package refresh

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/mpyw/mutpatch/internal/mutant"
)

// roundsLine is a line that is known by its id, whatever other lines say.
type roundsLine struct {
	id   int
	text string
}

type roundsFile []roundsLine

func (f roundsFile) String() string {
	var text strings.Builder
	for _, line := range f {
		text.WriteString(line.text + "\n")
	}
	return text.String()
}

func (f roundsFile) at(id int) int {
	return slices.IndexFunc(f, func(line roundsLine) bool { return line.id == id })
}

// with is the file with the bug at the line id: in its place, or above it.
func (f roundsFile) with(id int, adds bool) string {
	at := f.at(id)
	end := at + 1
	if adds {
		end = at
	}
	return slices.Concat(f[:at], roundsFile{{text: "bug"}}, f[end:]).String()
}

// TestRounds edits a file again and again, with a refresh by the real git after each
// time, as in the life of a mutant. Many lines say the same, and the test knows
// which is which. Each time the bug is at its own line, or refused, and a refused one
// is made again as a person would.
//
// Edits bring in only lines that say something new. TestSamePlaceInSmallFiles says why.
func TestRounds(t *testing.T) {
	mutantRepo(t, nil)
	made, refused := 0, 0
	rapid.Check(t, func(r *rapid.T) {
		ids := 0
		line := func(text string) roundsLine {
			ids++
			return roundsLine{ids, text}
		}
		var file roundsFile
		for _, text := range rapid.SliceOfN(rapid.SampledFrom([]string{"a", "b", "c", "\td", "\t}", "}", ""}), 4, 24).Draw(r, "file") {
			file = append(file, line(text))
		}
		var bug int
		var adds bool
		var m mutant.Mutant
		person := func() {
			bug = rapid.SampledFrom(file).Draw(r, "bug").id
			adds = rapid.Bool().Draw(r, "adds")
			mutantWrite(t, map[string]string{"f": file.String()})
			mutantGit(t, "add", "f")
			mutantWrite(t, map[string]string{"f": file.with(bug, adds)})
			m = mutant.Mutant{Patch: []byte(mutantGit(t, "diff", "f"))}
		}
		person()
		for range rapid.IntRange(1, 4).Draw(r, "rounds") {
			for range rapid.IntRange(1, 4).Draw(r, "edits") {
				at := rapid.IntRange(0, len(file)-1).Draw(r, "at")
				switch rapid.SampledFrom([]string{"add", "change", "delete"}).Draw(r, "edit") {
				case "add":
					file = slices.Insert(file, at, line(fmt.Sprint("new", ids)))
				case "change":
					file[at] = line(fmt.Sprint("new", ids))
				case "delete":
					if len(file) > 1 {
						file = slices.Delete(file, at, at+1)
					}
				}
			}
			mutantWrite(t, map[string]string{"f": file.String()})
			mutantGit(t, "add", "f")
			res, err := Mutant(t.Context(), m)
			if err != nil {
				r.Fatal(err)
			}
			if res.Refused != "" {
				refused++
				person()
				continue
			}
			made++
			if res.Patch != nil {
				m.Patch = res.Patch
			}
			mutantWrite(t, map[string]string{"p": string(m.Patch)})
			mutantGit(t, "apply", "p")
			got, err := os.ReadFile("f")
			if err != nil {
				r.Fatal(err)
			}
			if file.at(bug) < 0 {
				r.Fatalf("its line is gone, and the bug is put in:\n%s", got)
			}
			if want := file.with(bug, adds); string(got) != want {
				r.Fatalf("got:\n%s\nwant:\n%s", got, want)
			}
		}
	})
	t.Logf("%d taken over, %d refused", made, refused)
	if made == 0 || refused == 0 {
		t.Error("this shows little")
	}
}
