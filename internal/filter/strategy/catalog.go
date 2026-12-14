package strategy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

func init() { register("catalog", NeverWorse(each(catalog))) }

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
	if m.Cache != nil {
		// Keep descriptions in catalog order so ranges correspond to the displayed list.
		var parts []Part
		for start := 0; start < len(tools); start += 8 {
			end := min(start+8, len(tools))
			data, _ := json.Marshal(tools[start:end])
			parts = append(parts, Part{
				Content: string(data), JSON: true,
				Metadata: map[string]string{"first": names[start], "last": names[end-1]},
			})
		}
		m.Cache(parts, func(paths []string) string {
			var hint strings.Builder
			hint.WriteString("[interpose · 工具描述按上方顺序分组，已知用法可跳过，仅查需要的组")
			for i, path := range paths {
				meta := parts[i].Metadata
				fmt.Fprintf(&hint, "\n%s … %s  %s", meta["first"], meta["last"], path)
			}
			return hint.String() + "]"
		})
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
