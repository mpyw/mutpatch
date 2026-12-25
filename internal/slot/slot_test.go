package slot

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Each case spoils one path that a step needs. The step must say so, since a slot
// that lacks a file could make its check fail.
func TestStepsReportErrors(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads and writes everywhere")
	}
	ctx := t.Context()
	patch := []byte("diff --git a/f.go b/f.go\n--- a/f.go\n+++ b/f.go\n@@ -1 +1 @@\n-good\n+bad\n")
	lock := func(path string) error { return os.Chmod(path, 0) }
	file := func(path string) error { return os.WriteFile(path, nil, 0o644) }
	for name, tt := range map[string]struct {
		spoil func(base string) error
		step  func(s *Slot, base string) error
	}{
		"New, a file is locked": {
			func(base string) error { return lock(base + "/snapshot/f.go") },
			func(_ *Slot, base string) error {
				_, err := New(ctx, base+"/snapshot", base+"/new", []string{"f.go"}, nil, Config{})
				return err
			},
		},
		"New, .git is a file": {
			func(base string) error { return errors.Join(os.Mkdir(base+"/new", 0o755), file(base+"/new/.git")) },
			func(_ *Slot, base string) error {
				_, err := New(ctx, base+"/snapshot", base+"/new", nil, nil, Config{})
				return err
			},
		},
		"New, the folder is in a file": {
			func(base string) error { return file(base + "/new") },
			func(_ *Slot, base string) error {
				_, err := New(ctx, base+"/snapshot", base+"/new/in", nil, nil, Config{})
				return err
			},
		},
		"Clone, the old one cannot go": {
			func(base string) error { return os.MkdirAll(base+"/locked/old", 0o755) },
			func(s *Slot, base string) error {
				return errors.Join(os.Chmod(base+"/locked", 0o500), func() error { _, err := s.Clone(ctx, base+"/locked/old"); return err }())
			},
		},
		"Clone, the folder is in a file": {
			func(base string) error { return file(base + "/new") },
			func(s *Slot, _ string) error { return copyTree(ctx, s.dir, filepath.Dir(s.dir)+"/new/in/x") },
		},
		"Overlay, the folder is in a file": {
			func(base string) error { return file(base + "/new") },
			func(s *Slot, base string) error {
				_, err := s.Overlay(ctx, base+"/new/in", patch, []string{"f.go"})
				return err
			},
		},
		"Overlay, a file is locked": {
			func(base string) error { return lock(base + "/slot/f.go") },
			func(s *Slot, base string) error {
				_, err := s.Overlay(ctx, base+"/new", patch, []string{"f.go"})
				return err
			},
		},
		"State, a folder is locked": {
			func(base string) error { return os.Mkdir(base+"/slot/d", 0) },
			func(s *Slot, _ string) error { _, err := s.State(); return err },
		},
		"Run, the slot is gone": {
			func(base string) error { return os.RemoveAll(base + "/slot") },
			func(s *Slot, _ string) error { _, err := s.Run(ctx, "true"); return err },
		},
		"Run, a variable is not set": {
			func(string) error { return nil },
			func(s *Slot, _ string) error {
				s.cfg.Env = map[string]string{"A": "$MUTPATCH_TEST_UNSET"}
				_, err := s.Run(ctx, "true")
				return err
			},
		},
		"copyFile, its folder is locked": {
			func(base string) error { return errors.Join(os.Mkdir(base+"/d", 0)) },
			func(_ *Slot, base string) error { _, err := copyFile(base+"/d/f", base+"/f"); return err },
		},
		"copyFile, the target is in a file": {
			func(base string) error { return file(base + "/d") },
			func(_ *Slot, base string) error { _, err := copyFile(base+"/snapshot/f.go", base+"/d/f"); return err },
		},
		"copyFile, the target is a folder": {
			func(base string) error { return os.MkdirAll(base+"/d/f", 0o755) },
			func(_ *Slot, base string) error { _, err := copyFile(base+"/snapshot/f.go", base+"/d"); return err },
		},
		"copyFile, the target's folder is locked": {
			func(base string) error { return os.Mkdir(base+"/d", 0o500) },
			func(_ *Slot, base string) error { _, err := copyFile(base+"/snapshot/f.go", base+"/d/f"); return err },
		},
	} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			t.Cleanup(func() { _ = Remove(base) })
			if err := errors.Join(os.Mkdir(base+"/snapshot", 0o755), os.WriteFile(base+"/snapshot/f.go", []byte("good\n"), 0o644)); err != nil {
				t.Fatal(err)
			}
			s, err := New(ctx, base+"/snapshot", base+"/slot", []string{"f.go"}, nil, Config{Timeout: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			if err := tt.spoil(base); err != nil {
				t.Fatal(err)
			}
			if err := tt.step(s, base); err == nil {
				t.Error("no error")
			}
		})
	}
}
