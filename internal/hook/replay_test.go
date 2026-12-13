package hook_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"codex-interpose/internal/hook"
	"codex-interpose/internal/proto"
	"codex-interpose/internal/tape"
)

const svcPrefix = "/codex.code_mode.v1.CodeModeHost/"

// Minimal protobuf encoders for building deterministic synthetic test tapes.
func pbStr(num protowire.Number, s string) []byte {
	var b []byte
	b = protowire.AppendTag(b, num, protowire.BytesType)
	return protowire.AppendString(b, s)
}

func pbBytes(num protowire.Number, v []byte) []byte {
	var b []byte
	b = protowire.AppendTag(b, num, protowire.BytesType)
	return protowire.AppendBytes(b, v)
}

func pbVarint(num protowire.Number, v uint64) []byte {
	var b []byte
	b = protowire.AppendTag(b, num, protowire.VarintType)
	return protowire.AppendVarint(b, v)
}

func encodeSessionOpened(sessionID string) []byte {
	opened := pbStr(1, sessionID)
	return pbBytes(1, opened)
}

func encodeCellClosed(execID, cellID string, finalSeq uint64) []byte {
	var cc []byte
	cc = append(cc, pbStr(1, execID)...)
	cc = append(cc, pbStr(2, cellID)...)
	cc = append(cc, pbVarint(3, finalSeq)...)
	return pbBytes(5, cc)
}

func encodeExecuteRequest(sessionID, execID, callID, source string) []byte {
	var b []byte
	b = append(b, pbStr(1, sessionID)...)
	b = append(b, pbStr(2, execID)...)
	b = append(b, pbStr(3, callID)...)
	b = append(b, pbStr(4, source)...)
	return b
}

func encodeExecutionStarted(execID, cellID string) []byte {
	var st []byte
	st = append(st, pbStr(1, execID)...)
	st = append(st, pbStr(2, cellID)...)
	return pbBytes(1, st)
}

func encodeExecutionOutcomeEvent(cellID, text string) []byte {
	textItem := pbBytes(1, pbStr(1, text)) // ContentItem{text: TextContent{text}}
	var oc []byte
	oc = append(oc, pbStr(1, cellID)...)
	oc = append(oc, pbBytes(2, textItem)...)
	oc = append(oc, pbBytes(5, nil)...) // completed: ExecutionCompleted{}
	oc = append(oc, pbVarint(6, 12345)...)
	return pbBytes(2, oc)
}

func encodeToolCall(sessionID, execID, cellID, invID, toolName, inputJSON string, seq uint64) []byte {
	tn := pbStr(1, toolName)
	var b []byte
	b = append(b, pbStr(1, sessionID)...)
	b = append(b, pbStr(2, execID)...)
	b = append(b, pbStr(3, cellID)...)
	b = append(b, pbStr(4, invID)...)
	b = append(b, pbBytes(6, tn)...)
	b = append(b, pbVarint(7, 1)...)
	b = append(b, pbBytes(8, []byte(inputJSON))...)
	b = append(b, pbVarint(9, seq)...)
	return b
}

func encodeCompleteToolCall(sessionID, invID, outputJSON string) []byte {
	succ := pbBytes(1, []byte(outputJSON))
	var b []byte
	b = append(b, pbStr(1, sessionID)...)
	b = append(b, pbStr(2, invID)...)
	b = append(b, pbBytes(3, succ)...)
	return b
}

func writeSyntheticTape(t *testing.T, path string) {
	t.Helper()
	rec, err := tape.NewRecorder(path)
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}

	const sid = "sess-test-001"

	// Stream 1: OpenSession
	sOpen := rec.NextStreamID()
	rec.RecordOpen(sOpen, svcPrefix+"OpenSession")
	rec.RecordFrame(sOpen, svcPrefix+"OpenSession", tape.DirCoreToHost, []byte{})
	rec.RecordFrame(sOpen, svcPrefix+"OpenSession", tape.DirHostToCore, encodeSessionOpened(sid))

	// Stream 2: SubscribeToToolCalls
	sSub := rec.NextStreamID()
	rec.RecordOpen(sSub, svcPrefix+"SubscribeToToolCalls")
	rec.RecordFrame(sSub, svcPrefix+"SubscribeToToolCalls", tape.DirCoreToHost, pbStr(1, sid))

	// Stream 3: Execute #1 with 1 nested ToolCall -> CompleteToolCall
	sExec1 := rec.NextStreamID()
	rec.RecordOpen(sExec1, svcPrefix+"Execute")
	rec.RecordFrame(sExec1, svcPrefix+"Execute", tape.DirCoreToHost, encodeExecuteRequest(sid, "exec-1", "call-1", "text(await tools.exec_command({cmd:'echo hi'}))"))
	rec.RecordFrame(sExec1, svcPrefix+"Execute", tape.DirHostToCore, encodeExecutionStarted("exec-1", "1"))
	rec.RecordFrame(sSub, svcPrefix+"SubscribeToToolCalls", tape.DirHostToCore, encodeToolCall(sid, "exec-1", "1", "inv-1", "exec_command", `{"cmd":"echo hi"}`, 1))

	sComp1 := rec.NextStreamID()
	rec.RecordOpen(sComp1, svcPrefix+"CompleteToolCall")
	rec.RecordFrame(sComp1, svcPrefix+"CompleteToolCall", tape.DirCoreToHost, encodeCompleteToolCall(sid, "inv-1", `{"output":"hi\n","exit_code":0}`))
	rec.RecordFrame(sComp1, svcPrefix+"CompleteToolCall", tape.DirHostToCore, []byte{})
	rec.RecordClose(sComp1, svcPrefix+"CompleteToolCall", 200, "0", "")

	rec.RecordFrame(sOpen, svcPrefix+"OpenSession", tape.DirHostToCore, encodeCellClosed("exec-1", "1", 1))
	rec.RecordFrame(sExec1, svcPrefix+"Execute", tape.DirHostToCore, encodeExecutionOutcomeEvent("1", "hi\n"))
	rec.RecordClose(sExec1, svcPrefix+"Execute", 200, "0", "")

	// Stream 4: Execute #2 with 2 concurrent ToolCalls -> CompleteToolCalls
	sExec2 := rec.NextStreamID()
	rec.RecordOpen(sExec2, svcPrefix+"Execute")
	rec.RecordFrame(sExec2, svcPrefix+"Execute", tape.DirCoreToHost, encodeExecuteRequest(sid, "exec-2", "call-2", "Promise.all([tools.a(), tools.b()])"))
	rec.RecordFrame(sExec2, svcPrefix+"Execute", tape.DirHostToCore, encodeExecutionStarted("exec-2", "2"))
	rec.RecordFrame(sSub, svcPrefix+"SubscribeToToolCalls", tape.DirHostToCore, encodeToolCall(sid, "exec-2", "2", "inv-2a", "tool_a", `{}`, 1))
	rec.RecordFrame(sSub, svcPrefix+"SubscribeToToolCalls", tape.DirHostToCore, encodeToolCall(sid, "exec-2", "2", "inv-2b", "tool_b", `{}`, 2))

	sComp2a := rec.NextStreamID()
	rec.RecordOpen(sComp2a, svcPrefix+"CompleteToolCall")
	rec.RecordFrame(sComp2a, svcPrefix+"CompleteToolCall", tape.DirCoreToHost, encodeCompleteToolCall(sid, "inv-2a", `{"v":"A"}`))
	rec.RecordFrame(sComp2a, svcPrefix+"CompleteToolCall", tape.DirHostToCore, []byte{})
	rec.RecordClose(sComp2a, svcPrefix+"CompleteToolCall", 200, "0", "")

	sComp2b := rec.NextStreamID()
	rec.RecordOpen(sComp2b, svcPrefix+"CompleteToolCall")
	rec.RecordFrame(sComp2b, svcPrefix+"CompleteToolCall", tape.DirCoreToHost, encodeCompleteToolCall(sid, "inv-2b", `{"v":"B"}`))
	rec.RecordFrame(sComp2b, svcPrefix+"CompleteToolCall", tape.DirHostToCore, []byte{})
	rec.RecordClose(sComp2b, svcPrefix+"CompleteToolCall", 200, "0", "")

	rec.RecordFrame(sExec2, svcPrefix+"Execute", tape.DirHostToCore, encodeExecutionOutcomeEvent("2", "A+B"))
	rec.RecordClose(sExec2, svcPrefix+"Execute", 200, "0", "")

	// Stream 5: CloseSession
	sClose := rec.NextStreamID()
	rec.RecordOpen(sClose, svcPrefix+"CloseSession")
	rec.RecordFrame(sClose, svcPrefix+"CloseSession", tape.DirCoreToHost, pbStr(1, sid))
	rec.RecordFrame(sClose, svcPrefix+"CloseSession", tape.DirHostToCore, []byte{})
	rec.RecordClose(sClose, svcPrefix+"CloseSession", 200, "0", "")

	rec.RecordClose(sOpen, svcPrefix+"OpenSession", 200, "0", "")
	rec.RecordClose(sSub, svcPrefix+"SubscribeToToolCalls", 200, "0", "")

	if err := rec.Close(); err != nil {
		t.Fatalf("rec.Close: %v", err)
	}
}

type dualTestInterceptor struct{}

func (dualTestInterceptor) OnRawToolOutput(_ context.Context, info proto.CompleteToolCallInfo, outputJSON []byte) ([]byte, bool) {
	if info.InvocationID == "inv-1" {
		return []byte(strings.ReplaceAll(string(outputJSON), "hi", "HI_FILTERED")), true
	}
	return outputJSON, false
}

func (dualTestInterceptor) OnExecutionOutcome(_ context.Context, _ string, _ proto.OutcomeInfo, items []proto.ContentItem) ([]proto.ContentItem, bool) {
	out := make([]proto.ContentItem, len(items))
	changed := false
	for i, it := range items {
		if it.Kind == "text" {
			it.Text = "[filtered] " + it.Text
			changed = true
		}
		out[i] = it
	}
	return out, changed
}

func TestReplayPassthroughAndRoundTripRecording(t *testing.T) {
	dir := t.TempDir()
	origPath := filepath.Join(dir, "orig.tape.jsonl")
	reRecPath := filepath.Join(dir, "rerecorded.tape.jsonl")
	tracePath := filepath.Join(dir, "trace.jsonl")

	writeSyntheticTape(t, origPath)
	tp, err := tape.Load(origPath)
	if err != nil {
		t.Fatalf("tape.Load: %v", err)
	}

	mh, err := tape.StartMockHost(tp, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartMockHost: %v", err)
	}
	defer mh.Close()

	proxy, err := hook.Start(hook.Options{
		UpstreamURL:  mh.URL(),
		ListenAddr:   "127.0.0.1:0",
		TraceLogPath: tracePath,
		TapePath:     reRecPath,
	})
	if err != nil {
		t.Fatalf("hook.Start: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rep, err := tape.RunMockCore(ctx, tp, proxy.URL())
	if err != nil {
		t.Fatalf("RunMockCore: %v", err)
	}
	proxy.Close()

	if rep.StreamsSent != 8 {
		t.Fatalf("expected 8 streams sent, got %d", rep.StreamsSent)
	}
	if rep.RespFramesChanged != 0 {
		t.Fatalf("expected 0 changed host->core frames in passthrough, got %d", rep.RespFramesChanged)
	}
	for _, fr := range mh.Received() {
		if fr.ChangedFromTape {
			t.Fatalf("unexpected mutation on core->host frame %s", fr.RPC)
		}
	}

	// Verify the re-recorded tape produced by Proxy can itself be replayed cleanly!
	tp2, err := tape.Load(reRecPath)
	if err != nil {
		t.Fatalf("load re-recorded tape: %v", err)
	}
	mh2, err := tape.StartMockHost(tp2, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartMockHost(2): %v", err)
	}
	defer mh2.Close()
	rep2, err := tape.RunMockCore(ctx, tp2, mh2.URL())
	if err != nil {
		t.Fatalf("RunMockCore(2): %v", err)
	}
	if rep2.StreamsSent != 8 || rep2.RespFramesChanged != 0 {
		t.Fatalf("round-trip replay mismatch: streams=%d changed=%d", rep2.StreamsSent, rep2.RespFramesChanged)
	}
}

func TestReplayDualDirectionMutation(t *testing.T) {
	dir := t.TempDir()
	tapePath := filepath.Join(dir, "mut.tape.jsonl")
	writeSyntheticTape(t, tapePath)

	tp, err := tape.Load(tapePath)
	if err != nil {
		t.Fatalf("tape.Load: %v", err)
	}
	mh, err := tape.StartMockHost(tp, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartMockHost: %v", err)
	}
	defer mh.Close()

	proxy, err := hook.Start(hook.Options{
		UpstreamURL: mh.URL(),
		ListenAddr:  "127.0.0.1:0",
		Interceptor: dualTestInterceptor{},
	})
	if err != nil {
		t.Fatalf("hook.Start: %v", err)
	}
	defer proxy.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rep, err := tape.RunMockCore(ctx, tp, proxy.URL())
	if err != nil {
		t.Fatalf("RunMockCore: %v", err)
	}

	// Check MockHost saw the mutated CompleteToolCall for inv-1.
	sawMutatedRaw := false
	for _, fr := range mh.Received() {
		if fr.RPC == "CompleteToolCall" && fr.ChangedFromTape {
			info := proto.DecodeCompleteToolCallRequest(fr.Payload)
			if info.InvocationID == "inv-1" && strings.Contains(info.OutputJSON, "HI_FILTERED") {
				sawMutatedRaw = true
			}
		}
	}
	if !sawMutatedRaw {
		t.Fatalf("MockHost did not observe expected OnRawToolOutput mutation for inv-1")
	}

	// Check MockCore saw both Execute outcomes mutated with "[filtered] ".
	mutatedOutcomes := 0
	for _, fr := range rep.Received {
		if fr.RPC == "Execute" && fr.ChangedFromTape {
			if ob, ok, _ := proto.ExtractExecuteEventOutcome(fr.Payload); ok {
				info := proto.DecodeExecutionOutcome(ob)
				if len(info.ContentItems) > 0 && strings.HasPrefix(info.ContentItems[0].Text, "[filtered] ") {
					mutatedOutcomes++
				}
			}
		}
	}
	if mutatedOutcomes != 2 {
		t.Fatalf("expected 2 mutated Execute outcomes on MockCore, got %d", mutatedOutcomes)
	}
}
