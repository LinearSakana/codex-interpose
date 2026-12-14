package strategy

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

func init() { register("dedup", NeverWorse(plain(dedup))) }

func dedup(_ Meta, s string) (string, string) {
	if strings.Count(s, "\n") < 2 {
		return s, ""
	}
	var out strings.Builder
	var prev, ending string
	var start, end, last, count int
	flush := func() {
		if count < 3 || strings.TrimSpace(prev) == "" {
			return
		}
		mark := fmt.Sprintf(" [x%d]", count)
		if utf8.RuneCountInString(s[start:end]) <= utf8.RuneCountInString(prev)+len(mark)+len(ending) {
			return
		}
		out.WriteString(s[last:start])
		out.WriteString(prev)
		out.WriteString(mark)
		out.WriteString(ending)
		last = end
	}
	for line := range strings.SplitAfterSeq(s, "\n") {
		if line == "" {
			break
		}
		body, eol := splitEnding(line)
		if body != prev || (eol != "" && eol != ending) {
			flush()
			start, count, prev = end, 0, body
		}
		count++
		end += len(line)
		ending = eol
	}
	flush()
	if last == 0 {
		return s, ""
	}
	out.WriteString(s[last:])
	return out.String(), "adjacent repeats"
}
