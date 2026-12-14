package filter

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestComposeMixedOutcome(t *testing.T) {
	e := Open("builtin", t.TempDir())
	m := Meta{Session: "mix", RPC: "Execute", Stage: "outcome", Tools: []string{"exec_command", "write_stdin"}}
	var mixed, diag strings.Builder
	mixed.WriteString("files\r\n")
	for i := range 12 {
		fmt.Fprintf(&mixed, "D:\\path with spaces\\subfolder\\x-%d.txt\r\n", i)
	}
	mixed.WriteString("matches\r\n")
	for i := range 8 {
		fmt.Fprintf(&mixed, "D:\\path with spaces\\test.go:%d:   match: %d\r\n", i+1, i)
	}
	mixed.WriteString("diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1,41 +1,41 @@\n" + strings.Repeat(" unchanged line\n", 40) + "-old\n+new\n")
	for i := range 30 {
		fmt.Fprintf(&mixed, "2026-12-14 12:01:%02d INFO still running\n", i)
		fmt.Fprintf(&diag, "src/example.ts(%d,2): error TS1234: repeated diagnostic\n", i+1)
	}
	for i := range 24 {
		fmt.Fprintf(&mixed, "ok\tproject/pkg%d\t(cached)\n", i)
	}
	mixed.WriteString("FAIL pkg/special\n" + strings.Repeat("waiting...\n", 10))
	array := "summary\n[\n" + strings.Repeat("{\"id\": 12345678901234567890, \"label\": \"a,b\"},\n", 12) + "{\"label\": \"last\", \"id\": null}]\nend\n"
	in := []string{mixed.String(), array, diag.String(), "unchanged"}
	out, r := e.Process(m, in)
	if r.Error != "" || r.After >= r.Before || len(r.Cache) != 1 || len(out) != len(in) || out[3] != in[3] {
		t.Fatalf("%+v", r)
	}
	for _, id := range []string{"file_group", "grep_group", "diff_context", "log_group", "test_summary", "dedup", "minify_json", "toon", "lint_group"} {
		if !slices.ContainsFunc(r.Steps, func(s Step) bool { return s.Name == id && s.Changed }) {
			t.Errorf("missing %s in %+v", id, r.Steps)
		}
	}
	for _, v := range []string{"x-11.txt", "8:   match: 7", "@@ -1,41 +1,41 @@", "-old\n+new\n", "12:01:29", "FAIL pkg/special", "[x10]"} {
		if !strings.Contains(out[0], v) {
			t.Errorf("lost %q", v)
		}
	}
	if !strings.Contains(out[1], "12345678901234567890,\"a,b\"") || !strings.HasSuffix(out[1], "null,\"last\"\nend\n") || !strings.Contains(out[2], "src/example.ts(30,2)") {
		t.Fatal(out[1:])
	}
	data, err := os.ReadFile(filepath.Join(e.cacheDir, r.Cache[0].Ref))
	var original []string
	if err != nil || json.Unmarshal(data, &original) != nil || !slices.Equal(original, in) {
		t.Fatal("cache recovery", err)
	}
	for _, boundary := range []Meta{{Stage: "raw"}, {Failed: true}, {Source: "// interpose:pass"}, {Source: "# interpose:pass"}, {Tools: []string{"apply_patch", "exec_command"}}} {
		boundary.Session = m.Session
		got, r := e.Process(boundary, in)
		if !slices.Equal(got, in) || len(r.Cache) > 0 {
			t.Error(r)
		}
	}
}

func TestAutoFreeAndProtected(t *testing.T) {
	e := Open("builtin", t.TempDir())
	m := Meta{Session: "mix", Stage: "outcome", RPC: "Execute", Tools: []string{"other_tool"}}
	arr := "[" + strings.Repeat("{\"name\":\"a\",\"id\":1},", 20) + "{\"name\":\"b\",\"id\":2}]"
	log := strings.Repeat("2026-12-01 00:00:00 INFO x\n", 4)
	in := []string{arr, log, "Name       : file.txt\r\nMode       : -a--\r\n", "-a---      12/14/2026   7:30 PM      456 a  b.txt\n-a---      12/14/2026   7:30 PM      123 c.txt\n",
		"D:\\long folder\\test.cpython-313-pytest.pyc\nD:\\long folder\\test.cpython-314-pytest.pyc\n",
		"a.go:1:2: warning: duplicated message\na.go:2:2: warning: duplicated message\n",
		`{"chunk_id":"abcdef","wall_time_seconds":1,"exit_code":0,"original_token_count":2,"output":"hello"}`}
	out, r := e.Process(m, in)
	if r.Error != "" || r.CacheEnabled || len(r.Cache) > 0 || !strings.HasPrefix(out[0], "[21]{name,id}") || !strings.Contains(out[1], "[x4]") || out[2] != "Name: file.txt\r\nMode: -a--\r\n" || !strings.Contains(out[3], "456 a  b.txt") || len(out[3]) >= len(in[3]) || !strings.Contains(out[4], "  test.cpython-313-pytest.pyc") || strings.Count(out[5], "warning") != 1 || out[6] != "hello" {
		t.Fatal(out, r.Steps)
	}
	html := "<html><body><h1>Keep</h1><script>" + strings.Repeat("hidden();", 200) + "</script></body></html>"
	protected := []string{"package main\nvar page = `\n" + html + "\n`", "~~~html\n" + html + "\n~~~", "@@ -1,60 +1,60 @@\n" + strings.Repeat(" unchanged\n", 30) + "-old\n+new\n", `{"chunk_id":"abcdef","wall_time_seconds":1,"exit_code":1,"original_token_count":2,"output":"bad"}`, `{"exit_code":0,"output":"hello"}`}
	got, r := e.Process(m, protected)
	if !slices.Equal(got, protected) || len(r.Cache) > 0 {
		t.Fatal(r.Steps)
	}
	partialHTML := "HTTP/1.1 200 OK\n\n<!DOCTYPE html><html><body><h1>Cut</h1><script>" + strings.Repeat("hidden();", 200) + "</script>"
	fragmentHTML := "<div><h1>Frag</h1><p>ok</p><script>" + strings.Repeat("hidden();", 200) + "</script></div>"
	metaMD := "---\ntitle: Doc\n---\n\n# Heading\n<!--" + strings.Repeat("noise", 120) + "-->\nbody"
	got, r = e.Process(m, []string{"before\n" + html + "\nafter", metaMD, partialHTML, fragmentHTML})
	if len(r.Cache) != 1 || !strings.Contains(got[0], "before\n# Keep\nafter") || strings.Contains(got[1], "noise") || !strings.Contains(got[2], "HTTP/1.1 200 OK\n\n# Cut") || strings.Contains(got[2], "hidden") || !strings.Contains(got[3], "# Frag") || strings.Contains(got[3], "hidden") {
		t.Fatal(got, r.Steps)
	}
	tail := strings.Repeat("hidden();", 80) + "\nFAIL build failed"
	short := "# A\n<!--" + strings.Repeat("x", 500) + "-->" // 511 B
	mixed := []string{"<div><p>visible</p><script>" + tail, "HTTP/1.1 200 OK\n<html><p>visible</p><style>" + tail, short, short + "\n"}
	got, r = e.Process(m, mixed)
	if !slices.Equal(got[:3], mixed[:3]) || strings.Contains(got[3], "<!--") {
		t.Fatal(r.Steps)
	}
	m.Source = "// interpose:minify"
	got, r = e.Process(m, []string{arr})
	if got[0] != arr || r.Route != "minify" {
		t.Fatal(r)
	}
}

func TestAutoStepHits(t *testing.T) {
	e := Open("builtin", t.TempDir())
	m := Meta{Session: "hits", RPC: "Execute", Stage: "outcome"}
	line := "repeated status line\n"
	_, r := e.Process(m, []string{strings.Repeat(line, 3), strings.Repeat(line, 4)})
	for _, step := range r.Steps {
		if step.Name == "dedup" && step.Hits == 2 && step.Before-step.After == 5*len(line)-10 {
			return
		}
	}
	t.Fatalf("%+v", r)
}
