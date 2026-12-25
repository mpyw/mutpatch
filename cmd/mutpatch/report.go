package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mpyw/mutpatch/internal/mutant"
	"github.com/mpyw/mutpatch/internal/outcome"
	"github.com/mpyw/mutpatch/internal/runner"
)

type reportPrinter struct {
	w     io.Writer
	color bool
}

// newReportPrinter colors on a terminal and in GitHub Actions, unless NO_COLOR is set.
//
//declscope:shared // refresh.go prints with it too
func newReportPrinter(w io.Writer) reportPrinter {
	color := os.Getenv("GITHUB_ACTIONS") == "true"
	if f, ok := w.(*os.File); ok && !color {
		info, err := f.Stat()
		color = err == nil && info.Mode()&os.ModeCharDevice != 0
	}
	return reportPrinter{w, color && os.Getenv("NO_COLOR") == ""}
}

//declscope:shared // refresh.go prints with it too
func (p reportPrinter) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(p.w, format, args...)
}

func (p reportPrinter) outcome(o outcome.Outcome) string {
	text := fmt.Sprintf("%-12s", o)
	if !p.color {
		return text
	}
	code := "33"
	switch {
	case o.OK():
		code = "32"
	case o == outcome.Missed:
		code = "1;31"
	}
	return "\033[" + code + "m" + text + "\033[0m"
}

// reportTests names the tests that caught a bug, the first three of them.
func reportTests(tests []string) string {
	if len(tests) == 0 {
		return ""
	}
	text := "  by " + strings.Join(tests[:min(3, len(tests))], ", ")
	if more := len(tests) - 3; more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text
}

// reportRun runs the mutants, prints a line as each finishes, and then says again
// which are not caught, and why.
//
//declscope:shared // command.go runs it
func reportRun(ctx context.Context, cfg runner.Config, mutants []mutant.Mutant, w io.Writer) (bool, error) {
	p := newReportPrinter(w)
	start := time.Now()
	clock := func() string {
		secs := int(time.Since(start).Seconds())
		return fmt.Sprintf("%d:%02d", secs/60, secs%60)
	}
	finished := 0
	results, err := runner.Run(ctx, cfg, mutants,
		func(command string, passes bool) {
			word := "passes"
			if !passes {
				word = "FAILS"
			}
			p.printf("baseline  %s  %s  %s\n", clock(), word, command)
		},
		func(r runner.Result) {
			finished++
			took := fmt.Sprintf("%.1fs", r.Took.Seconds())
			if r.Overlay {
				took += " via overlay"
			}
			if r.Cached {
				took = "cached"
			}
			p.printf("%*d/%d  %s  %s  %s: %s%s  %s\n", len(fmt.Sprint(len(mutants))), finished, len(mutants),
				clock(), p.outcome(r.Outcome), r.Mutant.Path, r.Mutant.Name, reportTests(r.By), took)
		})
	if err != nil {
		return false, err
	}

	counts, bad, cached := map[outcome.Outcome]int{}, 0, 0
	for _, r := range results {
		counts[r.Outcome]++
		if r.Cached {
			cached++
		}
		if r.Outcome.OK() {
			continue
		}
		if bad == 0 {
			p.printf("\n")
		}
		bad++
		p.printf("%s  %s: %s\n    %s\n", p.outcome(r.Outcome), r.Mutant.Path, r.Mutant.Name, strings.ReplaceAll(r.Why, "\n", "\n    "))
	}
	p.printf("\n%d of %d caught", counts[outcome.Caught], len(results))
	if n := counts[outcome.Open]; n > 0 {
		p.printf(", %d open", n)
	}
	p.printf(", %d not as asked", bad)
	if cached > 0 {
		p.printf(", %d from the cache", cached)
	}
	p.printf("\n")
	return bad == 0, nil
}
