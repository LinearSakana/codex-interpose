package filter

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"unicode/utf8"

	"codex-interpose/internal/filter/strategy"
	"codex-interpose/internal/persist"
)

func (e *Engine) SessionDir(session string) string { return persist.Today(e.cacheDir, session).Dir() }
func (e *Engine) CacheDir(ref string) string {
	return filepath.Dir(filepath.Join(e.cacheDir, filepath.FromSlash(ref)))
}

type CacheFile struct {
	Ref      string            `json:"ref"`
	Strategy string            `json:"strategy,omitempty"`
	Bytes    int               `json:"bytes"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

type plan struct {
	bucket persist.Bucket
	parts  []strategy.Part
	files  []CacheFile
	suffix string
}

func extension(p strategy.Part) string {
	if p.JSON {
		return ".json"
	}
	return ".txt"
}
func (p *plan) add(owner string, parts []strategy.Part, render func([]string) string) {
	if len(parts) == 0 {
		return
	}
	paths := make([]string, len(parts))
	for i, part := range parts {
		ref := p.bucket.Ref(part.Content, extension(part))
		paths[i] = filepath.Join(p.bucket.Root, filepath.FromSlash(ref))
		p.files = append(p.files, CacheFile{Ref: ref, Strategy: owner, Bytes: len(part.Content), Metadata: part.Metadata})
	}
	p.parts = append(p.parts, parts...)
	p.suffix += "\n" + render(paths)
}

func (p *plan) fallback(in []string) {
	if len(p.parts) > 0 {
		return
	}
	part := strategy.Part{Content: in[0]}
	if len(in) > 1 {
		data, _ := json.Marshal(in)
		part.Content, part.JSON = string(data), true
	}
	p.add("", []strategy.Part{part}, func(paths []string) string {
		return "[interpose · 原文 " + paths[0] + " · 仅在必要时按字节切片读取，每次最多 4096 B，勿整份载入]"
	})
}

func (p *plan) publish() error {
	for _, part := range p.parts {
		if !utf8.ValidString(part.Content) || part.JSON && !json.Valid([]byte(part.Content)) {
			return fmt.Errorf("invalid cache content")
		}
	}
	for _, part := range p.parts {
		if _, err := p.bucket.Save(part.Content, extension(part)); err != nil {
			return err
		}
	}
	return nil
}
