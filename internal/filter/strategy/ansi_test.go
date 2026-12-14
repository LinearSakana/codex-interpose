package strategy

import "testing"

func TestANSI(t *testing.T) {
	if got, _ := stripANSI(Meta{}, "\x1b[32mOK\x1b[0m\n"); got != "OK\n" {
		t.Fatal(got)
	}
}
