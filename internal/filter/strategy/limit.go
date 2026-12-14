package strategy

import (
	"fmt"
	"unicode/utf8"
)

func init() {
	register("limit", NeverWorse(func(m Meta, blocks []string) string {
		if n := Total(blocks); n > m.LimitBytes {
			limit(blocks, n, m.LimitBytes)
			return "head + tail"
		}
		return ""
	}))
}

func Total(in []string) (n int) {
	for _, s := range in {
		n += len(s)
	}
	return
}

func head(s string, n int) string {
	if n >= len(s) {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
func tail(s string, n int) string {
	if n >= len(s) {
		return s
	}
	start := len(s) - n
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

func Preview(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return head(s, n/2) + "\n…\n" + tail(s, n/2)
}

// Keep both ends of the whole result in their original positions, even
// when many tiny text blocks are interleaved with images or audio.
func limit(blocks []string, size, budget int) {
	marker := fmt.Sprintf("\n[… interpose · %d B before clipping …]\n", size)
	left := (budget - len(marker)) * 2 / 3
	right := size - (budget - len(marker) - left)
	offset := 0
	marked := false
	for i, s := range blocks {
		end := offset + len(s)
		if end > left && offset < right {
			out := head(s, max(0, left-offset))
			if !marked {
				out += marker
				marked = true
			}
			blocks[i] = out + tail(s, max(0, end-right))
		}
		offset = end
	}
}
