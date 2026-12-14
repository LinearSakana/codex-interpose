package strategy

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

func init() { registerCached("cap", plain(capTerminal)) }

func clippedLine(line string, limit int) string {
	if len(line) <= limit {
		return line
	}
	body, ending := splitEnding(line)
	n := utf8.RuneCountInString(body)
	if n <= limit {
		return line
	}
	for i := range body {
		if limit == 0 {
			return fmt.Sprintf("%s [+%d chars]%s", body[:i], n, ending)
		}
		limit--
		n--
	}
	return line
}

func lineCount(s string) int {
	n := strings.Count(s, "\n")
	if s != "" && !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

func capTerminal(_ Meta, s string) (string, string) {
	const first, last = 50, 200
	n := lineCount(s)
	var out strings.Builder
	i := 0
	for line := range strings.SplitAfterSeq(s, "\n") {
		if n > 300 && i >= first && i < n-last {
			if i == first {
				fmt.Fprintf(&out, "[%d lines elided]\n", n-first-last)
			}
		} else {
			out.WriteString(clippedLine(line, 2000))
		}
		i++
	}
	if out.Len() >= len(s) {
		return s, ""
	}
	return out.String(), "terminal window"
}
