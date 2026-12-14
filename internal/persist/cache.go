package persist

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

func Digest(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
func SessionKey(session string) string { return Digest(session)[:32] }

type Bucket struct{ Root, Day, Session string }

func Today(root, session string) Bucket {
	return Bucket{root, time.Now().Format(time.DateOnly), session}
}
func (b Bucket) Dir() string {
	if b.Root == "" || b.Session == "" {
		return ""
	}
	return filepath.Join(b.Root, b.Day, SessionKey(b.Session))
}

// Only expire files we own. Skip legacy layouts, links and unrelated data.
var sessionName = regexp.MustCompile("^[a-f0-9]{32}$")
var objectName = regexp.MustCompile("^[a-f0-9]{24}[.](txt|json)$")

func Prune(root string, days int, now time.Time) error {
	if days <= 0 || root == "" {
		return nil
	}
	cutoff := now.AddDate(0, 0, 1-days).Format(time.DateOnly)
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var result error
	for _, day := range entries {
		if !day.IsDir() || day.Name() >= cutoff {
			continue
		}
		if _, err := time.Parse(time.DateOnly, day.Name()); err != nil {
			continue
		}
		path := filepath.Join(root, day.Name())
		sessions, err := os.ReadDir(path)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		for _, session := range sessions {
			if !session.IsDir() || !sessionName.MatchString(session.Name()) {
				continue
			}
			dir := filepath.Join(path, session.Name())
			files, err := os.ReadDir(dir)
			if err != nil {
				result = errors.Join(result, err)
				continue
			}
			for _, file := range files {
				if file.Type().IsRegular() && (file.Name() == "trajectory.jsonl" || objectName.MatchString(file.Name())) {
					if err := os.Remove(filepath.Join(dir, file.Name())); err != nil && !os.IsNotExist(err) {
						result = errors.Join(result, err)
					}
				}
			}
			_ = os.Remove(dir)
		}
		_ = os.Remove(path)
	}
	return result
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

func (b Bucket) Ref(content, ext string) string {
	return b.Day + "/" + SessionKey(b.Session) + "/" + Digest(content)[:24] + ext
}

func (b Bucket) Save(content, ext string) (string, error) {
	dir := b.Dir()
	if dir == "" || (ext != ".txt" && ext != ".json") {
		return "", fmt.Errorf("invalid cache directory, session or extension")
	}
	ref := b.Ref(content, ext)
	dst := filepath.Join(b.Root, filepath.FromSlash(ref))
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
