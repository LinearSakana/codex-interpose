package hook

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/klauspost/compress/zstd"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"

	"codex-interpose/internal/filter"
	"codex-interpose/internal/proto"
	"codex-interpose/internal/tape"
	"codex-interpose/internal/winproc"
)

// TraceEvent is emitted as one JSONL line per gRPC message frame between Core and Code Mode Host.
type TraceEvent struct {
	Time       string         `json:"time"`
	Seq        int64          `json:"seq"`
	PID        int            `json:"pid"`
	RPC        string         `json:"rpc"`
	Direction  string         `json:"direction"` // "core->host" or "host->core"
	Size       int            `json:"size"`
	Mutated    bool           `json:"mutated,omitempty"`
	Decoded    any            `json:"decoded,omitempty"`
	RawBase64  string         `json:"raw_b64,omitempty"`
	Stream     int64          `json:"stream_id,omitempty"`
	Session    string         `json:"session_id,omitempty"`
	Execution  string         `json:"execution_id,omitempty"`
	Cell       string         `json:"cell_id,omitempty"`
	Invocation string         `json:"invocation_id,omitempty"`
	Tools      []string       `json:"tools,omitempty"`
	Hook       *filter.Report `json:"hook,omitempty"`
}

type Options struct {
	HostBin      string
	UpstreamURL  string // optional: connect to an existing Host/MockHost instead of spawning HostBin
	ListenAddr   string // e.g. "127.0.0.1:0"
	TraceLogPath string
	TapePath     string // optional: record lossless Host<->Core trajectory tape (.tape.jsonl)
	IncludeRaw   bool
	Interceptor  Interceptor
	Filter       *filter.Engine
	Job          *winproc.Job
}

type Proxy struct {
	opts        Options
	upstreamURL string
	proxyURL    string
	hostCmd     *exec.Cmd
	server      *http.Server
	listener    net.Listener
	zstdDec     *zstd.Decoder
	recorder    *tape.Recorder

	logMu     sync.Mutex
	logFile   *os.File
	seq       atomic.Int64
	streams   atomic.Int64
	corr      correlation
	closeOnce sync.Once
}

// Start launches the real codex-code-mode-host.exe over loopback gRPC and starts
// the transparent HTTP/2 (h2c) MITM proxy in front of it.
func Start(opts Options) (*Proxy, error) {
	if opts.ListenAddr == "" {
		opts.ListenAddr = "127.0.0.1:0"
	}

	p := &Proxy{opts: opts}

	if opts.TraceLogPath != "" {
		f, err := os.OpenFile(opts.TraceLogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, fmt.Errorf("open trace log %s: %w", opts.TraceLogPath, err)
		}
		p.logFile = f
	}
	if opts.TapePath != "" {
		rec, err := tape.NewRecorder(opts.TapePath)
		if err != nil {
			p.Close()
			return nil, err
		}
		p.recorder = rec
	}

	dec, err := zstd.NewReader(nil)
	if err != nil {
		p.Close()
		return nil, fmt.Errorf("init zstd decoder: %w", err)
	}
	p.zstdDec = dec

	if strings.TrimSpace(opts.UpstreamURL) != "" {
		p.upstreamURL = strings.TrimRight(strings.TrimSpace(opts.UpstreamURL), "/")
	} else {
		// Spawn upstream codex-code-mode-host.exe --listen grpc://127.0.0.1:0
		cmd := exec.Command(opts.HostBin, "--listen", "grpc://127.0.0.1:0")
		cmd.SysProcAttr = winproc.NoWindowSysProcAttr()
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			p.Close()
			return nil, fmt.Errorf("host stdout pipe: %w", err)
		}
		// Discard upstream stderr so pipe never blocks
		cmd.Stderr = io.Discard
		if err := cmd.Start(); err != nil {
			p.Close()
			return nil, fmt.Errorf("start host %s: %w", opts.HostBin, err)
		}
		p.hostCmd = cmd
		if opts.Job != nil {
			_ = opts.Job.AssignProcess(cmd.Process)
		}

		sc := bufio.NewScanner(stdout)
		if !sc.Scan() {
			p.Close()
			return nil, fmt.Errorf("host exited before publishing listen URL")
		}
		p.upstreamURL = strings.TrimSpace(sc.Text())
		go func() {
			for sc.Scan() {
			}
		}()
	}

	ln, err := net.Listen("tcp", opts.ListenAddr)
	if err != nil {
		p.Close()
		return nil, fmt.Errorf("listen %s: %w", opts.ListenAddr, err)
	}
	p.listener = ln
	p.proxyURL = "http://" + ln.Addr().String()

	h2Transport := &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	}
	client := &http.Client{Transport: h2Transport}

	h2s := &http2.Server{}
	p.server = &http.Server{
		Handler: h2c.NewHandler(p.newHandler(client), h2s),
	}
	go func() {
		_ = p.server.Serve(ln)
	}()

	return p, nil
}

func (p *Proxy) URL() string         { return p.proxyURL }
func (p *Proxy) UpstreamURL() string { return p.upstreamURL }

func (p *Proxy) Close() {
	p.closeOnce.Do(p.shutdown)
}

func (p *Proxy) shutdown() {
	if p.server != nil {
		_ = p.server.Close()
	}
	if p.hostCmd != nil && p.hostCmd.Process != nil {
		_ = p.hostCmd.Process.Kill()
	}
	if p.zstdDec != nil {
		p.zstdDec.Close()
	}
	if p.recorder != nil {
		_ = p.recorder.Close()
	}
	if p.logFile != nil {
		p.logMu.Lock()
		_ = p.logFile.Close()
		p.logMu.Unlock()
	}
}

func (p *Proxy) emitTrace(ev TraceEvent) {
	p.logMu.Lock()
	defer p.logMu.Unlock()
	ev.Time = time.Now().Format(time.RFC3339Nano)
	ev.Seq = p.seq.Add(1)
	ev.PID = os.Getpid()
	if ev.Hook != nil && ev.Hook.Cache != "" {
		dir := p.opts.Filter.SessionDir(ev.Session)
		if err := indexCached(dir, ev); err != nil {
			ev.Hook.Warning = strings.TrimSpace(ev.Hook.Warning + " cache index: " + err.Error())
		}
	}
	if p.logFile == nil {
		return
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	_, _ = p.logFile.Write(append(b, '\n'))
}

func (p *Proxy) newHandler(client *http.Client) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}

		rpcName := shortRPCName(r.URL.Path)
		reqEncoding := r.Header.Get("Grpc-Encoding")
		streamID := p.streams.Add(1)
		var binding atomic.Pointer[filter.Meta]
		known := r.URL.Path == "/codex.code_mode.v1.CodeModeHost/"+rpcName
		if p.recorder != nil {
			streamID = p.recorder.NextStreamID()
			p.recorder.RecordOpen(streamID, r.URL.Path)
		}
		pr, pw := io.Pipe()
		defer pr.Close()

		// Stream request frames Core -> Host
		go func() {
			defer pw.Close()
			for {
				comp, payload, err := readGRPCFrame(r.Body)
				if err == io.EOF {
					return
				}
				if err != nil {
					pw.CloseWithError(err)
					return
				}
				workPayload := payload
				workComp := comp
				if comp && reqEncoding == "zstd" {
					if dec, derr := p.zstdDec.DecodeAll(payload, nil); derr == nil {
						workPayload = dec
						workComp = false
					}
				}
				if p.recorder != nil {
					p.recorder.RecordFrame(streamID, r.URL.Path, tape.DirCoreToHost, workPayload)
				}

				mutated := false
				m := filter.Meta{RPC: rpcName}
				var report *filter.Report
				if known && !workComp {
					m = p.corr.request(rpcName, workPayload)
					binding.Store(&m)
					if p.opts.Filter != nil && m.Stage == "raw" {
						raw := proto.DecodeCompleteToolCallRequest(workPayload)
						value := raw.OutputJSON
						if !raw.Succeeded {
							value = raw.FailedMsg
						}
						_, dec := p.opts.Filter.Process(m, []string{value})
						report = &dec
					}
				}
				if known && !workComp && p.opts.Interceptor != nil && rpcName == "CompleteToolCall" {
					info := proto.DecodeCompleteToolCallRequest(workPayload)
					if info.Succeeded {
						if next, ok := proto.MutateCompleteToolCallOutput(workPayload, func(outJSON []byte) ([]byte, bool) {
							return p.opts.Interceptor.OnRawToolOutput(r.Context(), info, outJSON)
						}); ok {
							workPayload = next
							workComp = false
							mutated = true
						}
					}
				}

				p.recordFrame(streamID, m, "core->host", workPayload, mutated, report)
				if err := writeGRPCFrame(pw, workComp, workPayload); err != nil {
					return
				}
			}
		}()

		upReq, err := http.NewRequestWithContext(r.Context(), r.Method, p.upstreamURL+r.URL.RequestURI(), pr)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		for k, vals := range r.Header {
			if strings.EqualFold(k, "Content-Length") {
				continue
			}
			// Omit Grpc-Accept-Encoding on loopback so upstream sends uncompressed frames.
			// Also omit Grpc-Encoding if we decompressed zstd on the request side.
			if strings.EqualFold(k, "Grpc-Accept-Encoding") {
				continue
			}
			if strings.EqualFold(k, "Grpc-Encoding") && reqEncoding == "zstd" {
				continue
			}
			for _, v := range vals {
				upReq.Header.Add(k, v)
			}
		}

		resp, err := client.Do(upReq)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()

		respEncoding := resp.Header.Get("Grpc-Encoding")
		for k, vals := range resp.Header {
			if strings.EqualFold(k, "Content-Length") {
				continue
			}
			if strings.EqualFold(k, "Grpc-Encoding") && respEncoding == "zstd" {
				continue
			}
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		flusher, _ := w.(http.Flusher)
		if flusher != nil {
			flusher.Flush()
		}

		// Stream response frames Host -> Core
		var opened string
		defer func() {
			if opened != "" {
				p.corr.drop(opened)
			}
		}()
		for {
			comp, payload, err := readGRPCFrame(resp.Body)
			if err == io.EOF {
				break
			}
			if err != nil {
				break
			}
			workPayload := payload
			workComp := comp
			if comp && respEncoding == "zstd" {
				if dec, derr := p.zstdDec.DecodeAll(payload, nil); derr == nil {
					workPayload = dec
					workComp = false
				}
			}
			if p.recorder != nil {
				p.recorder.RecordFrame(streamID, r.URL.Path, tape.DirHostToCore, workPayload)
			}

			mutated := false
			m := filter.Meta{RPC: rpcName}
			var report *filter.Report
			if known && !workComp {
				if req := binding.Load(); req != nil {
					m = *req
				}
				if rpcName == "OpenSession" {
					m.Session = opened
				}
				m = p.corr.response(m, workPayload)
				if rpcName == "OpenSession" {
					opened = m.Session
				}
				if rpcName == "CloseSession" {
					p.corr.drop(m.Session)
				}
				if m.Stage == "outcome" && (p.opts.Filter != nil || p.opts.Interceptor != nil) {
					workPayload, mutated, report = p.outcome(r.Context(), m, workPayload)
				}
			}

			p.recordFrame(streamID, m, "host->core", workPayload, mutated, report)
			if err := writeGRPCFrame(w, workComp, workPayload); err != nil {
				break
			}
			if flusher != nil {
				flusher.Flush()
			}
		}

		// Forward HTTP/2 trailers (grpc-status, grpc-message, etc.)
		for k, vals := range resp.Trailer {
			for _, v := range vals {
				w.Header().Add(http.TrailerPrefix+k, v)
			}
		}
		if p.recorder != nil {
			p.recorder.RecordClose(streamID, r.URL.Path, resp.StatusCode, resp.Trailer.Get("Grpc-Status"), resp.Trailer.Get("Grpc-Message"))
		}
	})
}

func (p *Proxy) outcome(ctx context.Context, m filter.Meta, b []byte) ([]byte, bool, *filter.Report) {
	mutate := proto.MutateWaitResponseOutcome
	if m.RPC == "Execute" {
		mutate = proto.MutateExecuteEventOutcome
	}
	var report *filter.Report
	next, changed := mutate(b, func(items []proto.ContentItem) ([]proto.ContentItem, bool) {
		modified := false
		if p.opts.Filter != nil {
			var texts []string
			for _, it := range items {
				if it.Kind == "text" {
					texts = append(texts, it.Text)
				}
			}
			values, d := p.opts.Filter.Process(m, texts)
			report = &d
			if !slices.Equal(texts, values) {
				for i, j := 0, 0; i < len(items); i++ {
					if items[i].Kind == "text" {
						items[i].Text = values[j]
						j++
					}
				}
				modified = true
			}
		}
		if ic := p.opts.Interceptor; ic != nil {
			var ob []byte
			if m.RPC == "Execute" {
				ob, _, _ = proto.ExtractExecuteEventOutcome(b)
			} else {
				ob, _ = proto.ExtractWaitResponseOutcome(b)
			}
			if out, ok := ic.OnExecutionOutcome(ctx, m.RPC, proto.DecodeExecutionOutcome(ob), items); ok {
				return out, true
			}
		}
		return items, modified
	})
	return next, changed, report
}

func (p *Proxy) recordFrame(streamID int64, m filter.Meta, direction string, payload []byte, mutated bool, report *filter.Report) {
	if p.logFile == nil && (report == nil || report.Cache == "") {
		return
	}
	ev := TraceEvent{
		RPC:        m.RPC,
		Stream:     streamID,
		Session:    m.Session,
		Execution:  m.Execution,
		Cell:       m.Cell,
		Invocation: m.Invocation,
		Tools:      m.Tools,
		Hook:       report,
		Direction:  direction,
		Size:       len(payload),
		Mutated:    mutated,
	}
	if p.logFile == nil {
		p.emitTrace(ev)
		return
	}
	ev.Decoded = decodeForTrace(m.RPC, direction, payload)
	if p.opts.IncludeRaw {
		ev.RawBase64 = base64.StdEncoding.EncodeToString(payload)
	} else if p.opts.Filter != nil {
		ev.Decoded = tracePreview(ev.Decoded)
	}
	p.emitTrace(ev)
}

func decodeForTrace(rpcName, direction string, payload []byte) any {
	switch rpcName + ":" + direction {
	case "OpenSession:host->core":
		return proto.DecodeSessionEvent(payload)
	case "Execute:core->host":
		return proto.DecodeExecuteRequest(payload)
	case "Execute:host->core":
		if ob, isOutcome, isStarted := proto.ExtractExecuteEventOutcome(payload); isOutcome {
			return proto.DecodeExecutionOutcome(ob)
		} else if isStarted {
			return map[string]string{"event": "ExecutionStarted"}
		}
	case "Wait:host->core", "Terminate:host->core":
		if ob, ok := proto.ExtractWaitResponseOutcome(payload); ok {
			return proto.DecodeExecutionOutcome(ob)
		}
	case "SubscribeToToolCalls:host->core":
		return proto.DecodeToolCall(payload)
	case "CompleteToolCall:core->host":
		return proto.DecodeCompleteToolCallRequest(payload)
	}
	return nil
}

func shortRPCName(path string) string {
	if idx := strings.LastIndex(path, "/"); idx >= 0 {
		return path[idx+1:]
	}
	return path
}

func readGRPCFrame(r io.Reader) (bool, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return false, nil, err
	}
	comp := hdr[0] == 1
	n := binary.BigEndian.Uint32(hdr[1:5])
	payload := make([]byte, n)
	if n > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return false, nil, err
		}
	}
	return comp, payload, nil
}

func writeGRPCFrame(w io.Writer, compressed bool, payload []byte) error {
	var hdr [5]byte
	if compressed {
		hdr[0] = 1
	}
	binary.BigEndian.PutUint32(hdr[1:5], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}
