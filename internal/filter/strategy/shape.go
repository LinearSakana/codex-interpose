package strategy

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

func init() { registerCached("shape", each(shape)) }

// Samples are explicitly labelled. Keep large integers in their original
// representation and sort object keys for deterministic output.
func jsonSample(v any, depth int) string {
	switch x := v.(type) {
	case []any:
		if depth > 0 || len(x) == 0 {
			return fmt.Sprintf("[%d items]", len(x))
		}
		return fmt.Sprintf("[%d items, first %s]", len(x), jsonSample(x[0], 1))
	case map[string]any:
		if depth >= 2 {
			return fmt.Sprintf("{%d keys}", len(x))
		}
		keys := slices.Sorted(maps.Keys(x))
		var parts []string
		for i, k := range keys {
			if i == 12 {
				parts = append(parts, fmt.Sprintf("… +%d keys", len(keys)-i))
				break
			}
			parts = append(parts, fmt.Sprintf("%q: %s", head(k, 90), jsonSample(x[k], depth+1)))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case string:
		if n := utf8.RuneCountInString(x); n > 24 {
			return fmt.Sprintf("%q… (%d chars)", string([]rune(head(x, 96))[:24]), n)
		}
		return fmt.Sprintf("%q", x)
	case nil:
		return "null"
	default:
		return fmt.Sprint(x)
	}
}

func shape(_ Meta, s string) (string, string) {
	if len(s) < 1024 || len(s) > 8<<20 {
		return s, ""
	}
	switch kind := literalKind(s); kind {
	case "structured JSON":
		d := json.NewDecoder(strings.NewReader(s))
		d.UseNumber()
		var v any
		if d.Decode(&v) != nil {
			return s, ""
		}
		sample := jsonSample(v, 0)
		if len(sample) > 900 {
			sample = head(sample, 900) + "…"
		}
		return "[JSON preview] " + sample, "JSON skeleton"
	case "", "source code":
	default:
		return s, kind
	}
	n := lineCount(s)
	if n <= 3 {
		count := utf8.RuneCountInString(s)
		if count <= 600 {
			return s, ""
		}
		first := []rune(head(s, 1600))
		last := []rune(tail(s, 800))
		return fmt.Sprintf("%s[… %d chars elided …]%s", string(first[:400]), count-600, string(last[len(last)-200:])), "character window"
	}
	if n <= 28 || n > 200000 {
		return s, ""
	}
	lines := strings.SplitAfter(s, "\n")[:n]
	numbered := numberedLines(s)
	indents := make([]int, n)
	minimum := len(s)
	for i, line := range lines {
		if numbered != nil {
			line = numbered[i].body
		}
		if strings.TrimSpace(line) == "" {
			indents[i] = -1
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		indents[i] = indent
		minimum = min(minimum, indent)
	}
	keep := make([]bool, n)
	next, parents := 0, 0
	for i := n - 1; i >= 0; i-- {
		if indents[i] < 0 {
			continue
		}
		if next > indents[i] {
			parents++
			keep[i] = true
		}
		if indents[i] == minimum {
			keep[i] = true
		}
		next = indents[i]
	}
	note := "head and tail"
	nested := parents >= 2
	if nested {
		note = "indentation outline"
	}
	used := 0
	for i := range keep {
		if nested {
			keep[i] = i == 0 || i == n-1 || keep[i] && used < 48
			if keep[i] {
				used++
			}
		} else {
			keep[i] = i < 20 || i >= n-8
		}
	}
	var b strings.Builder
	for i := 0; i < n; {
		if keep[i] {
			b.WriteString(lines[i])
			i++
			continue
		}
		j := i + 1
		for j < n && !keep[j] {
			j++
		}
		if j-i < 3 {
			for _, line := range lines[i:j] {
				b.WriteString(line)
			}
		} else if numbered != nil {
			fmt.Fprintf(&b, "[lines %d–%d elided]\n", numbered[i].number, numbered[j-1].number)
		} else {
			fmt.Fprintf(&b, "[%d lines elided]\n", j-i)
		}
		i = j
	}
	if b.Len() >= len(s) {
		return s, ""
	}
	return b.String(), note
}
