package strategy

import (
	"fmt"
	"regexp"
)

func init() { register("hash", plain(func(_ Meta, s string) (string, string) { return hashes(s) })) }

var hexRun = regexp.MustCompile(`\b[0-9a-fA-F]{32,128}\b`)
var hexLetter = regexp.MustCompile(`[a-fA-F]`)

func hashes(s string) (string, string) {
	if len(s) < 32 || len(s) > 2<<20 {
		return s, ""
	}
	// A label that would refer to two distinct hashes stays unabbreviated.
	labels := make(map[string]string)
	seen := make(map[string]bool)
	label := func(v string) string { return v[:10] + "…" + v[len(v)-4:] }
	for _, v := range hexRun.FindAllString(s, -1) {
		switch len(v) {
		case 32, 40, 64, 96, 128:
		default:
			continue
		}
		if !hexLetter.MatchString(v) {
			continue
		}
		k := label(v)
		if prev, ok := labels[k]; ok && prev != v {
			labels[k] = ""
		} else {
			labels[k] = v
		}
	}
	if len(labels) == 0 {
		return s, ""
	}
	hits := 0
	out := hexRun.ReplaceAllStringFunc(s, func(v string) string {
		k := label(v)
		if labels[k] != v {
			return v
		}
		if !seen[v] {
			seen[v] = true
			return v
		}
		hits++
		return k
	})
	if hits == 0 {
		return s, ""
	}
	return out, fmt.Sprintf("缩写 %d 个重复哈希", hits)
}
