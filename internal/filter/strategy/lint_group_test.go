package strategy

import (
	"strings"
	"testing"
)

func TestLintGroup(t *testing.T) {
	raw := "D:\\a.ts(9,1): error TS2322: Type 'x' is not assignable\nb.ts(7,8): error TS2322: Type 'x' is not assignable\nnext\nf:1:1: F401 unused import\nf:2:3: F401 unused import\nf:3:4: F402 other"
	got, _ := lintGroup(Meta{}, raw)
	if strings.Count(got, "TS2322") != 1 || strings.Count(got, "F401") != 1 || !strings.Contains(got, "D:\\a.ts(9,1)") || !strings.Contains(got, "b.ts(7,8)") || !strings.Contains(got, "next\n") || !strings.HasSuffix(got, "F402 other") {
		t.Error(got)
	}
}
