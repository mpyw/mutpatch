package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func checkoutWrite(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func checkoutGit(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", args, out)
	}
}

// A check gets each kind of file as it is in the checkout.
func TestKindsOfFiles(t *testing.T) {
	check := "test -L link && test -x run.sh && test ! -e gone && test -f folder && test ! -e sub/f.txt && test -e out/a && test -e out/in/b && test ! -e out/out && grep -q good link"
	commandRepo(t, map[string]string{
		".gitignore":      "out/\n",
		".mutpatch.yaml":  "copy: [out, out/in]\nchecks: [{match: link, files: [f.txt, link, run.sh, sub, gone, folder]}]\n",
		"f.txt":           "good\n",
		"gone":            "",
		"folder/file":     "", // a file takes the place of its folder
		"run.sh":          "",
		"out/a":           "",
		"out/in/b":        "",
		"mutants/1.patch": commandPatch("Check: "+check, "good", "bad"),
	})
	if err := os.Chmod("run.sh", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("f.txt", "link"); err != nil {
		t.Fatal(err)
	}
	checkoutGit(t, "add", ".")
	// A submodule that is not checked out is an empty folder.
	checkoutGit(t, "update-index", "--add", "--cacheinfo", "160000,1234567890123456789012345678901234567890,sub")
	if err := os.Mkdir("sub", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Remove("gone"), os.RemoveAll("folder"), os.WriteFile("folder", nil, 0o644)); err != nil {
		t.Fatal(err)
	}
	for _, cached := range []bool{false, true} {
		if code, out := commandExec(t); code != 0 || strings.Contains(out, "cached") != cached {
			t.Errorf("exit %d, want cached %v:\n%s", code, cached, out)
		}
	}
	// The target of a link is an input too.
	if err := os.Remove("link"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("./f.txt", "link"); err != nil {
		t.Fatal(err)
	}
	if code, out := commandExec(t); code != 0 || strings.Contains(out, "cached") {
		t.Errorf("exit %d after an edit of the link:\n%s", code, out)
	}
}

// A file that go embeds is found without a rule for it.
func TestEmbeddedFileIsAnInput(t *testing.T) {
	commandRepo(t, map[string]string{
		".mutpatch.yaml":  "checks: [{match: go test, packages: [.]}]\n",
		"go.mod":          "module example.com/x\n\ngo 1.27\n",
		"x.go":            "package x\n\nimport _ \"embed\"\n\n//go:embed data/f.txt\nvar text string\n",
		"x_test.go":       "package x\n\nimport \"testing\"\n\nfunc Test(t *testing.T) {\n\tif text != \"good\\n\" {\n\t\tt.Error()\n\t}\n}\n",
		"data/f.txt":      "good\n",
		"mutants/1.patch": strings.ReplaceAll(commandPatch("Check: go test .", "good", "bad"), "f.txt", "data/f.txt"),
	})
	if code, out := commandExec(t); code != 0 {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

// An error of the setup says what is wrong, and never becomes an outcome.
func TestSetupErrors(t *testing.T) {
	for name, tt := range map[string]struct {
		config string
		args   []string
		spoil  func(cache string) error
		want   string
	}{
		"no repository":         {spoil: func(string) error { return os.RemoveAll(".git") }, want: "list the files of"},
		"unreadable file":       {spoil: func(string) error { return os.Chmod("f.txt", 0) }, want: "permission denied"},
		"settings are a folder": {spoil: func(string) error { return os.Mkdir(".mutpatch.yaml", 0o755) }, want: "is a directory"},
		"cache is a file":       {spoil: func(cache string) error { return os.WriteFile(cache, nil, 0o644) }, want: "not a directory"},
		"results are a file":    {spoil: func(cache string) error { return os.MkdirAll(cache, 0o755) }, args: []string{"--cache-dir", "f.txt"}, want: "not a directory"},
		"no such package":       {config: "checks: [{match: grep, packages: [none]}]\n", want: "list the packages of checks"},
		"no file to copy":       {config: "copy: [none]\n", want: "no such file"},
		"broken submodule": {spoil: func(string) error {
			return errors.Join(os.Mkdir("sub", 0o755), os.WriteFile("sub/.git", []byte("gitdir: /none\n"), 0o644), exec.Command("git", "update-index", "--add", "--cacheinfo", "160000,1234567890123456789012345678901234567890,sub").Run())
		}, want: "/sub: "},
		"go list is garbage": {config: "checks: [{match: grep, packages: [.]}]\n", spoil: func(string) error {
			if err := errors.Join(os.Mkdir("bin", 0o755), os.WriteFile("bin/go", []byte("#!/bin/sh\necho garbage\n"), 0o755)); err != nil {
				return err
			}
			dir, err := filepath.Abs("bin")
			return errors.Join(err, os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH")))
		}, want: "invalid character"},
		"lock is a folder": {spoil: func(cache string) error {
			root, err := os.Getwd()
			return errors.Join(err, os.MkdirAll(filepath.Join(cache, "work", fmt.Sprintf("%x", sha256.Sum256([]byte(root)))[:16]+".lock"), 0o755))
		}, want: "is a directory"},
		"bad --run":       {args: []string{"--run", "("}, want: "--run"},
		"no cache folder": {spoil: func(string) error { return os.Unsetenv("MUTPATCH_CACHE_DIR") }, want: "use --cache-dir"},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "unreadable file" && os.Getuid() == 0 {
				t.Skip("root reads every file")
			}
			files := map[string]string{
				"go.mod": "module example.com/x\n\ngo 1.27\n", "f.txt": "good\n",
				"mutants/1.patch": commandPatch("Check: grep -q good f.txt", "good", "bad"),
			}
			if tt.config != "" {
				files[".mutpatch.yaml"] = tt.config
			}
			commandRepo(t, files)
			cache := filepath.Join(t.TempDir(), "cache")
			t.Setenv("MUTPATCH_CACHE_DIR", cache)
			t.Setenv("PATH", os.Getenv("PATH")) // put back after spoil
			if name == "no cache folder" {
				t.Setenv("HOME", "")
				t.Setenv("XDG_CACHE_HOME", "")
			}
			if tt.spoil != nil {
				if err := tt.spoil(cache); err != nil {
					t.Fatal(err)
				}
			}
			if code, out := commandExec(t, tt.args...); code != 2 || !strings.Contains(out, tt.want) {
				t.Errorf("exit %d, want %q in:\n%s", code, tt.want, out)
			}
		})
	}
}

func TestDefaultCacheFolder(t *testing.T) {
	commandRepo(t, map[string]string{"f.txt": "good\n", "mutants/1.patch": commandPatch("Check: grep -q good f.txt", "good", "bad")})
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("MUTPATCH_CACHE_DIR", "")
	if code, out := commandExec(t); code != 0 {
		t.Errorf("exit %d:\n%s", code, out)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cache, "mutpatch", "results")); err != nil || !strings.HasPrefix(cache, home) {
		t.Errorf("no results in %s: %v", cache, err)
	}
}

// A result goes when no run has used it for a month.
func TestOldResultsAreDeleted(t *testing.T) {
	commandRepo(t, map[string]string{"f.txt": "good\n", "mutants/1.patch": commandPatch("Check: grep -q good f.txt", "good", "bad")})
	results := func() []string {
		files, err := filepath.Glob(filepath.Join(os.Getenv("MUTPATCH_CACHE_DIR"), "results", "*", "*"))
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	commandExec(t)
	old := time.Now().Add(-31 * 24 * time.Hour)
	first := results()
	if len(first) != 1 || os.Chtimes(first[0], old, old) != nil {
		t.Fatalf("results: %v", first)
	}
	if _, out := commandExec(t); !strings.Contains(out, "cached") || len(results()) != 1 {
		t.Errorf("a result in use is gone:\n%s", out)
	}
	if err := os.Chtimes(first[0], old, old); err != nil {
		t.Fatal(err)
	}
	checkoutWrite(t, "g.txt", "") // an input now, so the old result is of no use
	commandExec(t)
	if now := results(); len(now) != 1 || now[0] == first[0] {
		t.Errorf("results: %v, want only a new one", now)
	}
}

// Each call of git and cp fails once, in turn. No failure may turn into a bug that
// is caught: the check here never fails.
func TestFailingToolsCatchNothing(t *testing.T) {
	bin, count := t.TempDir(), filepath.Join(t.TempDir(), "count")
	for _, tool := range []string{"git", "cp"} {
		real, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		script := "#!/bin/sh\necho >>" + count + "\n[ $(wc -l <" + count + ") -eq \"$FAIL_AT\" ] && { echo 'told to fail' >&2; exit 1; }\nexec " + real + " \"$@\"\n"
		if err := os.WriteFile(filepath.Join(bin, tool), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	commandRepo(t, map[string]string{
		".gitignore":      "out/\n",
		".mutpatch.yaml":  "copy: [out]\nbuild: touch out/b\nchecks: [{match: x.go, files: [x.go], overlay: true}]\n",
		"out/a":           "",
		"x.go":            "good\n",
		"mutants/1.patch": strings.ReplaceAll(commandPatch("Check: test -f x.go", "good", "bad"), "f.txt", "x.go"),
	})
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for at := 1; ; at++ {
		if err := os.WriteFile(count, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("FAIL_AT", strconv.Itoa(at))
		code, out := commandExec(t)
		if code == 0 || strings.Contains(out, "caught  ") {
			t.Errorf("call %d fails, exit %d:\n%s", at, code, out)
		}
		calls, err := os.ReadFile(count)
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) < at {
			if at < 10 || code != 1 || !strings.Contains(out, "MISSED") {
				t.Errorf("only %d calls, exit %d:\n%s", len(calls), code, out)
			}
			return
		}
	}
}

// The run is stopped at many moments. It says so, and leaves nothing behind.
func TestInterruptAtAnyTime(t *testing.T) {
	commandRepo(t, map[string]string{
		".mutpatch.yaml":  "build: sleep 0.05\nchecks: [{match: x.go, files: [x.go], overlay: true}]\n",
		"x.go":            "good\n",
		"mutants/1.patch": strings.ReplaceAll(commandPatch("Check: sleep 0.05; test -f x.go", "good", "bad"), "f.txt", "x.go"),
	})
	for after := time.Millisecond; ; after = after*5/4 + time.Millisecond {
		ctx, cancel := context.WithTimeout(t.Context(), after)
		var out bytes.Buffer
		code := runCommand(ctx, []string{"mutpatch"}, &out, &out)
		cancel()
		if left, _ := filepath.Glob(filepath.Join(os.Getenv("MUTPATCH_CACHE_DIR"), "work", "*[^k]")); len(left) > 0 {
			t.Fatalf("after %v: left behind: %v", after, left)
		}
		if code == 1 && strings.Contains(out.String(), "MISSED") {
			return
		}
		if code != 2 || strings.Contains(out.String(), "caught  ") {
			t.Fatalf("after %v: exit %d:\n%s", after, code, out.String())
		}
	}
}

// The working folder can be gone, as in a shell that stays in a deleted one.
func TestFolderIsGone(t *testing.T) {
	patch := filepath.Join(t.TempDir(), "1.patch")
	checkoutWrite(t, patch, commandPatch("Check: true", "good", "bad"))
	for _, cache := range []string{"relative", t.TempDir()} {
		commandRepo(t, nil)
		dir, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("PWD", "")
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if code, out := commandExec(t, "--cache-dir", cache, patch); code != 2 || !strings.HasPrefix(out, "mutpatch: ") {
			t.Errorf("%s: exit %d:\n%s", cache, code, out)
		}
		t.Chdir(t.TempDir())
	}
}

// The run is stopped during each command in turn: builds, baselines, and checks,
// in a shared copy and in others.
func TestInterruptDuringEachCommand(t *testing.T) {
	log, stop := filepath.Join(t.TempDir(), "log"), filepath.Join(t.TempDir(), "stop")
	command := `echo >>"$LOG"; if [ $(wc -l <"$LOG") -eq "$STOP_AT" ]; then touch "$STOP"; sleep 60; fi; true`
	commandRepo(t, map[string]string{
		".mutpatch.yaml":  "build: |-\n  " + command + "\nchecks: [{match: x.go, files: [x.go], overlay: true}, {match: y.go, files: [x.go]}]\n",
		"x.go":            "good\n",
		"mutants/1.patch": strings.ReplaceAll(commandPatch("Check: "+command+" # x.go", "good", "bad"), "f.txt", "x.go"),
		"mutants/2.patch": strings.ReplaceAll(commandPatch("Check: "+command+" # y.go", "good", "bad"), "f.txt", "x.go"),
	})
	t.Setenv("LOG", log)
	t.Setenv("STOP", stop)
	for at := 1; ; at++ {
		t.Setenv("STOP_AT", strconv.Itoa(at))
		checkoutWrite(t, log, "")
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			for ctx.Err() == nil {
				if os.Remove(stop) == nil {
					cancel()
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
		var out bytes.Buffer
		code := runCommand(ctx, []string{"mutpatch", "-j", "1"}, &out, &out)
		stopped := ctx.Err() != nil
		cancel()
		if !stopped {
			if at < 8 || code != 1 || strings.Count(out.String(), "\nMISSED") != 2 {
				t.Errorf("command %d is none, exit %d:\n%s", at, code, out.String())
			}
			return
		}
		if code != 2 || strings.Contains(out.String(), "caught  ") {
			t.Errorf("stopped at command %d, exit %d:\n%s", at, code, out.String())
		}
	}
}
