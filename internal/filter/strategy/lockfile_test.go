package strategy

import (
	"strings"
	"testing"
)

func TestLockfile(t *testing.T) {
	for raw, want := range map[string]string{
		`{"lockfileVersion":3,"packages":{"":{},"node_modules/a/node_modules/@org/b":{"version":"1"},"node_modules/@org/b":{"version":"1"}}}`: "@org/b@1",
		`{"lockfileVersion":1,"dependencies":{"abc":{"version":"2","dependencies":{"dep":{"version":"1"}}}}}`:                                 "abc@2\ndep@1",
		"version = 4\r\n[[package]]\r\nname = \"serde\"\r\nversion = \"1\"":                                                                   "serde@1",
		"# yarn lockfile v1\n\"@org/a@^1\", \"@org/a@1\":\n  version \"1\"":                                                                   "@org/a@1",
		"lockfileVersion: 9\npackages:\n  '/@org/a@1(peer@2)':\n    foo: x\nsnapshots:\n  b@2:":                                               "@org/a@1",
	} {
		got, _ := lockfile(Meta{}, raw)
		if !strings.HasSuffix(got, "\n"+want) || strings.Count(got, want) != 1 {
			t.Error(got)
		}
	}
	for _, raw := range []string{"[[package]]\nname = \"bad\"", "lockfileVersion: 9\npackages:\n  unknown:", "{\"lockfileVersion\":1}", "diff --git a/yarn.lock b/yarn.lock\n# yarn lockfile v1"} {
		if got, _ := lockfile(Meta{}, raw); got != raw {
			t.Error(raw)
		}
	}
}
