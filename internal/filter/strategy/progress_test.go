package strategy

import "testing"

func TestProgress(t *testing.T) {
	for in, want := range map[string]string{
		"a\r\nb\r\n":                  "a\r\nb\r\n",
		"ok\r\n10%\r30%\r完毕\r\r\nend": "ok\r\n完毕\r\nend",
		"a\rb\r":                      "b", "final\r": "final\r", "x\\ry": "x\\ry",
		"diff --git a/x b/x\nabc\rdef": "diff --git a/x b/x\nabc\rdef",
	} {
		b := []string{in}
		Builtins()["progress"](Meta{Tools: []string{"exec_command"}}, b)
		if b[0] != want {
			t.Errorf("%q => %q", in, b[0])
		}
		if got, _ := progress(Meta{}, in); got != in {
			t.Error("non-shell redraw")
		}
	}
}
