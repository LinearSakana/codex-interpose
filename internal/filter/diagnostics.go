package filter

import (
	"encoding/json"
	"strings"
)

// A transport success may still represent a process failure.
func FailedResult(raw string) bool {
	if !strings.Contains(raw, `"exit_code"`) && !strings.Contains(raw, `"isError"`) {
		return false
	}
	var info struct {
		Exit  *int `json:"exit_code"`
		Error bool `json:"isError"`
	}
	return json.Unmarshal([]byte(raw), &info) == nil && (info.Error || info.Exit != nil && *info.Exit != 0)
}
