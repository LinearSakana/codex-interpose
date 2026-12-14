package hook_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"codex-interpose/internal/filter"
	"codex-interpose/internal/hook"
	"codex-interpose/internal/proto"
	"codex-interpose/internal/tape"
)

func TestFilterMockHost(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "fixture.tape.jsonl")
	writeSyntheticTape(t, src)
	tp, err := tape.Load(src)
	if err != nil {
		t.Fatal(err)
	}
	// Include unknown fields around text, media and an entire future item.
	inner := pbStr(42, "extension")
	outer := pbStr(63, "future")
	image := pbBytes(2, pbStr(1, "data:image/png;base64,xyz"))
	audio := pbBytes(3, pbStr(1, "data:audio/wav;base64,xyz"))
	text := append(pbBytes(1, append(pbStr(1, `{"exit_code":0,"output":"浣犲ソ"}`), inner...)), outer...)
	var oc []byte
	for _, it := range [][]byte{image, text, audio, outer} {
		oc = append(oc, pbBytes(2, it)...)
	}
	oc = append(oc, pbStr(1, "1")...)
	oc = append(oc, pbBytes(5, nil)...)
	oc = append(oc, pbVarint(99, 42)...)
	for _, st := range tp.Streams {
		if st.RPC == "Execute" {
			if proto.ExtractStringField(st.ReqFrames[0].Payload, 2) == "exec-1" {
				st.RespFrames[1].Payload = pbBytes(2, oc)
			} else {
				st.RespFrames[1].Payload = encodeExecutionOutcomeEvent("2", strings.Repeat("Q", 40000))
			}
		}
		if st.RPC == "SubscribeToToolCalls" {
			st.RespFrames[2].Payload = encodeToolCall("sess-test-001", "exec-2", "2", "inv-2b", "apply_patch", "{}", 2)
		}
	}
	mh, err := tape.StartMockHost(tp, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer mh.Close()
	trace := filepath.Join(dir, "trace.jsonl")
	p, err := hook.Start(hook.Options{UpstreamURL: mh.URL(), TraceLogPath: trace, Filter: filter.Open("builtin", trace+".cache")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rep, err := tape.RunMockCore(ctx, tp, p.URL())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range mh.Received() {
		if f.ChangedFromTape {
			t.Fatal("request modified", f.RPC)
		}
	}
	if rep.RespFramesChanged != 1 {
		t.Fatalf("%d changed", rep.RespFramesChanged)
	}
	for _, f := range rep.Received {
		if !f.ChangedFromTape {
			continue
		}
		for _, extension := range [][]byte{image, audio, inner, outer, pbVarint(99, 42)} {
			if !bytes.Contains(f.Payload, extension) {
				t.Fatal("lost field")
			}
		}
		b, _, _ := proto.ExtractExecuteEventOutcome(f.Payload)
		items := proto.DecodeExecutionOutcome(b).ContentItems
		if len(items) != 4 || items[0].Kind != "image" || !strings.HasPrefix(items[1].Text, "你好") || items[2].Kind != "audio" || items[3].Kind != "unknown" {
			t.Fatal(items)
		}
	}
	file, err := os.Open(trace)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	routes := map[string]string{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var event hook.TraceEvent
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			t.Fatal(err)
		}
		if d := event.Hook; d != nil {
			if event.Session != "sess-test-001" || event.Cell == "" || len(event.Tools) == 0 {
				t.Fatal("lost correlation", event)
			}
			if d.Stage == "outcome" {
				routes[event.Execution] = d.Route
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if routes["exec-1"] != "shell" || routes["exec-2"] != "allowlist[1]" {
		t.Fatal(routes)
	}
	if _, err := os.Stat(trace + ".cache"); !os.IsNotExist(err) {
		t.Fatal("unexpected disk cache")
	}
}

func TestWaitAndTerminateMockHost(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "flow.tape.jsonl")
	rec, err := tape.NewRecorder(path)
	if err != nil {
		t.Fatal(err)
	}
	// Same cell and execution IDs, two distinct sessions. One execution
	// inherits a bypass marker across yield, the other gets compacted.
	send := func(rpc string, req, resp []byte) {
		id := rec.NextStreamID()
		path := svcPrefix + rpc
		rec.RecordOpen(id, path)
		rec.RecordFrame(id, path, tape.DirCoreToHost, req)
		rec.RecordFrame(id, path, tape.DirHostToCore, resp)
		rec.RecordClose(id, path, 200, "0", "")
	}
	for _, sid := range []string{"A", "B"} {
		src := "text(x)"
		if sid == "A" {
			src = "// interpose:pass\n" + src
		}
		send("Execute", encodeExecuteRequest(sid, "exec", "call", src), pbBytes(2, append(pbStr(1, "1"), pbBytes(3, nil)...)))
	}
	original := strings.Repeat("你好", 6000)
	ob, _, _ := proto.ExtractExecuteEventOutcome(encodeExecutionOutcomeEvent("1", original))
	send("Wait", append(pbStr(1, "A"), pbStr(2, "1")...), pbBytes(1, ob))
	send("Terminate", append(pbStr(1, "B"), pbStr(2, "1")...), pbBytes(1, ob))
	rec.Close()
	tp, err := tape.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	mh, err := tape.StartMockHost(tp, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer mh.Close()
	e := filter.Open("builtin", filepath.Join(dir, "cache"))
	p, err := hook.Start(hook.Options{UpstreamURL: mh.URL(), Filter: e})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rep, err := tape.RunMockCore(ctx, tp, p.URL())
	if err != nil {
		t.Fatal(err)
	}
	if rep.RespFramesChanged != 1 || !rep.Received[3].ChangedFromTape || rep.Received[3].RPC != "Terminate" {
		t.Fatal("incorrect session mapping")
	}
	if _, err := os.Stat(e.SessionDir("A")); !os.IsNotExist(err) {
		t.Fatal("bypass persisted")
	}
	files, err := filepath.Glob(filepath.Join(e.SessionDir("B"), "*.txt"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	got, err := os.ReadFile(files[0])
	if err != nil || string(got) != original {
		t.Fatal("cache does not contain original")
	}
	index, err := os.ReadFile(filepath.Join(e.SessionDir("B"), "trajectory.jsonl"))
	var entry hook.TraceEvent
	if err != nil || json.Unmarshal(index, &entry) != nil || entry.Session != "B" || entry.Execution != "exec" || entry.Hook == nil || len(entry.Hook.Cache) == 0 || entry.Hook.Preview != "" || entry.Decoded != nil {
		t.Fatalf("cache index %s %v", index, err)
	}
}
