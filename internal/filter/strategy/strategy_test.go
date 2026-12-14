package strategy

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestANSI(t *testing.T) {
	if got, _ := stripANSI(Meta{}, "\x1b[32mOK\x1b[0m\n"); got != "OK\n" {
		t.Fatal(got)
	}
	esc := "\x1b[2K\x1b[5C\\x1b[31m"
	if got, _ := stripANSI(Meta{}, esc); got != esc {
		t.Fatal(got)
	}
}

func TestCatalog(t *testing.T) {
	raw := `[{"name":"exec_command","description":"shell"},{"name":"write_stdin","description":"read next chunk"}]`
	if out, _ := catalog(Meta{}, raw); out != raw {
		t.Fatal("matched arbitrary JSON")
	}
	if out, _ := catalog(Meta{Source: "text(ALL_TOOLS.filter(fn))"}, raw); out != raw {
		t.Fatal("matched filtered catalog")
	}
	if out, _ := catalog(Meta{Source: "text(ALL_TOOLS)"}, raw); !strings.HasSuffix(out, "exec_command\nwrite_stdin") {
		t.Fatal(out)
	}
	jsonl := "TEST-08\n{\"name\":\"exec_command\",\"description\":\"shell\"}\n{\"name\":\"write_stdin\",\"description\":\"read next chunk\"}"
	if out, _ := catalog(Meta{Source: `text("TEST-08\n" + ALL_TOOLS.map(t => JSON.stringify(t)).join("\n"))`}, jsonl); !strings.HasPrefix(out, "TEST-08\n") || !strings.HasSuffix(out, "exec_command\nwrite_stdin") {
		t.Fatal(out)
	}
}

func TestEnvelope(t *testing.T) {
	shell := Meta{Tools: []string{"exec_command"}}
	for raw, want := range map[string]string{
		`{"exit_code":0,"output":"ok\n","wall_time_seconds":0.25}`:                                     "ok\n",
		`{"exit_code":0,"output":""}`:                                                                  "[exit_code=0, no output]",
		`{"session_id":123,"output":"","exit_code":null}`:                                              "[running session_id=123]",
		`[{"status":"fulfilled","value":{"content":[{"type":"text","text":"done"}],"isError":false}}]`: "[#1] done",
	} {
		if out, _ := envelope(shell, raw); out != want {
			t.Error(out)
		}
	}
	for _, raw := range []string{
		`{"exit_code":1,"output":"bad"}`,
		`{"exit_code":0,"output":"ok","warning":"extra"}`,
		`{"content":[{"type":"text","text":"failed"}],"isError":true}`,
		`[{"status":"rejected","reason":"no"}]`,
		`{"content":[{"type":"image","data":"a"}]}`,
		`{"content":[{"type":"text","text":"ok"}],"structuredContent":{}}`,
		`{"exit_code":0,"output":"abcdef`,
	} {
		if out, _ := envelope(shell, raw); out != raw {
			t.Error(out)
		}
	}
	if out, _ := envelope(Meta{}, `{"exit_code":0,"output":"data"}`); !strings.Contains(out, "exit_code") {
		t.Fatal(out)
	}
}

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

func TestInlineData(t *testing.T) {
	uri := "data:image/png;base64," + strings.Repeat("A", 2000)
	if out, _ := inlineData(Meta{}, "start "+uri+" end"); !strings.HasPrefix(out, "start [data:image/png") || !strings.HasSuffix(out, "] end") {
		t.Fatal(out)
	}
	if out, _ := inlineData(Meta{}, uri[:150]); out != uri[:150] {
		t.Fatal(out)
	}
}

func TestMojibake(t *testing.T) {
	for _, literal := range []string{"package strategy\n\nvar lostRun = regexp.MustCompile(\"\ufffd+\")", `你好 浣犲ソ '\u6d63\u72b2\u30bd'`} {
		blocks := []string{literal}
		if note := Builtins()["mojibake"](Meta{}, blocks); blocks[0] != literal || note == "" {
			t.Fatalf("literal changed: %s", blocks[0])
		}
	}
	for raw, want := range map[string]string{
		"锟斤拷锟斤拷": "[乱码×4]",
		"浣犲ソ涓栫晫": "你好世界", "涓\ue15f枃娴嬭瘯": "中文测试", "ä¸­æ–‡": "中文", "æµ\u008bè¯\u0095": "测试", "路径 \ufffd\ufffdֵ\ufffd㷨": "无法还原",
	} {
		got, note := mojibake(raw)
		if note == "" || !strings.Contains(got, want) || !strings.Contains(got, "[interpose") || strings.Contains(got, "\ufffd") {
			t.Errorf("%q -> %q", raw, got)
		}
	}
	for _, good := range []string{"正常中文测试，也可能出现涓涓细流。", "Café déjà vu", "UnicodeEncodeError: gbk"} {
		if got, _ := mojibake(good); got != good {
			t.Fatal(got)
		}
	}
}

func TestShared(t *testing.T) {
	var lines []string
	for i, id := range []string{"04", "04", "07", "07", "0e", "0e"} {
		lines = append(lines, fmt.Sprintf(`[STDOUT] D:\OtherGitRepos\codex-interpose\.git\objects\%s\%s`, id, []string{"", "abc"}[i%2]))
	}
	raw := strings.Join(lines, "\r\n") + "\r\n"
	got, note := shared(raw, 14)
	if note == "" || !strings.Contains(got, `[ ... \07\abc`) || strings.Count(got, " ... ") != 4 || strings.Count(got, "\r\n") != 6 {
		t.Fatal(got)
	}
	for _, i := range []int{0, 5} {
		if strings.Split(got, "\r\n")[i] != lines[i] {
			t.Fatal(i)
		}
	}
	for i := range lines {
		lines[i] = fmt.Sprintf("%d%s目录0123456789abcdefghij/ %d 文件0123456789abcdefghij/ %d", i, strings.Repeat("X", i), i, i)
	}
	got, _ = shared(strings.Join(lines, "\n"), 14)
	if !utf8.ValidString(got) || strings.Count(got, " ... ") != 8 || !strings.Contains(got, " 2 ") {
		t.Fatal(got)
	}
	// 3-line window folds the middle line; 2 lines stay untouched.
	s3 := strings.Join(lines[:3], "\n")
	if out, _ := shared(s3, 14); strings.Count(out, " ... ") != 2 {
		t.Fatal(out)
	}
	s2 := strings.Join(lines[:2], "\n")
	if out, _ := shared(s2, 14); out != s2 {
		t.Fatal(out)
	}
	// When prefix (6) + suffix (6) leave < 5 runes in the middle, do not fold.
	shortCommon := "1abcdefghijklmnop\n2abcdefghijklmnop\n3abcdefghijklmnop"
	if out, _ := shared(shortCommon, 14); out != shortCommon {
		t.Fatalf("folded with <5 middle runes: %q", out)
	}
}
