package strategy

import (
	"regexp"
	"strings"
)

func init() { register("ansi", plain(stripANSI)) }

var ansi = regexp.MustCompile("\x1b\\[[0-9:;]*m")

func stripANSI(_ Meta, s string) (string, string) {
	if !strings.Contains(s, "\x1b") {
		return s, ""
	}
	out := ansi.ReplaceAllString(s, "")
	if out != s && out != "" {
		return out, "SGR"
	}
	return s, ""
}
