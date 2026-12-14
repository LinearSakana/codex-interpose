package strategy

import (
	"strings"
	"testing"
)

func TestSlimMarkdown(t *testing.T) {
	refs := "# Project [![CI]][build] [![Photo]][page]\n[CI]: https://img.shields.io/job.svg\n[build]: /status\n[Photo]: /photo.png\n"
	if got, _ := slimMarkdown(Meta{}, refs); got != "# Project  [![Photo]][page]\n[build]: /status\n[Photo]: /photo.png\n" {
		t.Error(got)
	}
	badge := "![CI](https://img.shields.io/a.svg)"
	code := "~~~md\n" + badge + "\n<!--example-->\n~~~\n"
	raw := "[" + badge + "](https://ci)\n# Title\n<!--hidden\ncomment-->\n\n\n\n[ref]: /doc\n![pic](/a.png)\n" + code
	got, _ := slimMarkdown(Meta{}, raw)
	if strings.Count(got, badge) != 1 || strings.Contains(got, "hidden") || strings.Contains(got, "\n\n\n\n") || !strings.HasSuffix(got, "[ref]: /doc\n![pic](/a.png)\n"+code) {
		t.Error(got)
	}
	if got, _ := slimMarkdown(Meta{}, badge); got != badge {
		t.Error("blank result")
	}
}
