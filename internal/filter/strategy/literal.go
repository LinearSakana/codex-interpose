package strategy

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Only presentation filters use this guard. A byte budget can still shorten
// a long file read with an explicit marker and a reference to the original.
var sourceHeader = regexp.MustCompile(`(?i)^(?:package\s+[\w.]+;?\s*$|#![^\n]+|<!doctype\s+html|<\?xml|<\?php|syntax\s*=\s*"proto[23]")`)

const codePattern = `(?:func|def|class|import|export|from|const|let|var|type|function|return)\s+[^\r\n]+|#include[ \t]+[<"][^\r\n]+`

var codeKeyword = regexp.MustCompile(`(?m)^[ \t]*(?:` + codePattern + `)`)
var sourceLine = regexp.MustCompile(`(?m)^[ \t]*(?:` + codePattern + `|[}\]];?[ \t]*\r?$)`)

func literalKind(s string) string {
	text := strings.TrimSpace(s)
	if text == "" {
		return ""
	}
	if (text[0] == '{' || text[0] == '[') && json.Valid([]byte(text)) {
		return "structured JSON"
	}
	if strings.Contains(text, "```") || strings.HasPrefix(text, "diff --git ") || strings.HasPrefix(text, "@@ ") || (strings.HasPrefix(text, "--- ") && strings.Contains(text, "\n+++ ")) {
		return "fenced code or diff"
	}
	line, rest, _ := strings.Cut(text, "\n")
	if rest != "" {
		rest = strings.TrimSpace(rest)
		if (strings.HasPrefix(rest, "{") || strings.HasPrefix(rest, "[")) && json.Valid([]byte(rest)) {
			return "labelled JSON"
		}
		if (line[0] == '{' || line[0] == '[') && json.Valid([]byte(line)) {
			return "JSON lines"
		}
	}
	if sourceHeader.MatchString(strings.TrimSpace(line)) {
		return "source code"
	}
	// Fragments can begin in the middle of a file. Require several code
	// lines so an isolated warning or a shell prompt doesn't disable filters.
	if strings.Count(text, "\n") >= 3 && len(sourceLine.FindAllStringIndex(head(text, 8192), 4)) == 4 {
		return "source code"
	}
	return ""
}
