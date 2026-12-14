// Package filter operates on text blocks only. It has no knowledge of gRPC,
// protobuf or how the caller correlates tool invocations.
package filter

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"codex-interpose/internal/filter/strategy"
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
	r := &rules{SharedChars: 18, LimitBytes: 24000}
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
	r.revision = digest(string(data) + string(extra))[:12]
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
		case "pass", "cache":
			if len(v.Filters) != 0 || v.Cache || v.CacheOnChange {
				return nil, fmt.Errorf("unexpected filters or cache flag for %q", v.Name)
			}
		default:
			return nil, fmt.Errorf("invalid action %q", v.Action)
		}
		if v.CacheOnChange && v.Cache {
			return nil, fmt.Errorf("route %q: choose one cache mode", v.Name)
		}
		for j, id := range v.Filters {
			if id == "limit" && !v.Cache {
				return nil, fmt.Errorf("route %q: limit requires cache:true", v.Name)
			}
			if (id == "catalog" || id == "repeat" || id == "inline_data") && !v.Cache && !v.CacheOnChange {
				return nil, fmt.Errorf("route %q: %s requires cache", v.Name, id)
			}
			if r.transforms[id] == nil || id == "limit" && j != len(v.Filters)-1 {
				return nil, fmt.Errorf("route %q: unknown or misplaced filter %q", v.Name, id)
			}
		}
	}
	return r, nil
}

func (r *rules) selectRoute(m Meta, blocks []string, n int) route {
	for i, c := range r.Allow {
		if c.match(m, blocks, n) {
			return route{Name: fmt.Sprintf("allowlist[%d]", i), Action: "pass"}
		}
	}
	for _, v := range r.Routes {
		if m.Stage == "raw" && v.Action == "filter" {
			continue
		}
		if v.When.match(m, blocks, n) {
			return v
		}
	}
	return route{Name: "unmatched", Action: "pass"}
}

// Engine is shared by concurrent streams. A request uses one immutable
// snapshot, including when a new config is being saved.
type Engine struct {
	cacheDir, file string
	mu             sync.Mutex
	active         *rules
	warning        string
	next           time.Time
	last           string
}

// An optional sibling folder my-rules.d contains one file per local
// replacement. File name (without .json) is the strategy ID in routes.
func load(file string) ([]byte, map[string][]byte, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, err
	}
	dir := strings.TrimSuffix(file, filepath.Ext(file)) + ".d"
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return data, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var files = map[string][]byte{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, nil, err
		}
		files[strings.TrimSuffix(entry.Name(), ".json")] = b
	}
	return data, files, nil
}

// Open uses an embedded policy for "builtin" and disables filtering for "off".
// File errors are reported on traces. If no good snapshot exists, pass through.
func Open(file, cacheDir string) *Engine {
	if strings.EqualFold(file, "off") {
		return nil
	}
	e := &Engine{cacheDir: cacheDir, file: file}
	if file == "" || file == "builtin" {
		e.file = ""
		var err error
		e.active, err = parse(Defaults, nil)
		if err != nil {
			e.warning = err.Error()
		}
	} else {
		e.snapshot()
	}
	return e
}

func (e *Engine) snapshot() (*rules, string) {
	if e.file == "" {
		return e.active, e.warning
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if time.Now().Before(e.next) {
		return e.active, e.warning
	}
	e.next = time.Now().Add(time.Second)
	data, files, err := load(e.file)
	if err != nil {
		e.last = ""
		e.warning = err.Error()
		return e.active, e.warning
	}
	extra, _ := json.Marshal(files)
	signature := digest(string(data) + string(extra))
	if e.last == signature {
		return e.active, e.warning
	}
	e.last = signature
	next, err := parse(data, files)
	if err != nil {
		e.warning = err.Error()
		return e.active, e.warning
	}
	e.active, e.warning = next, ""
	return e.active, ""
}

func (e *Engine) Warning() string {
	if e == nil {
		return ""
	}
	_, w := e.snapshot()
	return w
}
