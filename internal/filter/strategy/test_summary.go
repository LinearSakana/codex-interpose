package strategy

import (
	"fmt"
	"regexp"
	"strings"
)

func init() { registerCached("test_summary", plain(testSummary)) }

var testSuccess = regexp.MustCompile(`^(?:test \S+(?: \(.*\))? \.\.\. ok|--- PASS: \S+ \([0-9.]+s\)|\S+::\S+ PASSED(?: +\[ *\d+%\])?)$`)
var goPackageOK = regexp.MustCompile(`^ok\s+\S+\s+(?:[0-9.]+s|\(cached\))$`)
var goCase = regexp.MustCompile(`^=== RUN +\S+$`)

func testSummary(_ Meta, s string) (string, string) {
	lines := strings.SplitAfter(s, "\n")
	var out strings.Builder
	// Only summarize consecutive runs. Preserve runner totals as
	// authoritative, including any failures hidden by a shell pipeline.
	kind := ""
	start, count := 0, 0
	flush := func(end int) {
		if count >= 3 {
			fmt.Fprintf(&out, "[%d %s passed]\n", count, kind)
		} else {
			for _, l := range lines[start:end] {
				out.WriteString(l)
			}
		}
		count = 0
		start = end
	}
	for i := 0; i < len(lines); i++ {
		line, _ := splitEnding(lines[i])
		next := ""
		pair := false
		switch {
		case goPackageOK.MatchString(line):
			next = "packages"
		case testSuccess.MatchString(line):
			next = "tests"
		case goCase.MatchString(line) && i+1 < len(lines):
			pass, _ := splitEnding(lines[i+1])
			name := strings.TrimSpace(strings.TrimPrefix(line, "=== RUN"))
			if strings.HasPrefix(pass, "--- PASS: "+name+" (") && testSuccess.MatchString(pass) {
				next = "tests"
				pair = true
			}
		}
		if next != kind {
			flush(i)
			kind = next
		}
		if next != "" {
			count++
		}
		if pair {
			i++
		}
	}
	flush(len(lines))
	if out.Len() >= len(s) {
		return s, ""
	}
	return out.String(), "passing test runs"
}
