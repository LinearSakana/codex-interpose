package strategy

import "strings"

func init() { registerCached("progress", plain(progress)) }

// Keep CRLF endings byte-for-byte. A trailing redraw with no text does
// not invalidate the last visible frame.
func splitEnding(line string) (string, string) {
	body := strings.TrimSuffix(line, "\n")
	if len(body) < len(line) {
		body = strings.TrimSuffix(body, "\r")
	}
	return body, line[len(body):]
}

func progress(m Meta, s string) (string, string) {
	if !strings.Contains(s, "\r") || !(m.HasTool("exec_command") || m.HasTool("write_stdin")) {
		return s, ""
	}
	var b strings.Builder
	start, last := 0, 0
	for line := range strings.SplitAfterSeq(s, "\n") {
		body, eol := splitEnding(line)
		visible := strings.TrimRight(body, "\r")
		if i := strings.LastIndexByte(visible, '\r'); i >= 0 {
			b.WriteString(s[last:start])
			b.WriteString(visible[i+1:])
			b.WriteString(eol)
			last = start + len(line)
		}
		start += len(line)
	}
	if last == 0 {
		return s, ""
	}
	b.WriteString(s[last:])
	return b.String(), "terminal redraws"
}
