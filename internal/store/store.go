// Package store keeps results between runs, each in a file named by its key.
package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Store is a folder of results.
type Store struct{ Dir string }

// Get reads the result of a key into v, and reports whether there is one. A file
// that cannot be read is no result.
func (s Store) Get(key string, v any) bool {
	data, err := os.ReadFile(s.path(key))
	if err != nil || json.Unmarshal(data, v) != nil {
		return false
	}
	// Prune goes by the time of the last use.
	now := time.Now()
	_ = os.Chtimes(s.path(key), now, now)
	return true
}

// Put keeps the result of a key. A run that is stopped leaves no half of a file.
func (s Store) Put(key string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	path := s.path(key)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "tmp-")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// Prune deletes the results that no run has used for the given time.
func (s Store) Prune(unused time.Duration) error {
	err := filepath.WalkDir(s.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err == nil && time.Since(info.ModTime()) > unused {
			err = os.Remove(path)
		}
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil // nothing is kept yet, or another run deleted it first
	}
	return err
}

func (s Store) path(key string) string { return filepath.Join(s.Dir, key[:2], key) }
