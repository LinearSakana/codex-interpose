package filter

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"unicode/utf8"
)

func TestOptInOnly(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	e := Open("builtin", root)
	if e.Warning() != "" {
		t.Fatal(e.Warning())
	}
	raw := `{"session_id":432,"output":""}`
	long := strings.Repeat("x", 100000)
	for _, test := range []struct {
		meta         Meta
		input, route string
		change       bool
	}{
		{Meta{Tools: []string{"write_stdin"}}, raw, "shell", true},
		{Meta{Tools: []string{"exec_command", "apply_patch"}}, long, "allowlist[1]", false},
		{Meta{Source: "// interpose:pass\ntext(x)"}, long, "allowlist[0]", false},
		{Meta{Failed: true}, long, "diagnostics", false},
		{Meta{Stage: "raw", Tools: []string{"exec_command"}}, long, "raw", false},
		{Meta{}, "浣犲ソ", "context", true},
		{Meta{}, `{"value":"浣犲ソ"}`, "context", false},
	} {
		m := test.meta
		m.Session = "s"
		m.RPC = "Execute"
		if m.Stage == "" {
			m.Stage = "outcome"
		}
		out, r := e.Process(m, []string{test.input})
		if r.Route != test.route || r.CacheEnabled || len(r.Cache) != 0 || r.Error != "" || (out[0] != test.input) != test.change {
			t.Errorf("%+v", r)
		}
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("ordinary traffic created a cache")
	}
}
func TestCacheIsolationAndBudget(t *testing.T) {
	root := t.TempDir()
	policy := filepath.Join(root, "limit.json")
	if err := os.WriteFile(policy, []byte(`{"version":1,"routes":[{"name":"budget","when":{"min_bytes":24001},"action":"filter","cache":true,"filters":["limit"]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	e := fixture(t, policy, root)
	in := []string{"开始" + strings.Repeat("中文", 3000), strings.Repeat("B", 8000), strings.Repeat("🪴", 6000) + "结束"}
	m := Meta{Session: "../A", RPC: "Wait", Stage: "outcome"}
	out, r := e.Process(m, in)
	if r.Error != "" || !r.CacheEnabled || len(r.Cache) == 0 || r.After > 24000 || !strings.HasPrefix(out[0], "开始") || !strings.Contains(out[2], "结束") || !strings.Contains(out[2], filepath.FromSlash(r.Cache[0].Ref)) || !utf8.ValidString(strings.Join(out, "")) {
		t.Fatalf("%+v", r)
	}
	if len(out) != len(in) || out[1] != "" {
		t.Fatal("block alignment")
	}
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(r.Cache[0].Ref)))
	var saved []string
	if err != nil || json.Unmarshal(b, &saved) != nil || !slices.Equal(saved, in) {
		t.Fatal("incorrect backup")
	}
	_, r2 := e.Process(m, in)
	if r.Cache[0].Ref != r2.Cache[0].Ref {
		t.Fatal("cache not deduplicated")
	}
	m.Session = "../B"
	_, r3 := e.Process(m, in)
	if filepath.Dir(r.Cache[0].Ref) == filepath.Dir(r3.Cache[0].Ref) {
		t.Fatal("crossed sessions")
	}
	file := filepath.Join(root, "as-file")
	os.WriteFile(file, []byte("test"), 0600)
	out, r = fixture(t, policy, file).Process(m, in)
	if !slices.Equal(out, in) || r.Error == "" || r.After != r.Before || len(r.Cache) != 0 {
		t.Fatal("cache failure not rolled back")
	}
	for _, id := range []string{"limit", "inline_data", "catalog", "repeat"} {
		rule := `{"version":1,"routes":[{"name":"test","action":"filter","filters":["` + id + `"]}]}`
		if _, err := parse([]byte(rule), nil); err == nil {
			t.Fatal("missing cache requirement:", id)
		}
	}
}

func TestDefaultProtectionAndRepeat(t *testing.T) {
	root := t.TempDir()
	e := Open("builtin", root)
	m := Meta{Stage: "outcome", Session: "a", RPC: "Execute"}
	uri := "data:image/png;base64," + strings.Repeat("A", 5000)
	periodic := strings.Repeat("0123456789ABCDEF", 3000)
	for _, s := range []string{
		"package main\n" + periodic + "\n" + uri,
		"diff --git a/x b/x\n" + periodic,
		"TEST\n{\"image\":\"" + uri + "\"}",
		uri + "=invalid",
	} {
		if out, r := e.Process(m, []string{s}); out[0] != s || len(r.Cache) != 0 || r.Error != "" {
			t.Fatalf("protected content altered: %.40s %+v", s, r)
		}
	}
	in := []string{"head\n" + periodic + "\r\nmid\n" + strings.Repeat("Q", 9000) + "\nend", "untouched"}
	out, r := e.Process(m, in)
	if !strings.Contains(out[0], "× 3000") || !strings.Contains(out[0], "× 9000") || out[1] != in[1] || len(r.Cache) == 0 {
		t.Fatal(r)
	}
	file := filepath.Join(root, filepath.FromSlash(r.Cache[0].Ref))
	orig, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, make([]byte, len(orig)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, r = e.Process(m, in); r.Error != "" {
		t.Fatal(r)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != string(orig) {
		t.Fatal("corrupted cache not repaired")
	}
}
func TestOfflineValidationAndImmutableRules(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "rules.d"), 0700)
	policy := filepath.Join(dir, "rules.json")
	extra := filepath.Join(dir, "rules.d", "local.json")
	write := func(name, s string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(policy, `{"version":1,"routes":[
  {"name":"shell","when":{"tools":["exec_*"],"sessions":["s*"],"source":"echo","text":"#","min_bytes":3,"max_bytes":8},"action":"filter","filters":["local"]},
  {"name":"shadow","when":{"stage":"raw"},"action":"cache"}]}`)
	write(extra, `{"pattern":"#(.*)","replace":"$1!"}`)
	e := fixture(t, policy, dir)
	m := Meta{RPC: "Execute", Session: "sess", Tools: []string{"exec_command"}, Source: "echo", Stage: "outcome"}
	run := func(want string, warn bool) {
		t.Helper()

		got, r := e.Process(m, []string{"#ok"})
		if got[0] != want || (r.Warning != "") != warn || r.Error != "" {
			t.Fatalf("%q %+v", got, r)
		}
	}
	run("ok!", false)
	write(extra, `{"pattern":"["}`)
	if Check(policy) == nil {
		t.Fatal("invalid RE2")
	}
	run("ok!", false)
	write(extra, `{"pattern":"#","replace":"new "}`)
	run("ok!", false)
	if Open(policy, dir).Warning() == "" {
		t.Fatal("runtime accepted external rules")
	}
	m.Tools = nil
	run("#ok", false)
	m.Tools = []string{"exec_command"}
	m.Stage = "raw"
	got, r := e.Process(m, []string{"#ok"})
	if got[0] != "#ok" || r.Route != "shadow" || len(r.Cache) == 0 {
		t.Fatal(r)
	}
	write(policy, `{"version":1,"typo":true}`)
	if Check(policy) == nil {
		t.Fatal("unknown field")
	}
}
func fixture(t *testing.T, file, root string) *Engine {
	t.Helper()
	r, err := load(file)
	if err != nil {
		t.Fatal(err)
	}
	return &Engine{active: r, cacheDir: root}
}

func TestManagedCatalog(t *testing.T) {
	root := t.TempDir()
	e := Open("builtin", root)
	m := Meta{Stage: "outcome", Session: "a", Source: "text(ALL_TOOLS)"}
	var tools []map[string]string
	for i := range 10 {
		tools = append(tools, map[string]string{"name": fmt.Sprintf("tool%d", i), "description": strings.Repeat("长描述", 200)})
	}
	raw, _ := json.Marshal(tools)
	out, r := e.Process(m, []string{string(raw)})
	if len(r.Cache) != 2 || r.Error != "" || characters(out) >= utf8.RuneCount(raw) {
		t.Fatal(r)
	}
	entries, err := os.ReadDir(e.SessionDir("a"))
	if err != nil || len(entries) != 2 {
		t.Fatal("extra backup", entries, err)
	}
	var combined []map[string]string
	for _, file := range r.Cache {
		path := filepath.Join(root, filepath.FromSlash(file.Ref))
		data, err := os.ReadFile(path)
		var part []map[string]string
		if err != nil || file.Strategy != "catalog" || json.Unmarshal(data, &part) != nil || file.Metadata["first"] != part[0]["name"] || !strings.Contains(out[0], path) {
			t.Fatal(file, err)
		}
		combined = append(combined, part...)
	}
	if !reflect.DeepEqual(combined, tools) {
		t.Fatal("incomplete descriptions")
	}
	// Fail the second publication. No partial hints or index entries may escape.
	path := filepath.Join(root, filepath.FromSlash(r.Cache[1].Ref))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	out, r = e.Process(m, []string{string(raw)})
	if out[0] != string(raw) || len(r.Cache) != 0 || r.Error == "" {
		t.Fatal(r)
	}
}

func TestNeverWorse(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		in, replacement, want string
		cache                 bool
	}{
		{"猫", "ab", "猫", false}, {"ab", "猫", "猫", false}, {"ab", "a", "ab", true},
	} {
		policy := fmt.Sprintf(`{"version":1,"routes":[{"name":"re","action":"filter","filters":["x"],"cache_on_change":%t}]}`, tc.cache)
		def, _ := json.Marshal(replacement{Pattern: "^.+$", Replace: tc.replacement})
		rules, err := parse([]byte(policy), map[string][]byte{"x": def})
		if err != nil {
			t.Fatal(err)
		}
		e := Engine{active: rules, cacheDir: root}
		out, r := e.Process(Meta{Session: "a", Stage: "outcome"}, []string{tc.in})
		if out[0] != tc.want || r.Error != "" || len(r.Cache) != 0 || tc.cache && r.Rollback == "" {
			t.Fatal(out, r)
		}
	}
	if files, _ := os.ReadDir(root); len(files) > 0 {
		t.Fatal("unpublished cache written")
	}
}
