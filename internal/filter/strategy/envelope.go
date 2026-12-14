package strategy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

func init() { register("envelope", each(envelope)) }

func only(obj map[string]any, keys ...string) bool {
	for k := range obj {
		found := false
		for _, key := range keys {
			if k == key {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// A compound cell may report only its first tool. Require the full
// transport signature before inferring a missing shell tool.
var chunkID = regexp.MustCompile("^[0-9a-f]{6}$")

func shellResult(obj map[string]any) bool {
	id, _ := obj["chunk_id"].(string)
	_, wall := obj["wall_time_seconds"].(json.Number)
	_, tokens := obj["original_token_count"].(json.Number)
	return wall && tokens && chunkID.MatchString(id)
}

// Unwrap only entirely recognized, successful results. Never discard a
// rejected promise, structuredContent, an unknown field or a media block.
func unwrap(m Meta, value any) (string, string, bool) {
	obj, ok := value.(map[string]any)
	if !ok {
		return "", "", false
	}
	if obj["status"] == "fulfilled" && only(obj, "status", "value") {
		return unwrap(m, obj["value"])
	}
	if output, ok := obj["output"].(string); ok && (m.HasTool("exec_command") || m.HasTool("write_stdin") || shellResult(obj)) &&
		only(obj, "output", "exit_code", "session_id", "wall_time_seconds", "original_token_count", "chunk_id") {
		if id, ok := obj["session_id"].(json.Number); ok && obj["exit_code"] == nil {
			if _, err := strconv.ParseUint(id.String(), 10, 64); err != nil {
				return "", "", false
			}
			status := "[running session_id=" + id.String() + "]"
			if output != "" {
				status += "\n" + output
			}
			return status, "poll", true
		}
		if obj["exit_code"] == json.Number("0") && obj["session_id"] == nil {
			if output == "" {
				output = "[exit_code=0, no output]"
			}
			return output, "exit_code=0", true
		}
	}
	if items, ok := obj["content"].([]any); ok && len(items) > 0 &&
		(obj["isError"] == nil || obj["isError"] == false) && only(obj, "content", "isError") {
		var parts []string
		for _, item := range items {
			block, ok := item.(map[string]any)
			if !ok || !only(block, "type", "text") || block["type"] != "text" {
				return "", "", false
			}
			text, ok := block["text"].(string)
			if !ok || text == "" {
				return "", "", false
			}
			parts = append(parts, text)
		}
		return strings.Join(parts, "\n"), "MCP text", true
	}
	return "", "", false
}

func envelope(m Meta, s string) (string, string) {
	if len(m.Tools) == 0 {
		return s, ""
	}
	raw := strings.TrimSpace(s)
	if len(raw) == 0 || (raw[0] != '{' && raw[0] != '[') || !json.Valid([]byte(raw)) {
		return s, ""
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	var obj any
	if d.Decode(&obj) != nil {
		return s, ""
	}
	if batch, ok := obj.([]any); ok && len(batch) > 0 {
		parts := make([]string, len(batch))
		for i, v := range batch {
			part, _, ok := unwrap(m, v)
			if !ok {
				return s, ""
			}
			parts[i] = fmt.Sprintf("[#%d] %s", i+1, part)
		}
		return strings.Join(parts, "\n"), "batch"
	}
	if value, note, ok := unwrap(m, obj); ok {
		return value, note
	}
	return s, ""
}
