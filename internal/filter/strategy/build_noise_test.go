package strategy

import (
	"strings"
	"testing"
)

func TestBuildNoise(t *testing.T) {
	raw := "   Compiling foo v1.0.0\n" + strings.Repeat("    Checking bar v2.0.0\n", 40) + "go: downloading module v1.2\nwarning: deprecated\nFinished\n"
	got, _ := buildNoise(Meta{}, raw)
	if got != "   Compiling foo v1.0.0\n[40 build steps elided]\ngo: downloading module v1.2\nwarning: deprecated\nFinished\n" {
		t.Error(got)
	}
	raw = strings.Repeat("make[1]: Entering directory 'failed'\n", 12)
	if got, _ := buildNoise(Meta{}, raw); got != raw {
		t.Error(got)
	}
}
