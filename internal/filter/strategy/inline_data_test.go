package strategy

import (
	"strings"
	"testing"
)

func TestInlineData(t *testing.T) {
	uri := "data:image/png;base64," + strings.Repeat("A", 2000)
	if out, _ := inlineData(Meta{}, "start "+uri+" end"); !strings.HasPrefix(out, "start [data:image/png") || !strings.HasSuffix(out, "] end") {
		t.Fatal(out)
	}
	if out, _ := inlineData(Meta{}, uri[0:150]); out != uri[:150] {
		t.Fatal(out)
	}
}
