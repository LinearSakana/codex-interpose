package strategy

import (
	"maps"
)

type Meta struct {
	LimitBytes, SharedChars              int
	Session, Execution, Cell, Invocation string
	Tools                                []string
	Stage, RPC, Source, State            string
	Failed                               bool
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
		if kind := literalKind(s); kind != "" {
			return s, kind
		}
		return fn(m, s)
	})
}
