package persist

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestRetention(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 1, 2, 0, 1, 0, 0, time.Local)
	for _, day := range []string{"2025-12-30", "2025-12-31", "2026-01-03"} {
		b := Bucket{root, day, "session"}
		ref, err := b.Save("data", ".txt")
		if err != nil {
			t.Fatal(err)
		}
		if !sessionName.MatchString(SessionKey(b.Session)) || !objectName.MatchString(filepath.Base(ref)) {
			t.Fatalf("unexpected cache layout: %s", ref)
		}
		index := filepath.Join(b.Dir(), "trajectory.jsonl")
		if err := Append(index, 42); err != nil {
			t.Fatal(err)
		}
		unrelated := filepath.Join(b.Dir(), "keep.txt")
		if err := os.WriteFile(unrelated, nil, 0600); err != nil {
			t.Fatal(err)
		}
		for _, days := range []int{0, 3} {
			if err := Prune(root, days, now); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{filepath.Join(root, ref), index, unrelated} {
				_, err := os.Stat(path)
				expired := days == 3 && day == "2025-12-30" && path != unrelated
				if expired && !os.IsNotExist(err) || !expired && err != nil {
					t.Fatal(path, err)
				}
			}
		}
	}
}
func TestJournal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "events")
	j, err := Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Go(func() {
			if err := j.Write([]int{i}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if j.Close() != nil || j.Close() != nil || j.Write(0) == nil {
		t.Fatal("close")
	}
	data, err := os.ReadFile(path)
	lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	if err != nil || len(lines) != 100 {
		t.Fatal(err, len(lines))
	}
	for _, line := range lines {
		if !json.Valid(line) {
			t.Fatal("torn record")
		}
	}
}
