// Package runner seeds each mutant in a slot of its own and judges what its
// check does.
package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mpyw/mutpatch/internal/drain"
	"github.com/mpyw/mutpatch/internal/input"
	"github.com/mpyw/mutpatch/internal/mutant"
	"github.com/mpyw/mutpatch/internal/outcome"
	"github.com/mpyw/mutpatch/internal/slot"
	"github.com/mpyw/mutpatch/internal/store"
	"github.com/mpyw/mutpatch/internal/workspace"
)

// Result is the outcome of one mutant.
type Result struct {
	outcome.Verdict
	Mutant  mutant.Mutant
	Cached  bool // whether the verdict is from an earlier run
	Overlay bool // whether the bug got to the check through an overlay
	Took    time.Duration
}

// Config is what all the mutants of a run share.
type Config struct {
	Root     string            // the checkout, which is only read
	Checks   []input.Rule      // what the checks read
	Rest     input.Rule        // the same, for a check that no rule matches
	Env      map[string]string // variables for the commands
	Jobs     int
	Timeout  time.Duration // of each command
	FailFast bool          // whether go test stops at its first failure
	CacheDir string        // where results and copies are kept
	NoCache  bool          // whether to run what an earlier run settled
}

// Run runs each distinct check without a bug, then each mutant, and returns the
// results in the order of the mutants. It calls baseline and done, one call at
// a time, as each finishes. A mutant that an earlier run settled with the same
// inputs does not run.
func Run(ctx context.Context, cfg Config, mutants []mutant.Mutant, baseline func(command string, passes bool), done func(Result)) (_ []Result, err error) {
	work, err := workspace.Open(cfg.CacheDir, cfg.Root)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, work.Close()) }()
	sets, err := cfg.sets(ctx, work.Snapshot, mutants)
	if err != nil {
		return nil, err
	}

	results := make([]Result, len(mutants))
	keys := make([]string, len(mutants))
	kept := store.Store{Dir: filepath.Join(cfg.CacheDir, "results")}
	waiting := map[commands][]int{} // the mutants to run
	var clean []commands            // the keys of waiting, in order
	left := 0
	tools := cfg.tools(ctx)
	for i, m := range mutants {
		if keys[i], err = cfg.key(tools, sets[m.Check], m); err != nil {
			return nil, err
		}
		var v outcome.Verdict
		if !cfg.NoCache && kept.Get(keys[i], &v) && v.Outcome.OK() {
			results[i] = Result{Verdict: v, Mutant: m, Cached: true}
			done(results[i])
			continue
		}
		c := commandsOf(m)
		if waiting[c] == nil {
			clean = append(clean, c)
		}
		waiting[c] = append(waiting[c], i)
		left++
	}

	slots := slots{work, slot.Config{Env: cfg.goFlags(), Timeout: cfg.Timeout}}
	var mu sync.Mutex
	// The mutants of a check start as soon as its own baseline is done.
	tasks := make(chan drain.Task, len(clean)+left)
	for _, c := range clean {
		set := sets[c.check]
		tasks <- func(worker int) error {
			broken, err := slots.baseline(ctx, worker, set, c)
			if err != nil {
				return err
			}
			if broken != nil && len(cfg.Checks) > 0 {
				broken.Why += "\nIt ran with only the files that checks in .mutpatch.yaml gives it"
			}
			mu.Lock()
			baseline(c.check, broken == nil)
			mu.Unlock()
			for _, i := range waiting[c] {
				tasks <- func(worker int) error {
					start := time.Now()
					r := Result{Mutant: mutants[i]}
					if broken != nil {
						r.Verdict = *broken
					} else {
						var err error
						if r.Verdict, r.Overlay, err = slots.mutant(ctx, worker, set, r.Mutant); err != nil {
							return err
						}
					}
					r.Took = time.Since(start)
					mu.Lock()
					defer mu.Unlock()
					results[i] = r
					done(r)
					// Only a verdict that is OK is kept. The others are worth running
					// again, and say why with output that would be old.
					if r.Outcome.OK() && !cfg.NoCache {
						return kept.Put(keys[i], r.Verdict)
					}
					return nil
				}
			}
			return nil
		}
	}
	if left > 0 {
		if err := drain.Drain(ctx, cfg.Jobs, tasks); err != nil {
			return nil, err
		}
	}
	return results, kept.Prune(30 * 24 * time.Hour)
}

// slots runs commands, each time in a new slot.
type slots struct {
	work *workspace.Workspace
	cfg  slot.Config
}

// overlay seeds a mutant in no slot, but in what the go command sees of a shared
// one. It reports whether the check caught it there. Everything else proves
// nothing: the check may read the file itself, or the slot may be written to.
func (s slots) overlay(ctx context.Context, worker int, set *input.Set, m mutant.Mutant) (outcome.Verdict, bool, error) {
	none := outcome.Verdict{}
	// A test often reads the Go files in testdata itself.
	if !set.Overlay || m.Build != "" || slices.ContainsFunc(m.Files, func(name string) bool {
		return path.Ext(name) != ".go" || slices.Contains(strings.Split(name, "/"), "testdata")
	}) {
		return none, false, nil
	}
	shared, err := s.work.Shared(ctx, s.cfg, set)
	if err != nil {
		return none, false, err
	}
	if !shared.Untouched() {
		return none, false, nil
	}
	bad, err := shared.Overlay(ctx, s.work.OverlayDir(worker), m.Patch, m.Files)
	if err != nil {
		return none, false, ctx.Err() // a slot of its own tells why
	}
	out, err := bad.Run(ctx, m.Check)
	if ctx.Err() != nil {
		return none, false, ctx.Err()
	}
	v := outcome.Judge(m, outcome.Check, out, err)
	return v, v.Outcome == outcome.Caught && shared.Untouched(), nil
}

// baseline runs commands with no bug. It returns the verdict on their mutants if
// they fail, as they would fail with any bug.
func (s slots) baseline(ctx context.Context, worker int, set *input.Set, c commands) (*outcome.Verdict, error) {
	if set.Overlay && c.build == "" {
		// This also compiles there what the mutants need. A failure is tried again
		// in a slot that nothing else has written to.
		if shared, err := s.work.Shared(ctx, s.cfg, set); err == nil {
			if _, err := shared.Run(ctx, c.check); err == nil && shared.Untouched() {
				return nil, nil
			}
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	clean, err := s.work.Slot(ctx, s.cfg, worker, set)
	if failure, ok := errors.AsType[workspace.BuildError](err); ok {
		broken := outcome.Unseeded(outcome.Build, failure.Out, failure)
		return &broken, nil
	}
	if err != nil {
		return nil, err
	}
	step, out, failure := c.run(ctx, clean, set)
	if ctx.Err() != nil || failure == nil {
		return nil, ctx.Err()
	}
	broken := outcome.Unseeded(step, out, failure)
	return &broken, nil
}

// mutant seeds a mutant, and judges it. The error is one of the slot, not of the
// mutant.
func (s slots) mutant(ctx context.Context, worker int, set *input.Set, m mutant.Mutant) (v outcome.Verdict, overlay bool, err error) {
	for _, file := range m.Files {
		if _, ok := slices.BinarySearch(set.Files, file); !ok {
			if _, err := os.Lstat(filepath.Join(s.work.Snapshot, file)); err == nil {
				return outcome.Verdict{Outcome: outcome.Inconclusive, Why: "the bug is in " + file + ", which is not among the inputs of the check"}, false, nil
			}
		}
	}
	if v, ok, err := s.overlay(ctx, worker, set, m); ok || err != nil {
		return v, ok, err
	}
	bad, err := s.work.Slot(ctx, s.cfg, worker, set)
	if err != nil {
		return outcome.Verdict{}, false, err
	}
	if err := bad.Seed(ctx, m.Patch, m.Files); err != nil {
		return outcome.Verdict{Outcome: outcome.Inconclusive, Why: "the patch does not apply: " + err.Error()}, false, ctx.Err()
	}
	step, out, failure := commandsOf(m).run(ctx, bad, set)
	return outcome.Judge(m, step, out, failure), false, ctx.Err()
}

// sets takes the snapshot, and finds in it what each check reads. No check gets
// the patch files, so that a new mutant changes nothing for the others.
func (cfg Config) sets(ctx context.Context, snapshot string, mutants []mutant.Mutant) (map[string]*input.Set, error) {
	extra := slices.Clone(cfg.Rest.Copy)
	for _, rule := range cfg.Checks {
		extra = append(extra, rule.Copy...)
	}
	slices.Sort(extra)
	files, err := slot.Snapshot(ctx, cfg.Root, snapshot, slices.Compact(extra))
	if err != nil {
		return nil, err
	}
	files = slices.DeleteFunc(files, func(name string) bool {
		return path.Ext(name) == ".patch" && mutant.IsMutant(filepath.Join(snapshot, name))
	})
	var checks []string
	for _, m := range mutants {
		checks = append(checks, m.Check)
	}
	slices.Sort(checks)
	return input.Resolve(ctx, snapshot, files, cfg.Checks, cfg.Rest, slices.Compact(checks))
}

// tools says which Go runs the checks. The other tools of a check are not known.
func (cfg Config) tools(ctx context.Context) string {
	var all []byte
	for _, args := range [][]string{{"version"}, {"env", "GOFLAGS", "CGO_ENABLED", "CC", "GOEXPERIMENT"}} {
		cmd := exec.CommandContext(ctx, "go", args...)
		cmd.Dir = cfg.Root
		out, _ := cmd.Output() // a repository may have no Go
		all = append(all, out...)
	}
	return string(all)
}

// key names all that the outcome of a mutant depends on. Change the number at its
// start when the same inputs may come to another outcome.
func (cfg Config) key(tools string, set *input.Set, m mutant.Mutant) (string, error) {
	env := map[string]string{}
	for name, value := range cfg.Env {
		var err error
		if env[name], err = slot.ExpandEnv(value, "$MUTPATCH_ROOT"); err != nil {
			return "", err
		}
	}
	expect := ""
	if m.Expect != nil {
		expect = m.Expect.String()
	}
	data, err := json.Marshal([]any{
		4, runtime.GOOS, runtime.GOARCH, tools, env, cfg.FailFast,
		set.ID, set.Digest, m.Check, m.Build, m.Open, expect, m.Patch,
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

// goFlags returns the variables with flags for go test added to GOFLAGS. The go
// command ignores them where they mean nothing, as in go build.
func (cfg Config) goFlags() map[string]string {
	flags, ok := cfg.Env["GOFLAGS"]
	if !ok {
		flags = os.Getenv("GOFLAGS")
	}
	// go test runs vet before the tests. It takes time for each bug, and one that
	// it reports never gets to the tests.
	flags += " -vet=off"
	// Go keeps the result of a test by the files that it saw the test open, which
	// are not those of a program that the test runs.
	flags += " -count=1"
	if cfg.FailFast {
		flags += " -failfast"
	}
	env := map[string]string{}
	maps.Copy(env, cfg.Env)
	env["GOFLAGS"] = strings.TrimSpace(flags)
	return env
}

// commands are what a mutant runs. Mutants with the same ones share a baseline.
type commands struct{ build, check string }

func commandsOf(m mutant.Mutant) commands { return commands{m.Build, m.Check} }

// run runs the builds and then the check. It returns the last step that ran, what
// it printed, and how it ended.
func (c commands) run(ctx context.Context, s *slot.Slot, set *input.Set) (outcome.Step, []byte, error) {
	for _, build := range []string{set.Build, c.build} {
		if build != "" {
			if out, err := s.Run(ctx, build); err != nil {
				return outcome.Build, out, err
			}
		}
	}
	out, err := s.Run(ctx, c.check)
	return outcome.Check, out, err
}
