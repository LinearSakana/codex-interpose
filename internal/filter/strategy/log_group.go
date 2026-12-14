package strategy

import (
	"fmt"
	"regexp"
	"strings"
)

func init() { registerCached("log_group", plain(logGroup)) }

var logStamp = regexp.MustCompile(`^\[?\d{4}[-/]\d\d[-/]\d\d[T ]\d\d:\d\d:\d\d(?:[.,]\d+)?(?:Z|[+-]\d\d:?\d\d)?\]?\s+`)
var logLevel = regexp.MustCompile(`(?i)^\[?(?:debug|trace|info|warn(?:ing)?|error|fatal|panic|critical|alert|emergency|severe|notice)\b`)

// Time is the only ignored field. Preserve IDs, status codes and paths,
// and never reorder interleaved messages or stack traces.
func logGroup(_ Meta, s string) (string, string) {
	var out strings.Builder
	var previous, first, last string
	count := 0
	flush := func() {
		if count > 0 {
			out.WriteString(first)
		}
		if count > 2 {
			fmt.Fprintf(&out, "[%d more identical events except time]\n", count-2)
		}
		if count > 1 {
			out.WriteString(last)
		}
		count = 0
	}
	for line := range strings.SplitAfterSeq(s, "\n") {
		text, _ := splitEnding(line)
		stamp := logStamp.FindString(text)
		body := text[len(stamp):]
		if stamp == "" || !logLevel.MatchString(body) {
			flush()
			out.WriteString(line)
			continue
		}
		if previous != body {
			flush()
		}
		if count == 0 {
			first = line
		}
		previous, last = body, line
		count++
	}
	flush()
	if out.Len() >= len(s) {
		return s, ""
	}
	return out.String(), "timestamped events"
}
