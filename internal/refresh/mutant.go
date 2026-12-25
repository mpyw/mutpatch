// Package refresh makes patches again that no longer fit the code around the bug.
//
// A bug that a refresh puts in the wrong place can still be caught, and then
// nobody sees that its place has no guard any more. So whatever leaves a doubt is
// refused: a person who makes one patch again loses a minute. Even so, two versions
// of a file cannot show every wrong place, and somebody has to read the new diffs.
package refresh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/bluekeyes/go-gitdiff/gitdiff"

	"github.com/mpyw/mutpatch/internal/mutant"
)

// MutantResult is what a refresh makes of one mutant.
type MutantResult struct {
	Refused string // why it needs a person, or ""
	Patch   []byte // the new diff, or nil when the old one still holds
	Moves   []MutantMove
	Unsaved string // a file that git does not have as it is now, or ""
}

// MutantMove says where the bug was and where it is now, for a person to check.
type MutantMove struct {
	File             string
	OldLine, NewLine int64
	OldIn, NewIn     string // the code around it, from the outside, as "func f() { > if ok {"
}

// Mutant makes the diff of m again for the files as they are now in the current
// folder. It writes nothing.
func Mutant(ctx context.Context, m mutant.Mutant) (MutantResult, error) {
	files, _, err := gitdiff.Parse(bytes.NewReader(m.Patch))
	if err != nil {
		return MutantResult{}, err
	}
	if head, _, _ := bytes.Cut(m.Patch, []byte("\n")); bytes.HasSuffix(head, []byte("\r")) {
		return MutantResult{Refused: "the patch file has CRLF line ends"}, nil
	}
	starts := mutantSectionRE.FindAllIndex(m.Patch, -1)
	if len(starts) != len(files) {
		return MutantResult{Refused: "the diff is not one of git diff"}, nil
	}
	seen := map[string]bool{}
	for _, f := range files {
		name := mutantSection{File: f}.name()
		if seen[name] {
			return MutantResult{Refused: name + ": the diff has two parts about this file"}, nil
		}
		seen[name] = true
	}
	var res MutantResult
	var patch []byte
	changed := false
	for i, f := range files {
		end := len(m.Patch)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		s := mutantSection{f, m.Patch[starts[i][0]:end]}
		diff, moves, err := s.refresh(ctx)
		if err == nil && diff != nil {
			var saved bool
			if saved, err = gitHas(ctx, diff); !saved {
				res.Unsaved = s.name()
			}
		}
		if why, ok := errors.AsType[placeDoubt](err); ok {
			return MutantResult{Refused: s.name() + ": " + why.Error()}, nil
		}
		if err != nil {
			return MutantResult{}, err
		}
		changed = changed || diff != nil
		if diff == nil {
			diff = s.diff
		}
		patch = append(patch, diff...)
		res.Moves = append(res.Moves, moves...)
	}
	if changed {
		res.Patch = patch
	}
	return res, nil
}

var (
	mutantSectionRE = regexp.MustCompile(`(?m)^diff --git `)
	//declscope:shared // git.go reads the ids of a diff with it
	mutantIndexRE = regexp.MustCompile(`(?m)^index [0-9a-f]+\.\.[0-9a-f]+`)
	mutantIDRE    = regexp.MustCompile(`^[0-9a-f]{7,}$`)
)

// mutantSection is the part of a diff about one file.
type mutantSection struct {
	*gitdiff.File
	diff []byte
}

func (s mutantSection) name() string {
	if s.IsNew {
		return s.NewName
	}
	return s.OldName
}

// refresh returns the new diff, or nil when the old one holds.
func (s mutantSection) refresh(ctx context.Context) ([]byte, []MutantMove, error) {
	info, err := os.Lstat(s.name())
	gone := errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
	switch {
	case err != nil && !gone:
		return nil, nil, err
	case s.IsNew && gone:
		return nil, nil, s.holds(ctx)
	case s.IsNew:
		return nil, nil, placeDoubt("the patch makes this file, and it is there now")
	case gone:
		return nil, nil, placeDoubt("the file is gone")
	case !info.Mode().IsRegular():
		return nil, nil, placeDoubt("not a regular file")
	}
	ours, err := os.ReadFile(s.name())
	if err != nil {
		return nil, nil, err
	}
	stored, err := gitBlobID(ctx, ours, s.name())
	if err != nil {
		return nil, nil, err
	}
	asIs, err := gitBlobID(ctx, ours, "")
	if err != nil {
		return nil, nil, err
	}
	hasIDs := mutantIDRE.MatchString(s.OldOIDPrefix) && mutantIDRE.MatchString(s.NewOIDPrefix)
	if hasIDs && strings.HasPrefix(stored, s.OldOIDPrefix) {
		return nil, nil, s.holds(ctx) // the very file that the patch was made for
	}
	switch {
	case s.IsBinary, s.IsRename, s.IsCopy, s.IsDelete, s.NewMode != 0 && s.NewMode != s.OldMode:
		return nil, nil, placeDoubt("the file changed, and only a patch of its text can be made again")
	case asIs != stored:
		return nil, nil, placeDoubt("the file changed, and git stores it in another form than it has here, for example with other line ends")
	case s.hasTail():
		return nil, nil, placeDoubt("the patch file has more text after the diff")
	case !hasIDs:
		return nil, nil, placeDoubt("the diff has no index line, which names the version that it was made for")
	}

	base, err := git(ctx, ".", nil, "cat-file", "blob", s.OldOIDPrefix)
	if err != nil {
		return nil, nil, placeDoubt(fmt.Sprintf("the version that it was made for, %s, is not in this repository", s.OldOIDPrefix))
	}
	if bytes.IndexByte(slices.Concat(ours, base), 0) >= 0 {
		return nil, nil, placeDoubt("git takes the file for a binary one")
	}
	bugged, err := s.apply(base)
	if err != nil {
		return nil, nil, placeDoubt("the diff does not fit the version that its index line names, as if it was edited by hand")
	}
	if id, err := gitBlobID(ctx, bugged, ""); err != nil {
		return nil, nil, err
	} else if !strings.HasPrefix(id, s.NewOIDPrefix) {
		return nil, nil, placeDoubt("the diff does not fit its index line: it was edited by hand, or has no context")
	}
	dir, err := os.MkdirTemp("", "mutpatch-refresh-")
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	merged, err := gitMerge(ctx, dir, ours, base, bugged)
	if err != nil {
		return nil, nil, err
	}
	came, err := gitCame(ctx, dir)
	if err != nil {
		return nil, nil, err
	}
	now, taken, err := s.gitApply(ctx, dir, ours)
	if err != nil {
		return nil, nil, err
	}
	if taken && !bytes.Equal(now, merged) {
		return nil, nil, placeDoubt("git apply puts the bug in another place than a merge does")
	}
	if now, err := s.apply(ours); taken && err == nil && bytes.Equal(now, merged) {
		// It fits as it is. It can still be in other code than it was made for.
		err := mutantSure(base, ours, s.File, s.File, came)
		if why, ok := errors.AsType[placeDoubt](err); ok {
			return nil, nil, "it still applies, but " + why
		}
		return nil, nil, err
	}

	diff, err := s.diffOf(ctx, dir, ours, merged, info.Mode())
	if err != nil {
		return nil, nil, err
	}
	made, err := s.reread(diff, ours, merged)
	if err != nil {
		return nil, nil, err
	}
	if err := mutantSure(base, ours, s.File, made, came); err != nil {
		return nil, nil, err
	}
	return diff, mutantMoves(base, ours, s.File, made), nil
}

// mutantSure refuses a bug that may be another one now.
func mutantSure(base, ours []byte, old, made *gitdiff.File, came map[string]bool) error {
	if err := samePlace(base, ours, old, made, came); err != nil {
		return err
	}
	return placeSameNames(base, ours, old)
}

// hasTail reports text after the last hunk, such as the signature of an email.
func (s mutantSection) hasTail() bool {
	hunks := 0
	for _, frag := range s.TextFragments {
		hunks += 1 + len(frag.Lines)
	}
	n := 0
	for line := range bytes.Lines(s.diff[max(0, bytes.Index(s.diff, []byte("\n@@ "))+1):]) {
		if line[0] == '\\' {
			continue // about the end of the line before
		}
		if n++; n > hunks && len(bytes.TrimSpace(line)) > 0 {
			return true
		}
	}
	return false
}

// apply applies the section at exactly its line numbers.
func (s mutantSection) apply(to []byte) ([]byte, error) {
	var out bytes.Buffer
	err := gitdiff.Apply(&out, bytes.NewReader(to), s.File)
	return out.Bytes(), err
}

// holds refuses a section that does not apply to the very version that it was made
// for. Only an edit by hand leads there.
func (s mutantSection) holds(ctx context.Context) error {
	_, err := git(ctx, ".", s.diff, "apply", "--check", "--whitespace=nowarn", "-")
	if gitExit(err) == 1 {
		return placeDoubt("git apply does not take the diff, as if it was edited by hand")
	}
	return err
}

// gitApply applies the section as a run does, where git may move it. It reports
// whether git took it.
func (s mutantSection) gitApply(ctx context.Context, dir string, ours []byte) ([]byte, bool, error) {
	dir = filepath.Join(dir, "apply")
	file := filepath.Join(dir, s.OldName)
	if err := mutantFile(file, ours, 0o644); err != nil {
		return nil, false, err
	}
	if _, err := git(ctx, dir, s.diff, "apply", "--whitespace=nowarn", "-"); gitExit(err) == 1 {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	now, err := os.ReadFile(file)
	return now, true, err
}

// diffOf is what git diff says, whatever the settings of the user and of the
// repository are.
func (s mutantSection) diffOf(ctx context.Context, dir string, ours, merged []byte, mode os.FileMode) ([]byte, error) {
	perm := os.FileMode(0o644)
	if mode&0o100 != 0 {
		perm = 0o755
	}
	a, b := filepath.Join("a", s.OldName), filepath.Join("b", s.OldName)
	if err := errors.Join(mutantFile(filepath.Join(dir, a), ours, perm), mutantFile(filepath.Join(dir, b), merged, perm)); err != nil {
		return nil, err
	}
	out, err := git(ctx, dir, nil, "diff", "--no-index", "--no-prefix", "--no-ext-diff", "--no-textconv", "--no-color",
		"--no-renames", "--diff-algorithm=myers", "--abbrev=12", "-U3", "--", a, b)
	if gitExit(err) != 1 { // they differ
		return nil, err
	}
	// Outside of the repository, git may use another kind of ids.
	was, err := gitBlobID(ctx, ours, "")
	if err != nil {
		return nil, err
	}
	is, err := gitBlobID(ctx, merged, "")
	if err != nil {
		return nil, err
	}
	return mutantIndexRE.ReplaceAll(out, []byte("index "+was[:12]+".."+is[:12])), nil
}

// reread checks that the new diff has the same bug, and nothing else.
func (s mutantSection) reread(diff, ours, merged []byte) (*gitdiff.File, error) {
	files, _, err := gitdiff.Parse(bytes.NewReader(diff))
	if err != nil {
		// Unreachable: git wrote it.
		return nil, err
	}
	if len(files) != 1 || !slices.Equal(placeChanges(files[0]), placeChanges(s.File)) {
		return nil, placeDoubt("a part of the bug is in the code already")
	}
	made := mutantSection{files[0], diff}
	if now, err := made.apply(ours); err != nil || !bytes.Equal(now, merged) || made.OldName != s.OldName {
		// Unreachable: git wrote the diff from these two files.
		return nil, placeDoubt("the new diff does not say what it was made from")
	}
	return files[0], nil
}

func mutantMoves(base, ours []byte, old, made *gitdiff.File) []MutantMove {
	from, to := placeGroups(old), placeGroups(made)
	moves := make([]MutantMove, 0, len(from))
	for i := range from { // samePlace has seen that there are as many
		move := MutantMove{File: old.OldName}
		move.OldLine, move.OldIn = placeIn(base, from[i])
		move.NewLine, move.NewIn = placeIn(ours, to[i])
		moves = append(moves, move)
	}
	return moves
}

func mutantFile(path string, data []byte, perm os.FileMode) error {
	return errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, data, perm))
}
