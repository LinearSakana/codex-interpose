// Package filter operates on text blocks only. It has no knowledge of gRPC,
// protobuf or how the caller correlates tool invocations.
package filter

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"codex-interpose/internal/filter/strategy"
	"codex-interpose/internal/persist"
)

//go:embed default.json
var Defaults []byte

type Meta = strategy.Meta

type condition struct {
	Stage        string   `json:"stage"`
	RPC          []string `json:"rpc"`
	Tools        []string `json:"tools"`
	Sessions     []string `json:"sessions"`
	State        []string `json:"state"`
	Source       string   `json:"source"`
	Text         string   `json:"text"`
	Min          int      `json:"min_bytes"`
	Max          int      `json:"max_bytes"`
	Failed       *bool    `json:"failed"`
	source, text *regexp.Regexp
}

type route struct {
	Name          string    `json:"name"`
	When          condition `json:"when"`
	Action        string    `json:"action"`
	CacheOnChange bool      `json:"cache_on_change"`
	Cache         bool      `json:"cache"`
	Filters       []string  `json:"filters"`
	RequireChange []string  `json:"require_change"`
	lastRequired  int
}

type replacement struct {
	Pattern string `json:"pattern"`
	Replace string `json:"replace"`
}

type rules struct {
	Version     int         `json:"version"`
	LimitBytes  int         `json:"limit_bytes"`
	SharedChars int         `json:"shared_chars"`
	Allow       []condition `json:"allowlist"`
	Routes      []route     `json:"routes"`
	transforms  map[string]strategy.Func
	revision    string
}

func (c *condition) compile() error {
	if c.Stage != "" && c.Stage != "raw" && c.Stage != "outcome" {
		return fmt.Errorf("invalid stage %q", c.Stage)
	}
	if c.Min < 0 || c.Max < 0 || (c.Max > 0 && c.Min > c.Max) {
		return fmt.Errorf("invalid byte range")
	}
	for _, patterns := range [][]string{c.RPC, c.Tools, c.Sessions, c.State} {
		for _, pattern := range patterns {
			if _, err := path.Match(pattern, ""); err != nil {
				return fmt.Errorf("glob %q: %w", pattern, err)
			}
		}
	}
	var err error
	if c.Source != "" {
		if c.source, err = regexp.Compile(c.Source); err != nil {
			return err
		}
	}
	if c.Text != "" {
		if c.text, err = regexp.Compile(c.Text); err != nil {
			return err
		}
	}
	return nil
}

func matches(patterns []string, values ...string) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, pattern := range patterns {
		for _, value := range values {
			if ok, _ := path.Match(pattern, value); ok {
				return true
			}
		}
	}
	return false
}

func (c condition) match(m Meta, blocks []string, size int) bool {
	if c.Stage != "" && c.Stage != m.Stage || size < c.Min || (c.Max > 0 && size > c.Max) ||
		c.Failed != nil && *c.Failed != m.Failed || !matches(c.RPC, m.RPC) || !matches(c.State, m.State) ||
		!matches(c.Sessions, m.Session) || !matches(c.Tools, m.Tools...) ||
		c.source != nil && !c.source.MatchString(m.Source) {
		return false
	}
	if c.text == nil {
		return true
	}
	for _, s := range blocks {
		if c.text.MatchString(s) {
			return true
		}
	}
	return false
}

func parse(data []byte, files map[string][]byte) (*rules, error) {
	r := &rules{SharedChars: 14, LimitBytes: 24000}
	d := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	d.DisallowUnknownFields()
	if err := d.Decode(r); err != nil {
		return nil, err
	}
	if d.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("trailing data")
	}
	if r.Version != 1 || r.LimitBytes < 512 || r.SharedChars < 10 || r.SharedChars > 1024 {
		return nil, fmt.Errorf("expected version 1, limit_bytes >= 512, shared_chars in [10,1024]")
	}
	extra, _ := json.Marshal(files)
	r.revision = persist.Digest(string(data) + string(extra))[:12]
	r.transforms = strategy.Builtins()
	for id, raw := range files {
		var def replacement
		decoder := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&def); err != nil {
			return nil, fmt.Errorf("%s.json: %w", id, err)
		}
		if decoder.Decode(new(any)) != io.EOF {
			return nil, fmt.Errorf("%s.json: trailing data", id)
		}
		if id == "" || r.transforms[id] != nil || def.Pattern == "" || len(def.Replace) > 4096 {
			return nil, fmt.Errorf("invalid replacement %q", id)
		}
		re, err := regexp.Compile(def.Pattern)
		if err != nil {
			return nil, fmt.Errorf("replacement %q: %w", id, err)
		}
		r.transforms[id] = strategy.Substitute(re, def.Replace)
	}
	for i := range r.Allow {
		if err := r.Allow[i].compile(); err != nil {
			return nil, fmt.Errorf("allowlist[%d]: %w", i, err)
		}
	}
	seen := map[string]bool{}
	for i := range r.Routes {
		v := &r.Routes[i]
		if v.Name == "" || seen[v.Name] {
			return nil, fmt.Errorf("empty or duplicate route %q", v.Name)
		}
		seen[v.Name] = true
		if err := v.When.compile(); err != nil {
			return nil, fmt.Errorf("route %q: %w", v.Name, err)
		}
		switch v.Action {
		case "filter":
			if len(v.Filters) == 0 || v.When.Stage == "raw" {
				return nil, fmt.Errorf("route %q needs filters on outcome", v.Name)
			}
		case "auto", "pass", "cache":
			if v.Action == "auto" && v.When.Stage == "raw" {
				return nil, fmt.Errorf("route %q: auto requires outcome", v.Name)
			}
			if len(v.Filters) != 0 || v.Cache || v.CacheOnChange || len(v.RequireChange) > 0 {
				return nil, fmt.Errorf("unexpected filters or cache flag for %q", v.Name)
			}
		default:
			return nil, fmt.Errorf("invalid action %q", v.Action)
		}
		if v.CacheOnChange && v.Cache {
			return nil, fmt.Errorf("route %q: choose one cache mode", v.Name)
		}
		for _, id := range v.RequireChange {
			if v.Cache || !slices.Contains(v.Filters, id) {
				return nil, fmt.Errorf("route %q: require_change needs a listed filter and cannot use cache:true", v.Name)
			}
		}
		for j, id := range v.Filters {
			if slices.Contains(v.RequireChange, id) {
				v.lastRequired = j
			}
			if id == "limit" && !v.Cache {
				return nil, fmt.Errorf("route %q: limit requires cache:true", v.Name)
			}
			if strategy.RequiresCache(id) && !v.Cache && !v.CacheOnChange {
				return nil, fmt.Errorf("route %q: %s requires cache", v.Name, id)
			}
			if r.transforms[id] == nil || id == "limit" && j != len(v.Filters)-1 {
				return nil, fmt.Errorf("route %q: unknown or misplaced filter %q", v.Name, id)
			}
		}
	}
	return r, nil
}

func (r *rules) matching(m Meta, blocks []string, n int) iter.Seq[route] {
	return func(yield func(route) bool) {
		for i, c := range r.Allow {
			if c.match(m, blocks, n) {
				yield(route{Name: fmt.Sprintf("allowlist[%d]", i), Action: "pass"})
				return
			}
		}
		for _, v := range r.Routes {
			if m.Stage == "raw" && (v.Action == "filter" || v.Action == "auto") {
				continue
			}
			if v.When.match(m, blocks, n) && !yield(v) {
				return
			}
		}
	}
}

//go:embed default.d/*.json
var extensions embed.FS

var compiled = func() *rules {
	files, err := readExtensions(extensions, "default.d")
	if err != nil {
		panic(err)
	}
	r, err := parse(Defaults, files)
	if err != nil {
		panic(err)
	}
	return r
}()

type Engine struct {
	cacheDir string
	active   *rules
	warning  string
}

// RetentionDays counts local calendar dates including today. Zero disables pruning.
const RetentionDays = 0

func Open(mode, cacheDir string) *Engine {
	switch strings.ToLower(mode) {
	case "off":
		return nil
	case "", "builtin":
		if cacheDir != "" {
			absolute, err := filepath.Abs(cacheDir)
			if err != nil {
				return &Engine{warning: err.Error()}
			}
			cacheDir = absolute
		}
		e := &Engine{active: compiled, cacheDir: cacheDir}
		if err := persist.Prune(cacheDir, RetentionDays, time.Now()); err != nil {
			e.warning = err.Error()
		}
		return e
	default:
		return &Engine{warning: "external rules are no longer loaded; rebuild with internal/filter/default.json and default.d"}
	}
}

func (e *Engine) Warning() string {
	if e == nil {
		return ""
	}
	return e.warning
}

// Check validates source files offline. Runtime engines only use compiled rules.
func Check(file string) error {
	_, err := load(file)
	return err
}

func load(file string) (*rules, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	dir := strings.TrimSuffix(file, filepath.Ext(file)) + ".d"
	files, err := readExtensions(os.DirFS(dir), ".")
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return parse(data, files)
}

func readExtensions(root fs.FS, dir string) (map[string][]byte, error) {
	entries, err := fs.ReadDir(root, dir)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		data, err := fs.ReadFile(root, path.Join(dir, name))
		if err != nil {
			return nil, err
		}
		files[strings.TrimSuffix(name, ".json")] = data
	}
	return files, nil
}
