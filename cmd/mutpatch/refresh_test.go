package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/mpyw/mutpatch/internal/mutant"
)

// refreshRepo has a mutant that fits, one whose surroundings changed, and one
// whose line changed.
func refreshRepo(t *testing.T) {
	t.Helper()
	const base = "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\n"
	commandRepo(t, map[string]string{"f.txt": base, "g.txt": base})
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-c", "user.name=x", "-c", "user.email=x@localhost"}, args...)...).Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	git("add", ".")
	git("commit", "-qm", "x")
	files := map[string]string{}
	for name, bug := range map[string][3]string{"fits": {"g.txt", "two", "2"}, "stale": {"f.txt", "five", "5"}, "changed": {"f.txt", "nine", "9"}} {
		if err := os.WriteFile(bug[0], []byte(strings.Replace(base, bug[1], bug[2], 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		files["mutants/"+name+".patch"] = name + "\n\nWhy it matters.\n\nCheck: false\n\n" + git("diff")
		git("checkout", "-q", ".")
	}
	files["f.txt"] = "zero\n" + strings.NewReplacer("three", "3", "nine", "NINE").Replace(base)
	if err := os.Mkdir("mutants", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func refreshAdd(t *testing.T) {
	t.Helper()
	if out, err := exec.Command("git", "add", "f.txt").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestRefresh(t *testing.T) {
	read := func(name string) string {
		data, err := os.ReadFile("mutants/" + name + ".patch")
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	refreshRepo(t)
	stale, changed := read("stale"), read("changed")

	code, out := commandExec(t, "refresh")
	for _, want := range []string{
		"REFUSED  mutants/changed.patch: changed\n    f.txt: the lines of the bug changed",
		"stale    mutants/stale.patch: stale\n    was f.txt:5\n    now f.txt:6\n",
		"\n-five\n+5\n", "1 of 3 fit, 1 stale, 1 refused\nNothing is written.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if code != 1 || read("stale") != stale {
		t.Errorf("exit status %d, and the patch is now:\n%s", code, read("stale"))
	}
	if code, out := commandExec(t, "refresh", "--run", "stale"); code != 1 || !strings.Contains(out, "0 of 1 fit, 1 stale") {
		t.Errorf("exit status %d:\n%s", code, out)
	}

	// The next refresh needs the version that a patch is made for.
	if code, out := commandExec(t, "refresh", "--write", "mutants/stale.patch"); code != 1 || !strings.Contains(out, "run git add on it first") || read("stale") != stale {
		t.Errorf("exit status %d:\n%s", code, out)
	}
	refreshAdd(t)

	code, out = commandExec(t, "refresh", "--write")
	text, _, _ := strings.Cut(stale, "diff --git")
	if now := read("stale"); code != 1 || !strings.HasPrefix(now, text) || now == stale || !strings.Contains(out, "are written") {
		t.Errorf("exit status %d:\n%s\nthe patch is now:\n%s", code, out, now)
	}
	if info, err := os.Stat("mutants/stale.patch"); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", info.Mode(), err)
	}
	if read("changed") != changed {
		t.Error("a refused patch was changed")
	}
	if code, out := commandExec(t, "refresh", "mutants/stale.patch", "mutants/fits.patch"); code != 0 || out != "2 of 2 fit, 0 stale, 0 refused\n" {
		t.Errorf("exit status %d:\n%s", code, out)
	}
}

func TestRefreshErrors(t *testing.T) {
	refreshRepo(t)
	for _, args := range [][]string{
		{"refresh", "none"},
		{"refresh", "--run", "("},
		{"refresh", "--run", "no such mutant"},
		{"refresh", "--jobs", "2"},
		{"--run", "stale", "refresh"},
		{"--list", "refresh"},
	} {
		if code, out := commandExec(t, args...); code != 2 {
			t.Errorf("%v: exit status %d:\n%s", args, code, out)
		}
	}
	t.Run("in a subfolder", func(t *testing.T) {
		t.Chdir("mutants")
		if code, out := commandExec(t, "refresh", "."); code != 2 || !strings.Contains(out, "at the root") {
			t.Errorf("exit status %d:\n%s", code, out)
		}
	})
	refreshAdd(t)
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	for name, mode := range map[string]os.FileMode{"mutants": 0o500, "mutants/stale.patch": 0o400, "f.txt": 0} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(name, mode); err != nil {
			t.Fatal(err)
		}
		if code, out := commandExec(t, "refresh", "--write"); code != 2 || !strings.Contains(out, "permission denied") {
			t.Errorf("%s: exit status %d:\n%s", name, code, out)
		}
		if err := os.Chmod(name, info.Mode()); err != nil {
			t.Fatal(err)
		}
	}
}

// A link to a patch stays a link, and a patch that changed since it was read stays
// as it is.
func TestRefreshWrite(t *testing.T) {
	refreshRepo(t)
	if err := errors.Join(os.Rename("mutants/stale.patch", "real"), os.Symlink("../real", "mutants/stale.patch")); err != nil {
		t.Fatal(err)
	}
	refreshAdd(t)
	mutants, err := mutant.Load([]string{"mutants/stale.patch"})
	if err != nil {
		t.Fatal(err)
	}
	if code, out := commandExec(t, "refresh", "--write", "mutants/stale.patch"); code != 0 {
		t.Errorf("exit status %d:\n%s", code, out)
	}
	if info, err := os.Lstat("mutants/stale.patch"); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is gone: %v, %v", info, err)
	}
	if err := refreshWrite(mutants[0], []byte("x")); err == nil || !strings.Contains(err.Error(), "changed in the meantime") {
		t.Errorf("got %v", err)
	}
	if err := os.Remove("real"); err != nil {
		t.Fatal(err)
	}
	if err := refreshWrite(mutants[0], []byte("x")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("got %v", err)
	}
}
