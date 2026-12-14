package strategy

import (
	"strings"
	"testing"
)

func TestWebMarkdown(t *testing.T) {
	in := `<!DOCTYPE html><html><head><style>hidden</style></head><body><h1>标题</h1>
    <p>read <a href="/a">A &amp; B</a> now</p><script>hidden</script>
    <ul><li>first</li></ul><pre><code>  a &lt; b
    c</code></pre></body></html>`
	got, _ := webMarkdown(Meta{}, in)
	for _, part := range []string{"# 标题", "read [A & B](/a) now", "- first", "  a < b\n    c"} {
		if !strings.Contains(got, part) || strings.Contains(got, "hidden") {
			t.Error(got)
		}
	}
	for _, in := range []string{"text <p>hi</p>", "<a>one</a>", "<html><script>nothing</script></html>"} {
		if got, _ := webMarkdown(Meta{}, in); got != in {
			t.Error(got)
		}
	}
}
