package strategy

import (
	"strings"
	"testing"
)

func TestEnvelope(t *testing.T) {
	shell := Meta{Tools: []string{"exec_command"}}
	for raw, want := range map[string]string{
		`{"exit_code":0,"output":"ok\n","wall_time_seconds":0.25}`:                                     "ok\n",
		`{"session_id":123,"output":"","exit_code":null}`:                                              "[running session_id=123]",
		`[{"status":"fulfilled","value":{"content":[{"type":"text","text":"done"}],"isError":false}}]`: "[#1] done",
	} {
		if out, _ := envelope(shell, raw); out != want {
			t.Error(out)
		}
	}
	for _, raw := range []string{
		`{"exit_code":1,"output":"bad"}`,
		`{"exit_code":0,"output":"ok","warning":"extra"}`,
		`{"content":[{"type":"text","text":"failed"}],"isError":true}`,
		`[{"status":"rejected","reason":"no"}]`,
		`{"content":[{"type":"image","data":"a"}]}`,
		`{"content":[{"type":"text","text":"ok"}],"structuredContent":{}}`,
		`{"exit_code":0,"output":"abcdef`,
	} {
		if out, _ := envelope(shell, raw); out != raw {
			t.Error(out)
		}
	}
	if out, _ := envelope(Meta{}, `{"exit_code":0,"output":"data"}`); !strings.Contains(out, "exit_code") {
		t.Fatal(out)
	}
}
