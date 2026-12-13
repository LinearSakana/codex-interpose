package tape

import (
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"

	"codex-interpose/internal/proto"
)

type streamPusher struct {
	frames chan []byte
	done   chan struct{}
	once   sync.Once
}

func newStreamPusher() *streamPusher {
	return &streamPusher{
		frames: make(chan []byte, 64),
		done:   make(chan struct{}),
	}
}

func (sp *streamPusher) push(payload []byte) bool {
	select {
	case <-sp.done:
		return false
	case sp.frames <- payload:
		return true
	}
}

func (sp *streamPusher) close() {
	sp.once.Do(func() { close(sp.done) })
}

type scheduledFrame struct {
	frame   RecordedFrame
	emitted bool
}

type expectedComplete struct {
	openSeq      int64
	invocationID string
}

// MockHost exposes a recorded tape's Host side as a real HTTP/2 (h2c) gRPC server.
// The main codex-interpose Proxy can connect to MockHost via --upstream or hook.Options.UpstreamURL.
type MockHost struct {
	tape     *Tape
	listener net.Listener
	server   *http.Server
	url      string

	waitTimeout time.Duration

	mu                sync.Mutex
	queues            map[string][]*Stream
	completeByInv     map[string]*Stream
	pendingToolCalls  []*scheduledFrame
	pendingSessionEvs []*scheduledFrame
	expectedCompletes []expectedComplete

	openPusher *streamPusher
	subPusher  *streamPusher
	subReady   chan struct{}

	completedCh map[string]chan struct{}
	received    []CapturedFrame
}

// StartMockHost starts an HTTP/2 h2c gRPC server replaying the Host side of tape t.
// listenAddr may be "127.0.0.1:0" or "grpc://127.0.0.1:0".
func StartMockHost(t *Tape, listenAddr string) (*MockHost, error) {
	addr := strings.TrimPrefix(strings.TrimSpace(listenAddr), "grpc://")
	if addr == "" {
		addr = "127.0.0.1:0"
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("mock host listen %s: %w", addr, err)
	}

	mh := &MockHost{
		tape:          t,
		listener:      ln,
		url:           "http://" + ln.Addr().String(),
		waitTimeout:   10 * time.Second,
		queues:        make(map[string][]*Stream),
		completeByInv: make(map[string]*Stream),
		subReady:      make(chan struct{}),
		completedCh:   make(map[string]chan struct{}),
	}
	mh.indexTape(t)

	h2s := &http2.Server{}
	mh.server = &http.Server{
		Handler: h2c.NewHandler(http.HandlerFunc(mh.serveHTTP), h2s),
	}
	go func() {
		_ = mh.server.Serve(ln)
	}()
	return mh, nil
}

func (mh *MockHost) indexTape(t *Tape) {
	for _, st := range t.Streams {
		mh.queues[st.RPC] = append(mh.queues[st.RPC], st)
		switch st.RPC {
		case "OpenSession":
			// Frame 0 is SessionOpened (sent immediately on open); subsequent frames are pushed causally.
			for i := 1; i < len(st.RespFrames); i++ {
				mh.pendingSessionEvs = append(mh.pendingSessionEvs, &scheduledFrame{frame: st.RespFrames[i]})
			}
		case "SubscribeToToolCalls":
			for _, rf := range st.RespFrames {
				mh.pendingToolCalls = append(mh.pendingToolCalls, &scheduledFrame{frame: rf})
			}
		case "CompleteToolCall":
			if len(st.ReqFrames) > 0 {
				invID := proto.ExtractStringField(st.ReqFrames[0].Payload, 2)
				if invID != "" {
					mh.completeByInv[invID] = st
					mh.expectedCompletes = append(mh.expectedCompletes, expectedComplete{
						openSeq:      st.OpenSeq,
						invocationID: invID,
					})
				}
			}
		}
	}
	sort.Slice(mh.pendingToolCalls, func(i, j int) bool {
		return mh.pendingToolCalls[i].frame.Seq < mh.pendingToolCalls[j].frame.Seq
	})
	sort.Slice(mh.pendingSessionEvs, func(i, j int) bool {
		return mh.pendingSessionEvs[i].frame.Seq < mh.pendingSessionEvs[j].frame.Seq
	})
	sort.Slice(mh.expectedCompletes, func(i, j int) bool {
		return mh.expectedCompletes[i].openSeq < mh.expectedCompletes[j].openSeq
	})
}

func (mh *MockHost) URL() string { return mh.url }

// Received returns a snapshot of all core->host frames observed by MockHost.
func (mh *MockHost) Received() []CapturedFrame {
	mh.mu.Lock()
	defer mh.mu.Unlock()
	out := make([]CapturedFrame, len(mh.received))
	copy(out, mh.received)
	return out
}

func (mh *MockHost) Close() {
	mh.closeActiveStreams()
	if mh.server != nil {
		_ = mh.server.Close()
	}
}

func (mh *MockHost) closeActiveStreams() {
	mh.mu.Lock()
	op := mh.openPusher
	sp := mh.subPusher
	mh.openPusher = nil
	mh.subPusher = nil
	mh.subReady = make(chan struct{})
	mh.mu.Unlock()

	if op != nil {
		op.close()
	}
	if sp != nil {
		sp.close()
	}
}

func (mh *MockHost) popStream(rpc string) *Stream {
	mh.mu.Lock()
	defer mh.mu.Unlock()
	q := mh.queues[rpc]
	if len(q) == 0 {
		return nil
	}
	st := q[0]
	mh.queues[rpc] = q[1:]
	return st
}

func (mh *MockHost) matchCompleteStream(invID string) *Stream {
	mh.mu.Lock()
	defer mh.mu.Unlock()
	if invID != "" {
		if st, ok := mh.completeByInv[invID]; ok {
			delete(mh.completeByInv, invID)
			// Also remove from FIFO queue if present.
			q := mh.queues["CompleteToolCall"]
			for i, cand := range q {
				if cand == st {
					mh.queues["CompleteToolCall"] = append(q[:i], q[i+1:]...)
					break
				}
			}
			return st
		}
	}
	q := mh.queues["CompleteToolCall"]
	if len(q) == 0 {
		return nil
	}
	st := q[0]
	mh.queues["CompleteToolCall"] = q[1:]
	return st
}

func (mh *MockHost) recordReceived(rpc, path string, payload []byte, expected []byte, hasExpected bool) {
	cp := append([]byte(nil), payload...)
	cf := CapturedFrame{
		Time:            time.Now().Format(time.RFC3339Nano),
		RPC:             rpc,
		Path:            path,
		Direction:       DirCoreToHost,
		Size:            len(cp),
		ChangedFromTape: hasExpected && !equalBytes(cp, expected),
		Decoded:         DecodeSummary(rpc, DirCoreToHost, cp),
		RawBase64:       base64.StdEncoding.EncodeToString(cp),
		Payload:         cp,
	}
	mh.mu.Lock()
	mh.received = append(mh.received, cf)
	mh.mu.Unlock()
}

func (mh *MockHost) getCompletedChan(invID string) chan struct{} {
	mh.mu.Lock()
	defer mh.mu.Unlock()
	ch, ok := mh.completedCh[invID]
	if !ok {
		ch = make(chan struct{})
		mh.completedCh[invID] = ch
	}
	return ch
}

func (mh *MockHost) markCompleted(invID string) {
	if invID == "" {
		return
	}
	mh.mu.Lock()
	ch, ok := mh.completedCh[invID]
	if !ok {
		ch = make(chan struct{})
		mh.completedCh[invID] = ch
	}
	mh.mu.Unlock()

	select {
	case <-ch:
	default:
		close(ch)
	}
}

func (mh *MockHost) emitToolCallsBefore(maxSeq int64) {
	var toEmit [][]byte
	mh.mu.Lock()
	for _, sf := range mh.pendingToolCalls {
		if !sf.emitted && sf.frame.Seq < maxSeq {
			sf.emitted = true
			toEmit = append(toEmit, sf.frame.Payload)
		}
	}
	ready := mh.subReady
	sp := mh.subPusher
	mh.mu.Unlock()

	if len(toEmit) == 0 {
		return
	}
	if sp == nil {
		select {
		case <-ready:
			mh.mu.Lock()
			sp = mh.subPusher
			mh.mu.Unlock()
		case <-time.After(2 * time.Second):
			return
		}
	}
	if sp == nil {
		return
	}
	for _, payload := range toEmit {
		sp.push(payload)
	}
}

func (mh *MockHost) emitSessionEventsUpTo(maxSeq int64) {
	var toEmit [][]byte
	mh.mu.Lock()
	for _, sf := range mh.pendingSessionEvs {
		if !sf.emitted && sf.frame.Seq <= maxSeq {
			sf.emitted = true
			toEmit = append(toEmit, sf.frame.Payload)
		}
	}
	op := mh.openPusher
	mh.mu.Unlock()

	if op == nil {
		return
	}
	for _, payload := range toEmit {
		op.push(payload)
	}
}

func (mh *MockHost) waitCompletesInRange(minSeq, maxSeq int64) {
	var invIDs []string
	mh.mu.Lock()
	for _, ec := range mh.expectedCompletes {
		if ec.openSeq > minSeq && ec.openSeq < maxSeq {
			invIDs = append(invIDs, ec.invocationID)
		}
	}
	mh.mu.Unlock()

	if len(invIDs) == 0 {
		return
	}
	deadline := time.NewTimer(mh.waitTimeout)
	defer deadline.Stop()
	for _, invID := range invIDs {
		ch := mh.getCompletedChan(invID)
		select {
		case <-ch:
		case <-deadline.C:
			return
		}
	}
}

func (mh *MockHost) readAllReqFrames(r *http.Request) ([][]byte, error) {
	var frames [][]byte
	for {
		_, payload, err := ReadGRPCFrame(r.Body)
		if err == io.EOF {
			return frames, nil
		}
		if err != nil {
			return frames, err
		}
		frames = append(frames, payload)
	}
}

func writeGRPCHeaders(w http.ResponseWriter, statusCode int) http.Flusher {
	if statusCode == 0 {
		statusCode = http.StatusOK
	}
	w.Header().Set("Content-Type", "application/grpc")
	w.Header().Add("Trailer", "Grpc-Status")
	w.Header().Add("Trailer", "Grpc-Message")
	w.WriteHeader(statusCode)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	return flusher
}

func writeGRPCTrailers(w http.ResponseWriter, grpcStatus, grpcMsg string) {
	if grpcStatus == "" {
		grpcStatus = "0"
	}
	w.Header().Set(http.TrailerPrefix+"Grpc-Status", grpcStatus)
	if grpcMsg != "" {
		w.Header().Set(http.TrailerPrefix+"Grpc-Message", grpcMsg)
	}
}

func (mh *MockHost) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		w.WriteHeader(http.StatusOK)
		return
	}

	rpcName := ShortRPCName(r.URL.Path)
	reqFrames, _ := mh.readAllReqFrames(r)

	switch rpcName {
	case "OpenSession":
		st := mh.popStream(rpcName)
		mh.captureReqFrames(rpcName, r.URL.Path, reqFrames, st)
		mh.handleOpenSession(w, r, st)
	case "SubscribeToToolCalls":
		st := mh.popStream(rpcName)
		mh.captureReqFrames(rpcName, r.URL.Path, reqFrames, st)
		mh.handleSubscribe(w, r, st)
	case "CompleteToolCall":
		invID := ""
		if len(reqFrames) > 0 {
			invID = proto.ExtractStringField(reqFrames[0], 2)
		}
		st := mh.matchCompleteStream(invID)
		mh.captureReqFrames(rpcName, r.URL.Path, reqFrames, st)
		mh.writeSimpleStream(w, st)
		mh.markCompleted(invID)
	case "Execute", "Wait", "Terminate":
		st := mh.popStream(rpcName)
		mh.captureReqFrames(rpcName, r.URL.Path, reqFrames, st)
		mh.handleExecutionStream(w, st)
	case "CloseSession":
		st := mh.popStream(rpcName)
		mh.captureReqFrames(rpcName, r.URL.Path, reqFrames, st)
		if st != nil {
			mh.emitSessionEventsUpTo(st.OpenSeq)
		}
		mh.writeSimpleStream(w, st)
		mh.closeActiveStreams()
	default:
		st := mh.popStream(rpcName)
		mh.captureReqFrames(rpcName, r.URL.Path, reqFrames, st)
		mh.writeSimpleStream(w, st)
	}
}

func (mh *MockHost) captureReqFrames(rpc, path string, reqFrames [][]byte, st *Stream) {
	for i, payload := range reqFrames {
		var exp []byte
		hasExp := false
		if st != nil && i < len(st.ReqFrames) {
			exp = st.ReqFrames[i].Payload
			hasExp = true
		}
		mh.recordReceived(rpc, path, payload, exp, hasExp)
	}
}

func (mh *MockHost) writeSimpleStream(w http.ResponseWriter, st *Stream) {
	if st == nil {
		writeGRPCHeaders(w, http.StatusOK)
		writeGRPCTrailers(w, "12", "unmatched RPC in mock host tape")
		return
	}
	flusher := writeGRPCHeaders(w, st.HTTPStatus)
	for _, rf := range st.RespFrames {
		if err := WriteGRPCFrame(w, false, rf.Payload); err != nil {
			break
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
	writeGRPCTrailers(w, st.GRPCStatus, st.GRPCMsg)
}

func (mh *MockHost) handleOpenSession(w http.ResponseWriter, r *http.Request, st *Stream) {
	if st == nil {
		writeGRPCHeaders(w, http.StatusOK)
		writeGRPCTrailers(w, "12", "unmatched OpenSession in mock host tape")
		return
	}
	pusher := newStreamPusher()
	mh.mu.Lock()
	prev := mh.openPusher
	mh.openPusher = pusher
	mh.mu.Unlock()
	if prev != nil {
		prev.close()
	}

	flusher := writeGRPCHeaders(w, st.HTTPStatus)
	if len(st.RespFrames) > 0 {
		_ = WriteGRPCFrame(w, false, st.RespFrames[0].Payload)
		if flusher != nil {
			flusher.Flush()
		}
	}

	for {
		select {
		case payload := <-pusher.frames:
			if err := WriteGRPCFrame(w, false, payload); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		case <-pusher.done:
			// Drain any queued frames before closing.
			for {
				select {
				case payload := <-pusher.frames:
					_ = WriteGRPCFrame(w, false, payload)
					if flusher != nil {
						flusher.Flush()
					}
				default:
					writeGRPCTrailers(w, st.GRPCStatus, st.GRPCMsg)
					return
				}
			}
		case <-r.Context().Done():
			return
		}
	}
}

func (mh *MockHost) handleSubscribe(w http.ResponseWriter, r *http.Request, st *Stream) {
	if st == nil {
		writeGRPCHeaders(w, http.StatusOK)
		writeGRPCTrailers(w, "12", "unmatched SubscribeToToolCalls in mock host tape")
		return
	}
	pusher := newStreamPusher()
	mh.mu.Lock()
	prev := mh.subPusher
	mh.subPusher = pusher
	select {
	case <-mh.subReady:
	default:
		close(mh.subReady)
	}
	mh.mu.Unlock()
	if prev != nil {
		prev.close()
	}

	flusher := writeGRPCHeaders(w, st.HTTPStatus)
	for {
		select {
		case payload := <-pusher.frames:
			if err := WriteGRPCFrame(w, false, payload); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		case <-pusher.done:
			for {
				select {
				case payload := <-pusher.frames:
					_ = WriteGRPCFrame(w, false, payload)
					if flusher != nil {
						flusher.Flush()
					}
				default:
					writeGRPCTrailers(w, st.GRPCStatus, st.GRPCMsg)
					return
				}
			}
		case <-r.Context().Done():
			return
		}
	}
}

func (mh *MockHost) handleExecutionStream(w http.ResponseWriter, st *Stream) {
	if st == nil {
		writeGRPCHeaders(w, http.StatusOK)
		writeGRPCTrailers(w, "12", "unmatched Execute/Wait/Terminate in mock host tape")
		return
	}
	flusher := writeGRPCHeaders(w, st.HTTPStatus)
	prevSeq := st.OpenSeq
	for _, rf := range st.RespFrames {
		mh.emitToolCallsBefore(rf.Seq)
		mh.waitCompletesInRange(prevSeq, rf.Seq)
		mh.emitSessionEventsUpTo(rf.Seq)
		if err := WriteGRPCFrame(w, false, rf.Payload); err != nil {
			break
		}
		if flusher != nil {
			flusher.Flush()
		}
		prevSeq = rf.Seq
	}
	if st.CloseSeq > 0 {
		mh.emitSessionEventsUpTo(st.CloseSeq)
	}
	writeGRPCTrailers(w, st.GRPCStatus, st.GRPCMsg)
}
