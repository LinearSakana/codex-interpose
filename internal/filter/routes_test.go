package filter

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"codex-interpose/internal/filter/strategy"
)

func TestOutputRoutes(t *testing.T) {
	e := Open("builtin", t.TempDir())
	rows := func(format string, n int) string {
		var b strings.Builder
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, format, i)
		}
		return b.String()
	}
	tests := rows("test suite::test%d ... ok\n", 80)
	builds := rows("   Compiling dep%d v1.2.3\n", 80)
	numbered := rows("   %d|the same long line\r\n", 150)
	records := "[" + strings.TrimSuffix(rows("{\"index\": %d, \"label\": \"note\"},", 100), ",") + "]"
	for _, tc := range []struct {
		route, source, in, step string
	}{
		{"shell", "", strings.Repeat("waiting...\n", 40), "dedup"},
		{"redraws", "", rows("download %d%%\r", 90) + "done\n", "progress"},
		{"blobs", "", strings.Repeat("Az09", 500), "base64_elide"},
		{"file-list", "rg --files", rows("folder/subdirectory/file%d.txt\n", 50), "file_group"},
		{"search", "rg -n tag", rows("src/project/example.txt:%d:  match:here\n", 100), "grep_group"},
		{"test-runs", "go test ./...", rows("ok\tproject/pkg%d\t(cached)\n", 80), "test_summary"},
		{"build-runs", "cargo build", builds, "build_noise"},
		{"lock-read", "Get-Content $lockPath", rows("[[package]]\nname = \"lib%d\"\nversion = \"1\"\n", 60), "lockfile"},
		{"web-fetch", "", rows("<p>item %d</p><script>noise()</script>\n", 100), "web_md"},
		{"auto-rle", "", numbered, "rle"},
		{"minify", "// interpose:minify", records, "minify_json"},
		{"json", "// interpose:json", records, "toon"},
		{"web", "# interpose:web\nGet-Content page.md", rows("<!-- badge %d -->\n", 100) + "body", "md_slim"},
		{"unnumber", "// interpose:unnumber", numbered, "strip_line_numbers"},
		{"rle", "// interpose:rle", numbered, "rle"},
		{"cap", "// interpose:cap", rows("event %d\n", 400), "cap"},
		{"truncate", "// interpose:truncate", rows("line %d\n", 400), "truncate"},
		{"shape", "// interpose:shape", records, "shape"},
		{"tests", "// interpose:tests", tests, "test_summary"},
		{"build", "// interpose:build", builds, "build_noise"},
		{"logs", "// interpose:logs", rows("2026-12-01 11:00:%02d [INFO] message\n", 50), "log_group"},
		{"lint", "// interpose:lint", rows("main.go:%d:2: warning: bad formatting\n", 50), "lint_group"},
		{"diff", "// interpose:diff", "@@ -1,61 +1,61 @@\n" + rows(" unchanged line %d\n", 60) + "-old\n+new\n", "diff_context"},
	} {
		t.Run(tc.route, func(t *testing.T) {
			m := Meta{Session: "test", Stage: "outcome", RPC: "Execute", Source: tc.source, Tools: []string{"exec_command"}}
			if tc.route == "web-fetch" {
				m.Tools = []string{"web_fetch"}
			}
			if tc.route == "web" {
				m.Tools = []string{"exec_command", "write_stdin"}
			}
			out, r := e.Process(m, []string{tc.in})
			if r.Error != "" || r.Route != tc.route || r.After >= r.Before || !slices.ContainsFunc(r.Steps, func(step Step) bool { return step.Name == tc.step && step.Changed }) {
				t.Fatal(r)
			}
			if strategy.RequiresCache(tc.step) {
				if len(r.Cache) != 1 || !strings.Contains(out[0], filepath.FromSlash(r.Cache[0].Ref)) {
					t.Fatal(r)
				}
				b, err := os.ReadFile(filepath.Join(e.cacheDir, r.Cache[0].Ref))
				if err != nil || string(b) != tc.in {
					t.Fatal("recovery", err)
				}
			}
			m.Failed = true
			if got, r := e.Process(m, []string{tc.in}); got[0] != tc.in || r.Route != "diagnostics" || len(r.Cache) != 0 {
				t.Fatal(r)
			}
		})
	}
}

func TestSpecialistFallback(t *testing.T) {
	root := t.TempDir()
	e := Open("builtin", root)
	m := Meta{Session: "a", Stage: "outcome", RPC: "Execute", Tools: []string{"exec_command"}, Source: "rg -n x"}
	// An incidental envelope change cannot claim a mixed search response.
	raw := "p:1:match\n--\n" + strings.Repeat("waiting...\n", 10)
	wrapped, _ := json.Marshal(map[string]any{"exit_code": 0, "output": raw})
	got, r := e.Process(m, []string{string(wrapped)})
	if r.Route != "shell" || !strings.Contains(got[0], "[x10]") || len(r.Cache) != 0 {
		t.Fatal(r)
	}
	// A cache hint costs more than one tiny redraw. Fall back to shell
	// without leaking either a stale step or a speculative file.
	m.Source = ""
	raw = strings.Repeat("x", 550) + "\na\rb"
	got, r = e.Process(m, []string{raw})
	if r.Route != "shell" || got[0] != raw || len(r.Cache) != 0 {
		t.Fatal(r)
	}
	// Directory grouping saves more than the cache hint, but the three test results
	// alone do not. Keep the file grouping even when the test preview loses.
	m.Source = "go test ./..."
	raw = strings.Repeat("ok\tpkg\t(cached)\n", 3)
	for i := range 50 {
		raw += fmt.Sprintf("path/to/a/very/long/common/directory/file-%d\n", i)
	}
	got, r = e.Process(m, []string{raw})
	if r.Route != "file-list" || !strings.Contains(got[0], "[x3]") || len(r.Cache) != 0 {
		t.Fatal(r)
	}
	for i := range 50 {
		if !strings.Contains(got[0], fmt.Sprintf("  file-%d\n", i)) {
			t.Fatal(got)
		}
	}
	if files, err := os.ReadDir(root); err != nil || len(files) > 0 {
		t.Fatal(files, err)
	}
	for _, route := range []string{
		`"action":"filter","filters":["ansi"],"require_change":["dedup"]`,
		`"action":"filter","filters":["ansi"],"cache":true,"require_change":["ansi"]`,
		`"action":"pass","require_change":["ansi"]`,
	} {
		if _, err := parse([]byte(`{"version":1,"routes":[{"name":"invalid",`+route+`}]}`), nil); err == nil {
			t.Error(route)
		}
	}
}

func TestSharedAfterSpecialists(t *testing.T) {
	e := Open("builtin", t.TempDir())
	m := Meta{Session: "a", Stage: "outcome", RPC: "Wait", Source: "cargo test", Tools: []string{"write_stdin"}}
	raw := ""
	for i := range 70 {
		raw += fmt.Sprintf("test project::case%d ... ok\n", i)
	}
	for i := range 30 {
		raw += fmt.Sprintf("   Compiling dep%d v1.2.3\n", i)
	}
	hash := strings.Repeat("abcd1234", 8)
	raw += "a " + hash + "\nb " + hash + "\n"
	for i := range 10 {
		raw += fmt.Sprintf("item %d: very long common text that can be shared\n", i)
	}
	got, r := e.Process(m, []string{raw})
	var changed []string
	for _, step := range r.Steps {
		if step.Changed {
			changed = append(changed, step.Name)
		}
	}
	if !slices.Equal(changed, []string{"test_summary", "build_noise", "hash", "shared"}) || !strings.Contains(got[0], hash) || !strings.Contains(got[0], "[70 tests passed]") {
		t.Fatal(r)
	}
}
