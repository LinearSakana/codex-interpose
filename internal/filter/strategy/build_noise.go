package strategy

import (
	"fmt"
	"regexp"
	"strings"
)

func init() { registerCached("build_noise", plain(buildNoise)) }

var buildStep = regexp.MustCompile(`^\s*(?:(?:Compiling|Checking|Downloading|Downloaded) [\w.-]+ v\d\S*(?: \([^)]*\))?|go: downloading \S+ v\S+|make\[\d+\]: (?:Entering|Leaving) directory .+|\[ *\d+%\] Building (?:CXX|C) object \S+|Restored .+\.\w+proj \(in [0-9.]+ \w+\)\.|\[INFO\] (?:Downloading|Downloaded) from [^ ]+ https?://\S+(?: \(.*\))?)$`)
var diagnostic = regexp.MustCompile(`(?i)\b(?:warn(?:ing)?|error|fail(?:ed|ure)?|fatal|panic|critical|exception|denied|timeout)\b`)

func buildNoise(_ Meta, s string) (string, string) {
	var b strings.Builder
	var first, last string
	count := 0
	flush := func() {
		if count > 0 {
			b.WriteString(first)
		}
		if count > 2 {
			fmt.Fprintf(&b, "[%d build steps elided]\n", count-2)
		}
		if count > 1 {
			b.WriteString(last)
		}
		count = 0
	}
	for line := range strings.SplitAfterSeq(s, "\n") {
		text, _ := splitEnding(line)
		if !buildStep.MatchString(text) || diagnostic.MatchString(text) {
			flush()
			b.WriteString(line)
			continue
		}
		if count == 0 {
			first = line
		}
		last = line
		count++
	}
	flush()
	if b.Len() >= len(s) {
		return s, ""
	}
	return b.String(), "build progress"
}
