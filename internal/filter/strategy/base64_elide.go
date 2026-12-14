package strategy

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
)

func init() { registerCached("base64_elide", each(elideBase64)) }

const base64MinBytes = 256

var (
	blobRun       = regexp.MustCompile(`[A-Za-z0-9+/_%-]{60,}[=A-Za-z0-9+/_%-]*`)
	multiBlobLine = regexp.MustCompile(`^[A-Za-z0-9+/_-]{1,}={0,2}$`)
)

func decodeBase64Payload(clean string) ([]byte, bool) {
	if len(clean) < base64MinBytes || len(clean)%4 == 1 {
		return nil, false
	}
	var upper, lower, digit, nonHex, hasStd, hasURL, hasPad bool
	for _, c := range clean {
		switch {
		case c >= 'A' && c <= 'Z':
			upper = true
			if c > 'F' {
				nonHex = true
			}
		case c >= 'a' && c <= 'z':
			lower = true
			if c > 'f' {
				nonHex = true
			}
		case c >= '0' && c <= '9':
			digit = true
		case c == '+' || c == '/':
			hasStd = true
			nonHex = true
		case c == '-' || c == '_':
			hasURL = true
			nonHex = true
		case c == '=':
			hasPad = true
		default:
			return nil, false
		}
	}
	if !upper || !lower || !digit || !nonHex || (hasStd && hasURL) {
		return nil, false
	}
	var enc *base64.Encoding
	switch {
	case hasURL && hasPad:
		enc = base64.URLEncoding.Strict()
	case hasURL:
		enc = base64.RawURLEncoding.Strict()
	case hasPad:
		enc = base64.StdEncoding.Strict()
	default:
		enc = base64.RawStdEncoding.Strict()
	}
	decoded, err := enc.DecodeString(clean)
	if err != nil {
		return nil, false
	}
	return decoded, true
}

// consumeWrappedBase64 checks whether a wrapped multiline Base64 block
// (e.g. PEM / MIME, fixed line width 60..128 divisible by 4) starts at i.
func consumeWrappedBase64(s string, i int) (end int, clean string, ok bool) {
	if i > 0 && s[i-1] != '\n' {
		return 0, "", false
	}
	rest := s[i:]
	first, _, hasNL := strings.Cut(rest, "\n")
	if !hasNL {
		return 0, "", false
	}
	firstBody := strings.TrimSuffix(first, "\r")
	width := len(firstBody)
	if width < 60 || width > 128 || width%4 != 0 || !multiBlobLine.MatchString(firstBody) || strings.Contains(firstBody, "=") {
		return 0, "", false
	}
	var joined strings.Builder
	joined.WriteString(firstBody)
	pos := i + len(first) + 1
	lines := 1
	end = i + len(firstBody)
	for pos < len(s) {
		line, _, nl := strings.Cut(s[pos:], "\n")
		body := strings.TrimSuffix(line, "\r")
		if body == "" || len(body) > width || !multiBlobLine.MatchString(body) {
			break
		}
		// An unpadded short line can be an independent status (FAIL,
		// DONE, ...). Only include it before an explicit PEM terminator.
		if len(body) < width && !strings.HasSuffix(body, "=") &&
			(!nl || !strings.HasPrefix(s[pos+len(line)+1:], "-----END ")) {
			break
		}
		joined.WriteString(body)
		lines++
		end = pos + len(body)
		if len(body) < width || strings.Contains(body, "=") {
			break
		}
		if !nl {
			break
		}
		pos += len(line) + 1
	}
	if lines < 2 || joined.Len() < base64MinBytes {
		return 0, "", false
	}
	return end, joined.String(), true
}

func elideBase64(m Meta, s string) (string, string) {
	if len(s) < base64MinBytes {
		return s, ""
	}
	kind := m.classify(s)
	if kind == "source code" {
		return s, kind
	}
	trimmed := strings.TrimSpace(s)
	if kind == "fenced code or diff" && (strings.HasPrefix(trimmed, "diff --git ") || strings.HasPrefix(trimmed, "@@ ") || strings.HasPrefix(trimmed, "--- ")) {
		return s, kind
	}
	structured := kind == "structured JSON" || kind == "labelled JSON" || kind == "JSON lines"
	var b strings.Builder
	last, scanned := 0, 0
	for _, span := range blobRun.FindAllStringIndex(s, -1) {
		i, j := span[0], span[1]
		if i < last {
			continue
		}
		if !structured && i >= scanned {
			if end, clean, ok := consumeWrappedBase64(s, i); ok {
				// Do not retry every suffix of an invalid fixed-width run.
				// Only last advances the output cursor on successful decode.
				scanned = end
				if decoded, ok := decodeBase64Payload(clean); ok {
					b.WriteString(s[last:i])
					fmt.Fprintf(&b, "[base64 · %d B]", len(decoded))
					last = end
					continue
				}
			}
		}
		if j-i < base64MinBytes {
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
		decoded, ok := decodeBase64Payload(s[i:j])
		if !ok {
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
