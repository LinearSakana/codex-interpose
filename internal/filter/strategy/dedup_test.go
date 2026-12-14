package strategy

import (
	"strings"
	"testing"
)

func TestDedup(t *testing.T) {
	for in, want := range map[string]string{
		"retry_error_line\nretry_error_line":      "retry_error_line [x2]",
		"retry\nretry\nretry":                     "retry [x3]",
		"  retry\r\n  retry\r\n  retry\r\nok\r\n": "  retry [x3]\r\nok\r\n",
		strings.Repeat("中文\n", 10):                "中文 [x10]\n",
	} {
		got, _ := dedup(Meta{}, in)
		if got != want {
			t.Errorf("%q => %q", in, got)
		}
	}
	for _, in := range []string{"a\na\na", "one\none\nother\none", "\n\n\n\n", " a\n a\na\n", "diff --git a/x b/x\n" + strings.Repeat("same\n", 6), strings.Repeat("{\"x\":1}\n", 6)} {
		b := []string{in}
		Builtins()["dedup"](Meta{}, b)
		if b[0] != in {
			t.Errorf("changed %q", in)
		}
	}
}
