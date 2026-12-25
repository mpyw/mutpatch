package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mpyw/mutpatch/internal/mutant"
	"github.com/mpyw/mutpatch/internal/refresh"
)

//declscope:shared // command.go adds it
func newRefreshCommand() *cli.Command {
	return &cli.Command{
		Name:      "refresh",
		Usage:     "show the patches that no longer fit the code, made again",
		ArgsUsage: "[patch file or folder ...]",
		Description: "It needs the index line of git diff, and the version of the file that the line\n" +
			"names. It refuses a patch when the place of the bug is in doubt.\n\n" +
			"It cannot see every wrong place. When code near a bug was copied, read the diff:\n" +
			"a bug in the wrong place can be caught too.\n\n" +
			"With --write, run git add on the changed code first. The next refresh needs it.\n\n" +
			"Exit status: 0 when all patches fit or are written, 1 when one is stale or\n" +
			"refused, 2 on an error.",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "run", Usage: "refresh only the mutants whose path or text matches this `REGEXP`"},
			&cli.BoolFlag{Name: "write", Usage: "write the patches that it shows"},
		},
		Action:       refreshAction,
		OnUsageError: func(_ context.Context, _ *cli.Command, err error, _ bool) error { return err },
	}
}

func refreshAction(ctx context.Context, cmd *cli.Command) error {
	for _, name := range []string{"run", "shard", "jobs", "timeout", "fail-fast", "list"} {
		if cmd.Root().IsSet(name) {
			return fmt.Errorf("refresh does not read --%s in front of it", name)
		}
	}
	if err := refresh.GitRoot(ctx); err != nil {
		return err
	}
	mutants, err := mutant.Load(commandPaths(cmd))
	if err != nil {
		return err
	}
	if mutants, err = chooseMutants(mutants, "1/1", cmd.String("run")); err != nil {
		return err
	}
	p := newReportPrinter(cmd.Writer)
	write := cmd.Bool("write")
	stale, refused := 0, 0
	for _, m := range mutants {
		res, err := refresh.Mutant(ctx, m)
		if err != nil {
			return fmt.Errorf("%s: %w", m.Path, err)
		}
		if write && res.Unsaved != "" {
			res.Refused = res.Unsaved + ": git does not have this file as it is now, so run git add on it first"
		}
		switch {
		case res.Refused != "":
			refused++
			p.printf("REFUSED  %s: %s\n    %s\n\n", m.Path, m.Name, res.Refused)
		case res.Patch != nil:
			stale++
			p.printf("stale    %s: %s\n", m.Path, m.Name)
			for _, move := range res.Moves {
				was, now := fmt.Sprintf("%s:%d  %s", move.File, move.OldLine, move.OldIn), fmt.Sprintf("%s:%d  %s", move.File, move.NewLine, move.NewIn)
				p.printf("    was %s\n    now %s\n", strings.TrimSpace(was), strings.TrimSpace(now))
			}
			p.printf("%s\n", res.Patch)
			if write {
				if err := refreshWrite(m, res.Patch); err != nil {
					return err
				}
			}
		}
	}
	p.printf("%d of %d fit, %d stale, %d refused\n", len(mutants)-stale-refused, len(mutants), stale, refused)
	switch {
	case stale > 0 && write:
		p.printf("The stale ones are written. Read git diff, then run mutpatch and check which tests catch them.\n")
	case stale > 0:
		p.printf("Nothing is written. Check that each bug is still the one that its name says, then use --write.\n")
	}
	if refused > 0 || stale > 0 && !write {
		return errCommandNotCaught
	}
	return nil
}

// refreshWrite keeps the text above the diff as it is.
func refreshWrite(m mutant.Mutant, patch []byte) error {
	path, err := filepath.EvalSymlinks(m.Path)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0) // a rename would replace a read-only file too
	if err != nil {
		return err
	}
	data, err := io.ReadAll(file)
	info, gone := file.Stat()
	if err := errors.Join(err, gone, file.Close()); err != nil {
		// Unreachable: Load has read the file, and it is open.
		return err
	}
	text, ok := bytes.CutSuffix(data, m.Patch)
	if !ok {
		return fmt.Errorf("%s: the file changed in the meantime", m.Path)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".refresh-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone already when all went well
	_, err = tmp.Write(slices.Concat(text, patch))
	if err = errors.Join(err, tmp.Chmod(info.Mode()), tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	return err
}
