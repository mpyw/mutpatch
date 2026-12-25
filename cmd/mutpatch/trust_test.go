package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// trustGo is a module whose func unused no test runs, and a bug in it. A check
// that catches the bug does so for a reason that is not the bug.
func trustGo(check string, more map[string]string) map[string]string {
	files := map[string]string{
		"go.mod":    "module example.com/x\n\ngo 1.27\n",
		"x.go":      "package x\n\nfunc unused() int { return 1 }\n",
		"y.go":      "package x\n\nfunc used() int { return 1 }\n",
		"x_test.go": "package x\n\nimport \"testing\"\n\nfunc Test(t *testing.T) {\n\tif used() != 1 {\n\t\tt.Error()\n\t}\n}\n",
		"mutants/1.patch": "a bug in unused\n\nCheck: " + check + "\n\ndiff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1,3 +1,3 @@\n package x\n \n" +
			"-func unused() int { return 1 }\n+func unused() int { return 2 }\n",
	}
	for name, text := range more {
		files[name] = text
	}
	return files
}

// Nothing here is the bug's doing, so nothing may say caught.
func TestNotCaught(t *testing.T) {
	broken := strings.Replace(trustGo("CHECK", nil)["mutants/1.patch"], "return 2 }", "return \"\" }", 1)
	for name, tt := range map[string]struct {
		files map[string]string
		env   map[string]string
		want  string
	}{
		"the test compares the source with what is compiled": {files: trustGo("go test .", map[string]string{
			"x.go": "package x\n\nfunc unused() int { return 1 }\n",
			"x_test.go": "package x\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"strings\"\n\t\"testing\"\n)\n\nfunc Test(t *testing.T) {\n\tsrc, _ := os.ReadFile(\"x.go\")\n" +
				"\tif !strings.Contains(string(src), fmt.Sprintf(\"return %d\", unused())) {\n\t\tt.Error()\n\t}\n}\n",
		}), want: "MISSED"},
		"the tests write to one file": {files: trustGo("test ! -e lock && touch lock && sleep 0.3 && rm lock && go test .", map[string]string{
			"mutants/2.patch": strings.Replace(trustGo("test ! -e lock && touch lock && sleep 0.3 && rm lock && go test .", nil)["mutants/1.patch"], "return 2", "return 3", 1),
			"mutants/3.patch": strings.Replace(trustGo("test ! -e lock && touch lock && sleep 0.3 && rm lock && go test .", nil)["mutants/1.patch"], "return 2", "return 4", 1),
		}), want: "MISSED"},
		"the tests write to one file through an overlay": {files: trustGo("test ! -e lock && touch lock && sleep 0.3 && rm lock && go test .", map[string]string{
			".mutpatch.yaml":  "checks: [{match: go test, packages: [.], overlay: true}]\n",
			"mutants/2.patch": strings.Replace(trustGo("test ! -e lock && touch lock && sleep 0.3 && rm lock && go test .", nil)["mutants/1.patch"], "return 2", "return 3", 1),
			"mutants/3.patch": strings.Replace(trustGo("test ! -e lock && touch lock && sleep 0.3 && rm lock && go test .", nil)["mutants/1.patch"], "return 2", "return 4", 1),
		}), want: "MISSED"},
		"a test binary is killed": {files: trustGo("go test .", map[string]string{
			"x_test.go": "package x\n\nimport (\n\t\"os\"\n\t\"syscall\"\n\t\"testing\"\n)\n\nfunc Test(t *testing.T) {\n\tif unused() != 1 {\n\t\t_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)\n\t\tselect {}\n\t}\n}\n",
		}), want: "INCONCLUSIVE"},
		"the build of the settings fails": {files: trustGo("go test .", map[string]string{".mutpatch.yaml": "build: echo no model; false\n"}), want: "BROKEN"},
		"the patch does not apply to an overlay": {files: trustGo("go test .", map[string]string{
			".mutpatch.yaml": "checks: [{match: go test, packages: [.], overlay: true}]\n",
			"x.go":           "package x\n\nfunc unused() int { return 7 }\n",
		}), want: "INCONCLUSIVE"},
		"a quote in the path of an overlay": {files: trustGo("go test .", map[string]string{
			".mutpatch.yaml": "checks: [{match: go test, packages: [.], overlay: true}]\n",
		}), env: map[string]string{"MUTPATCH_CACHE_DIR": "o'brien"}, want: "MISSED"},
		"the check asks git for changes": {files: trustGo(`git diff --exit-code && test -z "$(git status --porcelain)"`, nil), want: "MISSED"},
		"the check is killed":            {files: trustGo("grep -q 'return 1' x.go || kill -9 $$", nil), want: "INCONCLUSIVE"},
		"a child of the check is killed": {files: trustGo("grep -q 'return 1' x.go || sh -c 'kill -9 $$'", nil), want: "INCONCLUSIVE"},
		"a tool is missing":              {files: trustGo("grep -q 'return 1' x.go || no-such-tool", nil), want: "INCONCLUSIVE"},
		"a process stays behind":         {files: trustGo("grep -q 'return 1' x.go || sleep 30 &", nil), want: "MISSED"},
		"go test -json does not build":   {files: trustGo("", map[string]string{"mutants/1.patch": strings.Replace(broken, "CHECK", "go test -json .", 1)}), want: "BROKEN"},
		"go build does not build":        {files: trustGo("", map[string]string{"mutants/1.patch": strings.Replace(broken, "CHECK", "go build ./... && go test .", 1)}), want: "BROKEN"},
		"go vet does not build":          {files: trustGo("", map[string]string{"mutants/1.patch": strings.Replace(broken, "CHECK", "go vet .", 1)}), want: "BROKEN"},
		"a quote in the cache folder":    {files: trustGo("go test .", nil), env: map[string]string{"MUTPATCH_CACHE_DIR": "o'brien"}, want: "MISSED"},
		"no folder for temporary files":  {files: trustGo("true", nil), env: map[string]string{"TMPDIR": "none"}, want: "BROKEN"},
		"a space in the cache folder":    {files: trustGo("go test .", nil), env: map[string]string{"MUTPATCH_CACHE_DIR": "a b"}, want: "MISSED"},
	} {
		t.Run(name, func(t *testing.T) {
			commandRepo(t, tt.files)
			t.Setenv("GOFLAGS", "")
			for key, value := range tt.env {
				t.Setenv(key, filepath.Join(t.TempDir(), value))
			}
			code, out := commandExec(t, "--timeout", "20s")
			if code != 1 || strings.Contains(out, "  caught  ") || !strings.Contains(out, "  "+tt.want+"  ") {
				t.Errorf("exit %d, want %s in:\n%s", code, tt.want, out)
			}
		})
	}
}

// What a build makes from a file of the first bug must not reach the second.
func TestBuildThatOnlyAddsDoesNotLeak(t *testing.T) {
	commandRepo(t, map[string]string{
		".gitignore":     "out/\n",
		".mutpatch.yaml": "build: mkdir -p out && for f in *.part; do cp $f out/; done\n",
		"a.part":         "a\n",
		"f.txt":          "good\n",
		"mutants/1.patch": "a part more\n\nCheck: test $(ls out | wc -l) -eq 1\n\ndiff --git a/b.part b/b.part\nnew file mode 100644\n" +
			"--- /dev/null\n+++ b/b.part\n@@ -0,0 +1 @@\n+b\n",
		"mutants/2.patch": commandPatch("Check: test $(ls out | wc -l) -eq 1", "good", "bad"),
	})
	if _, out := commandExec(t, "-j", "1"); !strings.Contains(out, "MISSED        mutants/2.patch") {
		t.Errorf("want 2 MISSED in:\n%s", out)
	}
}

// The first check edits the checkout, which the second must not see.
func TestEditDuringARunIsNotSeen(t *testing.T) {
	dir := commandRepo(t, map[string]string{
		".mutpatch.yaml":  "checks: [{match: sh check.sh, files: [check.sh, f.txt]}]\n",
		"check.sh":        "test -f f.txt\n",
		"f.txt":           "good\n",
		"mutants/1.patch": commandPatch(`Check: echo false >"$CHECKOUT/check.sh"`, "good", "bad"),
		"mutants/2.patch": commandPatch("Check: sh check.sh", "good", "bad"),
	})
	t.Setenv("CHECKOUT", dir)
	if _, out := commandExec(t, "-j", "1"); !strings.Contains(out, "MISSED        mutants/2.patch") {
		t.Errorf("want 2 MISSED in:\n%s", out)
	}
}

func TestGoTestCacheIsOff(t *testing.T) {
	commandRepo(t, trustGo("go test .", map[string]string{
		"data.txt":        "good\n",
		"x_test.go":       "package x\n\nimport (\n\t\"os/exec\"\n\t\"testing\"\n)\n\nfunc Test(t *testing.T) {\n\tif exec.Command(\"grep\", \"-q\", \"good\", \"data.txt\").Run() != nil {\n\t\tt.Error()\n\t}\n}\n",
		"mutants/1.patch": strings.ReplaceAll(commandPatch("Check: go test .", "good", "bad"), "f.txt", "data.txt"),
	}))
	t.Setenv("GOFLAGS", "")
	if code, out := commandExec(t, "-j", "1"); code != 0 {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

func TestSubmoduleIsCopied(t *testing.T) {
	commandRepo(t, map[string]string{
		"f.txt":           "good\n",
		"sub/g.txt":       "good\n",
		"mutants/1.patch": commandPatch("Check: grep -q good sub/g.txt && grep -q good f.txt", "good", "bad"),
	})
	for _, args := range [][]string{
		{"-C", "sub", "init", "-q"}, {"-C", "sub", "add", "."},
		{"-C", "sub", "-c", "user.name=x", "-c", "user.email=x@localhost", "-c", "commit.gpgsign=false", "commit", "-qm", "x"},
		{"add", "sub", "f.txt"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	if code, out := commandExec(t); code != 0 {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if err := os.WriteFile("sub/g.txt", []byte("good too\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, out := commandExec(t); strings.Contains(out, "cached") {
		t.Errorf("an edit in the submodule changed nothing:\n%s", out)
	}
}

// go list may write go.mod, so it must not run in the checkout.
func TestCheckoutIsOnlyRead(t *testing.T) {
	files := trustGo("go test .", map[string]string{
		".mutpatch.yaml": "checks: [{match: go test, packages: [.]}]\n",
		"go.mod":         "module example.com/x\n\ngo 1.27\n\nreplace example.com/dep => ./dep\n",
		"dep/go.mod":     "module example.com/dep\n\ngo 1.27\n",
		"dep/dep.go":     "package dep\n",
		"y.go":           "package x\n\nimport _ \"example.com/dep\"\n\nfunc used() int { return 1 }\n",
	})
	commandRepo(t, files)
	t.Setenv("GOFLAGS", "-mod=mod")
	_, out := commandExec(t)
	if data, _ := os.ReadFile("go.mod"); string(data) != files["go.mod"] {
		t.Errorf("go.mod is now:\n%s\n%s", data, out)
	}
}

func TestCopyMergesWithTrackedFiles(t *testing.T) {
	commandRepo(t, map[string]string{
		".gitignore":      "lib/out\n",
		".mutpatch.yaml":  "copy: [lib]\n",
		"lib/out":         "",
		"lib/kept":        "",
		"f.txt":           "good\n",
		"mutants/1.patch": commandPatch("Check: test -e lib/out && test ! -e lib/lib && grep -q good f.txt", "good", "bad"),
	})
	if code, out := commandExec(t); code != 0 {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

// A folder that the check locks must stop neither this run nor the next.
func TestLockedFolder(t *testing.T) {
	commandRepo(t, map[string]string{
		"d/f":             "",
		"f.txt":           "good\n",
		"mutants/1.patch": commandPatch("Check: chmod 000 d; grep -q good f.txt", "good", "bad"),
	})
	for range 2 {
		if code, out := commandExec(t, "--no-cache"); code != 0 {
			t.Errorf("exit %d:\n%s", code, out)
		}
	}
}

func TestPatchOutsideOfTheCheckout(t *testing.T) {
	commandRepo(t, map[string]string{
		"f.txt":           "good\n",
		"mutants/1.patch": strings.ReplaceAll(commandPatch("Check: true", "good", "bad"), "f.txt", "../f.go"),
	})
	if code, out := commandExec(t); code != 2 || !strings.Contains(out, "outside") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

// A run that was killed can leave a check that goes on writing.
func TestNextRunAfterAKill(t *testing.T) {
	commandRepo(t, map[string]string{
		"f.txt":           "good\n",
		"mutants/1.patch": commandPatch(`Check: if test -e "$FIRST"; then rm "$FIRST"; sleep 2; echo bad >"$PWD/f.txt"; else sleep 3; grep -q good f.txt; fi`, "good", "good too"),
	})
	first := filepath.Join(t.TempDir(), "first")
	t.Setenv("FIRST", first)
	if err := os.WriteFile(first, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-j", "1")
	cmd.Env = append(os.Environ(), "MUTPATCH_TEST_MAIN=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if _, err := os.Stat(first); err != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if _, out := commandExec(t, "-j", "1"); !strings.Contains(out, "MISSED") {
		t.Errorf("want MISSED in:\n%s", out)
	}
}

// Go code goes through the overlay when the check allows it. The rest does not.
func TestOverlay(t *testing.T) {
	bug := func(name, check, from, to string) string {
		text := strings.ReplaceAll(commandPatch("Check: "+check, from, to), "f.txt", name)
		return text
	}
	commandRepo(t, map[string]string{
		".mutpatch.yaml":  "checks: [{match: go, packages: [.], files: [data.txt], overlay: true}]\n",
		"go.mod":          "module example.com/x\n\ngo 1.27\n",
		"x.go":            "package x; const one = 1\n",
		"data.txt":        "good\n",
		"x_test.go":       "package x\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc Test(t *testing.T) {\n\tif data, _ := os.ReadFile(\"data.txt\"); one != 1 || string(data) != \"good\\n\" {\n\t\tt.Error()\n\t}\n}\n",
		"mutants/1.patch": bug("x.go", "go test .", "package x; const one = 1", "package x; const one = 2"),
		"mutants/2.patch": bug("data.txt", "go test .", "good", "bad"),
		"mutants/3.patch": bug("x.go", "! grep -q 2 x.go # go", "package x; const one = 1", "package x; const one = 2"),
		"mutants/4.patch": "a file is gone\n\nCheck: go vet .\nExpect: undefined: one\n\ndiff --git a/x.go b/x.go\ndeleted file mode 100644\n--- a/x.go\n+++ /dev/null\n@@ -1 +0,0 @@\n-package x; const one = 1\n",
	})
	code, out := commandExec(t)
	for name, want := range map[string]bool{"1": true, "2": false, "3": false, "4": true} {
		_, line, _ := strings.Cut(out, "caught        mutants/"+name+".patch")
		line, _, _ = strings.Cut(line, "\n")
		if code != 0 || line == "" || strings.HasSuffix(line, " via overlay") != want {
			t.Errorf("%s: exit %d, want overlay %v in:\n%s", name, code, want, out)
		}
	}
}
