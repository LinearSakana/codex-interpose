package strategy

import (
	"strings"
	"testing"
)

func TestDiffContext(t *testing.T) {
	raw := "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1,31 +1,31 @@ function\n" + strings.Repeat(" unchanged\n", 30) + "---like header\n+++like header\n"
	got, _ := diffContext(Meta{}, raw)
	if !strings.Contains(got, "26 context lines") || !strings.HasSuffix(got, "---like header\n+++like header\n") || !strings.Contains(got, "@@ function") {
		t.Error(got)
	}
	bad := strings.Replace(raw, "-1,31", "-1,32", 1)
	if got, _ := diffContext(Meta{}, bad); got != bad {
		t.Error("incomplete hunk")
	}
}
