package strategy

import (
	"maps"
)

// Part is one independently useful text or JSON object. Metadata is visible in trace and index.
type Part struct {
	Content  string
	JSON     bool
	Metadata map[string]string
}

// Cache adds files to this outcome. The pure renderer receives their final absolute paths
// in order. The engine publishes its hint only after every write succeeds.
type Cache func(parts []Part, render func(paths []string) string)

type Meta struct {
	Cache       Cache
	GuardGrowth func()
	literals    map[string]string

	LimitBytes, SharedChars              int
	Session, Execution, Cell, Invocation string
	Tools                                []string
	Stage, RPC, Source, State            string
	Failed                               bool
}

// WithLiteralCache shares classifications only within one sequential
// Process call. Keying by text also handles envelope and other rewrites.
func (m Meta) WithLiteralCache() Meta {
	m.literals = make(map[string]string)
	return m
}

func (m Meta) classify(s string) string {
	if m.literals == nil || len(s) < 512 {
		return literalKind(s)
	}
	if kind, ok := m.literals[s]; ok {
		return kind
	}
	kind := literalKind(s)
	m.literals[s] = kind
	return kind
}

func (m Meta) HasTool(name string) bool {
	for _, tool := range m.Tools {
		if tool == name {
			return true
		}
	}
	return false
}

// Func edits the text blocks in place without reordering them. Its return
// value is a short explanation for the observer, never sent to the model.
type Func func(Meta, []string) string
type transform func(Meta, string) (string, string)

// Every native strategy registers in its own file during package init.
// Basic (hash) and extended (inline_data) Go strategies share this registry.
var native = make(map[string]Func)

func register(id string, fn Func) {
	if id == "" || fn == nil || native[id] != nil {
		panic("invalid or duplicate strategy: " + id)
	}
	native[id] = fn
}

// Cached transforms are lossy. Require an explicit recovery policy even
// in offline custom rules, and count the recovery hint against savings.
var cached = make(map[string]bool)

func registerCached(id string, fn Func) {
	register(id, NeverWorse(fn))
	cached[id] = true
}

func RequiresCache(id string) bool { return cached[id] }

func Builtins() map[string]Func { return maps.Clone(native) }

func each(fn transform) Func {
	return func(m Meta, blocks []string) string {
		var note string
		for i, s := range blocks {
			next, n := fn(m, s)
			if n != "" && (note == "" || next != s) {
				note = n
			}
			blocks[i] = next
		}
		return note
	}
}

func plain(fn transform) Func {
	return each(func(m Meta, s string) (string, string) {
		if kind := m.classify(s); kind != "" {
			return s, kind
		}
		return fn(m, s)
	})
}

// NeverWorse opts a strategy into Unicode character comparisons at the step
// and final output (including rendered cache hints) boundaries.
func NeverWorse(fn Func) Func {
	return func(m Meta, blocks []string) string {
		if m.GuardGrowth != nil {
			m.GuardGrowth()
		}
		return fn(m, blocks)
	}
}
