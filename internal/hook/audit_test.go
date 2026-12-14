package hook_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"codex-interpose/internal/filter"
	"codex-interpose/internal/hook"
	"codex-interpose/internal/proto"
	"codex-interpose/internal/tape"
)

// Optional, aggregate-only replay of local audit previews. No source
// commands are evaluated, and no transcripts, tapes or traces are written.
func TestAuditPreviewsMockHost(t *testing.T) {
	path := os.Getenv("INTERPOSE_TEST_AUDIT")
	if path == "" {
		t.Skip("set INTERPOSE_TEST_AUDIT to the audit_summary.json file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var audit struct {
		Examples map[string][]struct {
			Preview string `json:"out_preview"`
		} `json:"failure_examples"`
	}
	if err = json.Unmarshal(data, &audit); err != nil {
		t.Fatal(err)
	}
	tp := &tape.Tape{}
	var categories []string
	for category, examples := range audit.Examples {
		for _, ex := range examples {
			id := fmt.Sprint(len(categories) + 1)
			body := ex.Preview
			if _, rest, ok := strings.Cut(body, `Output:\n`); ok {
				body = rest
			}
			tp.Streams = append(tp.Streams, &tape.Stream{
				RPC: "Execute", Path: svcPrefix + "Execute", HTTPStatus: 200,
				ReqFrames:  []tape.RecordedFrame{{Payload: encodeExecuteRequest("audit", id, id, "")}},
				RespFrames: []tape.RecordedFrame{{Payload: encodeExecutionOutcomeEvent(id, body)}},
			})
			categories = append(categories, category)
		}
	}
	if len(categories) == 0 {
		t.Fatal("no examples")
	}
	mh, err := tape.StartMockHost(tp, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer mh.Close()
	p, err := hook.Start(hook.Options{UpstreamURL: mh.URL(), Filter: filter.Open("builtin", "")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rep, err := tape.RunMockCore(ctx, tp, p.URL())
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Received) != len(categories) {
		t.Fatal("missing responses")
	}
	changes := map[string]int{}
	for i, fr := range rep.Received {
		ob, ok, _ := proto.ExtractExecuteEventOutcome(fr.Payload)
		d := proto.DecodeExecutionOutcome(ob)
		if !ok || d.CellID != fmt.Sprint(i+1) || len(d.ContentItems) != 1 || !utf8.ValidString(d.ContentItems[0].Text) {
			t.Fatalf("invalid response %d", i)
		}
		if fr.ChangedFromTape {
			changes[categories[i]]++
		}
	}
	t.Logf("audit preview rows=%d, changed=%d, by group=%v", len(categories), rep.RespFramesChanged, changes)
}
