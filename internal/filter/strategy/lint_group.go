package strategy

import (
	"fmt"
	"regexp"
	"strings"
)

func init() { register("lint_group", NeverWorse(plain(lintGroup))) }

// Combine adjacent identical diagnostics only. The complete message
// (including rule ID and severity) must agree, even across files.
var lintLine = regexp.MustCompile(`^((?:[A-Za-z]:[\\/])?[^:\r\n]+(?::[0-9]+(?::[0-9]+)?|\([0-9]+,[0-9]+\))):\s*((?:(?:error|warning|note|info)\b|[A-Z]+[0-9]+\b).*)$`)

func lintGroup(_ Meta, s string) (string, string) {
	var b strings.Builder
	var message, original string
	var positions []string
	flush := func() {
		if len(positions) == 1 {
			b.WriteString(original)
		}
		if len(positions) > 1 {
			fmt.Fprintf(&b, "[%d] %s\n", len(positions), message)
			for _, p := range positions {
				b.WriteString("  " + p + "\n")
			}
		}
		positions = positions[:0]
	}
	for line := range strings.SplitAfterSeq(s, "\n") {
		body, _ := splitEnding(line)
		m := lintLine.FindStringSubmatch(body)
		if m == nil {
			flush()
			b.WriteString(line)
			continue
		}
		if message != m[2] {
			flush()
		}
		message, original = m[2], line
		positions = append(positions, m[1])
	}
	flush()
	if b.Len() >= len(s) {
		return s, ""
	}
	return b.String(), "lint locations"
}
