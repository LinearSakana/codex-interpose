package strategy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

func init() { register("toon", NeverWorse(each(toon))) }

var tableKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z_0-9]*$`)

// Keep the first record's column order. Quoted scalars distinguish
// commas, whitespace, "null" and numeric strings without guessing types.
func toon(m Meta, s string) (string, string) {
	raw := strings.TrimSpace(s)
	if !strings.HasPrefix(raw, "[") || !json.Valid([]byte(raw)) {
		return s, ""
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.Token()
	var keys []string
	var rows strings.Builder
	n := 0
	for d.More() {
		if tok, _ := d.Token(); tok != json.Delim('{') {
			return s, ""
		}
		fields := map[string]string{}
		for d.More() {
			k, _ := d.Token()
			key, ok := k.(string)
			if !ok || !tableKey.MatchString(key) || fields[key] != "" {
				return s, ""
			}
			var v json.RawMessage
			if d.Decode(&v) != nil || v[0] == '{' || v[0] == '[' {
				return s, ""
			}
			fields[key] = string(v)
			if n == 0 {
				keys = append(keys, key)
			}
		}
		d.Token()
		if len(keys) == 0 || len(fields) != len(keys) {
			return s, ""
		}
		rows.WriteString("\n  ")
		for i, key := range keys {
			v, ok := fields[key]
			if !ok {
				return s, ""
			}
			if i > 0 {
				rows.WriteByte(',')
			}
			rows.WriteString(v)
		}
		n++
	}
	if n < 2 {
		return s, ""
	}
	table := fmt.Sprintf("[%d]{%s}:%s", n, strings.Join(keys, ","), rows.String())
	compact, _ := minifyJSON(m, s)
	if len(table) >= len(compact) {
		return s, ""
	}
	return table, "flat JSON table"
}
