package input

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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

func TestExcludedGroupIsNoGlob(t *testing.T) {
	root := t.TempDir()
	files := []string{"p*/n", "price/n"}
	for _, name := range files {
		name = filepath.Join(root, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(name), 0o755), os.WriteFile(name, nil, 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	rule := Rule{Check: regexp.MustCompile(`^check (.*)$`), Files: files, Exclude: []string{"$1/n"}}
	sets, err := Resolve(t.Context(), root, files, []Rule{rule}, Rule{}, []string{"check p*"})
	if err != nil {
		t.Fatal(err)
	}
	if got := sets["check p*"].Files; !slices.Equal(got, []string{"price/n"}) {
		t.Errorf("the check reads %q", got)
	}
}
