package strategy

import (
	"strings"
	"testing"
)

func TestHashes(t *testing.T) {
	a := strings.Repeat("abc123ef", 8)
	b := a[:20] + "d" + a[21:]
	got, _ := hashes(a + "\n" + a)
	if got != a+"\nabc123efab…23ef" {
		t.Fatal(got)
	}
	for _, v := range []string{a, "uuid 67ea39d8-56ae-4b20-81c1-660775ae143c", strings.Repeat("2", 32) + " " + strings.Repeat("2", 32), a + " " + a + " " + b, "id_" + a + " id_" + a} {
		if out, _ := hashes(v); out != v {
			t.Fatal(out)
		}
	}
}
