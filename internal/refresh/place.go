package refresh

import (
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/bluekeyes/go-gitdiff/gitdiff"
)

// placeDoubt says why a patch is left to a person.
//
//declscope:shared // all files refuse patches with it
type placeDoubt string

func (d placeDoubt) Error() string { return string(d) }

// placeGroup is a run of changed lines with no context between them.
type placeGroup struct {
	at      int64    // the line that it starts at, from 0, in the file without the bug
	removed []string // the lines that it takes away
	first   string   // the first line that it takes away or adds
}

//declscope:shared // mutant.go tells where a bug moved
func placeGroups(f *gitdiff.File) []placeGroup {
	var groups []placeGroup
	for _, frag := range f.TextFragments {
		at, open := frag.OldPosition-1, false
		for _, line := range frag.Lines {
			if line.Op == gitdiff.OpContext {
				open = false
				at++
				continue
			}
			if !open {
				groups = append(groups, placeGroup{at: at, first: line.Line})
				open = true
			}
			if line.Op == gitdiff.OpDelete {
				last := &groups[len(groups)-1]
				last.removed = append(last.removed, line.Line)
				at++
			}
		}
	}
	return groups
}

// samePlace refuses a bug that may be in other code than it was made for. A merge
// lines up two versions of a file by what they share. Between entries or functions
// that look alike it can take one for the other, with no conflict: when a new one
// comes in front of it, or when the right one changed or is gone.
//
// Two versions of a file do not tell a copy from a move, so no rule finds every
// such case. These refuse most of them, and good places too.
//
//declscope:shared // mutant.go checks each file with it
func samePlace(base, ours []byte, old, made *gitdiff.File, came map[string]bool) error {
	from, to := placeGroups(old), placeGroups(made)
	if len(from) != len(to) {
		return placeDoubt("lines between two parts of the bug came or went")
	}
	b, o := placeLines(base), placeLines(ours)
	flatB, flatO := placeFlat(b), placeFlat(o)
	for i, g := range from {
		bAt, oAt := int(g.at), int(to[i].at)
		for _, err := range []error{
			placeRivals(b, o, g.removed, bAt, oAt),
			// Code that went a level deeper can line up with its neighbor.
			placeRivals(flatB, flatO, placeFlat(g.removed), bAt, oAt),
			placeBeside(b, o, len(g.removed), bAt, oAt),
			placeCopied(flatB, flatO, len(g.removed), bAt),
			placeCameAnew(flatB, came, len(g.removed), bAt),
			placeGone(b, o, len(g.removed), bAt),
			placeInside(b, o, g, to[i]),
			placeEdited(b, o, g.removed, bAt, oAt),
			placeSides(flatB, flatO, len(g.removed), bAt, oAt),
		} {
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// placeRivals refuses a place when another is as good on either side. A place is as
// good as the lines that agree with the other version, counted up and down from the
// bug. The better sum is no proof: when a like block comes next to the right one,
// and a line above the bug changed, the wrong place agrees on more lines.
func placeRivals(b, o, removed []string, bAt, oAt int) error {
	n := len(removed)
	up, down := placeAgree(b, o, bAt, oAt, n)
	rival := func(up2, down2 int) bool { return up2 >= up || down2 >= down }
	for at := range len(o) - n + 1 {
		if at != oAt && slices.Equal(o[at:at+n], removed) && rival(placeAgree(b, o, bAt, at, n)) {
			return placeDoubt(fmt.Sprintf("a merge puts the bug at line %d, and line %d fits as well", oAt+1, at+1))
		}
	}
	for at := range len(b) - n + 1 {
		if at != bAt && slices.Equal(b[at:at+n], removed) && rival(placeAgree(b, o, at, oAt, n)) {
			return placeDoubt(fmt.Sprintf("a merge puts the bug at line %d, which may be other code than before that looked like it", oAt+1))
		}
	}
	return nil
}

// placeEdited refuses a place when another is as good but for the line next to it: that
// line may have changed, and a new block may have the old one.
func placeEdited(b, o, removed []string, bAt, oAt int) error {
	n := len(removed)
	up, down := placeAgree(b, o, bAt, oAt, n)
	above, below := 0, 0 // the lines that agree around the place of the merge, with a word or without
	for above < min(bAt, oAt) && b[bAt-above-1] == o[oAt-above-1] {
		above++
	}
	for n+below < min(len(b)-bAt, len(o)-oAt) && b[bAt+n+below] == o[oAt+n+below] {
		below++
	}
	for at := range len(o) - n + 1 {
		if at >= oAt-above && at <= oAt+below || !slices.Equal(o[at:at+n], removed) {
			continue
		}
		if up2, down2 := placeBeyond(b, o, bAt, at, n); up2 >= up || down2 >= down {
			return placeDoubt(fmt.Sprintf("a merge puts the bug at line %d, and line %d fits as well if the line next to it changed", oAt+1, at+1))
		}
	}
	return nil
}

// placeBeyond counts as placeAgree does, from the second line on, on each side where
// the first one differs.
func placeBeyond(b, o []string, bAt, oAt, n int) (up, down int) {
	if bAt > 0 && oAt > 0 && b[bAt-1] != o[oAt-1] {
		for i := 2; i <= min(bAt, oAt) && b[bAt-i] == o[oAt-i]; i++ {
			if placeNameRE.MatchString(b[bAt-i]) {
				up++
			}
		}
	}
	if bAt+n < len(b) && oAt+n < len(o) && b[bAt+n] != o[oAt+n] {
		for i := n + 1; i < min(len(b)-bAt, len(o)-oAt) && b[bAt+i] == o[oAt+i]; i++ {
			if placeNameRE.MatchString(b[bAt+i]) {
				down++
			}
		}
	}
	return up, down
}

// placeInside refuses a bug that is in other code than before: a line that it was in
// is still in the file, and the bug is not in it any more.
func placeInside(b, o []string, from, to placeGroup) error {
	flatO, now := placeFlat(o), placeFlat(placeAround(o, to))
	for _, line := range placeFlat(placeAround(b, from)) {
		if slices.Contains(flatO, line) && !slices.Contains(now, line) {
			return placeDoubt(fmt.Sprintf("the bug was in %q, which is still there, and is not in it any more", line))
		}
	}
	return nil
}

// placeAround lists the lines above a bug that are less indented, from the inside.
func placeAround(lines []string, g placeGroup) []string {
	indent := func(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }
	var around []string
	depth := indent(g.first)
	for at := int(g.at) - 1; at >= 0 && depth > 0; at-- {
		if d := indent(lines[at]); d < depth && placeNameRE.MatchString(lines[at]) {
			around = append(around, lines[at])
			depth = d
		}
	}
	return around
}

// placeSides refuses a place when a line that is there once, in both versions, was
// above the bug and is below it now, or the other way round. So the heading of a
// section tells, where nothing is indented.
func placeSides(b, o []string, n, bAt, oAt int) error {
	once := func(lines []string) map[string]int {
		at := map[string]int{}
		for i, line := range lines {
			if _, twice := at[line]; twice {
				at[line] = -1
			} else {
				at[line] = i
			}
		}
		return at
	}
	before, now := once(b), once(o)
	for was, line := range b {
		at, ok := now[line]
		if !ok || at < 0 || before[line] < 0 || !placeTextRE.MatchString(line) {
			continue
		}
		if was < bAt && at >= oAt || was >= bAt+n && at < oAt+n {
			return placeDoubt(fmt.Sprintf("a line that says %q was on the other side of the bug", line))
		}
	}
	return nil
}

// placeBeside refuses a place whose neighbors are not the old ones. A bug that
// only adds lines has nothing else to tell its place, so it needs both.
func placeBeside(b, o []string, n, bAt, oAt int) error {
	up, down := placeAgree(b, o, bAt, oAt, n)
	if up > 0 && down > 0 || n > 0 && (up > 0 || down > 0) {
		return nil
	}
	return placeDoubt("the lines next to the bug are not the ones that it was made next to")
}

// placeCopied refuses a bug when a line of it, or one of the three next to it on
// each side, is in the file more often than before. The code may have been copied,
// and the original changed, and then the copy is the better match.
func placeCopied(b, o []string, n, bAt int) error {
	count := func(lines []string, line string) (n int) {
		for _, l := range lines {
			if l == line {
				n++
			}
		}
		return n
	}
	for _, line := range placeNear(b, n, bAt, 3) {
		if placeTextRE.MatchString(line) && count(o, line) > count(b, line) {
			return placeDoubt(fmt.Sprintf("the code may have been copied: the file has more lines than before that say %q", strings.TrimSpace(line)))
		}
	}
	return nil
}

// placeCameAnew refuses a bug when a line that it takes away, or the next one with a
// word on each side, is among the lines that came to the file. The number of such
// lines can stay the same, when another one went away.
func placeCameAnew(b []string, came map[string]bool, n, bAt int) error {
	for _, line := range placeNear(b, n, bAt, 1) {
		if came[line] && placeTextRE.MatchString(line) {
			return placeDoubt(fmt.Sprintf("the code may have been copied: a line that says %q is new in the file", strings.TrimSpace(line)))
		}
	}
	return nil
}

// placeGone refuses a bug when its lines may as well have gone: when a diff without
// them is no longer than the shortest one. What is there now is then a like line.
func placeGone(b, o []string, n, bAt int) error {
	if n == 0 {
		return nil
	}
	without := slices.Clone(b)
	for i := range n {
		without[bAt+i] = "" // no line of a file is empty: it has its line end
	}
	if placeEdits(without, o) > placeEdits(b, o) {
		return nil
	}
	return placeDoubt("the lines of the bug may have gone, and others that look like them stayed")
}

// placeEdits is the length of the shortest diff, by the algorithm of Myers: ends has
// how far k edits lead on each diagonal.
func placeEdits(b, o []string) int {
	ends := make([]int, 2*(len(b)+len(o))+3)
	mid := len(b) + len(o) + 1
	for k := 0; ; k++ {
		for d := -k; d <= k; d += 2 {
			at := ends[mid+d-1] + 1
			if d == -k || d != k && ends[mid+d-1] < ends[mid+d+1] {
				at = ends[mid+d+1]
			}
			for at < len(b) && at-d < len(o) && b[at] == o[at-d] {
				at++
			}
			ends[mid+d] = at
			if at >= len(b) && at-d >= len(o) {
				return k
			}
		}
	}
}

// placeNear lists the n lines of a bug, and the next ones with a word on each side.
func placeNear(b []string, n, bAt, each int) []string {
	near := slices.Clone(b[bAt : bAt+n])
	for at, found := bAt-1, 0; at >= 0 && found < each; at-- {
		if placeNameRE.MatchString(b[at]) {
			near = append(near, b[at])
			found++
		}
	}
	for at, found := bAt+n, 0; at < len(b) && found < each; at++ {
		if placeNameRE.MatchString(b[at]) {
			near = append(near, b[at])
			found++
		}
	}
	return near
}

// placeAgree counts the lines that are the same above and below n lines. A line
// without a word, such as a brace, is no sign of a place and does not count. The
// start and the end of the file do.
func placeAgree(b, o []string, bAt, oAt, n int) (up, down int) {
	for i := 1; i <= min(bAt, oAt) && b[bAt-i] == o[oAt-i]; i++ {
		if placeNameRE.MatchString(b[bAt-i]) {
			up++
		}
	}
	if bAt == oAt && slices.Equal(b[:bAt], o[:oAt]) {
		up++
	}
	for i := n; i < min(len(b)-bAt, len(o)-oAt) && b[bAt+i] == o[oAt+i]; i++ {
		if placeNameRE.MatchString(b[bAt+i]) {
			down++
		}
	}
	if slices.Equal(b[bAt+n:], o[oAt+n:]) {
		down++
	}
	return up, down
}

// placeIn tells the line of a bug, from 1, and what it is in, from the outside: the lines above it that are
// less indented, as "limits: > - name: api". The heading of a hunk is of no use
// here, since git takes it from above the hunk.
//
//declscope:shared // mutant.go tells where a bug moved
func placeIn(data []byte, g placeGroup) (line int64, in string) {
	around := placeFlat(placeAround(placeLines(data), g))
	slices.Reverse(around)
	return g.at + 1, strings.Join(around, " > ")
}

// placeFlat takes the indentation away, and the line end, which the last line of a
// file may not have.
//
//declscope:shared // git.go compares lines without it
func placeFlat(lines []string) []string {
	flat := make([]string, len(lines))
	for i, line := range lines {
		flat[i] = strings.TrimRight(strings.TrimLeft(line, " \t"), "\r\n")
	}
	return flat
}

func placeLines(data []byte) []string {
	var lines []string
	for line := range bytes.Lines(data) {
		lines = append(lines, string(line))
	}
	return lines
}

// placeNameRE matches a name, and what it is taken from: self.fee, Kind::Low.
var placeNameRE = regexp.MustCompile(`[\pL_][\pL\pN_]*(?:(?:\.|::|->)[\pL_][\pL\pN_]*)*`)

// placeTextRE matches a line that is more than braces and the like.
var placeTextRE = regexp.MustCompile(`[\pL\pN]`)

var placeWordRE = regexp.MustCompile(`[\pL_][\pL\pN_]*`)

// placeSameNames refuses a bug that uses a name which may have changed. It would not
// build, or fail for that alone.
//
//declscope:shared // mutant.go checks each file with it
func placeSameNames(base, ours []byte, f *gitdiff.File) error {
	// Of a.b.c, the names are a, a.b, a.b.c, b, b.c, and c.
	namesOf := func(data []byte) map[string]int {
		names := map[string]int{}
		for _, chain := range placeNameRE.FindAll(data, -1) {
			words := placeWordRE.FindAllIndex(chain, -1)
			for i, from := range words {
				for _, to := range words[i:] {
					names[string(chain[from[0]:to[1]])]++
				}
			}
		}
		return names
	}
	var removed, added []byte
	for _, line := range placeChanges(f) {
		if line.Op == gitdiff.OpAdd {
			added = append(added, line.Line...)
		} else {
			removed = append(removed, line.Line...)
		}
	}
	was, is, had := namesOf(base), namesOf(ours), namesOf(removed)
	for _, name := range slices.Sorted(maps.Keys(namesOf(added))) {
		switch {
		case was[name] > 0 && is[name] == 0:
			return placeDoubt(fmt.Sprintf("the bug uses %s, which is not in the file any more", name))
		case had[name] == 0 && was[name] > is[name]:
			return placeDoubt(fmt.Sprintf("the bug brings in %s, which the file uses less than before, as if it has a new name", name))
		}
	}
	return nil
}

// placeChanges lists the lines that a diff removes and adds.
//
//declscope:shared // mutant.go compares the changes of two diffs
func placeChanges(f *gitdiff.File) []gitdiff.Line {
	var lines []gitdiff.Line
	for _, frag := range f.TextFragments {
		for _, line := range frag.Lines {
			if line.Op != gitdiff.OpContext {
				lines = append(lines, line)
			}
		}
	}
	return lines
}
