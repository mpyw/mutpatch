// Package workspace holds the copies that a run makes of a checkout.
package workspace

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/mpyw/mutpatch/internal/input"
	"github.com/mpyw/mutpatch/internal/slot"
)

// Workspace is a folder that only this run uses.
type Workspace struct {
	Snapshot  string // all that the run knows of the checkout
	dir       string
	lock      *os.File // nil for a temporary folder
	mu        sync.Mutex
	templates map[string]func() (*slot.Slot, error) // by the ID of a set
	shared    map[string]func() (*Shared, error)    // the same
}

// Open returns the same folder in each run, since the go command compiles
// a package again when its folder has another path. A run at the same time as
// another gets a temporary one. So does a run after one that was killed, while
// the commands of that one go on.
func Open(cacheDir, root string) (*Workspace, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	parent := filepath.Join(cacheDir, "work")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, err
	}
	// A test may compare its working directory with a resolved path.
	if parent, err = filepath.EvalSymlinks(parent); err != nil {
		return nil, err
	}
	dir := filepath.Join(parent, fmt.Sprintf("%x", sha256.Sum256([]byte(root)))[:16])
	lock, err := os.OpenFile(dir+".lock", os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		_ = lock.Close()
		if dir, err = os.MkdirTemp("", "mutpatch-"); err == nil {
			dir, err = filepath.EvalSymlinks(dir)
		}
		return newWorkspace(dir, nil), err
	}
	// A run that was killed leaves its files.
	if err := errors.Join(slot.Remove(dir), os.Mkdir(dir, 0o755)); err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	return newWorkspace(dir, lock), nil
}

func newWorkspace(dir string, lock *os.File) *Workspace {
	return &Workspace{Snapshot: filepath.Join(dir, "snapshot"), dir: dir, lock: lock, templates: map[string]func() (*slot.Slot, error){}, shared: map[string]func() (*Shared, error){}}
}

// Close deletes the folder.
func (w *Workspace) Close() error {
	err := slot.Remove(w.dir)
	if w.lock != nil {
		err = errors.Join(err, w.lock.Close())
	}
	return err
}

// Slot returns a new slot with the files of a set, and takes back the one that
// the worker had. Its path is the same each time, for the cache of the go command.
func (w *Workspace) Slot(ctx context.Context, cfg slot.Config, worker int, set *input.Set) (*slot.Slot, error) {
	return w.clone(ctx, cfg, fmt.Sprint(worker), set)
}

func (w *Workspace) clone(ctx context.Context, cfg slot.Config, name string, set *input.Set) (*slot.Slot, error) {
	t, err := once(&w.mu, w.templates, set.ID, func() (*slot.Slot, error) { return w.template(ctx, cfg, set) })
	if err != nil {
		return nil, err
	}
	return t.Clone(ctx, filepath.Join(w.dir, name))
}

// once makes the value of a key when it is first asked for. Others wait for it.
func once[V any](mu *sync.Mutex, made map[string]func() (V, error), key string, make func() (V, error)) (V, error) {
	mu.Lock()
	get, ok := made[key]
	if !ok {
		get = sync.OnceValues(make)
		made[key] = get
	}
	mu.Unlock()
	return get()
}

// Shared is a slot that the checks of an overlay share. None may write to it.
type Shared struct {
	*slot.Slot
	state string
}

// Shared returns the shared slot of a set.
func (w *Workspace) Shared(ctx context.Context, cfg slot.Config, set *input.Set) (*Shared, error) {
	return once(&w.mu, w.shared, set.ID, func() (*Shared, error) {
		s, err := w.clone(ctx, cfg, "shared-"+set.ID, set)
		if err != nil {
			return nil, err
		}
		state, err := s.State()
		return &Shared{s, state}, err
	})
}

// Untouched reports whether nothing has written to the slot so far. If something
// did, a check that ran there may have failed for it.
func (s *Shared) Untouched() bool {
	state, err := s.State()
	return err == nil && state == s.state
}

// OverlayDir is a folder for the overlay of a worker.
func (w *Workspace) OverlayDir(worker int) string {
	return filepath.Join(w.dir, fmt.Sprintf("overlay-%d", worker))
}

// BuildError says that a build of the settings fails without a bug.
type BuildError struct {
	Out []byte
	error
}

// template is what the slots of a set are copied from. It is built once without
// a bug, so that a build in a slot has only the bug to build.
func (w *Workspace) template(ctx context.Context, cfg slot.Config, set *input.Set) (*slot.Slot, error) {
	cfg.Lock = w.lock
	s, err := slot.New(ctx, w.Snapshot, filepath.Join(w.dir, "set-"+set.ID), set.Files, set.Copy, cfg)
	if err != nil || set.Build == "" {
		return s, err
	}
	if out, err := s.Run(ctx, set.Build); ctx.Err() != nil {
		return nil, ctx.Err()
	} else if err != nil {
		return nil, BuildError{out, err}
	}
	return s, nil
}
