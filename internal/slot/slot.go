// Package slot makes throwaway copies of a checkout to seed bugs in.
package slot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Snapshot copies to dir the files of the checkout at root that git tracks or
// would add, and the extra ones that are there. It returns the former, sorted.
// All that a run knows of the checkout comes from its snapshot, so an edit during
// the run changes nothing.
func Snapshot(ctx context.Context, root, dir string, extra []string) ([]string, error) {
	names, err := snapshotNames(ctx, root)
	if err != nil {
		return nil, err
	}
	extra = slices.DeleteFunc(slices.Clone(extra), func(name string) bool {
		_, err := os.Lstat(filepath.Join(root, name))
		return errors.Is(err, os.ErrNotExist) // a check that wants it says so
	})
	if err := copyExtra(ctx, root, dir, extra); err != nil {
		return nil, err
	}
	var files []string
	for _, name := range names {
		ok, err := copyFile(filepath.Join(root, name), filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if ok {
			files = append(files, name)
		}
	}
	return files, nil
}

func snapshotNames(ctx context.Context, root string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	cmd.Dir = root
	cmd.Env = cleanEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list the files of %s: %w", root, withStderr(err))
	}
	var names []string
	for name := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		full := filepath.Join(root, name)
		if info, err := os.Lstat(full); name == "" || err != nil || !info.IsDir() {
			names = append(names, name)
			continue
		}
		// A submodule, or a repository that is not one yet. Without a .git it is not
		// checked out, and git would list the files of root.
		if _, err := os.Lstat(filepath.Join(full, ".git")); err != nil {
			continue
		}
		inner, err := snapshotNames(ctx, full)
		if err != nil {
			return nil, err
		}
		for _, file := range inner {
			names = append(names, path.Join(name, file))
		}
	}
	names = slices.DeleteFunc(names, func(name string) bool { return name == "" })
	slices.Sort(names)
	return slices.Compact(names), nil // an unmerged file is listed more than once
}

// Slot is a copy of some files of a checkout, with a git repository of its own.
type Slot struct {
	dir string
	cfg Config
}

// Config is what the commands of a slot get.
type Config struct {
	Env     map[string]string // their values are expanded by ExpandEnv
	Timeout time.Duration     // of each command
	// Lock is a locked file. Each command holds it open, so that the lock outlives
	// a mutpatch that is killed while its commands go on.
	Lock *os.File
}

// New copies files of a snapshot to dir, and commits them. extra names ignored
// files or folders to copy too, such as build output.
func New(ctx context.Context, snapshot, dir string, files, extra []string, cfg Config) (*Slot, error) {
	if err := copyExtra(ctx, snapshot, dir, extra); err != nil {
		return nil, err
	}
	var have, exclude strings.Builder
	for _, name := range files {
		ok, err := copyFile(filepath.Join(snapshot, name), filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if ok {
			have.WriteString(name + "\x00")
		}
	}
	// To git the extra files are ignored, whether or not .gitignore names them.
	for _, name := range extra {
		fmt.Fprintf(&exclude, "/%s\n", filepath.ToSlash(filepath.Clean(name)))
	}
	info := filepath.Join(dir, ".git", "info")
	if err := errors.Join(os.MkdirAll(info, 0o755), os.WriteFile(filepath.Join(info, "exclude"), []byte(exclude.String()), 0o644)); err != nil {
		return nil, err
	}
	if err := git(ctx, dir, "", "init", "-q", "--template="); err != nil {
		return nil, err
	}
	if have.Len() > 0 {
		if err := git(ctx, dir, have.String(), "add", "-f", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return nil, err
		}
	}
	if err := git(ctx, dir, "", "commit", "-q", "--allow-empty", "--no-verify", "-m", "the checkout"); err != nil {
		return nil, err
	}
	// One pack is faster to copy than a file for each object.
	if err := git(ctx, dir, "", "repack", "-adq"); err != nil {
		return nil, err
	}
	return &Slot{dir, cfg}, nil
}

// Clone copies the slot to dir, and replaces what is there. No bug is ever taken
// back out of a slot: a clone is used once, so nothing of one can reach another.
func (s *Slot) Clone(ctx context.Context, dir string) (*Slot, error) {
	if err := Remove(dir); err != nil {
		return nil, err
	}
	return &Slot{dir, s.cfg}, copyTree(ctx, s.dir, dir)
}

// Seed applies a patch, all of it or nothing, and commits the files that it
// names. A check that asks git for changes would else find the bug itself.
func (s *Slot) Seed(ctx context.Context, patch []byte, files []string) error {
	if err := git(ctx, s.dir, string(patch), "apply", "--whitespace=nowarn", "-"); err != nil {
		return err
	}
	if err := git(ctx, s.dir, "", append([]string{"add", "-Af", "--"}, files...)...); err != nil {
		return err
	}
	return git(ctx, s.dir, "", "commit", "-q", "--allow-empty", "--no-verify", "-m", "the bug")
}

// Overlay returns the slot as the go command sees it with a patch applied, to
// copies in dir of the files that it names. The slot stays as it is, so many bugs
// can share it.
func (s *Slot) Overlay(ctx context.Context, dir string, patch []byte, files []string) (*Slot, error) {
	if strings.ContainsAny(dir, `'"`) {
		return nil, fmt.Errorf("GOFLAGS cannot hold the path %s", dir)
	}
	if err := errors.Join(Remove(dir), os.MkdirAll(dir, 0o755)); err != nil {
		return nil, err
	}
	for _, name := range files {
		if _, err := copyFile(filepath.Join(s.dir, name), filepath.Join(dir, name)); err != nil {
			return nil, err
		}
	}
	if err := git(ctx, dir, string(patch), "apply", "--whitespace=nowarn", "-"); err != nil {
		return nil, err
	}
	replace := map[string]string{}
	for _, name := range files {
		to := filepath.Join(dir, name)
		if _, err := os.Lstat(to); err != nil {
			to = "" // the patch deletes it
		}
		replace[filepath.Join(s.dir, name)] = to
	}
	data, _ := json.Marshal(map[string]map[string]string{"Replace": replace}) // strings always encode
	file := filepath.Join(dir, "overlay.json")
	seen := *s
	seen.cfg.Env = maps.Clone(s.cfg.Env)
	seen.cfg.Env["GOFLAGS"] += " '-overlay=" + strings.ReplaceAll(file, "$", "$$") + "'"
	return &seen, os.WriteFile(file, data, 0o644)
}

// State changes when a file of the slot does. A file that came and went shows in
// the time of its folder.
func (s *Slot) State() (string, error) {
	sum := sha256.New()
	err := filepath.WalkDir(s.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return fs.SkipDir // git refreshes its index when asked for changes
		}
		info, err := d.Info()
		if err == nil {
			_, err = fmt.Fprintf(sum, "%q %v %d %d\n", path, info.Mode(), info.Size(), info.ModTime().UnixNano())
		}
		return err
	})
	return hex.EncodeToString(sum.Sum(nil)), err
}

// ErrTimeout is the error of a command that ran for too long.
var ErrTimeout = errors.New("timed out")

// Run runs a shell command in the slot and returns what it printed. When the
// command ends, or its time does, the processes that it started are killed.
func (s *Slot) Run(ctx context.Context, command string) ([]byte, error) {
	// With a pipe, a process that the command left behind would hold up the end.
	out, err := os.CreateTemp("", "mutpatch-")
	if err != nil {
		return nil, err
	}
	defer func() { _, _ = out.Close(), os.Remove(out.Name()) }()

	ctx, cancel := context.WithTimeoutCause(ctx, s.cfg.Timeout, ErrTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = s.dir
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Env = append(cleanEnv(), "MUTPATCH_ROOT="+s.dir)
	for key, value := range s.cfg.Env {
		expanded, err := ExpandEnv(value, s.dir)
		if err != nil {
			return nil, err
		}
		cmd.Env = append(cmd.Env, key+"="+expanded)
	}
	cmd.Env = append(cmd.Env, "PWD="+s.dir)
	if s.cfg.Lock != nil {
		cmd.ExtraFiles = []*os.File{s.cfg.Lock}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	failure := cmd.Wait()
	if failure != nil && ctx.Err() != nil {
		failure = context.Cause(ctx)
	}
	// ctx kills only the shell. What it started is in its process group.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	data, err := io.ReadAll(io.NewSectionReader(out, 0, math.MaxInt64))
	return data, errors.Join(failure, err)
}

// ExpandEnv replaces $NAME and ${NAME} with the variables of the environment,
// $MUTPATCH_ROOT with root, and $$ with a dollar sign.
func ExpandEnv(value, root string) (string, error) {
	var err error
	expanded := os.Expand(value, func(name string) string {
		switch name {
		case "$":
			return "$"
		case "MUTPATCH_ROOT":
			return root
		}
		v, ok := os.LookupEnv(name)
		if !ok {
			err = fmt.Errorf("env: %q uses $%s, which is not set. Write $$ for a dollar sign", value, name)
		}
		return v
	})
	return expanded, err
}

// git runs git in dir, without the user's settings. It looks for no repository
// above dir.
func git(ctx context.Context, dir, stdin string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(cleanEnv(),
		"GIT_CEILING_DIRECTORIES="+filepath.Dir(dir), "GIT_LITERAL_PATHSPECS=1",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=mutpatch", "GIT_AUTHOR_EMAIL=mutpatch@localhost",
		"GIT_COMMITTER_NAME=mutpatch", "GIT_COMMITTER_EMAIL=mutpatch@localhost",
	)
	cmd.Stdin = strings.NewReader(stdin)
	if _, err := cmd.Output(); err != nil {
		return fmt.Errorf("git %s: %w", args[0], withStderr(err))
	}
	return nil
}

// cleanEnv is the environment without git's variables. A git hook sets GIT_DIR,
// which would point the slot's git at the user's repository.
func cleanEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") })
}

// Remove deletes a folder with all in it, and folders that a check locked too.
func Remove(dir string) error {
	if os.RemoveAll(dir) == nil {
		return nil
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, _ error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}

func withStderr(err error) error {
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && len(exit.Stderr) > 0 {
		return errors.New(strings.TrimSpace(string(exit.Stderr)))
	}
	return err
}

// copyFile copies a file with its time, which build tools go by. It reports
// whether there is one: a tracked file may be deleted in the checkout.
func copyFile(from, to string) (bool, error) {
	info, err := os.Lstat(from)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) { // a file may stand for its folder
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return false, err
	}
	if err := os.Remove(to); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err // an extra folder may have brought it
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(from)
		return true, errors.Join(err, os.Symlink(target, to))
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(to, data, info.Mode().Perm()); err != nil {
		return false, err
	}
	return true, os.Chtimes(to, info.ModTime(), info.ModTime())
}

func copyExtra(ctx context.Context, from, to string, names []string) error {
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	for _, name := range names {
		if err := copyTree(ctx, filepath.Join(from, name), filepath.Join(to, name)); err != nil {
			return err
		}
	}
	return nil
}

// copyCloneFlags make cp clone blocks, on each platform that there is a binary for.
var copyCloneFlags = map[string]string{"darwin": "-c", "linux": "--reflink=auto"}

// copyTree copies with cp, which clones the blocks where the file system can. A
// folder that is there already gets the files added.
func copyTree(ctx context.Context, from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if info, err := os.Stat(to); err == nil && info.IsDir() {
		from += "/."
	}
	if out, err := exec.CommandContext(ctx, "cp", "-Rp", copyCloneFlags[runtime.GOOS], from, to).CombinedOutput(); err != nil {
		return fmt.Errorf("copy %s: %w: %s", from, err, bytes.TrimSpace(out))
	}
	return nil
}
