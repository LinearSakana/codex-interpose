package filter

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func digest(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
func SessionKey(session string) string { return digest(session)[:32] }

func (e *Engine) SessionDir(session string) string {
	if session == "" || e.cacheDir == "" {
		return ""
	}
	return filepath.Join(e.cacheDir, SessionKey(session))
}

// A same-size stale or damaged file is not a usable backup.
func cacheMatches(path, content string) bool {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() != int64(len(content)) {
		return false
	}
	b, err := os.ReadFile(path)
	return err == nil && string(b) == content
}

// Each object is the exact original text, or a JSON array when multiple
// blocks were returned. Only publish a reference after a successful close.
func (e *Engine) save(session string, blocks []string) (string, error) {
	dir := e.SessionDir(session)
	if dir == "" {
		return "", fmt.Errorf("missing cache directory or session")
	}
	content, ext := blocks[0], ".txt"
	if len(blocks) > 1 {
		b, err := json.Marshal(blocks)
		if err != nil {
			return "", err
		}
		content, ext = string(b), ".json"
	}
	name := digest(content) + ext
	dst := filepath.Join(dir, name)
	ref := SessionKey(session) + "/" + name
	if cacheMatches(dst, content) {
		return ref, nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(content)
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err = os.Rename(f.Name(), dst); err != nil {
		// Two simultaneous calls can publish the same hash.
		if !cacheMatches(dst, content) {
			return "", err
		}
	}
	return ref, nil
}
