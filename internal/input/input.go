// Package input finds the files that a check reads.
package input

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
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Rule says what the checks that it matches read. $1 in Packages, Tags, Files and
// Exclude is the first group of Check, and so on. With neither, they read every file.
type Rule struct {
	Check    *regexp.Regexp // nil matches every check
	Packages []string       // Go packages whose tests run, as folders: ./x or ./x/...
	Tags     string         // the build tags of Packages
	Files    []string       // other files, and folders with all in them
	Exclude  []string       // globs of files, and of folders with all in them, that they do not read
	Build    string         // a shell command to run before the check, or ""
	Copy     []string       // ignored files that the check needs
	Overlay  bool           // whether the check neither writes files nor reads Go code itself
	Serial   bool           // whether no other serial check may run at the same time
}

// Set is what some checks read. Checks that read the same share one.
type Set struct {
	ID      string   // names the set, whatever its files hold
	Digest  string   // changes when a file of the set does
	Files   []string // sorted, relative to the checkout
	Build   string
	Copy    []string
	Overlay bool
	Serial  bool
}

// Resolve finds the set of each check. files are those of the checkout at root,
// sorted. root is absolute, with no symlink in it, as the go command names it. The first rule that matches a check counts, and rest when none does.
func Resolve(ctx context.Context, root string, files []string, rules []Rule, rest Rule, checks []string) (map[string]*Set, error) {
	wanted := map[string]Rule{}
	packages := map[string][]string{} // by tags
	for _, check := range checks {
		rule := rest
		for _, r := range rules {
			if match := r.Check.FindStringSubmatchIndex(check); match != nil {
				rule = r
				rule.Packages, rule.Files, rule.Exclude = nil, nil, nil
				for _, p := range r.Packages {
					rule.Packages = append(rule.Packages, path.Clean(r.expand(p, check, match)))
				}
				for _, f := range r.Files {
					rule.Files = append(rule.Files, path.Clean(r.expand(f, check, match)))
				}
				for _, glob := range r.Exclude {
					rule.Exclude = append(rule.Exclude, path.Clean(groupRE.ReplaceAllStringFunc(glob, func(group string) string {
						return globRE.ReplaceAllString(r.expand(group, check, match), `\$0`) // no glob of its own
					})))
				}
				rule.Tags = r.expand(r.Tags, check, match)
				break
			}
		}
		wanted[check] = rule
		packages[rule.Tags] = append(packages[rule.Tags], rule.Packages...)
	}
	graphs := map[string]graph{}
	for tags, patterns := range packages {
		if len(patterns) == 0 {
			continue
		}
		slices.Sort(patterns)
		g, err := load(ctx, root, tags, slices.Compact(patterns))
		if err != nil {
			return nil, err
		}
		graphs[tags] = g
	}

	sets := map[string]*Set{} // by ID
	hashes := hasher{root, map[string]string{}}
	found := map[string]*Set{}
	for check, rule := range wanted {
		set := &Set{Files: files, Build: rule.Build, Copy: rule.Copy, Overlay: rule.Overlay, Serial: rule.Serial}
		if len(rule.Packages)+len(rule.Files) > 0 {
			reads := graphs[rule.Tags].reads(rule.Packages)
			set.Files = nil
			for _, file := range files {
				if slices.Contains(versions, file) || reads(file) || slices.ContainsFunc(rule.Files, func(name string) bool { return within(file, name) }) {
					set.Files = append(set.Files, file)
				}
			}
		}
		for _, glob := range rule.Exclude {
			if !slices.ContainsFunc(files, func(file string) bool { return matches(file, glob) }) {
				return nil, fmt.Errorf("exclude has %q, which is no file of the repository", glob)
			}
		}
		if len(rule.Exclude) > 0 {
			set.Files = slices.DeleteFunc(slices.Clone(set.Files), func(file string) bool {
				return !slices.Contains(versions, file) && slices.ContainsFunc(rule.Exclude, func(glob string) bool { return matches(file, glob) })
			})
		}
		name := fmt.Appendf(nil, "%q %q %q %v", set.Files, set.Build, set.Copy, set.Overlay)
		if set.Serial {
			name = append(name, " serial"...) // and nothing otherwise, which keeps the results of older versions
		}
		id := sha256.Sum256(name)
		set.ID = hex.EncodeToString(id[:])[:16]
		if known, ok := sets[set.ID]; ok {
			found[check] = known
			continue
		}
		digest, err := hashes.set(set)
		if err != nil {
			return nil, err
		}
		set.Digest = digest
		sets[set.ID], found[check] = set, set
	}
	return found, nil
}

func (r Rule) expand(template, check string, match []int) string {
	return string(r.Check.ExpandString(nil, template, check, match))
}

// groupRE matches what regexp.Expand takes for a group: $1x is the group 1x.
var groupRE = regexp.MustCompile(`\$\$|\$(\w+)|\$\{(\w+)\}`)

// globRE matches what path.Match takes for more than itself.
var globRE = regexp.MustCompile(`[*?\[\\]`)

// Validate finds a group in Packages, Tags, Files or Exclude that Check does not
// have, since expanding it would leave a hole, and a malformed glob.
func (r Rule) Validate() error {
	for _, template := range slices.Concat(r.Packages, r.Files, r.Exclude, []string{r.Tags}) {
		for _, match := range groupRE.FindAllStringSubmatch(template, -1) {
			name := match[1] + match[2]
			n, err := strconv.Atoi(name)
			if name != "" && (err != nil || n > r.Check.NumSubexp()) && !slices.Contains(r.Check.SubexpNames(), name) {
				return fmt.Errorf("%q uses $%s, but %q has no such group. Write ${1}x for $1 before a letter", template, name, r.Check)
			}
		}
	}
	for _, glob := range r.Exclude {
		if _, err := path.Match(glob, ""); err != nil {
			return fmt.Errorf("exclude has %q, which is not a glob", glob)
		}
	}
	return nil
}

// versions are the files that choose the version of a tool. Without them a check
// could run with another Go than it does in the checkout.
var versions = []string{"mise.toml", ".mise.toml", ".config/mise.toml", ".tool-versions", ".go-version"}

// ownVersionRE matches the version of mutpatch in such a file. It decides no outcome
// of a check: Config.key has a number for that. So each version counts as 0.1.1, the
// one that the first results were kept with, and an upgrade keeps all results.
var ownVersionRE = regexp.MustCompile(`(mpyw/mutpatch"?[ \t=]+"?)v?[0-9][0-9A-Za-z.+-]*`)

// within reports whether a file is name, or in the folder name.
func within(file, name string) bool {
	return name == "." || file == name || strings.HasPrefix(file, name+"/")
}

// matches reports whether a glob matches the whole path of a file, or of a folder
// that it is in. A * does not match a slash.
func matches(file, glob string) bool {
	for name := file; name != "."; name = path.Dir(name) {
		if ok, _ := path.Match(glob, name); ok {
			return true
		}
	}
	return false
}

// graph has, for each folder with a Go package, what its tests are built from.
type graph struct {
	folders map[string]map[string]bool // the folders of the packages
	files   map[string]map[string]bool // files elsewhere: embedded ones and go.mod
}

// load asks the go command for the packages that match the patterns, and for all
// that they and their tests import.
func load(ctx context.Context, root, tags string, patterns []string) (graph, error) {
	args := []string{"list", "-deps", "-test", "-tags", tags, "-json=ImportPath,Dir,Deps,Module,EmbedFiles,TestEmbedFiles,XTestEmbedFiles", "--"}
	for _, p := range patterns {
		args = append(args, "./"+p)
	}
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			err = errors.New(strings.TrimSpace(string(exit.Stderr)))
		}
		return graph{}, fmt.Errorf("list the packages of checks: %w", err)
	}

	type listed struct {
		ImportPath, Dir                                   string
		Deps, EmbedFiles, TestEmbedFiles, XTestEmbedFiles []string
		Module                                            *struct{ GoMod string }
	}
	local := func(name string) (string, bool) {
		rel, err := filepath.Rel(root, name)
		return filepath.ToSlash(rel), name != "" && err == nil && filepath.IsLocal(rel)
	}
	folders := map[string]string{} // by import path, those of the checkout
	extra := map[string][]string{} // by folder
	var all []listed
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var p listed
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return graph{}, fmt.Errorf("list the packages of checks: %w", err)
		}
		dir, ok := local(p.Dir)
		if !ok {
			continue
		}
		folders[plain(p.ImportPath)] = dir
		for _, file := range slices.Concat(p.EmbedFiles, p.TestEmbedFiles, p.XTestEmbedFiles) {
			extra[dir] = append(extra[dir], path.Join(dir, file))
		}
		if p.Module != nil {
			if mod, ok := local(p.Module.GoMod); ok {
				extra[dir] = append(extra[dir], mod, strings.TrimSuffix(mod, ".mod")+".sum")
			}
		}
		all = append(all, p)
	}

	g := graph{map[string]map[string]bool{}, map[string]map[string]bool{}}
	for _, p := range all {
		dir := folders[plain(p.ImportPath)]
		if g.folders[dir] == nil {
			g.folders[dir] = map[string]bool{}
			g.files[dir] = map[string]bool{"go.work": true, "go.work.sum": true, "vendor/modules.txt": true}
		}
		for _, dep := range append(p.Deps, p.ImportPath) {
			if d, ok := folders[plain(dep)]; ok {
				g.folders[dir][d] = true
				for _, file := range extra[d] {
					g.files[dir][file] = true
				}
			}
		}
	}
	return g, nil
}

// plain takes from an import path what go list adds for a test: p.test is the
// binary, and "p [p.test]" and "p_test [p.test]" are what it is built from.
func plain(importPath string) string {
	p, _, variant := strings.Cut(importPath, " [")
	if variant {
		return strings.TrimSuffix(p, "_test")
	}
	return strings.TrimSuffix(p, ".test")
}

// reads returns whether the tests of the packages read a file.
func (g graph) reads(patterns []string) func(file string) bool {
	folders, files := map[string]bool{}, map[string]bool{}
	var testdata []string
	for dir := range g.folders {
		if slices.ContainsFunc(patterns, func(p string) bool {
			parent, all := strings.CutSuffix(p, "/...")
			return dir == p || p == "..." || all && within(dir, parent)
		}) {
			maps.Copy(folders, g.folders[dir])
			maps.Copy(files, g.files[dir])
			testdata = append(testdata, path.Join(dir, "testdata"))
		}
	}
	return func(file string) bool {
		return folders[path.Dir(file)] || files[file] ||
			slices.ContainsFunc(testdata, func(dir string) bool { return within(file, dir) })
	}
}

// hasher hashes files, each once.
type hasher struct {
	root  string
	known map[string]string
}

func (h hasher) set(s *Set) (string, error) {
	sum := sha256.New()
	add := func(name string) error {
		hash, err := h.file(name)
		if err == nil {
			_, err = fmt.Fprintf(sum, "%q %s\n", name, hash)
		}
		return err
	}
	for _, name := range s.Files {
		if err := add(name); err != nil {
			return "", err
		}
	}
	for _, name := range s.Copy {
		err := filepath.WalkDir(filepath.Join(h.root, name), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			return add(strings.TrimPrefix(p, h.root+"/"))
		})
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func (h hasher) file(name string) (string, error) {
	if hash, ok := h.known[name]; ok {
		return hash, nil
	}
	full := filepath.Join(h.root, name)
	info, err := os.Lstat(full)
	if err != nil {
		return "", err
	}
	var data []byte
	if info.Mode()&fs.ModeSymlink != 0 {
		var target string
		target, err = os.Readlink(full)
		data = []byte(target)
	} else {
		data, err = os.ReadFile(full)
	}
	if err != nil {
		return "", err
	}
	if slices.Contains(versions, name) {
		data = ownVersionRE.ReplaceAll(data, []byte("${1}0.1.1"))
	}
	h.known[name] = fmt.Sprintf("%v %x", info.Mode(), sha256.Sum256(data))
	return h.known[name], nil
}
