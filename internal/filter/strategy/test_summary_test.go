package strategy

import (
	"strings"
	"testing"
)

func TestTestSummary(t *testing.T) {
	raw := strings.Repeat("=== RUN   TestA\n--- PASS: TestA (0.01s)\n", 4) + "warning here\n" + strings.Repeat("ok\tproject/foo\t(cached)\n", 3) + "FAIL\n"
	got, _ := testSummary(Meta{}, raw)
	if got != "[4 tests passed]\nwarning here\n[3 packages passed]\nFAIL\n" {
		t.Error(got)
	}
	raw = strings.Repeat("test a ... ok\n", 5) + "test b ... ignored\n" + strings.Repeat("a.py::test_long PASSED [ 90%]\n", 3) + "1 failed"
	if got, _ := testSummary(Meta{}, raw); got != "[5 tests passed]\ntest b ... ignored\n[3 tests passed]\n1 failed" {
		t.Error(got)
	}
}
