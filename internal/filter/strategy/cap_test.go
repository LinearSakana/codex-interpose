package strategy

import (
	"strings"
	"testing"
)

func TestTerminalWindow(t *testing.T) {
	raw := strings.Repeat("start\n", 50) + strings.Repeat("skip\n", 51) + strings.Repeat("end\n", 199) + "最后"
	got, _ := capTerminal(Meta{}, raw)
	if strings.Contains(got, "skip") || !strings.Contains(got, "[51 lines elided]") || !strings.HasSuffix(got, "最后") || lineCount(got) != 251 {
		t.Error(got)
	}
	if got := clippedLine(strings.Repeat("🍵", 2008)+"\r\n", 2000); got != strings.Repeat("🍵", 2000)+" [+8 chars]\r\n" {
		t.Error("character boundary")
	}
	raw = strings.Repeat("a\n", 300)
	if got, _ := capTerminal(Meta{}, raw); got != raw {
		t.Error("boundary")
	}
}
