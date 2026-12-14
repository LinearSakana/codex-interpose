package strategy

import (
	"strings"
	"testing"
)

func TestTruncate(t *testing.T) {
	in := strings.Repeat("x\n", 150) + strings.Repeat("internal\n", 166) + "pub async fn signal() {\nend"
	got, _ := truncate(Meta{}, in)
	if !strings.HasSuffix(got, "[166 lines elided]\npub async fn signal() {\n[1 lines elided]\n") {
		t.Error(got)
	}
	raw := "[\"" + strings.Repeat("长", 1000) + "\"]"
	if got, _ := truncate(Meta{}, raw); got != raw {
		t.Error("clipped JSON")
	}
}
