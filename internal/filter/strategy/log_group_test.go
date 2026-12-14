package strategy

import (
	"fmt"
	"strings"
	"testing"
)

func TestLogGroup(t *testing.T) {
	raw := ""
	for i := range 15 {
		raw += fmt.Sprintf("2026-01-01T01:02:%02d.002Z [WARN] retry 1000\n", i)
	}
	raw += "2026-01-01T01:02:16Z [WARN] retry 1001\n  at fn\n"
	got, _ := logGroup(Meta{}, raw)
	if !strings.Contains(got, "13 more") || !strings.Contains(got, "14.002Z") || !strings.HasSuffix(got, "retry 1001\n  at fn\n") {
		t.Error(got)
	}
}
