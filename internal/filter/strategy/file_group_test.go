package strategy

import "testing"

func TestFileGroup(t *testing.T) {
	raw := "README\nD:\\Some dir\\a.txt\r\nD:\\Some dir\\b.txt\r\nx\nsrc/internal/a\nsrc/internal/a"
	want := "README\nD:\\Some dir\\\r\n  a.txt\r\n  b.txt\r\nx\nsrc/internal/\n  a\n  a"
	if got, _ := groupFiles(Meta{}, raw); got != want {
		t.Error(got)
	}
	if got, _ := groupFiles(Meta{}, raw+":1:x"); got != raw+":1:x" {
		t.Error(got)
	}
}
