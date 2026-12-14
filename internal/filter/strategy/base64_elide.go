package strategy

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
)

func init() { registerCached("base64_elide", each(elideBase64)) }

var blobRun = regexp.MustCompile(`[A-Za-z0-9+/_%-]{64,}[=A-Za-z0-9+/_%-]*`)
var dataMode = regexp.MustCompile(`(?m)^\s*//\s*interpose:json\s*$`)

func elideBase64(m Meta, s string) (string, string) {
	if len(s) < 1024 {
		return s, ""
	}
	kind := literalKind(s)
	structured := kind == "structured JSON" && dataMode.MatchString(m.Source)
	if kind != "" && !structured {
		return s, kind
	}
	var b strings.Builder
	last := 0
	for _, span := range blobRun.FindAllStringIndex(s, -1) {
		i, j := span[0], span[1]
		if j-i < 1024 || (j-i)%4 != 0 {
			continue
		}
		// Inside JSON restrict elision to complete string values (or
		// their data URI payload), never a number, fragment or key.
		if structured {
			if j == len(s) || s[j] != '"' || strings.HasPrefix(strings.TrimSpace(s[j+1:]), ":") {
				continue
			}
			if i == 0 || (s[i-1] != '"' && !strings.HasSuffix(s[max(0, i-8):i], ";base64,")) {
				continue
			}
		}
		raw := s[i:j]
		var upper, lower, digit, nonHex bool
		for _, c := range raw {
			upper = upper || c >= 'A' && c <= 'Z'
			lower = lower || c >= 'a' && c <= 'z'
			digit = digit || c >= '0' && c <= '9'
			nonHex = nonHex || c > 'f' || c > 'F' && c < 'a' || c == '+' || c == '/'
		}
		if !upper || !lower || !digit || !nonHex {
			continue
		}
		decoded, err := base64.StdEncoding.Strict().DecodeString(raw)
		if err != nil {
			continue
		}
		b.WriteString(s[last:i])
		fmt.Fprintf(&b, "[base64 · %d B]", len(decoded))
		last = j
	}
	if last == 0 {
		return s, ""
	}
	b.WriteString(s[last:])
	return b.String(), "base64 payloads"
}
