package strategy

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
)

func init() { register("inline_data", NeverWorse(plain(inlineData))) }

var dataURI = regexp.MustCompile(`(?i)\bdata:[a-z0-9.+/-]+;base64,[a-z0-9+/=_%-]{1000,}`)

func inlineData(_ Meta, s string) (string, string) {
	if len(s) < 1024 || !strings.Contains(strings.ToLower(s), "base64,") {
		return s, ""
	}
	out := dataURI.ReplaceAllStringFunc(s, func(uri string) string {
		header, data, _ := strings.Cut(uri, ",")
		if _, err := base64.StdEncoding.Strict().DecodeString(data); err != nil {
			return uri
		}
		return fmt.Sprintf("[%s… %d B]", header, len(uri))
	})
	return out, ""
}
