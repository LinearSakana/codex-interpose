package tape

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http2"

	"codex-interpose/internal/proto"
)

// ReplayReport summarizes a MockCore replay run against a target (e.g. codex-interpose Proxy).
type ReplayReport struct {
	TargetURL         string          `json:"target_url"`
	StreamsSent       int             `json:"streams_sent"`
	ReqFramesSent     int             `json:"req_frames_sent"`
	RespFramesRecvd   int             `json:"resp_frames_received"`
	RespFramesChanged int             `json:"resp_frames_changed"`
	Received          []CapturedFrame `json:"received,omitempty"`
}

type mockCoreRunner struct {
	tape      *Tape
	targetURL string
	client    *http.Client

	mu            sync.Mutex
	sessionMap    map[string]string // recordedSessionID -> liveSessionID
	completeByInv map[string]*Stream
	completeFIFO  []*Stream
	streamsSent   int
	reqSent       int
	received      []CapturedFrame
}

// RunMockCore replays the Core side of tape t against targetURL (an HTTP/2 h2c gRPC endpoint
// such as codex-interpose Proxy or a real/mock CodeModeHost).
func RunMockCore(ctx context.Context, t *Tape, targetURL string) (*ReplayReport, error) {
	targetURL = strings.TrimRight(strings.TrimSpace(targetURL), "/")
	h2Transport := &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	}
	defer h2Transport.CloseIdleConnections()

	r := &mockCoreRunner{
		tape:          t,
		targetURL:     targetURL,
		client:        &http.Client{Transport: h2Transport},
		sessionMap:    make(map[string]string),
		completeByInv: make(map[string]*Stream),
	}

	hasSubscribe := false
	for _, st := range t.Streams {
		if st.RPC == "SubscribeToToolCalls" {
			hasSubscribe = true
		}
		if st.RPC == "CompleteToolCall" {
			r.completeFIFO = append(r.completeFIFO, st)
			if len(st.ReqFrames) > 0 {
				invID := proto.ExtractStringField(st.ReqFrames[0].Payload, 2)
				if invID != "" {
					r.completeByInv[invID] = st
				}
			}
		}
	}

	bgCtx, bgCancel := context.WithCancel(ctx)
	var bgWG sync.WaitGroup
	var completeWG sync.WaitGroup

	for _, st := range t.Streams {
		if ctx.Err() != nil {
			break
		}
		switch st.RPC {
		case "CompleteToolCall":
			if hasSubscribe {
				// Triggered reactively when matching ToolCall arrives on SubscribeToToolCalls.
				continue
			}
			if err := r.runUnaryOrShortStream(ctx, st, ""); err != nil {
				bgCancel()
				bgWG.Wait()
				return nil, err
			}
		case "OpenSession":
			if err := r.startOpenSession(bgCtx, &bgWG, st); err != nil {
				bgCancel()
				bgWG.Wait()
				return nil, err
			}
		case "SubscribeToToolCalls":
			if err := r.startSubscribe(bgCtx, &bgWG, &completeWG, st); err != nil {
				bgCancel()
				bgWG.Wait()
				return nil, err
			}
		default:
			if err := r.runUnaryOrShortStream(ctx, st, ""); err != nil {
				bgCancel()
				bgWG.Wait()
				return nil, err
			}
		}
	}

	completeWG.Wait()
	bgCancel()
	bgWG.Wait()

	r.mu.Lock()
	defer r.mu.Unlock()
	changed := 0
	for _, fr := range r.received {
		if fr.ChangedFromTape {
			changed++
		}
	}
	return &ReplayReport{
		TargetURL:         targetURL,
		StreamsSent:       r.streamsSent,
		ReqFramesSent:     r.reqSent,
		RespFramesRecvd:   len(r.received),
		RespFramesChanged: changed,
		Received:          r.received,
	}, nil
}

func (r *mockCoreRunner) rewriteSessionID(rpc string, payload []byte) []byte {
	if rpc == "OpenSession" || rpc == "GetProcessMetrics" {
		return payload
	}
	recSID := proto.ExtractStringField(payload, 1)
	if recSID == "" {
		return payload
	}
	r.mu.Lock()
	liveSID := r.sessionMap[recSID]
	r.mu.Unlock()
	if liveSID == "" || liveSID == recSID {
		return payload
	}
	if next, ok := proto.RewriteStringField(payload, 1, liveSID); ok {
		return next
	}
	return payload
}

func (r *mockCoreRunner) encodeRequestBody(rpc string, frames []RecordedFrame, liveInvID string) ([]byte, int) {
	var buf bytes.Buffer
	for _, rf := range frames {
		payload := r.rewriteSessionID(rpc, rf.Payload)
		if rpc == "CompleteToolCall" && liveInvID != "" {
			if next, ok := proto.RewriteStringField(payload, 2, liveInvID); ok {
				payload = next
			}
		}
		_ = WriteGRPCFrame(&buf, false, payload)
	}
	return buf.Bytes(), len(frames)
}

func (r *mockCoreRunner) doGRPC(ctx context.Context, path string, body []byte, frameCount int) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.targetURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("Te", "trailers")

	r.mu.Lock()
	r.streamsSent++
	r.reqSent += frameCount
	r.mu.Unlock()

	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("grpc %s: %w", path, err)
	}
	return resp, nil
}

func (r *mockCoreRunner) recordReceived(rpc, path string, payload []byte, expected []byte, hasExpected bool) {
	cp := append([]byte(nil), payload...)
	cf := CapturedFrame{
		Time:            time.Now().Format(time.RFC3339Nano),
		RPC:             rpc,
		Path:            path,
		Direction:       DirHostToCore,
		Size:            len(cp),
		ChangedFromTape: hasExpected && !equalBytes(cp, expected),
		Decoded:         DecodeSummary(rpc, DirHostToCore, cp),
		RawBase64:       base64.StdEncoding.EncodeToString(cp),
		Payload:         cp,
	}
	r.mu.Lock()
	r.received = append(r.received, cf)
	r.mu.Unlock()
}

func (r *mockCoreRunner) startOpenSession(bgCtx context.Context, bgWG *sync.WaitGroup, st *Stream) error {
	body, n := r.encodeRequestBody(st.RPC, st.ReqFrames, "")
	resp, err := r.doGRPC(bgCtx, st.Path, body, n)
	if err != nil {
		return err
	}

	// Synchronously read the initial SessionOpened frame so we can remap session_id if needed.
	_, payload, err := ReadGRPCFrame(resp.Body)
	if err != nil {
		resp.Body.Close()
		return fmt.Errorf("OpenSession initial frame: %w", err)
	}
	var exp0 []byte
	hasExp0 := len(st.RespFrames) > 0
	if hasExp0 {
		exp0 = st.RespFrames[0].Payload
		recSID := proto.DecodeSessionEvent(exp0).SessionID
		liveSID := proto.DecodeSessionEvent(payload).SessionID
		if recSID != "" && liveSID != "" {
			r.mu.Lock()
			r.sessionMap[recSID] = liveSID
			r.mu.Unlock()
		}
	}
	r.recordReceived(st.RPC, st.Path, payload, exp0, hasExp0)

	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		defer resp.Body.Close()
		idx := 1
		for {
			_, p, err := ReadGRPCFrame(resp.Body)
			if err != nil {
				return
			}
			var exp []byte
			hasExp := idx < len(st.RespFrames)
			if hasExp {
				exp = st.RespFrames[idx].Payload
			}
			r.recordReceived(st.RPC, st.Path, p, exp, hasExp)
			idx++
		}
	}()
	return nil
}

func (r *mockCoreRunner) startSubscribe(bgCtx context.Context, bgWG, completeWG *sync.WaitGroup, st *Stream) error {
	body, n := r.encodeRequestBody(st.RPC, st.ReqFrames, "")
	resp, err := r.doGRPC(bgCtx, st.Path, body, n)
	if err != nil {
		return err
	}

	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		defer resp.Body.Close()
		idx := 0
		for {
			_, p, err := ReadGRPCFrame(resp.Body)
			if err != nil {
				return
			}
			var exp []byte
			hasExp := idx < len(st.RespFrames)
			if hasExp {
				exp = st.RespFrames[idx].Payload
			}
			r.recordReceived(st.RPC, st.Path, p, exp, hasExp)
			idx++

			tc := proto.DecodeToolCall(p)
			if tc.InvocationID == "" {
				continue
			}
			compSt := r.popCompleteStream(tc.InvocationID)
			if compSt == nil {
				continue
			}
			completeWG.Add(1)
			go func(cs *Stream, liveInv string) {
				defer completeWG.Done()
				_ = r.runUnaryOrShortStream(bgCtx, cs, liveInv)
			}(compSt, tc.InvocationID)
		}
	}()
	return nil
}

func (r *mockCoreRunner) popCompleteStream(invID string) *Stream {
	r.mu.Lock()
	defer r.mu.Unlock()
	if invID != "" {
		if st, ok := r.completeByInv[invID]; ok {
			delete(r.completeByInv, invID)
			for i, cand := range r.completeFIFO {
				if cand == st {
					r.completeFIFO = append(r.completeFIFO[:i], r.completeFIFO[i+1:]...)
					break
				}
			}
			return st
		}
	}
	if len(r.completeFIFO) == 0 {
		return nil
	}
	st := r.completeFIFO[0]
	r.completeFIFO = r.completeFIFO[1:]
	return st
}

func (r *mockCoreRunner) runUnaryOrShortStream(ctx context.Context, st *Stream, liveInvID string) error {
	body, n := r.encodeRequestBody(st.RPC, st.ReqFrames, liveInvID)
	resp, err := r.doGRPC(ctx, st.Path, body, n)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	idx := 0
	for {
		_, p, err := ReadGRPCFrame(resp.Body)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read %s frame: %w", st.RPC, err)
		}
		var exp []byte
		hasExp := idx < len(st.RespFrames)
		if hasExp {
			exp = st.RespFrames[idx].Payload
		}
		r.recordReceived(st.RPC, st.Path, p, exp, hasExp)
		idx++
	}
}
