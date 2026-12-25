package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mpyw/mutpatch/internal/slot"
)

// Files of a killed run that cannot be deleted stop the next one. It must not run
// among them.
func TestOpenNeedsAnEmptyFolder(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root deletes everything")
	}
	cache, root := t.TempDir(), t.TempDir()
	w, err := Open(cache, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.lock.Close(); err != nil { // as if killed
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.dir, "left"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(w.dir)
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slot.Remove(parent) })
	if _, err := Open(cache, root); err == nil {
		t.Error("no error")
	}
}
