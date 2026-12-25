package main

import (
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// aloneMutant changes the one line of a file, or adds the file.
type aloneMutant struct {
	file, from, to     string
	check, build, open string
}

func (m aloneMutant) patch() string {
	text := "a bug\n\nCheck: " + m.check + "\n"
	if m.build != "" {
		text += "Build: " + m.build + "\n"
	}
	if m.open != "" {
		text += "Open: " + m.open + "\n"
	}
	text += "\ndiff --git a/" + m.file + " b/" + m.file + "\n"
	if m.from == "" {
		return text + "new file mode 100644\n--- /dev/null\n+++ b/" + m.file + "\n@@ -0,0 +1 @@\n+" + m.to + "\n"
	}
	return text + "--- a/" + m.file + "\n+++ b/" + m.file + "\n@@ -1 +1 @@\n-" + m.from + "\n+" + m.to + "\n"
}

// aloneConfig is a .mutpatch.yaml, in parts.
type aloneConfig struct {
	build   string
	copied  bool // whether out is copied
	ruleFor string
	reads   []string // what the checks that ruleFor matches read
	overlay bool
}

func (c aloneConfig) yaml() string {
	text := ""
	if c.build != "" {
		text += "build: " + c.build + "\n"
	}
	if c.copied {
		text += "copy: [out]\n"
	}
	if c.ruleFor != "" {
		text += "checks:\n  - match: " + c.ruleFor + "\n    files: [" + strings.Join(c.reads, ", ") + "]\n"
		if c.overlay {
			text += "    overlay: true\n"
		}
	}
	return text
}

// aloneOutcome is what mutpatch must say of a mutant, found in the plain way: in a
// new folder, with nothing else going on, and with no code of mutpatch.
func aloneOutcome(t *testing.T, files map[string]string, c aloneConfig, m aloneMutant) string {
	restricted := c.ruleFor != "" && strings.Contains(m.check, c.ruleFor)
	fails := func(bug bool) (string, bool) {
		dir := t.TempDir()
		run := func(stdin, name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Dir, cmd.Stdin = dir, strings.NewReader(stdin)
			return cmd.Run()
		}
		for name, text := range files {
			extra := strings.HasPrefix(name, "out/")
			if extra && !c.copied || !extra && restricted && !slices.Contains(c.reads, name) {
				continue
			}
			full := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if bug && run(m.patch(), "git", "apply", "-") != nil {
			return "INCONCLUSIVE", true
		}
		for _, build := range []string{c.build, m.build} {
			if run("", "sh", "-c", build) != nil {
				return "BROKEN", true
			}
		}
		return "", run("", "sh", "-c", m.check) != nil
	}
	if _, failed := fails(false); failed {
		return "BROKEN"
	}
	if _, ok := files[m.file]; ok && restricted && !slices.Contains(c.reads, m.file) {
		return "INCONCLUSIVE"
	}
	other, failed := fails(true)
	switch {
	case other != "":
		return other
	case failed && m.open != "":
		return "STALE"
	case failed:
		return "caught"
	case m.open != "":
		return "open"
	}
	return "MISSED"
}

var aloneFileRE = regexp.MustCompile(`[abc]\.go`)

var aloneLineRE = regexp.MustCompile(`(?m)^ *\d+/\d+  \S+  (\S+) +mutants/(\d+)\.patch: `)

// However mutants are run, together, in any order, on any number of workers, and
// with the results of runs before edits, each gets the outcome that it has alone.
func TestEachMutantIsAsAlone(t *testing.T) {
	names := []string{"a.go", "b.go", "c.go"}
	name := rapid.SampledFrom(names)
	// Most checks must pass without a bug, or every mutant is BROKEN.
	word := rapid.SampledFrom([]string{"good", "good", "good", "bad"})
	// A step reads, writes, or builds. Several write what a later mutant can find.
	step := rapid.Custom(func(t *rapid.T) string {
		f, g := name.Draw(t, "file"), name.Draw(t, "other")
		return rapid.SampledFrom([]string{
			"grep -qv bad " + f,
			"test -f " + f,
			"test ! -e out/" + f,
			"! grep -q bad out/" + f,
			"! grep -qr bad out",
			"test $(ls out | wc -l) -lt 3",
			"mkdir -p out && cp " + f + " out/" + g,
			"echo bad >" + f,
			"touch litter",
			"test ! -e litter",
			"rm -rf out",
		}).Draw(t, "step")
	})
	steps := func(t *rapid.T, label string) string {
		return strings.Join(rapid.SliceOfN(step, 1, 2).Draw(t, label), " && ")
	}

	set := false
	flag.Visit(func(f *flag.Flag) { set = set || f.Name == "rapid.checks" })
	if !set {
		// A case runs git and sh many times, so the default of 100 takes minutes.
		if err := flag.Set("rapid.checks", "25"); err != nil {
			t.Fatal(err)
		}
	}
	outcomes := map[string]int{}
	defer func() { t.Log(outcomes) }()
	rapid.Check(t, func(r *rapid.T) {
		files := map[string]string{".gitignore": "out/\n"}
		for _, f := range names[:rapid.SampledFrom([]int{3, 3, 2}).Draw(r, "files")] {
			files[f] = word.Draw(r, f) + "\n"
		}
		if rapid.Bool().Draw(r, "built before") {
			files["out/a.go"] = "good\n"
		}
		_, out := files["out/a.go"]
		c := aloneConfig{
			copied: out && rapid.Bool().Draw(r, "copy"),
			build:  rapid.SampledFrom([]string{"", "mkdir -p out && for f in *.go; do cp $f out/; done"}).Draw(r, "build"),
		}
		if rapid.Bool().Draw(r, "rule") {
			c.ruleFor = name.Draw(r, "match")
			c.reads = rapid.SliceOfNDistinct(name, 1, 3, rapid.ID).Draw(r, "reads")
			c.overlay = rapid.Bool().Draw(r, "overlay")
		}
		files[".mutpatch.yaml"] = c.yaml()

		checks := make([]string, rapid.IntRange(1, 2).Draw(r, "checks"))
		for i := range checks {
			// Most checks end with a look at what a bug may change.
			look := name.Draw(r, "looks at")
			checks[i] = steps(r, "check") + rapid.SampledFrom([]string{"", " && ! grep -q bad " + look, " && ! grep -qr bad out", " && ! grep -qr bad out " + look}).Draw(r, "look")
		}
		mutants := make([]aloneMutant, rapid.IntRange(2, 4).Draw(r, "mutants"))
		for i := range mutants {
			check := rapid.SampledFrom(checks).Draw(r, "check of")
			f := name.Draw(r, "bug in")
			if read := aloneFileRE.FindAllString(check, -1); read != nil && rapid.IntRange(0, 3).Draw(r, "bug elsewhere") > 0 {
				f = read[len(read)-1]
			}
			mutants[i] = aloneMutant{
				file: f, from: strings.TrimSpace(files[f]), to: "bad",
				check: check,
				open:  rapid.SampledFrom([]string{"", "", "#1"}).Draw(r, "open"),
			}
			if rapid.IntRange(0, 2).Draw(r, "has build") == 0 {
				mutants[i].build = steps(r, "build of")
			}
		}

		tree := maps.Clone(files)
		for i, m := range mutants {
			tree[fmt.Sprintf("mutants/%d.patch", i)] = m.patch()
		}
		commandRepo(t, tree)
		for range rapid.IntRange(1, 3).Draw(r, "runs") {
			_, out := commandExec(t, "-j", fmt.Sprint(rapid.IntRange(1, 3).Draw(r, "jobs")))
			got := map[string]string{}
			for _, match := range aloneLineRE.FindAllStringSubmatch(out, -1) {
				got[match[2]] = match[1]
			}
			for i, m := range mutants {
				want := aloneOutcome(t, files, c, m)
				outcomes[want]++
				if got[fmt.Sprint(i)] != want {
					r.Fatalf("mutant %d is %s, but alone %s\n%+v\n%s\n%v\n%s", i, got[fmt.Sprint(i)], want, m, c.yaml(), files, out)
				}
			}
			// Edits for the next run. Results of this one must not survive them.
			i := rapid.IntRange(0, len(mutants)-1).Draw(r, "edit mutant")
			switch rapid.IntRange(0, 2).Draw(r, "edit trailer") {
			case 0:
				mutants[i].open = map[string]string{"": "#1"}[mutants[i].open]
			case 1:
				mutants[i].build = steps(r, "new build")
			}
			if err := os.WriteFile(fmt.Sprintf("mutants/%d.patch", i), []byte(mutants[i].patch()), 0o644); err != nil {
				r.Fatal(err)
			}
			f := rapid.SampledFrom(slices.Sorted(maps.Keys(files))).Draw(r, "edit")
			if strings.HasSuffix(f, ".go") && rapid.Bool().Draw(r, "edit it") {
				files[f] = word.Draw(r, "text") + "\n"
				if err := os.WriteFile(f, []byte(files[f]), 0o644); err != nil {
					r.Fatal(err)
				}
			}
		}
	})
}
