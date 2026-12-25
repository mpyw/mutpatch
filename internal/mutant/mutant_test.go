package mutant

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const diff = "diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -1 +1 @@\n-a\n+b\n"

func TestParse(t *testing.T) {
	m, err := parse([]byte("the name\n\nSome prose.\nNote: not a trailer here.\n\nCheck: go test -run 'A|B' ./x\nBuild: make\nOpen: #12\n\n" + diff))
	if err != nil {
		t.Fatal(err)
	}
	want := Mutant{Name: "the name", Check: "go test -run 'A|B' ./x", Build: "make", Open: "#12"}
	if len(m.Files) != 1 || m.Files[0] != "f" {
		t.Errorf("Files = %q", m.Files)
	}
	if string(m.Patch) != diff {
		t.Errorf("Patch = %q", m.Patch)
	}
	if m.Patch = nil; m.Name != want.Name || m.Check != want.Check || m.Build != want.Build || m.Open != want.Open {
		t.Errorf("got %+v, want %+v", m, want)
	}
}

func TestParseRejects(t *testing.T) {
	for name, tt := range map[string]struct{ in, want string }{
		"no diff":         {"name\n\nCheck: x\n", "no diff"},
		"no text":         {diff, "want a name"},
		"no name":         {"Check: x\n\n" + diff, "want a name"},
		"no check":        {"name\n\nBuild: x\n\n" + diff, "no Check trailer"},
		"unknown trailer": {"name\n\nChek: x\n\n" + diff, "unknown trailer Chek"},
		"prose last":      {"name\n\nCheck: x\n\nprose\n\n" + diff, "is not a trailer"},
		"two checks":      {"name\n\nCheck: x\nCheck: y\n\n" + diff, "two Check trailers"},
		"two expects":     {"name\n\nCheck: x\nExpect: a\nExpect: b\n\n" + diff, "two Expect trailers"},
		"bad expect":      {"name\n\nCheck: x\nExpect: (\n\n" + diff, "the Expect trailer: "},
		"cut diff":        {"name\n\nCheck: x\n\n" + diff[:len(diff)-3], "read the diff"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parse([]byte(tt.in)); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"b.patch", "a/c.patch", "README.md"} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("n\n\nCheck: x\n\n"+diff), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Load([]string{dir, filepath.Join(dir, "b.patch")})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Path != filepath.Join(dir, "a/c.patch") || got[1].Path != filepath.Join(dir, "b.patch") {
		t.Errorf("got %+v", got)
	}
	if _, err := Load([]string{filepath.Join(dir, "none")}); err == nil {
		t.Error("a missing path is no error")
	}
}

func TestIsMutantOfNoFile(t *testing.T) {
	if IsMutant(t.TempDir()) {
		t.Error("a folder is a mutant")
	}
}
