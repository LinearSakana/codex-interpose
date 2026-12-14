package strategy

import (
	"fmt"
	"regexp"
)

// User-defined RE2 substitutions support capture groups. Bound expansion
// before applying another match to avoid multiplying large responses.
func Substitute(re *regexp.Regexp, replacement string) Func {
	return NeverWorse(each(func(_ Meta, s string) (string, string) {
		indexes := re.FindAllStringSubmatchIndex(s, 4097)
		if len(indexes) > 4096 {
			return s, "over 4096 matches"
		}
		if len(indexes) == 0 {
			return s, ""
		}
		var b []byte
		last := 0
		for _, idx := range indexes {
			b = append(b, s[last:idx[0]]...)
			b = re.ExpandString(b, replacement, s, idx)
			if len(b) > 2*len(s)+4096 {
				return s, "expansion limit"
			}
			last = idx[1]
		}
		return string(append(b, s[last:]...)), fmt.Sprintf("%d matches", len(indexes))
	}))
}
