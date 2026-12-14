package strategy

import (
	"strings"
)

func init() { register("file_group", NeverWorse(plain(groupFiles))) }

// Factor only consecutive prefixes. Do not clean paths, sort, omit
// duplicates or fold case even on Windows.
func groupFiles(_ Meta, s string) (string, string) {
	var b strings.Builder
	prev := ""
	start, end := 0, 0
	flush := func() {
		if prev == "" {
			return
		}
		raw := s[start:end]
		if (lineCount(raw)-1)*len(prev) <= 2*lineCount(raw)+2 {
			b.WriteString(raw)
			return
		}
		_, eol := splitEnding(raw[:strings.IndexByte(raw, '\n')+1])
		b.WriteString(prev + eol)
		for line := range strings.SplitAfterSeq(raw, "\n") {
			if line != "" {
				b.WriteString("  " + line[len(prev):])
			}
		}
	}
	for line := range strings.SplitAfterSeq(s, "\n") {
		if line == "" {
			break
		}
		body, _ := splitEnding(line)
		check := body
		if len(body) > 2 && body[1] == ':' && (body[2] == '/' || body[2] == '\\') {
			check = body[2:]
		}
		if body == "" || strings.TrimSpace(body) != body || strings.ContainsAny(check, ":\t\r\x00<>|") {
			return s, ""
		}
		dir := body[:strings.LastIndexAny(body, "/\\")+1]
		if dir == "" || len(dir) == len(body) {
			flush()
			b.WriteString(line)
			prev = ""
		} else if dir != prev {
			flush()
			start, prev = end, dir
		}
		end += len(line)
	}
	flush()
	if b.Len() >= len(s) {
		return s, ""
	}
	return b.String(), "directory prefixes"
}
