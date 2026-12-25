package refresh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bluekeyes/go-gitdiff/gitdiff"
)

// git runs git and returns what it prints. In a folder of its own, where it makes
// diffs, it reads no settings of the user.
//
//declscope:shared // mutant.go calls it
func git(ctx context.Context, dir string, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1") // refresh only looks, also in a partial clone
	if dir != "." {
		cmd.Env = append(slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") }),
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1", "LC_ALL=C",
			"GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
	}
	cmd.Stdin = bytes.NewReader(stdin)
	out, err := cmd.Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		err = fmt.Errorf("git %s: %w: %s", args[0], err, bytes.TrimSpace(exit.Stderr))
	}
	return out, err
}

//declscope:shared // git diff says by it that two files differ
func gitExit(err error) int {
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode()
	}
	return -1
}

// gitMerge takes the bug over to ours. Two ways to line up the versions must agree.
//
//declscope:shared // mutant.go merges with it
func gitMerge(ctx context.Context, dir string, ours, base, bugged []byte) ([]byte, error) {
	files := map[string][]byte{"ours": ours, "base": base, "bugged": bugged}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			// Unreachable: the folder was made just before.
			return nil, err
		}
	}
	var results [][]byte
	for _, algorithm := range []string{"myers", "histogram"} {
		out, err := git(ctx, dir, nil, "merge-file", "-p", "--diff-algorithm="+algorithm, "ours", "base", "bugged")
		if code := gitExit(err); code > 0 && code < 128 {
			return nil, placeDoubt("the lines of the bug changed, or lines next to them")
		}
		if err != nil {
			return nil, err
		}
		results = append(results, out)
	}
	if !bytes.Equal(results[0], results[1]) {
		return nil, placeDoubt("it is not clear where the lines of the bug went")
	}
	return results[0], nil
}

// gitCame lists the lines that came to a file, without their indentation, as gitMerge has put it in dir.
//
//declscope:shared // mutant.go asks for them
func gitCame(ctx context.Context, dir string) (map[string]bool, error) {
	out, err := git(ctx, dir, nil, "diff", "--no-index", "--no-ext-diff", "--no-textconv", "--no-color", "--text", "--diff-algorithm=myers", "-U0", "--", "base", "ours")
	if gitExit(err) != 1 { // they differ
		return nil, err
	}
	files, _, err := gitdiff.Parse(bytes.NewReader(out))
	if err != nil {
		// Unreachable: git wrote it.
		return nil, err
	}
	came := map[string]bool{}
	for _, line := range placeChanges(files[0]) {
		if line.Op == gitdiff.OpAdd {
			came[placeFlat([]string{line.Line})[0]] = true
		}
	}
	return came, nil
}

// GitRoot fails unless the current folder is the root of a git repository. Patches
// name files from there.
func GitRoot(ctx context.Context) error {
	prefix, err := git(ctx, ".", nil, "rev-parse", "--show-prefix")
	if err == nil && len(bytes.TrimSpace(prefix)) > 0 {
		err = errors.New("refresh works at the root of the repository only")
	}
	return err
}

// gitBlobID is the name that git gives to these contents. With a path, git first
// changes them as it does to store that file, for example its line ends.
//
//declscope:shared // mutant.go compares versions by it
func gitBlobID(ctx context.Context, data []byte, path string) (string, error) {
	args := []string{"hash-object", "--stdin"}
	if path != "" {
		args = append(args, "--path="+path)
	}
	out, err := git(ctx, ".", data, args...)
	return string(bytes.TrimSpace(out)), err
}

// gitHas reports whether git has the version that a diff is made for. One that was
// never added or committed is lost with the next edit.
//
//declscope:shared // mutant.go asks it of new diffs
func gitHas(ctx context.Context, diff []byte) (bool, error) {
	id, _, _ := bytes.Cut(mutantIndexRE.Find(diff)[len("index "):], []byte(".."))
	_, err := git(ctx, ".", nil, "cat-file", "-e", string(id))
	if code := gitExit(err); code > 0 {
		return false, nil
	}
	return err == nil, err
}
