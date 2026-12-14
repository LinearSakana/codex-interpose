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
	jsonl := "TEST-08\n{\"name\":\"exec_command\",\"description\":\"shell\"}\n{\"name\":\"write_stdin\",\"description\":\"read next chunk\"}"
	if out, _ := catalog(Meta{Source: `text("TEST-08\n" + ALL_TOOLS.map(t => JSON.stringify(t)).join("\n"))`}, jsonl); !strings.HasPrefix(out, "TEST-08\n") || !strings.HasSuffix(out, "exec_command\nwrite_stdin") {
		t.Fatal(out)
	}
}
