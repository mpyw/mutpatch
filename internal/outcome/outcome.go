// Package outcome judges what a run of a check proves about a mutant.
package outcome

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"github.com/mpyw/mutpatch/internal/mutant"
	"github.com/mpyw/mutpatch/internal/slot"
)

// Outcome says what became of a mutant.
type Outcome string

const (
	Caught       Outcome = "caught"       // the check failed with the bug
	Open         Outcome = "open"         // the check passed, as the Open trailer says
	Missed       Outcome = "MISSED"       // the check passed with the bug
	Stale        Outcome = "STALE"        // the check catches a bug marked Open
	Inconclusive Outcome = "INCONCLUSIVE" // the patch does not apply, or the check did not fail by itself
	Broken       Outcome = "BROKEN"       // the check fails without the bug, or the bug does not build
)

// OK reports whether the outcome is the one that the mutant asks for.
func (o Outcome) OK() bool { return o == Caught || o == Open }

// Step is what a mutant runs.
type Step string

const (
	Build Step = "the build"
	Check Step = "the check"
)

// Verdict is an outcome and what led to it.
type Verdict struct {
	Outcome Outcome
	Why     string   `json:"-"` // why it is not OK, and the end of the output that shows it
	By      []string // the Go tests that caught it, when go test names them
}

// Judge says what the last step of a mutant proves: what it printed, and how it
// ended. Only a check that failed by itself has caught the bug.
func Judge(m mutant.Mutant, step Step, out []byte, err error) Verdict {
	text := goText(out)
	expected := m.Expect != nil && (m.Expect.Match(out) || m.Expect.Match(text))
	switch {
	case err == nil && m.Open != "":
		return Verdict{Open, "", nil}
	case err == nil:
		return Verdict{Missed, "the check passed with the bug seeded", nil}
	case errors.Is(err, slot.ErrTimeout) || goTimeoutRE.Match(text):
		return Verdict{Inconclusive, string(step) + " timed out, so it proves nothing", nil}
	case !expected && stopped(text, err) != "":
		return Verdict{Inconclusive, string(step) + " " + stopped(text, err) + ", so it proves nothing\n" + tail(text), nil}
	case step == Build || !expected && goBuildRE.Match(text):
		return Verdict{Broken, "the bug does not build, so the check never judged it\n" + tail(text), nil}
	case m.Expect != nil && !expected:
		return Verdict{Inconclusive, "the check failed, but printed nothing that Expect matches\n" + tail(text), nil}
	case m.Open != "":
		return Verdict{Stale, "the check catches it now, so remove the Open trailer", failedTests(text)}
	default:
		return Verdict{Caught, "", failedTests(text)}
	}
}

// stopped says what kept a command from failing by itself, or "".
func stopped(text []byte, err error) string {
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return "did not run: " + err.Error()
	}
	switch code := exit.ExitCode(); {
	case code == -1:
		return "was stopped by a " + strings.TrimSpace(exit.Error())
	case code == 126 || code == 127:
		return "calls a command that cannot run"
	case code > 128 && code <= 128+64: // a shell adds 128 to the signal
		return fmt.Sprintf("was stopped by signal %d", code-128)
	case goKilledRE.Match(text):
		return "had a test binary that was killed"
	}
	return ""
}

var (
	goTimeoutRE = regexp.MustCompile(`(?m)^panic: test timed out after`)
	goKilledRE  = regexp.MustCompile(`(?m)^signal: (killed|terminated)`)
	// The second form is of go build, and the third of go vet, which has another
	// one for what it finds in code that does build.
	goBuildRE = regexp.MustCompile(`(?m)^FAIL\s.*\[(build|setup) failed\]$` +
		`|^# \S+( \[\S+\])?\n[^\s#]\S*\.go:\d+:\d+: ` +
		`|^# \S+( \[\S+\])?\n(# \[\S+\]\n)?vet: `)
	goFailRE = regexp.MustCompile(`(?m)^\s*--- FAIL: (\S+)`)
)

// goText turns the events of go test -json into what go test prints without it.
func goText(out []byte) []byte {
	var text []byte
	for line := range bytes.Lines(out) {
		var event struct {
			Action string
			Output string
		}
		if !bytes.HasPrefix(line, []byte("{")) || json.Unmarshal(line, &event) != nil || event.Action == "" {
			text = append(text, line...)
			continue
		}
		text = append(text, event.Output...)
	}
	return text
}

// failedTests are the tests that go test says failed, without those that only
// failed for a subtest. go test prints a test before its subtests.
func failedTests(out []byte) []string {
	var tests []string
	for _, match := range goFailRE.FindAllSubmatch(out, -1) {
		name := string(match[1])
		if n := len(tests); n > 0 && strings.HasPrefix(name, tests[n-1]+"/") {
			tests = tests[:n-1]
		}
		tests = append(tests, name)
	}
	return tests
}

// Unseeded is the verdict on every mutant of a check that fails without a bug.
func Unseeded(step Step, out []byte, err error) Verdict {
	return Verdict{Broken, fmt.Sprintf("%s fails with no bug seeded: %v\n%s", step, err, tail(goText(out))), nil}
}

// tail is the last lines of an output.
func tail(out []byte) string {
	lines := strings.Split(string(bytes.TrimSpace(out)), "\n")
	return strings.Join(lines[max(0, len(lines)-20):], "\n")
}
