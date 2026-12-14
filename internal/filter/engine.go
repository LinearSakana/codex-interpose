package filter

import (
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"codex-interpose/internal/filter/strategy"
)

type Step struct {
	Name    string `json:"name"`
	Before  int    `json:"before"`
	After   int    `json:"after"`
	Changed bool   `json:"changed"`
	Note    string `json:"note,omitempty"`
}

type Report struct {
	Stage        string `json:"stage"`
	Revision     string `json:"revision,omitempty"`
	Route        string `json:"route"`
	State        string `json:"state,omitempty"`
	Action       string `json:"action"`
	Failed       bool   `json:"failed,omitempty"`
	Before       int    `json:"before"`
	After        int    `json:"after"`
	Blocks       int    `json:"blocks"`
	Steps        []Step `json:"steps,omitempty"`
	Cache        string `json:"cache,omitempty"`
	CacheEnabled bool   `json:"cache_enabled"`
	Preview      string `json:"input_preview,omitempty"`
	Warning      string `json:"warning,omitempty"`
	Error        string `json:"error,omitempty"`
	Elapsed      int64  `json:"elapsed_us"`
}

func Preview(s string, n int) string { return strategy.Preview(s, n) }

func (e *Engine) Process(m Meta, in []string) (out []string, report Report) {
	start := time.Now()
	n := strategy.Total(in)
	report = Report{Stage: m.Stage, State: m.State, Before: n, After: n, Failed: m.Failed, Blocks: len(in), Action: "pass", Route: "unavailable"}
	defer func() {
		if recover() != nil {
			out = in
			report.After = n
			report.Error = "filter panic; original forwarded"
		}
		report.Elapsed = time.Since(start).Microseconds()
	}()
	r, w := e.active, e.warning
	report.Warning = w
	if r == nil || m.Session == "" {
		return in, report
	}
	report.Revision = r.revision
	route := r.selectRoute(m, in, n)
	report.Action, report.Route = route.Action, route.Name
	report.CacheEnabled = route.Cache || route.Action == "cache"
	if route.Action == "pass" || len(in) == 0 {
		return in, report
	}
	for _, s := range in {
		if !utf8.ValidString(s) {
			report.Error = "invalid UTF-8"
			return in, report
		}
	}

	m.LimitBytes, m.SharedChars = r.LimitBytes, r.SharedChars
	var suffix string
	save := func() bool {
		ref, err := e.save(m.Session, in)
		if err != nil {
			report.Error = "cache: " + err.Error()
			return false
		}
		report.Cache = ref
		suffix = "\n[interpose · 原文 " + filepath.Join(e.cacheDir, filepath.FromSlash(ref)) + " · 仅在必要时按字节切片读取，每次最多 4096 B，勿整份载入]"
		return true
	}
	if report.CacheEnabled {
		if !save() {
			return in, report
		}

	}
	report.CacheEnabled = report.CacheEnabled || route.CacheOnChange
	out = slices.Clone(in)
	size := n
	for _, id := range route.Filters {
		step := Step{Name: id, Before: size}
		// An unchanged result that already fits needs no reference or clipping.
		if id == "limit" && (size > m.LimitBytes || !slices.Equal(out, in)) {
			m.LimitBytes -= len(suffix)
			if m.LimitBytes < 128 {
				report.Error = "cache reference exceeds budget"
				return in, report
			}
		}

		prev := slices.Clone(out)
		step.Note = r.transforms[id](m, out)
		step.Changed = !slices.Equal(prev, out)
		size = strategy.Total(out)
		if size > 2*n+4096 {
			report.Error = "excessive filter output: " + id
			return in, report
		}
		if step.Changed {
			for _, v := range out {
				if !utf8.ValidString(v) {
					report.Error = "invalid UTF-8: " + id
					return in, report
				}
			}
		}
		step.After = size
		report.Steps = append(report.Steps, step)
	}
	changed := !slices.Equal(in, out)
	if changed {
		if route.CacheOnChange && !save() {
			return in, report
		}
		report.Preview = Preview(strings.Join(in, "\n"), 1200)
	}
	if changed && suffix != "" {
		for i := len(out) - 1; i >= 0; i-- {
			if out[i] != in[i] {
				out[i] += suffix
				break
			}
		}
	}
	report.After = strategy.Total(out)
	return out, report
}
