package strategy

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRepeat(t *testing.T) {
	// Whole-line periodic repetition at the 1024 B threshold.
	line := strings.Repeat("abcd", 256)
	got, note := compactRepeat(Meta{}, line)
	if note == "" || got != `[interpose · "abcd" × 256 · 1024 B]` {
		t.Fatalf("whole line: got=%q note=%q", got, note)
	}

	// Below 1024 B stays untouched.
	short := strings.Repeat("abcd", 255)
	if got, _ := compactRepeat(Meta{}, short); got != short {
		t.Fatalf("short line altered: %q", got)
	}

	// Inline periodic run with prefix, partial trailing period, and suffix.
	inline := "payload: " + strings.Repeat("01234567", 150) + "012 tail\r\n"
	got, _ = compactRepeat(Meta{}, inline)
	want := "payload: [interpose · \"01234567\" × 150 · 1200 B]012 tail\r\n"
	if got != want {
		t.Fatalf("inline: got=%q want=%q", got, want)
	}

	// Multiple periodic runs on the same line.
	multi := "A=" + strings.Repeat("x", 1024) + ";B=" + strings.Repeat("yz", 600) + ";end"
	got, _ = compactRepeat(Meta{}, multi)
	wantMulti := `A=[interpose · "x" × 1024 · 1024 B];B=[interpose · "yz" × 600 · 1200 B];end`
	if got != wantMulti {
		t.Fatalf("multi: got=%q want=%q", got, wantMulti)
	}

	// Period up to 256 B is supported; > 256 B is skipped.
	unit256 := strings.Repeat("a", 255) + "Z"
	got, _ = compactRepeat(Meta{}, strings.Repeat(unit256, 5))
	if !strings.Contains(got, "× 5 · 1280 B]") {
		t.Fatalf("256B period missed: %q", got)
	}
	unit257 := strings.Repeat("a", 256) + "Z"
	over := strings.Repeat(unit257, 5)
	if got, _ := compactRepeat(Meta{}, over); got != over {
		t.Fatalf("257B period should not match: %q", got)
	}

	// Multi-byte UTF-8 periodic run preserves valid UTF-8 boundaries.
	zh := "前缀:" + strings.Repeat("测试", 200) + ":后缀"
	got, _ = compactRepeat(Meta{}, zh)
	if !utf8.ValidString(got) || got != `前缀:[interpose · "测试" × 200 · 1200 B]:后缀` {
		t.Fatalf("utf8: got=%q", got)
	}

	// Malformed data URI stays untouched.
	badURI := "data:image/png;base64," + strings.Repeat("A", 2000) + "=invalid"
	if got, _ := compactRepeat(Meta{}, badURI); got != badURI {
		t.Fatalf("malformed data URI altered: %q", got)
	}
}
