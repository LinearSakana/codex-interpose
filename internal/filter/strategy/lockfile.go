package strategy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

func init() { registerCached("lockfile", each(lockfile)) }

func lockfile(_ Meta, s string) (string, string) {
	t := strings.TrimSpace(s)
	first := head(t, 2048)
	firstLine, _, _ := strings.Cut(first, "\n")
	var kind string
	var packages []string
	switch {
	case strings.HasPrefix(t, "{") && strings.Contains(first, "\"lockfileVersion\""):
		kind = "package-lock.json"
		packages = npmPackages(t)
	case strings.Contains(first, "[[package]]") && (strings.HasPrefix(t, "#") || strings.HasPrefix(t, "version = ") || strings.HasPrefix(t, "[[package]]")):
		kind = tomlLockKind(first, t)
		packages = sectionPackages(t, false)
	case strings.Contains(first, "yarn lockfile v1") && strings.HasPrefix(t, "#"):
		kind = "yarn.lock"
		packages = sectionPackages(t, true)
	case strings.HasPrefix(t, "lockfileVersion:"):
		kind = "pnpm-lock.yaml"
		packages = pnpmPackages(t)
	case goSumLine.MatchString(strings.TrimSuffix(firstLine, "\r")):
		kind = "go.sum"
		packages = goSumPackages(t)
	}
	if len(packages) == 0 {
		return s, ""
	}
	slices.Sort(packages)
	packages = slices.Compact(packages)
	return fmt.Sprintf("[%s · %d package versions]\n%s", kind, len(packages), strings.Join(packages, "\n")), kind
}

func tomlLockKind(first, full string) string {
	switch {
	case strings.Contains(first, "Poetry") || strings.Contains(full, "\nlock-version = "):
		return "poetry.lock"
	case strings.Contains(first, "requires-python = ") || strings.Contains(first, "resolution-markers = ") || strings.Contains(first, "revision = "):
		return "uv.lock"
	default:
		return "Cargo.lock"
	}
}

type npmEntry struct {
	Version      string
	Dependencies map[string]npmEntry
}

func npmPackages(s string) []string {
	var lock struct {
		LockfileVersion int
		Packages        map[string]struct {
			Version string
			Link    bool
		}
		Dependencies map[string]npmEntry
	}
	if json.Unmarshal([]byte(s), &lock) != nil || lock.LockfileVersion < 1 || lock.LockfileVersion > 3 {
		return nil
	}
	var result []string
	if lock.Packages != nil {
		for path, p := range lock.Packages {
			if path == "" || p.Link {
				continue
			}
			name := path[max(0, strings.LastIndex("/"+path, "/node_modules/")):]
			name = strings.TrimPrefix(name, "node_modules/")
			if p.Version == "" || name == "" {
				return nil
			}
			result = append(result, name+"@"+p.Version)
		}
	} else if lock.LockfileVersion == 1 {
		stack := []map[string]npmEntry{lock.Dependencies}
		for len(stack) > 0 {
			deps := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for name, p := range deps {
				if p.Version == "" {
					return nil
				}
				result = append(result, name+"@"+p.Version)
				if p.Dependencies != nil {
					stack = append(stack, p.Dependencies)
				}
			}
		}
	}
	return result
}

var selectorName = regexp.MustCompile(`^"?(@?[\w./-]+)@`)
var lockField = regexp.MustCompile(`^(name|version) = "([^"]+)"$`)
var virtualSource = regexp.MustCompile(`^source\s*=\s*\{\s*virtual\s*=`)

// Scan generated Cargo, uv, Poetry and Yarn v1 sections. A partial section
// cannot borrow a version from the following package.
func sectionPackages(s string, yarn bool) []string {
	var entries []string
	var name, version string
	active, subtable, virtual := false, false, false
	finish := func() bool {
		if !active {
			return true
		}
		if version == "" && virtual && name != "" {
			name, version, virtual = "", "", false
			return true
		}
		if name == "" || version == "" {
			return false
		}
		entries = append(entries, name+"@"+version)
		name, version, virtual = "", "", false
		return true
	}
	for raw := range strings.SplitSeq(s, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if yarn {
			if !strings.HasPrefix(raw, " ") {
				m := selectorName.FindStringSubmatch(line)
				if m == nil || !strings.HasSuffix(line, ":") || !finish() {
					return nil
				}
				name, active = m[1], true
			} else if strings.HasPrefix(raw, "  version \"") && strings.HasSuffix(line, "\"") {
				version = strings.TrimSuffix(strings.TrimPrefix(line, "version \""), "\"")
			}
		} else if line == "[[package]]" {
			if !finish() {
				return nil
			}
			active, subtable = true, false
		} else if strings.HasPrefix(line, "[") {
			subtable = true
		} else if active && !subtable {
			if m := lockField.FindStringSubmatch(line); m != nil {
				if m[1] == "name" {
					name = m[2]
				} else {
					version = m[2]
				}
			} else if virtualSource.MatchString(line) {
				virtual = true
			}
		}
	}
	if !finish() {
		return nil
	}
	return entries
}

var goSumLine = regexp.MustCompile(`^([A-Za-z0-9._~!/+-]+[./][A-Za-z0-9._~!/+-]+) (v[^\s/]+)(?:/go\.mod)? h1:[A-Za-z0-9+/]{43}=$`)

func goSumPackages(s string) []string {
	var entries []string
	for raw := range strings.SplitSeq(s, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		m := goSumLine.FindStringSubmatch(line)
		if m == nil {
			return nil
		}
		entries = append(entries, m[1]+"@"+m[2])
	}
	return entries
}

var pnpmKey = regexp.MustCompile(`^/?(@?[\w./-]+)@([^\s:(]+)(?:\(.*\))?$`)

func pnpmPackages(s string) []string {
	active := false
	var entries []string
	for raw := range strings.SplitSeq(s, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !active {
			active = line == "packages:"
			continue
		}
		if !strings.HasPrefix(raw, " ") {
			break
		}
		if strings.HasPrefix(raw, "   ") {
			continue
		}
		key, _, ok := strings.Cut(line, ":")
		m := pnpmKey.FindStringSubmatch(strings.Trim(key, "'\""))
		if !ok || m == nil {
			return nil
		}
		entries = append(entries, m[1]+"@"+m[2])
	}
	return entries
}
