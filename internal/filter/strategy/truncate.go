package strategy

import (
	"fmt"
	"regexp"
	"strings"
)

func init() { registerCached("truncate", each(truncate)) }

var declaration = regexp.MustCompile(`^\s*(?:(?:pub|public|private|protected|static|abstract|async|export|default)\s+)*(?:package|import|from|use|require|#include|fn|def|function|func|class|struct|enum|trait|interface|type|const)\b`)

func truncate(_ Meta, s string) (string, string) {
	if kind := literalKind(s); kind != "" && kind != "source code" {
		return s, kind
	}
	n := lineCount(s)
	var b strings.Builder
	omitted, kept := 0, 0
	flush := func() {
		if omitted > 0 {
			fmt.Fprintf(&b, "[%d lines elided]\n", omitted)
			omitted = 0
		}
	}
	for line := range strings.SplitAfterSeq(s, "\n") {
		if line == "" {
			break
		}
		if n > 300 && kept >= 150 && (kept >= 299 || !declaration.MatchString(line)) {
			omitted++
			continue
		}
		flush()
		b.WriteString(clippedLine(line, 500))
		kept++
	}
	flush()
	if b.Len() >= len(s) {
		return s, ""
	}
	return b.String(), "head and declarations"
}
