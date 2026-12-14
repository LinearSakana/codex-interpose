package strategy

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBase64Elide(t *testing.T) {
	blob := strings.Repeat("Az09", 256)
	obj := `{"data":"` + blob + `","` + blob + `":0}`
	if got, _ := elideBase64(Meta{Source: "// interpose:json"}, obj); !json.Valid([]byte(got)) || strings.Count(got, blob) != 1 || !strings.Contains(got, "768 B") {
		t.Error(got)
	}
	if got, _ := elideBase64(Meta{}, "value="+blob+"\n"); got != "value=[base64 · 768 B]\n" {
		t.Error(got)
	}
	for _, in := range []string{obj, "package main\n" + blob, blob + "=bad", blob[:1020], strings.Repeat("Ab09", 300), strings.Repeat("1234", 300), blob + "-xxx"} {
		if got, _ := elideBase64(Meta{}, in); got != in {
			t.Errorf("changed %.12s", in)
		}
	}
}
