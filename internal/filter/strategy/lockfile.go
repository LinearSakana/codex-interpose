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
	first := head(t, 512)
	var kind string
	var packages []string
	switch {
	case strings.HasPrefix(t, "{") && strings.Contains(t, "\"lockfileVersion\""):
		kind = "package-lock.json"
		packages = npmPackages(t)
	case strings.Contains(first, "[[package]]") && (strings.HasPrefix(t, "#") || strings.HasPrefix(t, "version = ") || strings.HasPrefix(t, "[[package]]")):
		kind = "Cargo.lock"
		packages = sectionPackages(t, false)
	case strings.Contains(first, "yarn lockfile v1") && strings.HasPrefix(t, "#"):
		kind = "yarn.lock"
		packages = sectionPackages(t, true)
	case strings.HasPrefix(t, "lockfileVersion:"):
		kind = "pnpm-lock.yaml"
		packages = pnpmPackages(t)
	}
	if len(packages) == 0 {
		return s, ""
	}
	slices.Sort(packages)
	packages = slices.Compact(packages)
	return fmt.Sprintf("[%s · %d package versions]\n%s", kind, len(packages), strings.Join(packages, "\n")), kind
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

// Scan generated Cargo and Yarn v1 sections. A partial section cannot
// borrow a version from the following package.
func sectionPackages(s string, yarn bool) []string {
	var entries []string
	var name, version string
	active := false
	finish := func() bool {
		if !active {
			return true
		}
		if name == "" || version == "" {
			return false
		}
		entries = append(entries, name+"@"+version)
		name, version = "", ""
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
			active = true
		} else if active {
			if m := lockField.FindStringSubmatch(line); m != nil {
				if m[1] == "name" {
					name = m[2]
				} else {
					version = m[2]
				}
			}
		}
	}
	if !finish() {
		return nil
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
