package strategy

import (
	"strings"
	"testing"
)

func TestCatalog(t *testing.T) {
	raw := `[{"name":"exec_command","description":"shell"},{"name":"write_stdin","description":"read next chunk"}]`
	if out, _ := catalog(Meta{}, raw); out != raw {
		t.Fatal("matched arbitrary JSON")
	}
	if out, _ := catalog(Meta{Source: "text(ALL_TOOLS)"}, raw); !strings.HasSuffix(out, "exec_command\nwrite_stdin") {
		t.Fatal(out)
	}
}
