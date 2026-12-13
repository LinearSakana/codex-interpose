package tape

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"codex-interpose/internal/proto"
)

const (
	DirCoreToHost = "core->host"
	DirHostToCore = "host->core"

	KindOpen  = "open"
	KindFrame = "frame"
	KindClose = "close"
)

// Event is one JSONL record in a lossless Host<->Core gRPC trajectory tape.
type Event struct {
	Seq        int64  `json:"seq"`
	OffsetMs   int64  `json:"offset_ms"`
	StreamID   int64  `json:"stream_id"`
	Path       string `json:"path"`
	RPC        string `json:"rpc"`
	Direction  string `json:"direction"`
	Kind       string `json:"kind"`
	RawBase64  string `json:"raw_b64,omitempty"`
	HTTPStatus int    `json:"http_status,omitempty"`
	GRPCStatus string `json:"grpc_status,omitempty"`
	GRPCMsg    string `json:"grpc_msg,omitempty"`
}

// RecordedFrame is a single decoded protobuf frame from a tape.
type RecordedFrame struct {
	Seq      int64
	OffsetMs int64
	StreamID int64
	RPC      string
	Payload  []byte
}

// Stream groups all recorded events belonging to one HTTP/2 gRPC RPC stream.
type Stream struct {
	ID         int64
	Path       string
	RPC        string
	OpenSeq    int64
	CloseSeq   int64
	ReqFrames  []RecordedFrame
	RespFrames []RecordedFrame
	HTTPStatus int
	GRPCStatus string
	GRPCMsg    string
	Closed     bool
}

// Tape is an in-memory representation of a recorded Host<->Core session trajectory.
type Tape struct {
	Events  []Event
	Streams []*Stream // sorted by OpenSeq
}

// CapturedFrame records an actual wire frame observed by MockHost or MockCore during replay.
type CapturedFrame struct {
	Time            string `json:"time"`
	RPC             string `json:"rpc"`
	Path            string `json:"path"`
	Direction       string `json:"direction"`
	Size            int    `json:"size"`
	ChangedFromTape bool   `json:"changed_from_tape,omitempty"`
	Decoded         any    `json:"decoded,omitempty"`
	RawBase64       string `json:"raw_b64,omitempty"`
	Payload         []byte `json:"-"`
}

// Recorder writes lossless Host<->Core gRPC events to a JSONL tape file.
type Recorder struct {
	mu      sync.Mutex
	file    *os.File
	start   time.Time
	seq     atomic.Int64
	streams atomic.Int64
}

func NewRecorder(path string) (*Recorder, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create tape dir %s: %w", dir, err)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open tape %s: %w", path, err)
	}
	return &Recorder{
		file:  f,
		start: time.Now(),
	}, nil
}

func (r *Recorder) NextStreamID() int64 {
	return r.streams.Add(1)
}

func (r *Recorder) RecordOpen(streamID int64, path string) {
	r.write(Event{
		StreamID:  streamID,
		Path:      path,
		RPC:       ShortRPCName(path),
		Direction: DirCoreToHost,
		Kind:      KindOpen,
	})
}

func (r *Recorder) RecordFrame(streamID int64, path, direction string, payload []byte) {
	r.write(Event{
		StreamID:  streamID,
		Path:      path,
		RPC:       ShortRPCName(path),
		Direction: direction,
		Kind:      KindFrame,
		RawBase64: base64.StdEncoding.EncodeToString(payload),
	})
}

func (r *Recorder) RecordClose(streamID int64, path string, httpStatus int, grpcStatus, grpcMsg string) {
	r.write(Event{
		StreamID:   streamID,
		Path:       path,
		RPC:        ShortRPCName(path),
		Direction:  DirHostToCore,
		Kind:       KindClose,
		HTTPStatus: httpStatus,
		GRPCStatus: grpcStatus,
		GRPCMsg:    grpcMsg,
	})
}

func (r *Recorder) write(ev Event) {
	if r == nil {
		return
	}
	ev.Seq = r.seq.Add(1)
	ev.OffsetMs = time.Since(r.start).Milliseconds()
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	r.mu.Lock()
	if r.file != nil {
		_, _ = r.file.Write(b)
		_, _ = r.file.Write([]byte("\n"))
	}
	r.mu.Unlock()
}

func (r *Recorder) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return nil
	}
	err := r.file.Close()
	r.file = nil
	return err
}

// Load reads a JSONL tape file and reconstructs all streams in causal order.
func Load(path string) (*Tape, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open tape %s: %w", path, err)
	}
	defer f.Close()

	t := &Tape{}
	byID := make(map[int64]*Stream)

	sc := bufio.NewScanner(f)
	// Allow large frames (e.g. ExecuteRequest with full tool catalog or large tool outputs).
	sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
	lineNum := 0
	for sc.Scan() {
		lineNum++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			return nil, fmt.Errorf("parse tape %s line %d: %w", path, lineNum, err)
		}
		if ev.RPC == "" {
			ev.RPC = ShortRPCName(ev.Path)
		}
		t.Events = append(t.Events, ev)

		st, ok := byID[ev.StreamID]
		if !ok {
			st = &Stream{
				ID:         ev.StreamID,
				Path:       ev.Path,
				RPC:        ev.RPC,
				OpenSeq:    ev.Seq,
				HTTPStatus: 200,
				GRPCStatus: "0",
			}
			byID[ev.StreamID] = st
		}

		switch ev.Kind {
		case KindOpen:
			if ev.Seq < st.OpenSeq || st.OpenSeq == 0 {
				st.OpenSeq = ev.Seq
			}
		case KindFrame:
			var payload []byte
			if ev.RawBase64 != "" {
				payload, err = base64.StdEncoding.DecodeString(ev.RawBase64)
				if err != nil {
					return nil, fmt.Errorf("decode raw_b64 at line %d: %w", lineNum, err)
				}
			}
			rf := RecordedFrame{
				Seq:      ev.Seq,
				OffsetMs: ev.OffsetMs,
				StreamID: ev.StreamID,
				RPC:      ev.RPC,
				Payload:  payload,
			}
			if ev.Direction == DirCoreToHost {
				st.ReqFrames = append(st.ReqFrames, rf)
			} else {
				st.RespFrames = append(st.RespFrames, rf)
			}
		case KindClose:
			st.Closed = true
			st.CloseSeq = ev.Seq
			if ev.HTTPStatus != 0 {
				st.HTTPStatus = ev.HTTPStatus
			}
			if ev.GRPCStatus != "" {
				st.GRPCStatus = ev.GRPCStatus
			}
			st.GRPCMsg = ev.GRPCMsg
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("scan tape %s: %w", path, err)
	}

	for _, st := range byID {
		t.Streams = append(t.Streams, st)
	}
	sort.Slice(t.Streams, func(i, j int) bool {
		if t.Streams[i].OpenSeq != t.Streams[j].OpenSeq {
			return t.Streams[i].OpenSeq < t.Streams[j].OpenSeq
		}
		return t.Streams[i].ID < t.Streams[j].ID
	})
	return t, nil
}

// DumpCaptured writes captured frames as JSONL to path.
func DumpCaptured(path string, frames []CapturedFrame) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, fr := range frames {
		if err := enc.Encode(fr); err != nil {
			return err
		}
	}
	return nil
}

// DecodeSummary decodes known CodeModeHost frames into a human-readable struct for inspection.
func DecodeSummary(rpcName, direction string, payload []byte) any {
	switch rpcName + ":" + direction {
	case "OpenSession:" + DirHostToCore:
		return proto.DecodeSessionEvent(payload)
	case "Execute:" + DirCoreToHost:
		return proto.DecodeExecuteRequest(payload)
	case "Execute:" + DirHostToCore:
		if ob, isOutcome, isStarted := proto.ExtractExecuteEventOutcome(payload); isOutcome {
			return proto.DecodeExecutionOutcome(ob)
		} else if isStarted {
			return map[string]string{"event": "ExecutionStarted"}
		}
	case "Wait:" + DirHostToCore, "Terminate:" + DirHostToCore:
		if ob, ok := proto.ExtractWaitResponseOutcome(payload); ok {
			return proto.DecodeExecutionOutcome(ob)
		}
	case "SubscribeToToolCalls:" + DirHostToCore:
		return proto.DecodeToolCall(payload)
	case "CompleteToolCall:" + DirCoreToHost:
		return proto.DecodeCompleteToolCallRequest(payload)
	}
	return nil
}

func ShortRPCName(path string) string {
	if idx := strings.LastIndex(path, "/"); idx >= 0 {
		return path[idx+1:]
	}
	return path
}

func ReadGRPCFrame(r io.Reader) (bool, []byte, error) {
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

func WriteGRPCFrame(w io.Writer, compressed bool, payload []byte) error {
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

func equalBytes(a, b []byte) bool {
	return bytes.Equal(a, b)
}
