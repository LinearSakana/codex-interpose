package filter

import (
	"slices"
	"strings"
	"unicode/utf8"

	"codex-interpose/internal/filter/strategy"
	"codex-interpose/internal/persist"
)

// These labels preserve existing trace queries. They never control which
// filters may run. Steps record all contributors across the cell.
var autoLabels = map[string]string{
	"test_summary": "test-runs", "build_noise": "build-runs", "progress": "redraws",
	"grep_group": "search", "file_group": "file-list", "web_md": "web-fetch",
	"lockfile": "lock-read", "inline_data": "inline-data", "base64_elide": "blobs",
	"catalog": "catalog", "shorten_summary": "short-summary", "repeat": "large",
	"diff_context": "auto-diff", "log_group": "auto-logs", "lint_group": "auto-lint",
	"toon": "auto-json", "minify_json": "auto-json", "md_slim": "auto-markdown",
	"ps_list": "powershell", "ps_table": "powershell",
	"rle": "auto-rle",
}

func (e *Engine) auto(m Meta, in []string, report Report) ([]string, Report) {
	report.Action = "filter"
	report.Route = "context"
	if m.HasTool("exec_command") || m.HasTool("write_stdin") {
		report.Route = "shell"
	}
	bucket := persist.Today(e.cacheDir, m.Session)
	// A second, cache-free pass is needed only when a lossy edit actually
	// succeeded. This prices the hint against the best ordinary alternative.
	attempt := func(lossy bool) ([]string, Report, plan) {
		r := report
		cache := plan{bucket: bucket}
		out := slices.Clone(in)
		total := report.Before
		// Aggregate interleaved runs by strategy to keep traces bounded.
		savings := map[string]int{}
		hits := map[string]int{}
		run := func(id, s string, fn strategy.Func) string {
			cached := strategy.RequiresCache(id)
			if cached && !lossy {
				return s
			}
			v := []string{s}
			local := m
			local.Cache = nil
			if id == "catalog" && len(in) == 1 {
				local.Cache = func(parts []strategy.Part, render func([]string) string) { cache.add(id, parts, render) }
			}
			note := fn(local, v)
			next := v[0]
			// Encoding loss warnings may need extra space even on a short line.
			if next == s || id != "mojibake" && (len(next) > len(s) || utf8.RuneCountInString(next) > utf8.RuneCountInString(s)) {
				return s
			}
			if !utf8.ValidString(next) {
				r.Error = "invalid UTF-8: " + id
				return s
			}
			r.CacheEnabled = r.CacheEnabled || cached
			if label := autoLabels[id]; label != "" && (r.Route == "shell" || r.Route == "context" || r.Route == "redraws") {
				r.Route = label
			}
			if _, ok := savings[id]; !ok {
				r.Steps = append(r.Steps, Step{Name: id, Changed: true, Note: note})
			}
			hits[id]++
			savings[id] += len(s) - len(next)
			return next
		}
		for i, s := range in {
			out[i] = strategy.Auto(m, s, run, e.active.transforms["shorten_summary"])
		}
		for i := range r.Steps {
			step := &r.Steps[i]
			step.Hits = hits[step.Name]
			step.Before = total
			total -= savings[step.Name]
			step.After = total
		}
		r.After = total
		return out, r, cache
	}
	out, r, cache := attempt(true)
	if r.Error != "" {
		report.Error = r.Error
		return in, report
	}
	if r.CacheEnabled {
		free, base, _ := attempt(false)
		cache.fallback(in)
		if base.Error != "" {
			report.Error = base.Error
			return in, report
		}
		if !utf8.ValidString(cache.suffix) {
			report.Error = "invalid cache hint"
			return in, report
		}
		if r.After+len(cache.suffix) >= min(base.After, report.Before) ||
			characters(out)+utf8.RuneCountInString(cache.suffix) >= min(characters(free), characters(in)) {
			out, r = free, base
		} else {
			if err := cache.publish(); err != nil {
				report.Error = "cache: " + err.Error()
				return in, report
			}
			r.Cache = cache.files
			for i := len(out) - 1; i >= 0; i-- {
				if out[i] != free[i] {
					out[i] += cache.suffix
					break
				}
			}
		}
	}
	r.After = strategy.Total(out)
	if !slices.Equal(in, out) {
		r.Preview = Preview(strings.Join(in, "\n"), 1200)
	}
	return out, r
}
