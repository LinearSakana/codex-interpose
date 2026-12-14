package filter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPollAndSGR(t *testing.T) {
	e := Open("builtin", t.TempDir())
	m := Meta{Stage: "outcome", Session: "a", RPC: "Wait", Tools: []string{"exec_command", "write_stdin"}}
	poll := `{"chunk_id":"abc","wall_time_seconds":5.0027,"session_id":86652,"original_token_count":0,"output":""}`
	status := "[running session_id=86652]"
	bad := `{"output":"failure","exit_code":1}`
	in := []string{poll, poll, poll, poll, `{"session_id":86652,"output":"progress"}`, `{"exit_code":0,"output":""}`, bad, `{"exit_code":0,"output":"\u001b[31mRED\u001b[0m \u001b[38;5;34mGREEN\u001b[0m"}`}
	want := []string{status, status, status, status, status + "\nprogress", "[exit_code=0, no output]", bad, "RED GREEN"}
	out, r := e.Process(m, in)
	if !slices.Equal(out, want) || r.Error != "" {
		t.Fatal(out, r)
	}
	m.Tools = nil
	esc := "\x1b[2K\x1b[5C\\x1b[31m"
	out, r = e.Process(m, []string{"\x1b[31mRED\x1b[0m", esc, poll})
	if !slices.Equal(out, []string{"RED", esc, poll}) {
		t.Fatal(out, r)
	}
}
func TestFidelity(t *testing.T) {
	root := t.TempDir()
	e := Open("builtin", root)
	m := Meta{Stage: "outcome", Session: "a", RPC: "Execute"}
	uri := "data:image/png;base64," + strings.Repeat("A", 5000)
	periodic := strings.Repeat("0123456789ABCDEF", 3000)
	h := strings.Repeat("abcdef12", 8)
	for _, s := range []string{
		"prefix" + periodic + "unique", strings.Repeat("独特文本。", 4001) + "end",
		"package main\n" + periodic + "\n" + uri,
		"diff --git a/x b/x\n" + periodic,
		"TEST\n{\"image\":\"" + uri + "\"}",
		strings.Repeat("{\"message\":\""+h+"\"}\n", 400),
		uri + "=invalid", "metadata:image/png;base64," + periodic,
		`{"content":[{"type":"text","text":"example"}]}`,
	} {
		out, r := e.Process(m, []string{s})
		if out[0] != s || r.Cache != "" || r.Error != "" {
			t.Fatalf("%.40s %+v", s, r)
		}
	}
	out, r := e.Process(m, []string{strings.Repeat("sha256="+h+"\n", 10)})
	if strings.Count(out[0], "sha256=") != 10 || strings.Count(out[0], h) != 1 {
		t.Fatal(out, r)
	}
	in := []string{"TEST-06\n" + periodic + "\r\nunique", "untouched"}
	out, r = e.Process(m, in)
	if !strings.Contains(out[0], "× 3000") || !strings.Contains(out[0], "\r\nunique") || !strings.Contains(out[0], "4096") || out[1] != in[1] || r.Cache == "" {
		t.Fatal(r)
	}
	file := filepath.Join(root, r.Cache)
	b, err := os.ReadFile(file)
	var saved []string
	if err != nil || json.Unmarshal(b, &saved) != nil || !slices.Equal(in, saved) {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, make([]byte, len(b)), 0600); err != nil {
		t.Fatal(err)
	}
	_, r = e.Process(m, in)
	if got, err := os.ReadFile(file); err != nil || string(got) != string(b) {
		t.Fatal("cache not repaired", r)
	}
	if out, r = e.Process(m, []string{periodic[:24000] + "!" + periodic[24001:]}); r.Cache != "" || len(out[0]) != len(periodic) {
		t.Fatal(r)
	}
	if out, r = Open("builtin", file).Process(m, in); r.Error == "" || !slices.Equal(out, in) {
		t.Fatal(r)
	}
}

func TestLabelledCatalog(t *testing.T) {
	e := Open("builtin", t.TempDir())
	m := Meta{Stage: "outcome", Session: "a", RPC: "Execute", Source: `text("TEST-08\n"+JSON.stringify(ALL_TOOLS,null,2));`}
	raw := "TEST-08\r\n" + `[{"name":"tool","description":"` + strings.Repeat("word ", 1000) + `"}]`
	out, r := e.Process(m, []string{raw})
	if r.Cache == "" || !strings.HasPrefix(out[0], "TEST-08\r\n[interpose") || !strings.Contains(out[0], "\ntool\n") || strings.Contains(out[0], "word") {
		t.Fatal(r)
	}
	for _, s := range []string{raw + " trailing", strings.Replace(raw, "[{", `[{"other":"x",`, 1), strings.Replace(raw, "tool", "bad name", 1)} {
		if out, _ := e.Process(m, []string{s}); out[0] != s {
			t.Fatal("invalid catalog")
		}
	}
	m.Source = "text(ALL_TOOLS.filter(fn))"
	if out, _ := e.Process(m, []string{raw}); out[0] != raw {
		t.Fatal("filtered catalog")
	}
}

func TestBudgetRequiresExplicitCache(t *testing.T) {
	for _, id := range []string{"limit", "inline_data", "catalog", "repeat"} {
		rule := `{"version":1,"routes":[{"name":"test","action":"filter","filters":["` + id + `"]}]}`
		if _, err := parse([]byte(rule), nil); err == nil {
			t.Fatal("no cache", id)
		}
	}
	root := t.TempDir()
	policy := filepath.Join(root, "budget.json")
	if err := os.WriteFile(policy, []byte(`{"version":1,"limit_bytes":1024,"routes":[{"name":"test","action":"filter","cache":true,"filters":["ansi","limit"]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	e := Open(policy, root)
	m := Meta{Session: "s", RPC: "Execute", Stage: "outcome"}
	in := []string{strings.Repeat("x", 1024)}
	if out, r := e.Process(m, in); !slices.Equal(in, out) || r.Error != "" {
		t.Fatal(r)
	}
	in[0] += "a"
	if out, r := e.Process(m, in); r.After > 1024 || r.Cache == "" || !strings.Contains(out[0], "before clipping") {
		t.Fatal(r)
	}
}

func TestMultiplePeriodicLines(t *testing.T) {
	e := Open("builtin", t.TempDir())
	m := Meta{Session: "s", RPC: "Execute", Stage: "outcome"}
	s := "head\n" + strings.Repeat("中文", 3000) + "\r\nmid\n" + strings.Repeat("Q", 9000) + "\nend"
	out, r := e.Process(m, []string{s})
	if !strings.Contains(out[0], "× 3000") || !strings.Contains(out[0], "× 9000") || !strings.Contains(out[0], "\r\nmid\n") || !strings.Contains(out[0], "\nend\n") {
		t.Fatal(r)
	}
}
