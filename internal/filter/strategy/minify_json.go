package strategy

import (
	"bytes"
	"encoding/json"
	"strings"
)

func init() { register("minify_json", NeverWorse(each(minifyJSON))) }

// Compact only lexical whitespace. Decoding through a map would change
// key order, collapse duplicate keys and potentially round large numbers.
func minifyJSON(_ Meta, s string) (string, string) {
	t := strings.TrimSpace(s)
	if len(t) == 0 || (t[0] != '{' && t[0] != '[') {
		return s, ""
	}
	var buf bytes.Buffer
	if json.Compact(&buf, []byte(s)) != nil || buf.Len() >= len(s) {
		return s, ""
	}
	return buf.String(), "JSON whitespace"
}
