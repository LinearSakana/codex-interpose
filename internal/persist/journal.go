// Package persist owns the on-disk formats and write lifecycle of runtime data.
package persist

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// Journal serializes whole JSONL records. A fresh tape truncates, trace and index append.
type Journal struct {
	mu   sync.Mutex
	file *os.File
	err  error
}

func Open(path string, truncate bool) (*Journal, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	mode := os.O_APPEND
	if truncate {
		mode = os.O_TRUNC
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|mode, 0600)
	if err != nil {
		return nil, err
	}
	return &Journal{file: f}, nil
}
func (j *Journal) Write(record any) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.file == nil {
		return os.ErrClosed
	}
	if j.err == nil {
		j.err = json.NewEncoder(j.file).Encode(record)
	}
	return j.err
}
func (j *Journal) Close() error {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.file != nil {
		j.err = errors.Join(j.err, j.file.Close())
		j.file = nil
	}
	return j.err
}
func Append(path string, record any) error {
	j, err := Open(path, false)
	if err != nil {
		return err
	}
	j.Write(record)
	return j.Close()
}
