package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// commandRepo makes a git repository of the files, and changes to it.
//
//declscope:shared // all tests of the command use it
func commandRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("MUTPATCH_CACHE_DIR", t.TempDir())
	t.Setenv("NO_COLOR", "1") // GitHub Actions gets colors otherwise
	for name, text := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("git", "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return dir
}

// commandExec runs mutpatch, and returns its exit status and what it printed.
//
//declscope:shared // all tests of the command use it
func commandExec(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := runCommand(t.Context(), append([]string{"mutpatch"}, args...), &out, &out)
	return code, out.String()
}

// commandPatch is a mutant that turns the only line of f.txt from from to to.
//
//declscope:shared // all tests of the command use it
func commandPatch(trailers, from, to string) string {
	return "a bug\n\n" + trailers + "\n\ndiff --git a/f.txt b/f.txt\n--- a/f.txt\n+++ b/f.txt\n@@ -1 +1 @@\n-" + from + "\n+" + to + "\n"
}

func TestOutcomes(t *testing.T) {
	for name, tt := range map[string]struct {
		patch string
		want  string
		code  int
	}{
		"caught":                {commandPatch("Check: grep -q good f.txt", "good", "bad"), "caught", 0},
		"missed":                {commandPatch("Check: test -f f.txt", "good", "bad"), "MISSED", 1},
		"open":                  {commandPatch("Check: test -f f.txt\nOpen: #1", "good", "bad"), "open", 0},
		"expected":              {commandPatch("Check: cat f.txt; grep -q good f.txt\nExpect: ^bad$", "good", "bad"), "caught", 0},
		"not as expected":       {commandPatch("Check: cat f.txt; grep -q good f.txt\nExpect: ^ba$", "good", "bad"), "nothing that Expect matches", 1},
		"stale":                 {commandPatch("Check: grep -q good f.txt\nOpen: #1", "good", "bad"), "STALE", 1},
		"does not apply":        {commandPatch("Check: grep -q good f.txt", "other", "bad"), "does not apply", 1},
		"check fails anyway":    {commandPatch("Check: false", "good", "bad"), "fails with no bug seeded", 1},
		"bug does not build":    {commandPatch("Check: true\nBuild: grep -q good f.txt", "good", "bad"), "does not build", 1},
		"go says build failed":  {commandPatch(`Check: grep -q good f.txt || { printf 'FAIL\tx [build failed]\n'; exit 1; }`, "good", "bad"), "does not build", 1},
		"timeout":               {commandPatch("Check: grep -q good f.txt || sleep 60", "good", "bad"), "timed out", 1},
		"go says a test did so": {commandPatch(`Check: grep -q good f.txt || { echo 'panic: test timed out after 1s'; exit 1; }`, "good", "bad"), "timed out", 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// t.Chdir forbids parallel tests, so each runs the command itself.
			dir := t.TempDir()
			write := func(name, text string) {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			write("f.txt", "good\n")
			write("m.patch", tt.patch)
			if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			cmd := exec.Command(os.Args[0], "--timeout", "2s", "m.patch")
			cmd.Dir, cmd.Env = dir, append(os.Environ(), "MUTPATCH_TEST_MAIN=1", "MUTPATCH_CACHE_DIR="+t.TempDir())
			out, _ := cmd.CombinedOutput()
			if code := cmd.ProcessState.ExitCode(); code != tt.code || !strings.Contains(string(out), tt.want) {
				t.Errorf("exit %d, want %d, and %q in:\n%s", code, tt.code, tt.want, out)
			}
			if data, _ := os.ReadFile(filepath.Join(dir, "f.txt")); string(data) != "good\n" {
				t.Errorf("the checkout has %q", data)
			}
		})
	}
}

// One worker runs all three mutants. The first bug, and what its check wrote, must
// not reach the others, ignored files included.
func TestSlotsShareNothing(t *testing.T) {
	commandRepo(t, map[string]string{
		".gitignore":         "cache\n",
		"f.txt":              "good\n",
		"mutants/1.patch":    commandPatch("Check: touch cache litter; grep -q good f.txt", "good", "bad"),
		"mutants/2.patch":    commandPatch("Check: test ! -e litter && test ! -e cache && grep -q good f.txt", "good", "worse"),
		"mutants/note.txt":   "not a mutant",
		"mutants/3/x.patch":  commandPatch("Check: ! grep -q bad f.txt", "good", "worse and bad"),
		"mutants/3/README.x": "",
	})
	if code, out := commandExec(t, "-j", "1"); code != 0 || !strings.Contains(out, "3 of 3 caught") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if _, err := os.Stat("litter"); err == nil {
		t.Error("a check wrote to the checkout")
	}
}

func TestConfig(t *testing.T) {
	commandRepo(t, map[string]string{
		".gitignore":      "out/\n",
		"out/model":       "v1\n",
		"f.txt":           "good\n",
		".mutpatch.yaml":  "build: cp f.txt out/built\ncopy: [out/model]\nenv: {MODEL: $MUTPATCH_ROOT/out/model}\n",
		"mutants/1.patch": commandPatch(`Check: test "$MODEL" = "$PWD/out/model" && test -f "$MODEL" && grep -q good out/built`, "good", "bad"),
	})
	if code, out := commandExec(t); code != 0 {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if err := os.WriteFile(".mutpatch.yaml", []byte("biuld: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := commandExec(t); code != 2 || !strings.Contains(out, "biuld") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

// A git hook sets GIT_DIR. The slots must not reset the repository it names.
func TestGitVariablesAreIgnored(t *testing.T) {
	dir := commandRepo(t, map[string]string{
		"f.txt":           "good\n",
		"mutants/1.patch": commandPatch("Check: grep -q good f.txt", "good", "bad"),
	})
	t.Setenv("GIT_DIR", filepath.Join(dir, ".git"))
	t.Setenv("GIT_WORK_TREE", dir)
	if code, out := commandExec(t); code != 0 {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if out, err := exec.Command("git", "rev-parse", "--verify", "HEAD").CombinedOutput(); err == nil {
		t.Errorf("a slot committed to the user's repository: %s", out)
	}
}

func TestChoose(t *testing.T) {
	commandRepo(t, map[string]string{
		"f.txt":     "good\n",
		"m/1.patch": commandPatch("Check: true", "good", "one"),
		"m/2.patch": commandPatch("Check: true", "good", "two"),
		"m/3.patch": commandPatch("Check: true", "good", "three"),
	})
	for _, tt := range []struct {
		args []string
		want string
		code int
	}{
		{[]string{"--run", "two"}, "m/2.patch: a bug\n", 0},
		{[]string{"--run", "none"}, "mutpatch: no mutant to run\n", 2},
		{[]string{"--shard", "3/2"}, `mutpatch: --shard is "3/2", not k/n with 1 <= k <= n, such as 2/4` + "\n", 2},
	} {
		if code, out := commandExec(t, append(tt.args, "--list", "m")...); code != tt.code || out != tt.want {
			t.Errorf("%v: exit %d, %q", tt.args, code, out)
		}
	}
}

// Each mutant is in one shard, and stays there when others come. A shard without
// any passes, or a matrix would fail for having many jobs.
func TestShards(t *testing.T) {
	files := map[string]string{"f.txt": "good\n"}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		files["mutants/"+name+".patch"] = commandPatch("Check: grep -q good f.txt", "good", name)
	}
	commandRepo(t, files)
	shards := func(n int) map[string]int {
		of := map[string]int{}
		for k := 1; k <= n; k++ {
			code, out := commandExec(t, "--list", "--shard", fmt.Sprintf("%d/%d", k, n))
			if code != 0 {
				t.Errorf("shard %d/%d: exit %d:\n%s", k, n, code, out)
			}
			for line := range strings.Lines(out) {
				if of[line] != 0 {
					t.Errorf("%q is in shards %d and %d", line, of[line], k)
				}
				of[line] = k
			}
		}
		return of
	}
	before := shards(3)
	if len(before) != 6 {
		t.Errorf("%d of 6 mutants are in a shard: %v", len(before), before)
	}
	if err := os.WriteFile("mutants/0.patch", []byte(files["mutants/a.patch"]), 0o644); err != nil {
		t.Fatal(err)
	}
	after := shards(3)
	for line, k := range before {
		if after[line] != k {
			t.Errorf("a new mutant moved %q from shard %d to %d", line, k, after[line])
		}
	}
	empty := 0
	for k := 1; k <= 20; k++ {
		code, out := commandExec(t, "--shard", fmt.Sprintf("%d/20", k))
		if code != 0 {
			t.Errorf("shard %d/20: exit %d:\n%s", k, code, out)
		}
		if strings.Contains(out, "\n0 of 0 caught") {
			empty++
		}
	}
	if empty == 0 {
		t.Error("no shard is empty, so nothing shows that one passes")
	}
}

func TestInterrupt(t *testing.T) {
	commandRepo(t, map[string]string{"f.txt": "good\n", "mutants/1.patch": commandPatch("Check: sleep 60", "good", "bad")})
	tmp := filepath.Join(os.Getenv("MUTPATCH_CACHE_DIR"), "work")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var out bytes.Buffer
	if code := runCommand(ctx, []string{"mutpatch"}, &out, &out); code != 2 {
		t.Errorf("exit %d:\n%s", code, out.String())
	}
	if left, err := filepath.Glob(filepath.Join(tmp, "*")); err != nil || len(left) != 1 || filepath.Ext(left[0]) != ".lock" {
		t.Errorf("left behind: %v", left)
	}
}

func TestUsageError(t *testing.T) {
	commandRepo(t, nil)
	for _, args := range [][]string{{"--none"}, {"--jobs", "0"}, {"--jobs", "x"}, {"missing"}} {
		if code, out := commandExec(t, args...); code != 2 || !strings.HasPrefix(out, "mutpatch: ") {
			t.Errorf("%v: exit %d, %q", args, code, out)
		}
	}
}

// A real go test: it names the tests that catch the bug, or with --fail-fast
// only the first.
func TestGoTest(t *testing.T) {
	commandRepo(t, map[string]string{
		"go.mod": "module example.com/x\n\ngo 1.27\n",
		"x.go":   "package x\n\nfunc one() int { return 1 }\n",
		"x_test.go": `package x

import "testing"

func TestA(t *testing.T) {
	t.Run("ok", func(t *testing.T) {})
	t.Run("one", func(t *testing.T) {
		if one() != 1 {
			t.Error("not 1")
		}
	})
}

func TestB(t *testing.T) {
	if one() != 1 {
		t.Error("not 1")
	}
}
`,
		"mutants/1.patch": "one is two\n\nCheck: go test -count=1 .\n\n" +
			"diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1,3 +1,3 @@\n package x\n \n" +
			"-func one() int { return 1 }\n+func one() int { return 2 }\n",
		"broken/1.patch": "one is a string\n\nCheck: go test -count=1 .\n\n" +
			"diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1,3 +1,3 @@\n package x\n \n" +
			"-func one() int { return 1 }\n+func one() int { return \"\" }\n",
	})
	for _, tt := range []struct {
		args []string
		want string
		code int
	}{
		{nil, "mutants/1.patch: one is two  by TestA/one, TestB  ", 0},
		{[]string{"--fail-fast"}, "one is two  by TestA/one  ", 0},
		{[]string{"broken"}, "BROKEN", 1},
	} {
		if code, out := commandExec(t, tt.args...); code != tt.code || !strings.Contains(out, tt.want) {
			t.Errorf("%v: exit %d, want %q in:\n%s", tt.args, code, tt.want, out)
		}
	}
}

// The processes that a check started must not go on after its timeout.
func TestTimeoutKillsChildren(t *testing.T) {
	late := filepath.Join(t.TempDir(), "late")
	t.Setenv("LATE", late)
	commandRepo(t, map[string]string{
		"f.txt":           "good\n",
		"mutants/1.patch": commandPatch(`Check: grep -q good f.txt || { (sleep 3; touch "$LATE") & wait; }`, "good", "bad"),
	})
	if code, out := commandExec(t, "--timeout", "1s"); code != 1 || !strings.Contains(out, "timed out") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	time.Sleep(3 * time.Second)
	if _, err := os.Stat(late); err == nil {
		t.Error("a child of the check outlived its timeout")
	}
}

func TestReport(t *testing.T) {
	commandRepo(t, map[string]string{
		"f.txt":           "good\n",
		"mutants/1.patch": commandPatch("Check: for i in 1 2 3 4; do echo \"--- FAIL: Test$i\"; done; grep -q good f.txt", "good", "bad"),
		"mutants/2.patch": commandPatch("Check: true", "good", "bad"),
		"mutants/3.patch": commandPatch("Check: false", "good", "bad"),
	})
	t.Setenv("GITHUB_ACTIONS", "true")
	_, plain := commandExec(t)
	t.Setenv("NO_COLOR", "")
	_, colored := commandExec(t)
	for _, want := range []string{"\033[32mcaught", "\033[1;31mMISSED", "\033[33mBROKEN", "by Test1, Test2, Test3 and 1 more"} {
		if !strings.Contains(colored, want) {
			t.Errorf("no %q in:\n%s", want, colored)
		}
	}
	// A file is no terminal.
	t.Setenv("GITHUB_ACTIONS", "")
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	runCommand(t.Context(), []string{"mutpatch"}, file, file)
	if data, err := os.ReadFile(file.Name()); err != nil || !strings.Contains(string(data), "caught") || strings.Contains(string(data), "\033") {
		t.Errorf("%v in the file:\n%s", err, data)
	}
	if err := file.Close(); err != nil {
		t.Error(err)
	}
	if strings.Contains(plain, "\033") {
		t.Errorf("colors in spite of NO_COLOR:\n%s", plain)
	}
}

// Each step changes one thing, and says which mutants must run again.
func TestCache(t *testing.T) {
	mutant := func(name, dir, bug string) string {
		return name + "\n\nCheck: go test -count=1 ./" + dir + "\n\ndiff --git a/" + dir + "/x.go b/" + dir + "/x.go\n--- a/" + dir + "/x.go\n+++ b/" + dir +
			"/x.go\n@@ -1,3 +1,3 @@\n package " + dir + "\n \n-func one() int { return 1 }\n+func one() int { return " + bug + " }\n"
	}
	test := func(dir, imports, body string) string {
		return "package " + dir + "\n\nimport (\n\t\"testing\"\n" + imports + ")\n\nfunc Test(t *testing.T) {\n" + body + "\tif one() != 1 {\n\t\tt.Error()\n\t}\n}\n"
	}
	commandRepo(t, map[string]string{
		".mutpatch.yaml":  "checks:\n  - match: ^go test -count=1 \\./(\\S+)$\n    packages: [./$1]\n    files: [fixtures/$1]\n",
		"go.mod":          "module example.com/x\n\ngo 1.27\n",
		"README.md":       "",
		"mise.toml":       "[tools]\n\"github:mpyw/mutpatch\" = \"0.1.1\"\ngo = \"1.27.3\"\n",
		"dep/dep.go":      "package dep\n",
		"a/x.go":          "package a\n\nfunc one() int { return 1 }\n",
		"a/x_test.go":     test("a", "\t_ \"example.com/x/dep\"\n", ""),
		"a/testdata/f":    "",
		"b/x.go":          "package b\n\nfunc one() int { return 1 }\n",
		"b/x_test.go":     test("b", "\t\"os\"\n", "\tif _, err := os.Stat(\"../fixtures/b/f\"); err != nil {\n\t\tt.Fatal(err)\n\t}\n"),
		"fixtures/b/f":    "",
		"mutants/a.patch": mutant("a", "a", "2"),
		"mutants/b.patch": mutant("b", "b", "2"),
	})
	for _, step := range []struct {
		name, file, text string
		args             []string
		cached           int
	}{
		{name: "first run"},
		{name: "nothing changed", cached: 2},
		{name: "a file that no check reads", file: "README.md", text: "x", cached: 2},
		{name: "the version of mutpatch", file: "mise.toml", text: "[tools]\n\"github:mpyw/mutpatch\" = \"0.2.0\"\ngo = \"1.27.3\"\n", cached: 2},
		{name: "a dependency of a", file: "dep/dep.go", text: "package dep\n\nconst A = 1\n", cached: 1},
		{name: "testdata of a", file: "a/testdata/f", text: "x", cached: 1},
		{name: "a fixture of b", file: "fixtures/b/f", text: "x", cached: 1},
		{name: "a new mutant's file", file: "mutants/c.patch", text: mutant("c", "b", "3"), cached: 2},
		{name: "the name of a mutant", file: "mutants/a.patch", text: mutant("other", "a", "2"), cached: 3},
		{name: "go.mod", file: "go.mod", text: "module example.com/x\n\ngo 1.26\n"},
		{name: "the version of a tool", file: "mise.toml", text: "[tools]\ngo = \"1.27.2\"\n"},
		{name: "asked for none", args: []string{"--no-cache"}},
	} {
		if step.file != "" {
			if err := os.WriteFile(step.file, []byte(step.text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		code, out := commandExec(t, step.args...)
		if n := strings.Count(out, "  cached\n"); code != 0 || n != step.cached {
			t.Errorf("%s: exit %d, %d cached, want %d:\n%s", step.name, code, n, step.cached, out)
		}
	}
}

// A check gets only its inputs, so a missing one shows instead of going stale.
func TestInputsLeaveOutTheRest(t *testing.T) {
	commandRepo(t, map[string]string{
		".mutpatch.yaml":  "checks:\n  - match: f\n    files: [f.txt]\n  - match: g\n    files: [g.txt]\n",
		"f.txt":           "good\n",
		"g.txt":           "",
		"mutants/1.patch": commandPatch("Check: test -e g.txt && grep -q good f.txt", "good", "bad"),
		"mutants/2.patch": commandPatch("Check: test -e g.txt", "good", "bad"),
	})
	code, out := commandExec(t)
	for _, want := range []string{"It ran with only the files that checks", "the bug is in f.txt, which is not among the inputs"} {
		if code != 1 || !strings.Contains(out, want) {
			t.Errorf("exit %d, want %q in:\n%s", code, want, out)
		}
	}
}

// Without inputs, a check reads every file but the mutants.
func TestCacheWithoutInputs(t *testing.T) {
	commandRepo(t, map[string]string{
		"f.txt":           "good\n",
		"mutants/1.patch": commandPatch("Check: grep -q good f.txt", "good", "bad"),
	})
	for _, step := range []struct {
		file, text string
		cached     int
	}{
		{"mutants/1.patch", commandPatch("Check: grep -q good f.txt", "good", "bad"), 0},
		{"mutants/2.patch", commandPatch("Check: grep -q good f.txt", "good", "worse"), 1},
		{"other.txt", "", 0},
		{"mutants/2.patch", commandPatch("Check: grep -q good f.txt\nExpect: ^$", "good", "worse"), 1},
	} {
		if err := os.WriteFile(step.file, []byte(step.text), 0o644); err != nil {
			t.Fatal(err)
		}
		_, out := commandExec(t)
		if n := strings.Count(out, "  cached\n"); n != step.cached {
			t.Errorf("after %s: %d cached, want %d:\n%s", step.file, n, step.cached, out)
		}
	}
}

// vet would report the format, and go test would then run no test.
func TestVetDoesNotJudge(t *testing.T) {
	t.Setenv("GOFLAGS", "") // mutpatch may run this test, with -vet=off
	commandRepo(t, map[string]string{
		"go.mod":    "module example.com/x\n\ngo 1.27\n",
		"x.go":      "package x\n\nimport \"fmt\"\n\nfunc one() string { return fmt.Sprintf(\"%d\", 1) }\n",
		"x_test.go": "package x\n\nimport \"testing\"\n\nfunc Test(t *testing.T) {\n\tif one() != \"1\" {\n\t\tt.Error()\n\t}\n}\n",
		"mutants/1.patch": "the wrong verb\n\nCheck: go vet . || true; go test -count=1 .\n\ndiff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -3,3 +3,3 @@\n import \"fmt\"\n \n" +
			"-func one() string { return fmt.Sprintf(\"%d\", 1) }\n+func one() string { return fmt.Sprintf(\"%s\", 1) }\n",
	})
	if code, out := commandExec(t); code != 0 || !strings.Contains(out, "the wrong verb  by Test  ") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

// A checks a model that it builds with its bug. B must not see that model.
func TestBuildOutputDoesNotReachTheNextMutant(t *testing.T) {
	files := map[string]string{
		".gitignore":      "out/\n",
		".mutpatch.yaml":  "copy: [out]\n",
		"out/model":       "good\n",
		"f.txt":           "good\n",
		"g.txt":           "good\n",
		"mutants/a.patch": commandPatch("Check: grep -q good out/model\nBuild: cp f.txt out/model", "good", "bad"),
		"mutants/b.patch": strings.ReplaceAll(commandPatch("Check: grep -q good out/model", "good", "bad"), "f.txt", "g.txt"),
	}
	for _, build := range []string{"", "build: cp f.txt out/model\n"} {
		files[".mutpatch.yaml"] = "copy: [out]\n" + build
		commandRepo(t, files)
		code, out := commandExec(t, "-j", "1")
		if code != 1 || !strings.Contains(out, "MISSED        mutants/b.patch") || !strings.Contains(out, "caught        mutants/a.patch") {
			t.Errorf("build %q: exit %d:\n%s", build, code, out)
		}
	}
}

func TestChecksInheritBuildAndCopy(t *testing.T) {
	check := "Check: grep -q good f.txt && "
	for rule, want := range map[string]string{
		"":                              "test -e out/a && test -e out/b",
		"    build: touch out/c\n":      "test -e out/a && test ! -e out/b && test -e out/c",
		"    build: ''\n":               "test -e out/a && test ! -e out/b",
		"    build: ''\n    copy: []\n": "test ! -e out",
	} {
		commandRepo(t, map[string]string{
			".gitignore":      "out/\n",
			".mutpatch.yaml":  "copy: [out/a]\nbuild: touch out/b\nchecks:\n  - match: grep\n    files: [f.txt]\n" + rule,
			"out/a":           "",
			"f.txt":           "good\n",
			"mutants/1.patch": commandPatch(check+want, "good", "bad"),
		})
		if code, out := commandExec(t); code != 0 {
			t.Errorf("%q: exit %d:\n%s", rule, code, out)
		}
	}
}

func TestConfigMistakes(t *testing.T) {
	t.Setenv("MUTPATCH_TEST_SET", "x")
	for config, want := range map[string]string{
		"env: {A: $MUTPATCH_TEST_UNSET}":                            "uses $MUTPATCH_TEST_UNSET, which is not set",
		"checks: [{match: a, files: [$1]}]":                         "uses $1, but",
		"checks: [{match: (a), tags: $1x}]":                         "uses $1x, but",
		"checks: [{files: [a]}]":                                    "match is",
		"checks: [{match: (}]":                                      "match is",
		"checks: [{match: a, file: [a]}]":                           "unknown key file\n",
		"env: {A: '^$$MUTPATCH_TEST_SET$$', B: $MUTPATCH_TEST_SET}": "1 of 1 caught",
	} {
		commandRepo(t, map[string]string{
			".mutpatch.yaml":  config + "\n",
			"f.txt":           "good\n",
			"mutants/1.patch": commandPatch(`Check: grep -q good f.txt && test "$A$B" = '^$MUTPATCH_TEST_SET$x'`, "good", "bad"),
		})
		if _, out := commandExec(t); !strings.Contains(out, want) {
			t.Errorf("%s: want %q in:\n%s", config, want, out)
		}
	}
}

// Each check of the rule fails to see its bug when another one runs.
func TestSerial(t *testing.T) {
	lock := t.TempDir() + "/lock"
	files := map[string]string{"f.txt": "good\n", ".mutpatch.yaml": "checks:\n  - match: mkdir\n    serial: true\n"}
	for i := range 6 {
		files[fmt.Sprintf("mutants/%d.patch", i)] = commandPatch(fmt.Sprintf("Check: mkdir %s || exit 0; sleep 0.05; rmdir %s; grep -q good f.txt # %d", lock, lock, i%2), "good", "bad")
		files[fmt.Sprintf("mutants/other%d.patch", i)] = commandPatch("Check: grep -q good f.txt", "good", "bad")
	}
	commandRepo(t, files)
	if code, out := commandExec(t, "--jobs", "6"); code != 0 {
		t.Errorf("exit status %d:\n%s", code, out)
	}
}

// The package is at the root, so all files there are taken for files that it reads.
func TestExclude(t *testing.T) {
	const config = "checks:\n  - match: go test\n    packages: [.]\n    exclude: "
	repo := func(t *testing.T, exclude, body string) {
		commandRepo(t, map[string]string{
			".mutpatch.yaml": config + exclude + "\n",
			"go.mod":         "module example.com/x\n\ngo 1.27\n",
			"README.md":      "", "docs/a/b.md": "", "testdata/README.md": "",
			"x.go":            "package x\n\nfunc one() int { return 1 }\n",
			"x_test.go":       "package x\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc Test(t *testing.T) {\n" + body + "\tif one() != 1 {\n\t\tt.Error()\n\t}\n}\n",
			"mutants/a.patch": "a\n\nCheck: go test -count=1 .\n\ndiff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1,3 +1,3 @@\n package x\n \n-func one() int { return 1 }\n+func one() int { return 2 }\n",
		})
	}
	read := func(name string) string {
		return "\tif _, err := os.ReadFile(\"" + name + "\"); err != nil {\n\t\tt.Fatal(err)\n\t}\n"
	}
	t.Run("keeps results", func(t *testing.T) {
		repo(t, "['*.md', docs]", read("testdata/README.md"))
		for _, step := range []struct {
			file   string
			cached bool
		}{{"README.md", false}, {"README.md", true}, {"docs/a/b.md", true}, {"testdata/README.md", false}} {
			if err := os.WriteFile(step.file, []byte(time.Now().String()), 0o644); err != nil {
				t.Fatal(err)
			}
			if code, out := commandExec(t); code != 0 || strings.Contains(out, "  cached\n") != step.cached {
				t.Errorf("%s: exit %d, want cached %v:\n%s", step.file, code, step.cached, out)
			}
		}
	})
	t.Run("the check reads it", func(t *testing.T) {
		repo(t, "['*.md']", read("README.md"))
		if code, out := commandExec(t); code != 1 || !strings.Contains(out, "BROKEN") {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
	for exclude, want := range map[string]string{"[READM.md]": "is no file of the repository", "['[a']": "is not a glob", "[$1.md]": "no such group"} {
		t.Run(exclude, func(t *testing.T) {
			repo(t, exclude, "")
			if code, out := commandExec(t); code != 2 || !strings.Contains(out, want) {
				t.Errorf("exit %d, want %q:\n%s", code, want, out)
			}
		})
	}
}
