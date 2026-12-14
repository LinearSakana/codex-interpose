package strategy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

func init() { register("catalog", each(catalog)) }

// Only direct dumps. A search or projection may specifically request descriptions.
var dump = regexp.MustCompile(`\b(?:text\(\s*ALL_TOOLS\s*\)|JSON\.stringify\(\s*ALL_TOOLS\s*(?:,\s*null\s*(?:,\s*\d+\s*)?)?\)|ALL_TOOLS\s*\.\s*map\(\s*(?:\(\s*)?[A-Za-z_$][\w$]*\s*(?:\)\s*)?=>\s*JSON\.stringify\(\s*[A-Za-z_$][\w$]*\s*(?:,\s*null\s*(?:,\s*\d+\s*)?)?\)\s*\))`)
var heading = regexp.MustCompile(`^[\pL\pN_ .:#-]{1,80}$`)
var toolName = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func catalog(m Meta, s string) (string, string) {
	if !dump.MatchString(m.Source) {
		return s, ""
	}
	prefix, raw := "", strings.TrimSpace(s)
	if !strings.HasPrefix(raw, "[") && !strings.HasPrefix(raw, "{") {
		label, rest, ok := strings.Cut(s, "\n")
		if !ok || !heading.MatchString(strings.TrimSuffix(label, "\r")) {
			return s, ""
		}
		prefix, raw = label+"\n", strings.TrimSpace(rest)
	}
	tools, ok := parseCatalogTools(raw)
	if !ok || len(tools) == 0 {
		return s, ""
	}
	names := make([]string, len(tools))
	seen := map[string]bool{}
	for i, t := range tools {
		name := t["name"]
		if len(t) != 2 || !toolName.MatchString(name) || seen[name] || t["description"] == "" {
			return s, ""
		}
		names[i] = name
		seen[name] = true
	}
	return prefix + fmt.Sprintf("[interpose · %d tools, names only · use ALL_TOOLS.find by name for details]\n%s", len(tools), strings.Join(names, "\n")), "names only"
}

func parseCatalogTools(raw string) ([]map[string]string, bool) {
	var tools []map[string]string
	if strings.HasPrefix(raw, "[") {
		return tools, json.Unmarshal([]byte(raw), &tools) == nil
	}
	if !strings.HasPrefix(raw, "{") {
		return nil, false
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var item map[string]string
		if json.Unmarshal([]byte(line), &item) != nil {
			return nil, false
		}
		tools = append(tools, item)
	}
	return tools, true
}
