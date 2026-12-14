package strategy

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	diffStart = regexp.MustCompile(`(?m)^(?:diff --git |@@ -[0-9]|--- [^\n]*\n\+\+\+ )`)
	document  = regexp.MustCompile(`(?ims)\A[ \t]*(?:<!doctype html[^>]*>\s*)?<html\b[^>]*>.*?</html>[ \t]*\r?$`)
	markdown  = regexp.MustCompile(`(?m)^#{1,6} \S`)
	htmlBlock = regexp.MustCompile(`(?i)^[ \t]*<(?:!doctype\s+html|html|head|body|main|article|section|div|header|footer|nav|table|ul|ol|p|h[1-6]|form)\b`)
)

var (
	// PowerShell Format-List pads property names to a common column.
	property = regexp.MustCompile(`^([\pL_][\pL\pN_.+-]*)( +): `)
	pathLine = regexp.MustCompile(`^(?:[A-Za-z]:[\\/]|\\\\|\.{0,2}[\\/]|[\pL\pN_.@-]+[\\/])[^:<>|"\t\r\n]+$`)
	// Include rg -C context lines, retaining the '-' delimiter.
	matchLine = regexp.MustCompile(`^([> ]?)((?:[A-Za-z]:[\\/])?[^:\r\n]*[.\\/][^:\r\n]*?)(:[1-9][0-9]*:|-[1-9][0-9]*-)`)
	psRow     = regexp.MustCompile(`^[dlarhs-]{4,7} +\d{1,4}[-/.]\d{1,2}[-/.]\d{1,4} +\d{1,2}:\d\d(?::\d\d)?(?: +[AP]M)? +(?:\d+ +)?`)
	padding   = regexp.MustCompile(" {2,}")
)

// A hyphenated filename is not rg context unless a numbered match
// for the same path occurs in this block.
func hitPaths(s string) map[string]bool {
	paths := map[string]bool{}
	if !strings.Contains(s, ":") || !strings.Contains(s, "-") {
		return paths
	}
	for line := range strings.SplitSeq(s, "\n") {
		if p := grepHit.FindStringSubmatchIndex(line); p != nil {
			paths[line[:p[3]]] = true
		}
	}
	return paths
}

func lineFormat(body string, paths map[string]bool) string {
	switch {
	case logStamp.MatchString(body):
		return "log_group"
	case testSuccess.MatchString(body) || goPackageOK.MatchString(body) || goCase.MatchString(body):
		return "test_summary"
	case buildStep.MatchString(body):
		return "build_noise"
	case property.MatchString(body):
		return "ps_list"
	case psRow.MatchString(body):
		return "ps_table"
	case lintLine.MatchString(body):
		return "lint_group"
	}
	if p := matchLine.FindStringSubmatchIndex(body); p != nil && !strings.HasPrefix(body, "//") {
		if body[p[6]] == ':' || paths[body[p[4]:p[5]]] {
			return "grep_group"
		}
	}
	if !strings.HasPrefix(body, "//") && pathLine.MatchString(body) {
		return "file_group"
	}
	return ""
}

func compactRun(kind, raw string) string {
	var b strings.Builder
	prev := ""
	var dirs strings.Builder
	var dir string
	for line := range strings.SplitAfterSeq(raw, "\n") {
		if line == "" {
			break
		}
		switch kind {
		case "ps_list":
			p := property.FindStringSubmatchIndex(line)
			b.WriteString(line[:p[3]] + line[p[5]:])
		case "ps_table":
			prefix := psRow.FindString(line)
			b.WriteString(padding.ReplaceAllString(prefix, " ") + line[len(prefix):])
		case "grep_group":
			p := matchLine.FindStringSubmatchIndex(line)
			path := line[p[4]:p[5]]
			prefix := path[:strings.LastIndexAny(path, "/\\")+1]
			if prefix != dir {
				dirs.WriteString("[dir] " + prefix + "\n")
			}
			dir = prefix
			dirs.WriteString(line[:p[4]] + line[p[4]+len(prefix):])
			if prev != path {
				_, end := splitEnding(line)
				if end == "" {
					end = "\n"
				}
				b.WriteString("[file] " + path + end)
				prev = path
			}
			b.WriteString(line[:p[3]] + line[p[6]:])
		}
	}
	if kind == "grep_group" && dirs.Len() < b.Len() {
		return dirs.String()
	}
	return b.String()
}

// Run lets the engine account for and accept or decline each local edit.
type Run func(id, text string, fn Func) string

var webTool = regexp.MustCompile("^(?:WebFetch|.*[.]web_fetch|mcp__.*__web_fetch|web_fetch)$")
var summaryTool = regexp.MustCompile("(?:^mcp__.*summary|[.]update_running_summary)$")

// Auto unwraps one block, then dispatches its line-aligned spans.
func Auto(m Meta, s string, run Run, summary Func) string {
	apply := func(id, text string) string { return run(id, text, native[id]) }
	s = apply("envelope", s)
	if s == "Running summary updated." && summary != nil && slices.ContainsFunc(m.Tools, summaryTool.MatchString) {
		return run("shorten_summary", s, summary)
	}
	if len(s) >= 256 && dump.MatchString(m.Source) {
		if v := apply("catalog", s); v != s {
			return v
		}
	}
	if len(s) >= 1024 {
		if v := apply("lockfile", s); v != s {
			return v
		}
	}
	if len(s) >= 512 && slices.ContainsFunc(m.Tools, webTool.MatchString) {
		if v := apply("web_md", s); v != s {
			return run("md_slim", v, each(func(m Meta, v string) (string, string) {
				m.Tools = nil
				return slimMarkdown(m, v)
			}))
		}
	}
	if len(s) > 8<<20 {
		return s
	}
	kind := m.classify(s)
	if kind == "structured JSON" {
		if len(s) < 128 {
			return s
		}
		if len(s) >= base64MinBytes {
			s = apply("base64_elide", s)
		}
		return apply("toon", apply("minify_json", s))
	}
	// Pretty JSON can trip the source heuristic solely on closing braces.
	trimmed := strings.TrimSpace(s)
	first, _, _ := strings.Cut(trimmed, "\n")
	source := kind == "source code" && !htmlStart.MatchString(first) && (sourceHeader.MatchString(first) || codeKeyword.MatchString(s))
	if !source && !diffStart.MatchString(s) && len(s) >= 512 && htmlBlock.MatchString(first) {
		if v := run("web_md", s, each(func(m Meta, v string) (string, string) {
			m.Tools = nil
			return webMarkdown(m, v)
		})); v != s {
			return run("md_slim", v, each(func(m Meta, v string) (string, string) {
				m.Tools = nil
				return slimMarkdown(m, v)
			}))
		}
	}
	// A grep hit may contain fence delimiters or Markdown headings in matched text.
	rawFirst, _, _ := strings.Cut(s, "\n")
	isGrep := matchLine.MatchString(rawFirst) && grepHit.MatchString(rawFirst) && !lintLine.MatchString(strings.TrimSuffix(rawFirst, "\r"))
	// Avoid stripping comments inside a search match or a JSON value.
	preview := head(trimmed, 2048)
	if !source && !isGrep && !diffStart.MatchString(s) && (markdown.MatchString(preview) || badge.MatchString(preview) || slices.ContainsFunc(m.Tools, webTool.MatchString)) {
		s = run("md_slim", s, each(func(m Meta, v string) (string, string) {
			m.Tools = nil
			return slimMarkdown(m, v)
		}))
	}
	if !source && isGrep {
		if v := apply("grep_group", s); v != s {
			return v
		}
	}
	if strings.HasPrefix(s, "diff --git ") && !strings.Contains(s, "\n@@ -") {
		return s
	}
	if !source {
		s = apply("ansi", s)
		if strings.HasPrefix(s, "Warning: truncated output") {
			s = apply("base64_elide", s)
		}
	}
	return compose(s, source, run)
}

func compose(s string, source bool, run Run) string {
	apply := func(id, text string) string { return run(id, text, native[id]) }
	plain := func(v string) string {
		if source || v == "" {
			return v
		}
		if strings.Contains(v, "\r") {
			v = apply("progress", v)
		}
		v = apply("dedup", v)
		v = apply("mojibake", v)
		if len(v) >= 1024 {
			v = apply("inline_data", v)
		}
		if len(v) >= base64MinBytes {
			v = apply("base64_elide", v)
		}
		if len(v) >= 1024 {
			v = apply("repeat", v)
		}
		return apply("shared", apply("hash", v))
	}
	var b strings.Builder
	start := 0
	// Only decode at line boundaries. A failed scan consumes the remaining
	// length from a fixed budget, so malformed inputs cannot cause quadratic work.
	paths := hitPaths(s)
	budget := len(s) * 2
	for i := 0; i < len(s); {
		rest := s[i:]
		line, _, _ := strings.Cut(rest, "\n")
		n := min(len(line)+1, len(rest))
		body := strings.TrimSuffix(line, "\r")
		var out string
		switch {
		case fenceStart.MatchString(body):
			n = fenceSpan(rest, n, strings.TrimSpace(body))
			out = rest[:n]
		case strings.HasPrefix(body, "@@ -"):
			n = hunkSpan(rest)
			out = apply("diff_context", rest[:n])
		case strings.HasPrefix(body, "diff --git ") || strings.HasPrefix(body, "--- ") || strings.HasPrefix(body, "+++ "):
			out = rest[:n]
		case !source && linePrefix.MatchString(body):
			span, count := numberedSpan(rest)
			if count < 5 {
				i += max(span, n)
				continue
			}
			raw := rest[:span]
			out = apply("rle", raw)
			if out == raw {
				i += span
				continue
			}
			n = span
		case !source && strings.HasPrefix(strings.TrimSpace(body), "<") && budget >= len(rest) && htmlStart.MatchString(body):
			loc := document.FindStringIndex(rest)
			span := 0
			if loc != nil {
				span = loc[1]
			} else if len(rest) >= 512 {
				span = len(rest)
			}
			if span == 0 {
				budget -= len(rest)
				i += n
				continue
			}
			raw := strings.TrimSuffix(rest[:span], "\r")
			out = run("web_md", raw, each(func(m Meta, v string) (string, string) {
				// A complete document has its own boundaries even in a multi-tool cell.
				m.Tools = nil
				return webMarkdown(m, v)
			})) + rest[len(raw):span]
			if out == rest[:span] {
				budget -= len(rest)
				i += n
				continue
			}
			n = span
		case !source && budget >= len(rest) && jsonStart.MatchString(body):
			d := json.NewDecoder(strings.NewReader(rest))
			var raw json.RawMessage
			if d.Decode(&raw) != nil {
				budget -= len(rest)
				i += n
				continue
			}
			end := int(d.InputOffset())
			tail, _, _ := strings.Cut(rest[end:], "\n")
			if strings.TrimSpace(tail) != "" {
				i += n
				continue
			}
			n = min(end+len(tail)+1, len(rest))
			chunk := rest[:end]
			if len(chunk) >= base64MinBytes {
				chunk = apply("base64_elide", chunk)
			}
			out = apply("toon", apply("minify_json", chunk)) + rest[end:n]
		default:
			id := lineFormat(body, paths)
			if id == "" || source && id != "grep_group" {
				i += n
				continue
			}
			for i+n < len(s) {
				next, _, _ := strings.Cut(rest[n:], "\n")
				if lineFormat(strings.TrimSuffix(next, "\r"), paths) != id {
					break
				}
				n += min(len(next)+1, len(rest)-n)
			}
			raw := rest[:n]
			if n <= len(line)+1 {
				i += n
				continue
			}
			switch id {
			case "ps_list", "ps_table", "grep_group":
				out = run(id, raw, each(func(m Meta, v string) (string, string) { return compactRun(id, v), id }))
			default:
				out = apply(id, raw)
			}
			if out == raw && id != "grep_group" && id != "file_group" && id != "lint_group" {
				i += n
				continue
			}
		}
		b.WriteString(plain(s[start:i]))
		b.WriteString(out)
		i += n
		start = i
	}
	if start == 0 {
		return plain(s)
	}
	b.WriteString(plain(s[start:]))
	return b.String()
}

// numberedSpan consumes a contiguous 1-step sequence of numbered lines sharing
// one separator so rle can run on numbered reads without falling back to dedup.
func numberedSpan(s string) (span, count int) {
	var sep string
	prev := 0
	for raw := range strings.SplitAfterSeq(s, "\n") {
		if raw == "" {
			break
		}
		m := linePrefix.FindStringSubmatch(raw)
		if m == nil {
			break
		}
		n, _ := strconv.Atoi(m[1])
		if n == 0 || count > 0 && (m[2] != sep || n != prev+1) {
			break
		}
		sep, prev = m[2], n
		span += len(raw)
		count++
	}
	return span, count
}

// The opening fence fixes both delimiter and minimum closing length.
func fenceSpan(s string, n int, opener string) int {
	mark := opener[:1]
	width := len(opener) - len(strings.TrimLeft(opener, mark))
	for line := range strings.SplitAfterSeq(s[n:], "\n") {
		n += len(line)
		t := strings.TrimSpace(line)
		if len(t) >= width && strings.Trim(t, mark) == "" {
			break
		}
	}
	return n
}

// Traceback carets such as ~~~~^^^^ do not open Markdown fences.
var fenceStart = regexp.MustCompile("(?m)^[ \\t]*(?:\x60\x60\x60|~{3,}(?:$|[ \\t\\w.+-]))")
var htmlStart = regexp.MustCompile("(?i)^[ \\t]*<(?:!doctype html|html\\b)")
var jsonStart = regexp.MustCompile("^[ \\t]*(?:\\{[ \\t]*(?:\"|$)|\\[[ \\t]*(?:[\\[{\"0-9-]|true|false|null|$))")

// Protect even incomplete hunks from generic filters. Stop immediately
// after both declared counts have been consumed, leaving later output free.
func hunkSpan(s string) int {
	h := hunkHeader.FindStringSubmatch(s)
	if h == nil {
		return len(s)
	}
	a, b := hunkLength(h[1]), hunkLength(h[2])
	_, tail, _ := strings.Cut(s, "\n")
	n := len(s) - len(tail)
	for line := range strings.SplitAfterSeq(tail, "\n") {
		if line == "" || a == 0 && b == 0 {
			break
		}
		switch line[0] {
		case ' ':
			a--
			b--
		case '-':
			a--
		case '+':
			b--
		case '\\':
		default:
			return len(s)
		}
		if a < 0 || b < 0 {
			return len(s)
		}
		n += len(line)
	}
	return n
}
