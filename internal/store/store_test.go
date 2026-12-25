package store

import (
	"os"
	"path/filepath"
	"testing"
)

// A result that cannot be kept is an error, and leaves no file behind.
func TestPutErrors(t *testing.T) {
	key := "abcdef"
	for name, spoil := range map[string]func(dir string) error{
		"folder is a file":   func(dir string) error { return os.WriteFile(filepath.Join(dir, "ab"), nil, 0o644) },
		"folder is locked":   func(dir string) error { return os.Mkdir(filepath.Join(dir, "ab"), 0o500) },
		"result is a folder": func(dir string) error { return os.MkdirAll(filepath.Join(dir, "ab", key, "x"), 0o755) },
	} {
		if name == "folder is locked" && os.Getuid() == 0 {
			continue // root writes everywhere
		}
		s := Store{t.TempDir()}
		if err := spoil(s.Dir); err != nil {
			t.Fatal(err)
		}
		if err := s.Put(key, 1); err == nil {
			t.Errorf("%s: no error", name)
		}
		if left, _ := filepath.Glob(filepath.Join(s.Dir, "ab", "tmp-*")); len(left) > 0 {
			t.Errorf("%s: left %v", name, left)
		}
	}
	if err := (Store{t.TempDir()}).Put(key, func() {}); err == nil {
		t.Error("a func is kept")
	}
}
