package refresh

import (
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/bluekeyes/go-gitdiff/gitdiff"
)

// TestSamePlaceInSmallFiles tries each pair of small versions of a file, each bug that
// changes up to two lines or adds one, and each place where a shortest diff of the two
// can put it. So it does not depend on which of them git would take.
//
// What two versions can prove has a limit: a copy whose original was deleted looks
// like a move. So this holds the rules to edits that bring in no line that says the
// same as an old one. No such edits may put an accepted bug elsewhere, or take its
// lines away. With 5 lines it held too, and took ten times as long.
func TestSamePlaceInSmallFiles(t *testing.T) {
	const longest = 4
	versions := placeFiles([]string{"a\n", "b\n", "}\n", "new\n"}, longest)
	next := make(chan []string)
	var accepted atomic.Int64
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for b := range next {
				for _, o := range versions {
					if slices.Equal(b, o) {
						continue
					}
					shortest := placeReading{b: b, o: o}.edits(0, 0, len(b), len(o))
					for n := range 3 {
						for bAt := range len(b) - n + 1 {
							accepted.Add(placeTry(t, b, o, bAt, n, shortest))
						}
					}
				}
			}
		})
	}
	for _, b := range versions {
		if !slices.Contains(b, "new\n") {
			next <- b
		}
	}
	close(next)
	wg.Wait()
	if accepted.Load() < 10000 {
		t.Errorf("only %d places were accepted, so this shows little", accepted.Load())
	}
}

// placeTry counts the places that are accepted for a bug, and fails for a wrong one.
func placeTry(t *testing.T, b, o []string, bAt, n, shortest int) (accepted int64) {
	all := placeReading{b: b, o: o}
	strict := placeReading{b: b, o: o, never: func(line string) bool { return slices.Contains(b, line) }}
	for oAt := range len(o) - n + 1 {
		if !slices.Equal(b[bAt:bAt+n], o[oAt:oAt+n]) || all.through(bAt, oAt, n) != shortest {
			continue
		}
		came := map[string]bool{} // the lines that no such diff can do without
		for _, line := range o {
			less := placeReading{b: b, o: o, never: func(l string) bool { return l == line }}
			came[line] = less.through(bAt, oAt, n) > shortest
		}
		if samePlace([]byte(strings.Join(b, "")), []byte(strings.Join(o, "")), placeBug(b, bAt, n), placeBug(o, oAt, n), came) != nil {
			continue
		}
		accepted++
		if n > 0 && strict.without(bAt, n) < placeNever {
			t.Errorf("%q to %q: %d lines at %d may have gone, and are taken to be at %d", b, o, n, bAt, oAt)
		}
		for at := range len(o) - n + 1 {
			if at != oAt && slices.Equal(b[bAt:bAt+n], o[at:at+n]) && strict.through(bAt, at, n) < placeNever {
				t.Errorf("%q to %q: %d lines at %d may be at %d, and are taken to be at %d", b, o, n, bAt, at, oAt)
			}
		}
	}
	return accepted
}

// placeFiles lists all files of at most n lines.
func placeFiles(lines []string, n int) [][]string {
	files := [][]string{nil}
	for from := 0; n > 0; n-- {
		to := len(files)
		for _, f := range files[from:to] {
			for _, line := range lines {
				files = append(files, append(slices.Clone(f), line))
			}
		}
		from = to
	}
	return files
}

// placeBug is the diff that changes n lines, or adds one when n is 0.
func placeBug(lines []string, at, n int) *gitdiff.File {
	frag := &gitdiff.TextFragment{OldPosition: int64(at) + 1}
	for _, line := range lines[at : at+n] {
		frag.Lines = append(frag.Lines, gitdiff.Line{Op: gitdiff.OpDelete, Line: line})
	}
	frag.Lines = append(frag.Lines, gitdiff.Line{Op: gitdiff.OpAdd, Line: "bug\n"})
	return &gitdiff.File{TextFragments: []*gitdiff.TextFragment{frag}}
}

// placeNever is more than any number of edits here.
const placeNever = 1000

// placeReading counts the lines that went and came between two versions.
type placeReading struct {
	b, o  []string
	never func(line string) bool // lines that cannot have come, or nil
}

func (r placeReading) edits(bFrom, oFrom, bTo, oTo int) int {
	came := func(line string) int {
		if r.never != nil && r.never(line) {
			return placeNever
		}
		return 1
	}
	row := make([]int, oTo-oFrom+1)
	for j := 1; j < len(row); j++ {
		row[j] = row[j-1] + came(r.o[oFrom+j-1])
	}
	for i := bFrom; i < bTo; i++ {
		diagonal := row[0]
		row[0]++
		for j := 1; j < len(row); j++ {
			best := min(row[j]+1, row[j-1]+came(r.o[oFrom+j-1]))
			if r.b[i] == r.o[oFrom+j-1] {
				best = min(best, diagonal)
			}
			diagonal, row[j] = row[j], best
		}
	}
	return row[len(row)-1]
}

// through counts them when n lines at bAt are now at oAt.
func (r placeReading) through(bAt, oAt, n int) int {
	return r.edits(0, 0, bAt, oAt) + r.edits(bAt+n, oAt+n, len(r.b), len(r.o))
}

// without counts them when the n lines at bAt are gone.
func (r placeReading) without(bAt, n int) int {
	best := math.MaxInt32
	for at := range len(r.o) + 1 {
		best = min(best, n+r.edits(0, 0, bAt, at)+r.edits(bAt+n, at, len(r.b), len(r.o)))
	}
	return best
}
