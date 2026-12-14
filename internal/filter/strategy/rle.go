package strategy

import (
	"fmt"
	"strings"
)

func init() { registerCached("rle", each(rle)) }

// Numbered runs retain their range. Preserve indentation in the key:
// trimming it would merge distinct Python statements and YAML levels.
func rle(m Meta, s string) (string, string) {
	lines := numberedLines(s)
	if lines == nil {
		if kind := literalKind(s); kind != "" {
			return s, kind
		}
		return dedup(m, s)
	}
	var b strings.Builder
	for i := 0; i < len(lines); {
		j := i + 1
		for j < len(lines) && lines[j].body == lines[i].body {
			j++
		}
		if j-i >= 3 && strings.TrimSpace(lines[i].body) != "" {
			fmt.Fprintf(&b, "%s [x%d · lines %d–%d]%s", strings.TrimSuffix(lines[i].raw, lines[i].ending), j-i, lines[i].number, lines[j-1].number, lines[j-1].ending)
		} else {
			for _, l := range lines[i:j] {
				b.WriteString(l.raw)
			}
		}
		i = j
	}
	if b.Len() >= len(s) {
		return s, ""
	}
	return b.String(), "numbered runs"
}
