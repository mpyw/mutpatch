package input

import (
	"os"
	"path/filepath"
	"testing"
)

// A file that cannot be read is an error: a digest without it would let an edit
// of it go by.
func TestResolveNeedsEveryFile(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "locked"), nil, 0); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"gone", "locked"} {
		if name == "locked" && os.Getuid() == 0 {
			continue // root reads every file
		}
		if _, err := Resolve(t.Context(), root, []string{name}, nil, Rule{}, []string{"check"}); err == nil {
			t.Errorf("%s is no error", name)
		}
	}
}
