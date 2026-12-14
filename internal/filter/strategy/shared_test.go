package strategy

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestShared(t *testing.T) {
	var lines []string
	for i, id := range []string{"04", "04", "07", "07", "0e", "0e"} {
		lines = append(lines, fmt.Sprintf(`[STDOUT] D:\OtherGitRepos\codex-interpose\.git\objects\%s\%s`, id, []string{"", "abc"}[i%2]))
	}
	raw := strings.Join(lines, "\r\n") + "\r\n"
	got, note := shared(raw, 18)
	if note == "" || !strings.Contains(got, `[STD...\07\abc`) || strings.Count(got, "...") != 2 || strings.Count(got, "\r\n") != 6 {
		t.Fatal(got)
	}
	for _, i := range []int{0, 1, 4, 5} {
		if strings.Split(got, "\r\n")[i] != lines[i] {
			t.Fatal(i)
		}
	}
	for i := range lines {
		lines[i] = fmt.Sprintf("%d%s目录0123456789abcdefghij/ %d 文件0123456789abcdefghij/ %d", i, strings.Repeat("X", i), i, i)
	}
	got, _ = shared(strings.Join(lines, "\n"), 18)
	if !utf8.ValidString(got) || strings.Count(got, "...") != 4 || !strings.Contains(got, " 2 ") {
		t.Fatal(got)
	}
	s := strings.Join(lines[:4], "\n")
	if out, _ := shared(s, 18); out != s {
		t.Fatal(out)
	}
}
