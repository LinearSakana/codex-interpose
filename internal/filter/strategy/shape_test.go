package strategy

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestShape(t *testing.T) {
	raw := `[{"data":[` + strings.Repeat("0,", 700) + `1],"n":1234567890123456789012345}]`
	got, _ := shape(Meta{}, raw)
	if !strings.Contains(got, "701 items") || !strings.Contains(got, "1234567890123456789012345") {
		t.Error(got)
	}
	got, _ = shape(Meta{}, strings.Repeat("猫", 800)+"尾")
	if !utf8.ValidString(got) || !strings.Contains(got, "201 chars") || !strings.HasSuffix(got, "尾") {
		t.Error(got)
	}
	var numbered strings.Builder
	for i := 1; i <= 80; i++ {
		fmt.Fprintf(&numbered, "%d|long sample line\n", i)
	}
	if got, _ := shape(Meta{}, numbered.String()); !strings.Contains(got, "[lines 21–72 elided]") {
		t.Error(got)
	}
	section := strings.Repeat("    detail row\n", 60)
	got, _ = shape(Meta{}, "one\n"+section+"two\n"+section+"end")
	if !strings.Contains(got, "two") || strings.Count(got, "[60 lines elided]") != 2 {
		t.Error(got)
	}
}
