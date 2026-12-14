package strategy

import (
	"fmt"
	"regexp"
	"strings"
)

func init() { register("grep_group", NeverWorse(each(grepGroup))) }

// The drive colon is part of the path. Do not accept context separators,
// timestamps, or single-file output without a path.
var grepHit = regexp.MustCompile(`^((?:[A-Za-z]:[\\/])?[^:\r\n]+):([1-9][0-9]*):`)

func grepGroup(_ Meta, s string) (string, string) {
	var b strings.Builder
	prev := ""
	hits, groups := 0, 0
	for line := range strings.SplitAfterSeq(s, "\n") {
		if line == "" {
			break
		}
		body, eol := splitEnding(line)
		pos := grepHit.FindStringSubmatchIndex(body)
		if pos == nil {
			return s, ""
		}
		path := body[:pos[3]]
		if strings.TrimSpace(path) == "" || strings.Trim(path, "0123456789") == "" {
			return s, ""
		}
		if path != prev {
			groups++
			b.WriteString("[file] " + path)
			if eol == "" {
				b.WriteByte('\n')
			} else {
				b.WriteString(eol)
			}
			prev = path
		}
		b.WriteString(line[pos[4]:])
		hits++
	}
	if hits == groups || b.Len() >= len(s) {
		return s, ""
	}
	return b.String(), fmt.Sprintf("%d matches, %d groups", hits, groups)
}
