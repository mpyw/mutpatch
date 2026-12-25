// Package mutant reads mutants: patch files that each seed one bug.
package mutant

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/bluekeyes/go-gitdiff/gitdiff"
)

// Mutant is one bug, and the command that must catch it.
type Mutant struct {
	Path   string         // the patch file, as it was found
	Name   string         // the first line of the file
	Check  string         // the shell command that must fail with the bug
	Build  string         // a shell command that must still pass with the bug, or ""
	Open   string         // why no check catches the bug yet, or ""
	Patch  []byte         // the diff, without the text above it
	Files  []string       // the files that the diff names, old and new
	Expect *regexp.Regexp // what the failing check must print, or nil
}

// Load reads the mutants of each path: a patch file, or a folder that is
// searched for *.patch. They are sorted by path, and each is read once.
func Load(paths []string) ([]Mutant, error) {
	var files []string
	for _, root := range paths {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && (path == root || filepath.Ext(path) == ".patch") {
				files = append(files, filepath.Clean(path))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(files)
	files = slices.Compact(files)

	var mutants []Mutant
	var errs []error
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err == nil {
			var m Mutant
			if m, err = parse(data); err == nil {
				m.Path = file
				mutants = append(mutants, m)
				continue
			}
			err = fmt.Errorf("%s: %w", file, err)
		}
		errs = append(errs, err)
	}
	return mutants, errors.Join(errs...)
}

// IsMutant reports whether a file can be read as a mutant.
func IsMutant(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	_, err = parse(data)
	return err == nil
}

var trailerRE = regexp.MustCompile(`^([A-Za-z][A-Za-z-]*):[ \t]+(\S.*)$`)

// parse reads one mutant. Above the diff are its name, any prose, and last a
// paragraph of trailers, as in a commit message.
func parse(data []byte) (Mutant, error) {
	var m Mutant
	files, preamble, err := gitdiff.Parse(bytes.NewReader(data))
	if err != nil {
		return m, fmt.Errorf("read the diff: %w", err)
	}
	if len(files) == 0 {
		return m, errors.New("no diff")
	}
	m.Patch = data[len(preamble):]
	for _, f := range files {
		for _, name := range []string{f.OldName, f.NewName} {
			if name != "" && !filepath.IsLocal(name) {
				return m, fmt.Errorf("the diff names %s, which is outside of the checkout", name)
			}
			if name != "" && !slices.Contains(m.Files, name) {
				m.Files = append(m.Files, name)
			}
		}
	}

	text := strings.TrimSpace(strings.ReplaceAll(preamble, "\r\n", "\n"))
	cut := strings.LastIndex(text, "\n\n")
	if cut < 0 {
		return m, errors.New("want a name, a blank line, and trailers above the diff")
	}
	m.Name, _, _ = strings.Cut(text, "\n")
	for line := range strings.Lines(strings.TrimSpace(text[cut:])) {
		line = strings.TrimSpace(line)
		match := trailerRE.FindStringSubmatch(line)
		if match == nil {
			return m, fmt.Errorf("%q is not a trailer, which is written as Key: value", line)
		}
		var field *string
		var expect string
		switch match[1] {
		case "Check":
			field = &m.Check
		case "Build":
			field = &m.Build
		case "Open":
			field = &m.Open
		case "Expect":
			if m.Expect != nil {
				expect = m.Expect.String()
			}
			field = &expect
		default:
			return m, fmt.Errorf("unknown trailer %s: want Check, Expect, Build, or Open", match[1])
		}
		if *field != "" {
			return m, fmt.Errorf("two %s trailers", match[1])
		}
		*field = match[2]
		if expect != "" {
			if m.Expect, err = regexp.Compile("(?m)" + expect); err != nil {
				return m, fmt.Errorf("the Expect trailer: %w", err)
			}
		}
	}
	if m.Check == "" {
		return m, errors.New("no Check trailer")
	}
	return m, nil
}
