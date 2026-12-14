package strategy

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

func init() { registerCached("repeat", plain(compactRepeat)) }

const (
	repeatMinBytes  = 1024
	repeatMaxPeriod = 256
	repeatStep      = 256
)

// Recognize exact periodic runs (>= repeatMinBytes) anywhere within a line.
func compactRepeat(_ Meta, s string) (string, string) {
	if len(s) < repeatMinBytes {
		return s, ""
	}
	var out strings.Builder
	offset, last := 0, 0
	hits := 0
	for line := range strings.SplitAfterSeq(s, "\n") {
		start := offset
		offset += len(line)
		body, eol := splitEnding(line)
		if len(body) < repeatMinBytes || dataURI.MatchString(body) {
			continue
		}
		if compacted, n := compactPeriodicLine(body); n > 0 {
			out.WriteString(s[last:start])
			out.WriteString(compacted)
			out.WriteString(eol)
			last = offset
			hits += n
		}
	}
	if hits == 0 {
		return s, ""
	}
	out.WriteString(s[last:])
	return out.String(), fmt.Sprintf("%d periodic runs", hits)
}

func compactPeriodicLine(body string) (string, int) {
	var b strings.Builder
	last, hits := 0, 0
	for pos := 0; pos < len(body); pos += repeatStep {
		if pos < last {
			continue
		}
		for n := 1; n <= repeatMaxPeriod && pos+n < len(body); n++ {
			if body[pos] != body[pos+n] || (pos+n+1 < len(body) && body[pos+1] != body[pos+n+1]) {
				continue
			}
			l, r := pos, pos+n
			for l > last && body[l-1] == body[l-1+n] {
				l--
			}
			for r < len(body) && body[r] == body[r-n] {
				r++
			}
			for l < r && !utf8.RuneStart(body[l]) {
				l++
			}
			if l+n >= r || !utf8.RuneStart(body[l+n]) {
				continue
			}
			reps := (r - l) / n
			span := reps * n
			if reps < 2 || span < repeatMinBytes {
				continue
			}
			b.WriteString(body[last:l])
			fmt.Fprintf(&b, "[interpose · %q × %d · %d B]", body[l:l+n], reps, span)
			last = l + span
			hits++
			break
		}
	}
	if hits == 0 {
		return body, 0
	}
	b.WriteString(body[last:])
	return b.String(), hits
}
