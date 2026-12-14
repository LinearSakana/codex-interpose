package filter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Reconstruct the first live smoke test without executing any recorded JS.
// The trace contains previews, not wire payloads. Only this known fixture
// has sufficient independent evidence for the omitted bytes.
func TestLiveSmoke52(t *testing.T) {
	path := os.Getenv("INTERPOSE_SMOKE_TRACE")
	if path == "" {
		t.Skip("set INTERPOSE_SMOKE_TRACE to the original 2026-12-14 trace")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	buf := make([]byte, 71981392-71918882)
	if _, err = f.ReadAt(buf, 71918882); err != nil {
		t.Fatal(err)
	}
	type frame struct {
		Seq     int
		Session string `json:"session_id"`
		Tools   []string
		Hook    Report
		Decoded struct {
			Source string
			Output string                  `json:"output_json"`
			Items  []struct{ Text string } `json:"content_items"`
		}
	}
	rows := make([]frame, 53)
	lines := bytes.Split(bytes.TrimSpace(buf), []byte("\n"))
	if len(lines) != 52 {
		t.Fatal(len(lines))
	}
	for i, line := range lines {
		if json.Unmarshal(line, &rows[i+1]) != nil || rows[i+1].Seq != i+1 {
			t.Fatalf("bad frame %d", i+1)
		}
	}
	get := func(seq int) string { return rows[seq].Decoded.Items[0].Text }
	raw := map[int]string{7: strings.Replace(get(52), "TEST-09", "TEST-01", 1), 15: rows[15].Hook.Preview, 22: rows[19].Decoded.Output, 29: rows[26].Decoded.Output, 36: rows[33].Decoded.Output, 52: get(52)}
	raw[11] = "TEST-02"
	for i := 1; i <= 10; i++ {
		a, b := "0123456789abcdef0123456789abcdef01234567", strings.Repeat("abcdef0123456789", 4)
		if i == 7 {
			a = "89abcdef0123456789abcdef0123456789abcdef"
		}
		if i == 4 {
			b = strings.Repeat("fedcba9876543210", 4)
		}
		raw[11] += fmt.Sprintf("\nrecord %d: sha1=%s sha256=%s", i, a, b)
	}
	cache := path + ".cache"
	for _, seq := range []int{40, 44, 48} {
		ref := rows[seq].Hook.Cache
		if !filepath.IsLocal(ref) || filepath.Dir(filepath.FromSlash(ref)) != SessionKey(rows[seq].Session) {
			t.Fatal(seq)
		}
		b, err := os.ReadFile(filepath.Join(cache, ref))
		if err != nil || digest(string(b))+".txt" != filepath.Base(ref) {
			t.Fatal("cache mismatch", seq)
		}
		raw[seq] = string(b)
	}
	e := Open("builtin", t.TempDir())
	before, after, next := 0, 0, 0
	var source string
	for _, row := range rows {
		if row.Decoded.Source != "" {
			source = row.Decoded.Source
		}
		if row.Hook.Stage != "outcome" {
			continue
		}
		s, ok := raw[row.Seq]
		if !ok || len(s) != row.Hook.Before || row.Hook.Preview != "" && Preview(s, 1200) != row.Hook.Preview {
			t.Fatal("original mismatch", row.Seq)
		}
		m := Meta{Stage: "outcome", RPC: "Execute", Session: row.Session, Tools: row.Tools, Source: source}
		out, r := e.Process(m, []string{s})
		if r.Error != "" {
			t.Fatal(r.Error)
		}
		n := r.After
		if r.Cache != "" {
			n += len(cache) - len(e.cacheDir) // normalize the path length only
			b, err := os.ReadFile(filepath.Join(e.cacheDir, r.Cache))
			if err != nil || string(b) != s {
				t.Fatal("new cache mismatch", row.Seq)
			}
		}
		switch row.Seq {
		case 40:
			if !strings.Contains(out[0], "× 3000") {
				t.Fatal("repeat")
			}
		case 48:
			var tools []struct{ Name string }
			if json.Unmarshal([]byte(s[8:]), &tools) != nil || len(tools) != 53 {
				t.Fatal("catalog")
			}
			names := strings.Split(out[0], "\n")
			for i, tool := range tools {
				if names[i+2] != tool.Name {
					t.Fatal("name", i)
				}
			}
		case 11:
			if strings.Count(out[0], "sha256=") != 10 {
				t.Fatal("missing label")
			}
		case 44:
			if !strings.Contains(out[0], "5022 B") {
				t.Fatal("inline data")
			}
		default:
			if out[0] != get(row.Seq) {
				t.Fatal("unexpected change", row.Seq)
			}
		}
		before += len(s)
		after += row.Hook.After
		next += n
		t.Logf("#%d %d -> %d -> %d (%s)", row.Seq, len(s), row.Hook.After, n, r.Route)
	}
	if before != 149111 || after != 57504 {
		t.Fatal(before, after)
	}
	t.Log("normalized debug bytes", next)
}
