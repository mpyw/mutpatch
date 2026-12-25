package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/mpyw/mutpatch/internal/mutant"
)

//declscope:shared // refresh.go fails with it too
var errCommandNotCaught = errors.New("not every bug is caught")

// runCommand returns the exit status: 1 when a bug is not caught, 2 on an error.
//
//declscope:shared // main.go runs it
func runCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	cmd := newCommand()
	cmd.Writer, cmd.ErrWriter = stdout, stderr
	err := cmd.Run(ctx, args)
	switch {
	case errors.Is(err, errCommandNotCaught):
		return 1
	case err != nil:
		_, _ = fmt.Fprintln(stderr, "mutpatch:", err)
		return 2
	}
	return 0
}

func newCommand() *cli.Command {
	return &cli.Command{
		Name:      "mutpatch",
		Usage:     "seed bugs, each a patch file, and require a check to catch each one",
		ArgsUsage: "[patch file or folder ...]",
		Description: "Without a path, it reads the folder mutants. Run it at the root of the\n" +
			"repository, where .mutpatch.yaml is, if there is one.\n\n" +
			"Exit status: 0 when every bug is caught, 1 when one is not, 2 on an error.",
		Version: commandVersion(),
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "run", Local: true, Usage: "run only the mutants whose path or text matches this `REGEXP`"},
			&cli.StringFlag{Name: "shard", Local: true, Value: "1/1", Usage: "run only part k of n of the mutants, given as `K/N`"},
			&cli.IntFlag{Name: "jobs", Local: true, Aliases: []string{"j"}, Value: runtime.NumCPU(), Usage: "run `N` mutants at once"},
			&cli.DurationFlag{Name: "timeout", Local: true, Value: 10 * time.Minute, Usage: "stop a command after this `DURATION`"},
			&cli.BoolFlag{Name: "fail-fast", Local: true, Usage: "pass -failfast to go test, which is faster but may not name every test that catches a bug"},
			&cli.StringFlag{Name: "cache-dir", Local: true, Sources: cli.EnvVars("MUTPATCH_CACHE_DIR"), Usage: "keep results in this `FOLDER` (default: mutpatch in the user's cache folder)"},
			&cli.BoolFlag{Name: "no-cache", Local: true, Usage: "run every mutant, and keep no result"},
			&cli.BoolFlag{Name: "list", Local: true, Usage: "print the mutants and run nothing"},
		},
		Action:   commandAction,
		Commands: []*cli.Command{newRefreshCommand()},
		// runCommand prints the errors and chooses the exit status.
		OnUsageError:   func(_ context.Context, _ *cli.Command, err error, _ bool) error { return err },
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
	}
}

// commandVersion is the tag that the binary was built from, or installed at.
func commandVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		// Unreachable: go build puts it in every binary that it makes from a module.
		return "unknown"
	}
	return cmp.Or(info.Main.Version, "unknown")
}

// commandPaths are the patch files and folders that the user names.
//
//declscope:shared // refresh.go reads them the same way
func commandPaths(cmd *cli.Command) []string {
	if cmd.Args().Present() {
		return cmd.Args().Slice()
	}
	return []string{"mutants"}
}

func commandAction(ctx context.Context, cmd *cli.Command) error {
	jobs := cmd.Int("jobs")
	if jobs < 1 {
		return fmt.Errorf("--jobs is %d, not a positive number", jobs)
	}
	cfg, err := readConfig(".mutpatch.yaml")
	root, gone := os.Getwd()
	if err := errors.Join(err, gone); err != nil {
		return err
	}
	mutants, err := mutant.Load(commandPaths(cmd))
	if err != nil {
		return err
	}
	if mutants, err = chooseMutants(mutants, cmd.String("shard"), cmd.String("run")); err != nil {
		return err
	}
	if cmd.Bool("list") {
		for _, m := range mutants {
			_, _ = fmt.Fprintf(cmd.Writer, "%s: %s\n", m.Path, m.Name)
		}
		return nil
	}

	cfg.Root, cfg.Jobs, cfg.Timeout, cfg.FailFast = root, jobs, cmd.Duration("timeout"), cmd.Bool("fail-fast")
	cfg.NoCache, cfg.CacheDir = cmd.Bool("no-cache"), cmd.String("cache-dir")
	if cfg.CacheDir == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			return fmt.Errorf("%w: use --cache-dir", err)
		}
		cfg.CacheDir = filepath.Join(dir, "mutpatch")
	}
	if !filepath.IsAbs(cfg.CacheDir) {
		cfg.CacheDir = filepath.Join(root, cfg.CacheDir)
	}
	ok, err := reportRun(ctx, cfg, mutants, cmd.Writer)
	if err == nil && !ok {
		err = errCommandNotCaught
	}
	return err
}
