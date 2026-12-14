package filter

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"codex-interpose/internal/filter/strategy"
	"codex-interpose/internal/persist"
)

type Step struct {
	Name    string `json:"name"`
	Before  int    `json:"before"`
	After   int    `json:"after"`
	Changed bool   `json:"changed"`
	Note    string `json:"note,omitempty"`
	Hits    int    `json:"hits,omitempty"`
}

type Report struct {
	Stage        string      `json:"stage"`
	Revision     string      `json:"revision,omitempty"`
	Route        string      `json:"route"`
	State        string      `json:"state,omitempty"`
	Action       string      `json:"action"`
	Failed       bool        `json:"failed,omitempty"`
	Before       int         `json:"before"`
	After        int         `json:"after"`
	Blocks       int         `json:"blocks"`
	Steps        []Step      `json:"steps,omitempty"`
	Cache        []CacheFile `json:"cache,omitempty"`
	CacheEnabled bool        `json:"cache_enabled"`
	Preview      string      `json:"input_preview,omitempty"`
	Warning      string      `json:"warning,omitempty"`
	Rollback     string      `json:"rollback,omitempty"`
	Error        string      `json:"error,omitempty"`
	Elapsed      int64       `json:"elapsed_us"`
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
	r := e.active
	report.Warning = e.warning
	if r == nil || m.Session == "" {
		return in, report
	}
	report.Revision = r.revision
	if n >= 512 && m.Stage != "raw" {
		m = m.WithLiteralCache()
	}
	for route := range r.matching(m, in, n) {
		result, attempt := e.apply(route, m, in, report)
		if len(route.RequireChange) == 0 || attempt.Error != "" || !slices.Equal(result, in) {
			return result, attempt
		}
	}
	report.Route = "unmatched"
	return in, report
}

// Each speculative route starts from the original blocks. Discard its
// steps and pending cache plan together if only incidental filters ran.
func (e *Engine) apply(route route, m Meta, in []string, report Report) ([]string, Report) {
	r, n := e.active, report.Before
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
	if route.Action == "auto" {
		return e.auto(m, in, report)
	}
	always := report.CacheEnabled
	report.CacheEnabled = always || route.CacheOnChange
	cache := plan{bucket: persist.Today(e.cacheDir, m.Session)}
	// Even when only envelope or shared changed, a recovery hint must
	// not make a cache-on-change result longer than the original.
	guarded := route.CacheOnChange
	accepted := len(route.RequireChange) == 0
	specialistSavings := 0
	out := slices.Clone(in)
	size := n
	for i, id := range route.Filters {
		step := Step{Name: id, Before: size}
		// An unchanged result that already fits needs no reference or clipping.
		if id == "limit" && (size > m.LimitBytes || !slices.Equal(out, in)) {
			cache.fallback(in)
			m.LimitBytes -= len(cache.suffix)
			if m.LimitBytes < 128 {
				report.Error = "cache reference exceeds budget"
				return in, report
			}
		}

		prev := slices.Clone(out)
		candidate := cache
		m.Cache = nil
		if report.CacheEnabled {
			m.Cache = func(parts []strategy.Part, render func([]string) string) { candidate.add(id, parts, render) }
		}
		guard := false
		m.GuardGrowth = func() { guard = true }
		step.Note = r.transforms[id](m, out)
		step.Changed = !slices.Equal(prev, out)
		required := slices.Contains(route.RequireChange, id)
		saved := 0
		if step.Changed && (guard || required) {
			saved = characters(prev) - characters(out)
		}
		if guard && saved < 0 {
			out = prev
			step.Changed = false
			step.Note = "never worse"
		}
		size = strategy.Total(out)
		if size > 2*n+4096 {
			report.Error = "excessive filter output: " + id
			return in, report
		}
		if step.Changed {
			if required {
				accepted = true
				specialistSavings += saved
			}
			cache = candidate
			guarded = guarded || guard
			for _, v := range out {
				if !utf8.ValidString(v) {
					report.Error = "invalid UTF-8: " + id
					return in, report
				}
			}
		}
		step.After = size
		report.Steps = append(report.Steps, step)
		// Skip potentially expensive generic filters after the last
		// specialist declined, especially when the fallback repeats them.
		if !accepted && i == route.lastRequired {
			return in, report
		}
	}
	changed := !slices.Equal(in, out)
	if changed && report.CacheEnabled {
		cache.fallback(in)
		// Envelope and shared can save characters on the fallback route
		// too. Do not use those savings to subsidize a specialist's hint.
		if len(route.RequireChange) > 0 && specialistSavings <= utf8.RuneCountInString(cache.suffix) {
			return in, report
		}
		if !utf8.ValidString(cache.suffix) {
			report.Error = "invalid cache hint"
			return in, report
		}
		for i := len(out) - 1; i >= 0; i-- {
			if out[i] != in[i] {
				out[i] += cache.suffix
				break
			}
		}
	}
	if changed && guarded && characters(out) > characters(in) {
		report.Rollback = "never worse"
		out, changed = in, false
		cache = plan{bucket: cache.bucket}
	}
	if always || changed && report.CacheEnabled {
		cache.fallback(in)
		if err := cache.publish(); err != nil {
			report.Error = "cache: " + err.Error()
			return in, report
		}
		report.Cache = cache.files
	}
	if changed {
		report.Preview = Preview(strings.Join(in, "\n"), 1200)
	}
	report.After = strategy.Total(out)
	return out, report
}
func characters(blocks []string) (n int) {
	for _, s := range blocks {
		n += utf8.RuneCountInString(s)
	}
	return
}
