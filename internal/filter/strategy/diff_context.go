package strategy

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

func init() { registerCached("diff_context", each(diffContext)) }

var hunkHeader = regexp.MustCompile(`^@@ -[0-9]+(?:,([0-9]+))? \+[0-9]+(?:,([0-9]+))? @@`)

func hunkLength(v string) int {
	if v == "" {
		return 1
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return -1
	}
	return n
}

// Only elide unchanged lines within a complete unified hunk. Keep its
// coordinates and every change, even if an edit resembles a file header.
func diffContext(_ Meta, s string) (string, string) {
	if !strings.HasPrefix(s, "diff --git ") && !strings.HasPrefix(s, "--- ") && !strings.HasPrefix(s, "@@ ") {
		return s, ""
	}
	var b strings.Builder
	old, newLines := 0, 0
	var context []string
	flush := func() {
		if len(context) > 6 {
			b.WriteString(context[0])
			b.WriteString(context[1])
			fmt.Fprintf(&b, "[… %d context lines …]\n", len(context)-4)
			context = context[len(context)-2:]
		}
		for _, line := range context {
			b.WriteString(line)
		}
		context = nil
	}
	for line := range strings.SplitAfterSeq(s, "\n") {
		if line == "" {
			break
		}
		if old == 0 && newLines == 0 {
			flush()
			if h := hunkHeader.FindStringSubmatch(line); h != nil {
				old, newLines = hunkLength(h[1]), hunkLength(h[2])
			}
		} else {
			switch line[0] {
			case ' ':
				old--
				newLines--
				context = append(context, line)
			case '-':
				old--
			case '+':
				newLines--
			case '\\':
				if !strings.HasPrefix(line, "\\ No newline") {
					return s, ""
				}
			default:
				return s, ""
			}
			if old < 0 || newLines < 0 {
				return s, ""
			}
			if line[0] == ' ' {
				continue
			}
			flush()
		}
		b.WriteString(line)
	}
	flush()
	if old != 0 || newLines != 0 || b.Len() >= len(s) {
		return s, ""
	}
	return b.String(), "unified diff context"
}
