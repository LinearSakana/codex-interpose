package filter

import (
	"codex-interpose/internal/persist"
	"encoding/json"
	"path/filepath"
)

func (e *Engine) SessionDir(session string) string { return persist.Today(e.cacheDir, session).Dir() }
func (e *Engine) CacheDir(ref string) string {
	return filepath.Dir(filepath.Join(e.cacheDir, filepath.FromSlash(ref)))
}
func (e *Engine) save(session string, blocks []string) (string, error) {
	bucket := persist.Today(e.cacheDir, session)
	if len(blocks) == 1 {
		return bucket.Save(blocks[0], ".txt")
	}
	data, err := json.Marshal(blocks)
	if err != nil {
		return "", err
	}
	return bucket.Save(string(data), ".json")
}
