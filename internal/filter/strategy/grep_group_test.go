package strategy

import (
	"strings"
	"testing"
)

func TestGrepGroup(t *testing.T) {
	prefix := "D:\\path with space\\源文件.go:"
	in := prefix + "10:  x:y\r\n" + prefix + "12:\r\nb:3:z\r\n" + prefix + "20:  "
	want := "[file] " + strings.TrimSuffix(prefix, ":") + "\r\n10:  x:y\r\n12:\r\n[file] b\r\n3:z\r\n[file] " + strings.TrimSuffix(prefix, ":") + "\n20:  "
	if got, _ := grepGroup(Meta{}, in); got != want {
		t.Errorf("%q", got)
	}
	for _, bad := range []string{"--", "bad:0:no", "no numbers", "2:3:x", "abc-2-text"} {
		raw := in + "\n" + bad
		if got, _ := grepGroup(Meta{}, raw); got != raw {
			t.Error(bad)
		}
	}
}
