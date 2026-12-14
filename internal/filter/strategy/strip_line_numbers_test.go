package strategy

import (
	"strings"
	"testing"
)

func TestStripNumbers(t *testing.T) {
	for _, sep := range []string{"→", "|", "\t"} {
		raw := strings.ReplaceAll("    8|  a\r\n    9|\r\n   10|b\r\n   11|c\r\n   12|d", "|", sep)
		if got, _ := stripLineNumbers(Meta{}, raw); got != "[lines 8–12]\n  a\r\n\r\nb\r\nc\r\nd" {
			t.Error(got)
		}
	}
	for _, raw := range []string{"1:a\n2:b\n3:c\n4:d\n5:e", "1|a\n2|b\n3|c\n4|d\n6|e", "1|a\n2|b\n3|c\n4|d\n5→e"} {
		if numberedLines(raw) != nil {
			t.Error(raw)
		}
	}
}
