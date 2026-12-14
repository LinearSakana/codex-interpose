package strategy

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBase64Elide(t *testing.T) {
	blob := strings.Repeat("Az09", 64) // 256 B -> 192 B decoded
	obj := `{"data":"` + blob + `","` + blob + `":0}`
	// Structured JSON works without // interpose:json while keeping keys intact.
	if got, _ := elideBase64(Meta{}, obj); !json.Valid([]byte(got)) || strings.Count(got, blob) != 1 || !strings.Contains(got, "192 B") {
		t.Error(got)
	}
	// Labelled JSON and JSON lines also work without declaration.
	labelled := "RESULT\n" + obj
	if got, _ := elideBase64(Meta{}, labelled); !strings.Contains(got, "[base64 · 192 B]") || strings.Count(got, blob) != 1 {
		t.Error(got)
	}
	if got, _ := elideBase64(Meta{}, "value="+blob+"\n"); got != "value=[base64 · 192 B]\n" {
		t.Error(got)
	}
	// URL-safe unpadded Base64.
	urlBlob := strings.Repeat("Az09-_", 44) // 264 chars
	if got, _ := elideBase64(Meta{}, "tok="+urlBlob); got != "tok=[base64 · 198 B]" {
		t.Error(got)
	}
	// Multiline PEM-style wrapped Base64 (64 chars per line).
	pem := "-----BEGIN CERT-----\n" +
		strings.Repeat("Az09", 16) + "\n" +
		strings.Repeat("Az09", 16) + "\n" +
		strings.Repeat("Az09", 16) + "\n" +
		strings.Repeat("Az09", 16) + "\n" +
		"Az09\n" +
		"-----END CERT-----\n"
	if got, _ := elideBase64(Meta{}, pem); got != "-----BEGIN CERT-----\n[base64 · 195 B]\n-----END CERT-----\n" {
		t.Errorf("pem got: %q", got)
	}
	// Single-line base64 must not swallow the following normal line.
	withNext := blob + "\ndone\n"
	if got, _ := elideBase64(Meta{}, withNext); got != "[base64 · 192 B]\ndone\n" {
		t.Errorf("swallowed next line: %q", got)
	}
	for _, in := range []string{
		"package main\n" + blob,
		"diff --git a/x b/x\n+" + blob,
		blob + "=bad",
		blob[:252],
		strings.Repeat("Ab09", 100),
		strings.Repeat("1234", 100),
		strings.Repeat("Az0+", 64) + "-_", // mixed std and url-safe
	} {
		if got, _ := elideBase64(Meta{}, in); got != in {
			t.Errorf("changed %.12s", in)
		}
	}
}
