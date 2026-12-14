package strategy

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

func init() { registerCached("strip_line_numbers", each(stripLineNumbers)) }

var linePrefix = regexp.MustCompile(`^ *([0-9]{1,8})([\t→|])`)

type numberedLine struct {
	raw, body, ending string
	number            int
}

// A uniform, gap-free read can be addressed by its starting line.
// Colons and periods occur in matches and ordered lists, respectively.
func numberedLines(s string) []numberedLine {
	var lines []numberedLine
	sep := ""
	for raw := range strings.SplitAfterSeq(s, "\n") {
		if raw == "" {
			break
		}
		m := linePrefix.FindStringSubmatch(raw)
		if m == nil {
			return nil
		}
		n, _ := strconv.Atoi(m[1])
		if n == 0 || len(lines) > 0 && (m[2] != sep || n != lines[len(lines)-1].number+1) {
			return nil
		}
		sep = m[2]
		body, eol := splitEnding(raw[len(m[0]):])
		lines = append(lines, numberedLine{raw, body, eol, n})
	}
	if len(lines) < 5 {
		return nil
	}
	return lines
}

func stripLineNumbers(_ Meta, s string) (string, string) {
	lines := numberedLines(s)
	if lines == nil {
		return s, ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[lines %d–%d]\n", lines[0].number, lines[len(lines)-1].number)
	for _, line := range lines {
		b.WriteString(line.body)
		b.WriteString(line.ending)
	}
	if b.Len() >= len(s) {
		return s, ""
	}
	return b.String(), "contiguous file lines"
}
