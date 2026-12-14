package strategy

import (
	"strings"
	"testing"
)

func TestMojibake(t *testing.T) {
	for _, literal := range []string{"package strategy\n\nvar lostRun = regexp.MustCompile(\"�+\")", `你好 浣犲ソ '\u6d63\u72b2\u30bd'`} {
		blocks := []string{literal}
		if note := Builtins()["mojibake"](Meta{}, blocks); blocks[0] != literal || note == "" {
			t.Fatalf("literal changed: %s", blocks[0])
		}
	}
	for raw, want := range map[string]string{
		"锟斤拷锟斤拷": "[乱码×4]",
		"浣犲ソ涓栫晫": "你好世界", "涓\ue15f枃娴嬭瘯": "中文测试", "ä¸­æ–‡": "中文", "æµ\u008bè¯\u0095": "测试", "路径 ��ֵ�㷨": "无法还原",
	} {
		got, note := mojibake(raw)
		if note == "" || !strings.Contains(got, want) || !strings.Contains(got, "[interpose") || strings.Contains(got, "�") {
			t.Errorf("%q -> %q", raw, got)
		}
	}
	for _, good := range []string{"正常中文测试，也可能出现涓涓细流。", "Café déjà vu", "UnicodeEncodeError: gbk"} {
		if got, _ := mojibake(good); got != good {
			t.Fatal(got)
		}
	}
}
