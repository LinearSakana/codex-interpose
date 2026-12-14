package strategy

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

func init() {
	register("shared", plain(func(m Meta, s string) (string, string) { return shared(s, m.SharedChars) }))
}

var hashLabel = regexp.MustCompile(`\b[0-9A-Fa-f]{10}…[0-9A-Fa-f]{4}\b`)

// A block must occur verbatim in both preceding and both following lines.
// Search the original neighbours, never previously compacted lines. The
// offsets need not align and the gaps between blocks can be different.
func shared(s string, minimum int) (string, string) {
	if len(s) > 2<<20 {
		return s, "over 2 MiB"
	}
	if strings.Count(s, "\n") < 4 {
		return s, ""
	}
	lines := strings.Split(s, "\n")
	// Keep hashes verbatim in the affected windows. A checksum elsewhere
	// in a long report need not disable folding of unrelated path lists.
	protected := make([]bool, len(lines))
	for i, line := range lines {
		protected[i] = len(line) < minimum || len(line) > 4096 || hexRun.MatchString(line) ||
			(strings.Contains(line, "…") && hashLabel.MatchString(line))
	}
	out := append([]string(nil), lines...)
	hits := 0
	for i := 2; i+2 < len(lines); i++ {
		line := lines[i]
		near := [4]string{lines[i-2], lines[i-1], lines[i+1], lines[i+2]}
		possible := true
		for _, skip := range protected[i-2 : i+3] {
			if skip {
				possible = false
				break
			}
		}
		if !possible {
			continue
		}
		// Byte offsets at rune boundaries allow fast UTF-8 substring searches.
		offsets := make([]int, 0, len(line)+1)
		for pos := range line {
			offsets = append(offsets, pos)
		}
		offsets = append(offsets, len(line))
		common := func(v string) bool {
			for _, other := range near {
				if !strings.Contains(other, v) {
					return false
				}
			}
			return true
		}
		var b strings.Builder
		last := 0
		for a := 0; a+minimum < len(offsets); {
			start := offsets[a]
			if !common(line[start:offsets[a+minimum]]) {
				a++
				continue
			}
			// Prefix membership is monotone. Find the longest common block.
			end := a + minimum + sort.Search(len(offsets)-a-minimum-1, func(k int) bool {
				return !common(line[start:offsets[a+minimum+1+k]])
			})
			part := line[start:offsets[end]]
			if utf8.RuneCountInString(strings.TrimSpace(part)) >= minimum {
				b.WriteString(line[last:offsets[a+4]])
				b.WriteString("...")
				suffix := line[offsets[end-3]:offsets[end]]
				// Retain a partial filename, e.g. the common "0" in
				// objects\04, objects\07 and objects\0e.
				if sep := strings.LastIndexAny(suffix, "/\\"); sep >= 0 {
					suffix = suffix[sep:]
				}
				b.WriteString(suffix)
				last = offsets[end]
				hits++
			}
			a = end
		}
		if last != 0 {
			b.WriteString(line[last:])
			out[i] = b.String()
		}
	}
	if hits == 0 {
		return s, ""
	}
	return strings.Join(out, "\n"), fmt.Sprintf("折叠 %d 个共享片段", hits)
}
