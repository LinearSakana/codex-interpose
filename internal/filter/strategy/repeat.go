package strategy

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

func init() { register("repeat", NeverWorse(plain(compactRepeat))) }

// Recognize a whole periodic line, never infer repetition from a sample.
func compactRepeat(_ Meta, s string) (string, string) {
	if len(s) < 8192 {
		return s, ""
	}
	var out strings.Builder
	offset, last := 0, 0
	hits := 0
	for line := range strings.SplitAfterSeq(s, "\n") {
		start := offset
		offset += len(line)
		body := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if len(body) < 8192 {
			continue
		}
		for n := 1; n <= 128; n++ {
			if len(body)%n != 0 || !utf8.RuneStart(body[n]) || body[n:] != body[:len(body)-n] {
				continue
			}
			out.WriteString(s[last:start])
			fmt.Fprintf(&out, "[interpose · %q × %d · %d B]", body[:n], len(body)/n, len(body))
			out.WriteString(line[len(body):])
			last = offset
			hits++
			break
		}
	}
	if hits == 0 {
		return s, ""
	}
	out.WriteString(s[last:])
	return out.String(), fmt.Sprintf("%d periodic lines", hits)
}
