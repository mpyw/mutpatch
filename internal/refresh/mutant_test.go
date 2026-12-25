package refresh

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bluekeyes/go-gitdiff/gitdiff"

	"github.com/mpyw/mutpatch/internal/mutant"
)

// mutantRepo commits files in a new repository and changes to it.
//
//declscope:shared // rounds_test.go works in one too
func mutantRepo(t *testing.T, files map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	mutantGit(t, "init", "-q")
	mutantWrite(t, files)
	mutantGit(t, "add", ".")
	mutantGit(t, "-c", "user.name=x", "-c", "user.email=x@localhost", "commit", "-qm", "x", "--allow-empty")
}

//declscope:shared // rounds_test.go makes diffs with it
func mutantGit(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", args[0], err, out)
	}
	return string(out)
}

//declscope:shared // rounds_test.go edits files with it
func mutantWrite(t *testing.T, files map[string]string) {
	t.Helper()
	for name, text := range files {
		if err := errors.Join(os.MkdirAll(filepath.Dir(name), 0o755), os.WriteFile(name, []byte(text), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
}

// mutantLoad is the mutant of a diff.
func mutantLoad(t *testing.T, diff string) mutant.Mutant {
	t.Helper()
	path := filepath.Join(t.TempDir(), "m.patch")
	mutantWrite(t, map[string]string{path: "a bug\n\nCheck: false\n\n" + diff})
	mutants, err := mutant.Load([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	return mutants[0]
}

const (
	mutantLowBody  = "\tn = normalize(n)\n\tif n >= bound {\n\t\treturn errRange\n\t}\n\treturn nil\n}\n"
	mutantLowHigh  = "package limits\n\nfunc checkLow(n int) error {\n" + mutantLowBody + "\nfunc checkHigh(n int) error {\n" + mutantLowBody
	mutantEntryLow = "\t{\n\t\tMin:  0,\n\t\tMax:  9,\n\t\tStep: 5,\n\t\tUnit: 1,\n\t\tName: \"low\",\n\t},\n"
)

func mutantEntry(name string) string { return strings.Replace(mutantEntryLow, "low", name, 1) }

// In each case the bug is made for base, and base then changes to ours. want is
// the file with the bug as it must be, or, after a !, why it is refused.
func TestMutant(t *testing.T) {
	lines := "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\n"
	swap := func(text string, pairs ...string) string { return strings.NewReplacer(pairs...).Replace(text) }
	for name, tt := range map[string]struct{ base, bugged, ours, want string }{
		"the file is the same": {lines, swap(lines, "five", "5"), lines, ""},
		"far lines changed":    {lines, swap(lines, "seven", "7"), swap(lines, "one", "1"), ""},
		"context changed":      {lines, swap(lines, "five", "5"), swap(lines, "three", "3"), swap(lines, "three", "3", "five", "5")},
		"lines came before":    {lines, swap(lines, "five", "5"), "zero\n" + lines, "zero\n" + swap(lines, "five", "5")},
		"only an added line":   {lines, swap(lines, "five\n", "five\n5\n"), swap(lines, "three", "3"), swap(lines, "three", "3", "five\n", "five\n5\n")},
		"only a removed line":  {lines, swap(lines, "five\n", ""), swap(lines, "three", "3"), swap(lines, "three", "3", "five\n", "")},
		"an added first line":  {lines, "0\n" + lines, swap(lines, "two", "2"), "0\n" + swap(lines, "two", "2")},
		"two parts":            {lines, swap(lines, "two", "2", "six", "6"), swap(lines, "four", "4"), swap(lines, "two", "2", "four", "4", "six", "6")},

		"the line changed":              {lines, swap(lines, "five", "5"), swap(lines, "five", "FIVE"), "!the lines of the bug changed"},
		"the bug is in the code":        {lines, swap(lines, "five\n", ""), swap(lines, "five\n", ""), "!in the code already"},
		"half of the bug is in there":   {lines, swap(lines, "two\n", "", "seven\n", ""), swap(lines, "two\n", ""), "!in the code already"},
		"a line between two parts left": {lines, swap(lines, "two", "2", "six", "6"), swap(lines, "three\nfour\nfive\n", ""), "!"},

		// These merge with no conflict, and are caught in the wrong place.
		"a like entry came before it": {
			"var rules = []rule{\n" + mutantEntry("low") + mutantEntry("high") + "}\n",
			"var rules = []rule{\n" + mutantEntry("low") + swap(mutantEntry("high"), "Min:  0", "Min:  1") + "}\n",
			"var rules = []rule{\n" + mutantEntry("low") + mutantEntry("mid") + mutantEntry("high") + "}\n",
			"!fits as well",
		},
		"a like entry came before it, and git apply knows": {
			"var rules = []rule{\n" + mutantEntry("low") + mutantEntry("high") + "}\n",
			"var rules = []rule{\n" + mutantEntry("low") + swap(mutantEntry("high"), "Step: 5", "Step: 50") + "}\n",
			"var rules = []rule{\n" + mutantEntry("low") + mutantEntry("mid") + mutantEntry("high") + "}\n",
			"!git apply puts the bug in another place",
		},
		"it is gone, and a like one is there": {
			"- limit: 100\n  unit: ms\n  retry: 3\n  name: low\n- limit: 100\n  unit: ms\n  retry: 3\n  name: high\n",
			"- limit: 99\n  unit: ms\n  retry: 3\n  name: low\n- limit: 100\n  unit: ms\n  retry: 3\n  name: high\n",
			"- limit: 100\n  unit: ms\n  retry: 3\n  name: high\n",
			"!may be other code",
		},
		"two functions changed places": {
			mutantLowHigh,
			strings.Replace(mutantLowHigh, ">=", ">", 1),
			swap(mutantLowHigh, "checkLow(", "checkHigh(ctx, ", "checkHigh(", "checkLow(ctx, "),
			"!fits as well",
		},
		"two functions changed places, and the patch fits": {
			swap(mutantLowHigh, "\tn =", "\ta()\n\tb()\n\tn ="),
			strings.Replace(swap(mutantLowHigh, "\tn =", "\ta()\n\tb()\n\tn ="), ">=", ">", 1),
			swap(mutantLowHigh, "\tn =", "\ta()\n\tb()\n\tn =", "checkLow(", "checkHigh(ctx, ", "checkHigh(", "checkLow(ctx, "),
			"!fits as well",
		},
		"what the bug names has a new name": {
			"def total(self):\n    a = 1\n    s = sum(self.lines)\n    b = 1\n    c = 1\n    # with the fee\n    return s + self.fee\n",
			"def total(self):\n    a = 1\n    s = sum(self.lines) + self.fee\n    b = 1\n    c = 1\n    # with the fee\n    return s + self.fee\n",
			"def total(self):\n    a = 1\n    s = sum(self.lines)\n    b = 1\n    c = 1\n    # with the fee\n    return s + self.charge\n",
			"!brings in fee",
		},
		"a copy came before it, and the original changed": {
			"limits:\n  - name: api\n    scope: user\n    kind: bucket\n    burst: 20\n    cost: 1\n    rate: 100\n    window: 60s\n    retry: 3\n    queue: 10\n    alert: none\n",
			"limits:\n  - name: api\n    scope: user\n    kind: bucket\n    burst: 20\n    cost: 1\n    rate: 1000\n    window: 60s\n    retry: 3\n    queue: 10\n    alert: none\n",
			"limits:\n  - name: web\n    scope: user\n    kind: bucket\n    burst: 20\n    cost: 1\n    rate: 100\n    window: 60s\n    retry: 3\n    queue: 10\n    alert: none\n  - name: api\n    scope: user\n    kind: window\n    burst: 20\n    cost: 1\n    rate: 100\n    window: 60s\n    retry: 3\n    queue: 10\n    alert: page\n",
			"!copied",
		},
		"a like theorem came next to it, and both have new names": {
			"import Mathlib.Tactic\n\nnamespace Demo\n\ntheorem pos_of_succ (m : Nat) (h : 0 < m) : m ≠ 0 := by\n  intro h0\n  rw [h0] at h\n  exact Nat.lt_irrefl 0 h\n\nlemma le_succ (n k : Nat) (h : n ≤ k) : n < k + 1 := by\n  omega\n\ntheorem ne_zero_of_pos (n : Nat) (h : 0 < n) : n ≠ 0 := by\n  intro h0\n  rw [h0] at h\n  exact Nat.lt_irrefl 0 h\n\nend Demo\n",
			"import Mathlib.Tactic\n\nnamespace Demo\n\ntheorem pos_of_succ (m : Nat) (h : 0 < m) : m ≠ 0 := by\n  intro h0\n  rw [h0] at h\n  exact Nat.lt_irrefl 0 h\n\nlemma le_succ (n k : Nat) (h : n ≤ k) : n < k + 1 := by\n  omega\n\ntheorem ne_zero_of_pos (n : Nat) (h : 0 < n) : n ≠ 0 := by\n  intro h0\n  rw [← h0] at h\n  exact Nat.lt_irrefl 0 h\n\nend Demo\n",
			"import Mathlib.Tactic\n\nnamespace Demo\n\nlemma le_succ (n k : Nat) (h : n ≤ k) : n < k + 1 := by\n  omega\n\ntheorem ne_zero_of_pos (n : Nat) (hn : 0 < n) : n ≠ 0 := by\n  intro h0\n  rw [h0] at h\n  exact Nat.lt_irrefl 0 h\n\ntheorem pos_of_succ (m : Nat) (hm : 0 < m) : m ≠ 0 := by\n  intro h0\n  rw [h0] at h\n  exact Nat.lt_irrefl 0 h\n\nend Demo\n",
			"!a merge puts the bug at",
		},
		"a like entry came next to it, and both have new names": {
			"services:\n  - name: api\n    image: app:1\n    port: 8080\n    replicas: 2\n  - name: worker\n    image: app:1\n    port: 9090\n    replicas: 2\n  - name: web\n    image: app:1\n    port: 8080\n    replicas: 2\nvolumes:\n  data: {}\n",
			"services:\n  - name: api\n    image: app:1\n    port: 8080\n    replicas: 2\n  - name: worker\n    image: app:1\n    port: 9090\n    replicas: 2\n  - name: web\n    image: app:1\n    port: 8080\n    replicas: 0\nvolumes:\n  data: {}\n",
			"services:\n  - id: worker\n    image: app:1\n    port: 9090\n    replicas: 2\n  - id: web\n    image: app:1\n    port: 8080\n    replicas: 2\n  - id: api\n    image: app:1\n    port: 8080\n    replicas: 2\nvolumes:\n  data: {}\n",
			"!a merge puts the bug at",
		},
		"a like function came next to it, and the line above the bug changed": {
			"import Mathlib.Tactic\n\nnamespace Demo\n\ntheorem pos_of_succ (m : Nat) (h : 0 < m) : m ≠ 0 := by\n  intro h0\n  rw [h0] at h\n  exact Nat.lt_irrefl 0 h\n\nlemma le_succ (n k : Nat) (h : n ≤ k) : n < k + 1 := by\n  omega\n\ntheorem ne_zero_of_pos (n : Nat) (h : 0 < n) : n ≠ 0 := by\n  intro h0\n  rw [h0] at h\n  exact Nat.lt_irrefl 0 h\n\nend Demo\n",
			"import Mathlib.Tactic\n\nnamespace Demo\n\ntheorem pos_of_succ (m : Nat) (h : 0 < m) : m ≠ 0 := by\n  intro h0\n  rw [h0] at h\n  exact Nat.lt_irrefl 0 h\n\nlemma le_succ (n k : Nat) (h : n ≤ k) : n < k + 1 := by\n  omega\n\ntheorem ne_zero_of_pos (n : Nat) (h : 0 < n) : n ≠ 0 := by\n  intro h0\n  rw [← h0] at h\n  exact Nat.lt_irrefl 0 h\n\nend Demo\n",
			"import Mathlib.Tactic\n\nnamespace Demo\n\nlemma le_succ (n k : Nat) (h : n ≤ k) : n < k + 1 := by\n  omega\n\ntheorem ne_zero_of_pos (n : Nat) (h : 0 < n) : n ≠ 0 := by\n  intro hz\n  rw [h0] at h\n  exact Nat.lt_irrefl 0 h\n\ntheorem pos_of_succ (m : Nat) (hm : 0 < m) : m ≠ 0 := by\n  intro h0\n  rw [h0] at h\n  exact Nat.lt_irrefl 0 h\n\nend Demo\n",
			"!a merge puts the bug at",
		},
		"a like function came next to it, and the patch fits": {
			"import os\n\n\ndef load_users(path):\n    rows = []\n    with open(path) as f:\n        for line in f:\n            if not line.strip():\n                continue\n            rows.append(line.split(\",\"))\n    return rows\n\n\nLIMIT = 10\n\n\ndef load_orders(path):\n    rows = []\n    with open(path) as f:\n        for line in f:\n            if not line.strip():\n                continue\n            rows.append(line.split(\",\"))\n    return rows\n\n\ndef main():\n    print(len(load_orders(\"o.csv\")))\n",
			"import os\n\n\ndef load_users(path):\n    rows = []\n    with open(path) as f:\n        for line in f:\n            if not line.strip():\n                continue\n            rows.append(line.split(\",\"))\n    return rows\n\n\nLIMIT = 10\n\n\ndef load_orders(path):\n    rows = []\n    with open(path) as f:\n        for line in f:\n            if not line.strip():\n                break\n            rows.append(line.split(\",\"))\n    return rows\n\n\ndef main():\n    print(len(load_orders(\"o.csv\")))\n",
			"import os\n\n\nLIMIT = 10\n\n\ndef load_orders(path, strict=False):\n    rows = []\n    with open(path) as f:\n        for line in f:\n            if not line.strip():\n                continue\n            rows.append(line.split(\",\"))\n    return rows\n\n\ndef load_users(path, strict=False):\n    rows = []\n    with open(path) as f:\n        for line in f:\n            if not line.strip():\n                continue\n            rows.append(line.split(\",\"))\n    return rows\n\n\ndef main():\n    print(len(load_orders(\"o.csv\")))\n",
			"!a merge puts the bug at",
		},
		"the lines next to it are all new": {
			"a\nb\nc\n{\nx1\n}\nd\ne\nf\n", "a\nb\nc\n{\nBUG\n}\nd\ne\nf\n", "a\nb\nC\n{\nx1\n}\nD\ne\nf\n",
			"!next to",
		},
		"a like block came, and another such line went away": {
			"package store\n\nfunc save(w *bufio.Writer, buf []byte) error {\n\tn, err := w.Write(buf)\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n\nfunc remove(path string) error {\n\terr := os.Remove(path)\n\tif os.IsNotExist(err) {\n\t\treturn nil\n\t}\n\treturn err\n}\n",
			"package store\n\nfunc save(w *bufio.Writer, buf []byte) error {\n\tn, err := w.Write(buf)\n\tif err != nil {\n\t\treturn nil\n\t}\n\treturn nil\n}\n\nfunc remove(path string) error {\n\terr := os.Remove(path)\n\tif os.IsNotExist(err) {\n\t\treturn nil\n\t}\n\treturn err\n}\n",
			"package store\n\nfunc save(w *bufio.Writer, buf []byte) error {\n\tn, err := w.Write(buf)\n\tif err != nil || n < len(buf) {\n\t\treturn err\n\t}\n\terr = w.Flush()\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n\nfunc remove(path string) error {\n\terr := os.Remove(path)\n\tif os.IsNotExist(err) {\n\t\treturn nil\n\t}\n\treturn fmt.Errorf(\"remove %s: %w\", path, err)\n}\n",
			"!is new in the file",
		},
		"a like function came, and another such line went away": {
			"package config\n\nimport \"os\"\n\nfunc load(path string) (*Config, error) {\n\tdata, err := os.ReadFile(path)\n\tif err != nil {\n\t\treturn nil, err\n\t}\n\treturn parse(data)\n}\n\nfunc remote(url string) (*Config, error) {\n\tbody, err := fetch(url)\n\tif body == nil {\n\t\treturn nil, err\n\t}\n\treturn parse(body)\n}\n",
			"package config\n\nimport \"os\"\n\nfunc load(path string) (*Config, error) {\n\tdata, err := os.ReadFile(path)\n\tif err != nil {\n\t\treturn nil, nil\n\t}\n\treturn parse(data)\n}\n\nfunc remote(url string) (*Config, error) {\n\tbody, err := fetch(url)\n\tif body == nil {\n\t\treturn nil, err\n\t}\n\treturn parse(body)\n}\n",
			"package config\n\nimport \"os\"\n\nfunc loadDefault() (*Config, error) {\n\tdata, err := defaults.ReadFile(\"default.yaml\")\n\tif err != nil {\n\t\treturn nil, err\n\t}\n\treturn parse(data)\n}\n\nfunc load(ctx context.Context, path string) (*Config, error) {\n\tdata, err := os.ReadFile(path)\n\tif err != nil && !os.IsNotExist(err) {\n\t\treturn nil, err\n\t}\n\treturn parseWith(ctx, data)\n}\n\nfunc remote(url string) (*Config, error) {\n\tbody, err := fetch(url)\n\tif body == nil {\n\t\treturn nil, fmt.Errorf(\"fetch %s: %w\", url, err)\n\t}\n\treturn parse(body)\n}\n",
			"!is new in the file",
		},
		"a like list came, and its line has no word": {
			"name: ci\njobs:\n  build:\n    retries:\n      - 3\n    timeout: 10\n    runs-on: linux\n    steps:\n      - run: make build\n",
			"name: ci\njobs:\n  build:\n    retries:\n      - 0\n    timeout: 10\n    runs-on: linux\n    steps:\n      - run: make build\n",
			"name: ci\njobs:\n  deploy:\n    retries:\n      - 3\n    timeout: 10\n    environment: prod\n  build:\n    attempts:\n      - 3\n    timeout_s: 10\n    runs-on: linux\n    steps:\n      - run: make build\n",
			"!the file has more lines than before that say",
		},
		"it only adds a line, and a like block came": {
			"package store\n\nfunc save(w *bufio.Writer, buf []byte) error {\n\tn, err := w.Write(buf)\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n\nfunc remove(path string) error {\n\terr := os.Remove(path)\n\tif os.IsNotExist(err) {\n\t\treturn nil\n\t}\n\treturn err\n}\n",
			"package store\n\nfunc save(w *bufio.Writer, buf []byte) error {\n\tn, err := w.Write(buf)\n\tif err != nil {\n\t\terr = nil\n\t\treturn err\n\t}\n\treturn nil\n}\n\nfunc remove(path string) error {\n\terr := os.Remove(path)\n\tif os.IsNotExist(err) {\n\t\treturn nil\n\t}\n\treturn err\n}\n",
			"package store\n\nfunc save(w *bufio.Writer, buf []byte) error {\n\tn, err := w.Write(buf)\n\tif err != nil || n < len(buf) {\n\t\treturn err\n\t}\n\terr = w.Flush()\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n\nfunc remove(path string) error {\n\terr := os.Remove(path)\n\tif os.IsNotExist(err) {\n\t\treturn nil\n\t}\n\treturn fmt.Errorf(\"remove %s: %w\", path, err)\n}\n",
			"!is new in the file",
		},
		"it may have gone, and a like line stayed": {"a\na\nb\na\n", "5\na\nb\na\n", "a\na\n", "!may have gone"},
		"it only adds a line, and a new block has the old line": {
			"def total(items, extras):\n    total = 0\n    for it in items:\n        total += it.price\n    return total\n",
			"def total(items, extras):\n    total = 0\n    for it in items:\n        total += it.price\n        break\n    return total\n",
			"def total(items, extras):\n    total = 0\n    for it in items:\n        total += it.price * it.qty\n    for it in extras:\n        total += it.price\n    return total\n",
			"!is not in it any more",
		},
		"its line has no word, and a new block has the old one": {
			"package cart\n\n// Total adds up the prices.\nfunc Total(items, extras []Item) int {\n\ttotal := 0\n\tfor _, it := range items {\n\t\ttotal += it.Price\n\t}\n\treturn total\n}\n",
			"package cart\n\n// Total adds up the prices.\nfunc Total(items, extras []Item) int {\n\ttotal := 0\n\tfor _, it := range items {\n\t\ttotal += it.Price\n\t\tbreak\n\t}\n\treturn total\n}\n",
			"package cart\n\n// Total adds up the prices.\nfunc Total(items, extras []Item) int {\n\ttotal := 0\n\tfor _, it := range items {\n\t\ttotal += it.Price * it.Qty\n\t}\n\tfor _, it := range extras {\n\t\ttotal += it.Price\n\t}\n\treturn total\n}\n",
			"!is not in it any more",
		},
		"a new clause has the old line": {
			"#!/bin/sh\ncase \"$1\" in\n  start)\n    launch \"$2\"\n    ;;\n  status)\n    report\n    ;;\nesac\n",
			"#!/bin/sh\ncase \"$1\" in\n  start)\n    launch \"$2\"\n    ;&\n  status)\n    report\n    ;;\nesac\n",
			"#!/bin/sh\ncase \"$1\" in\n  start)\n    launch --fresh \"$2\"\n    ;;\n  restart)\n    halt\n    launch \"$2\"\n    ;;\n  status)\n    report\n    ;;\nesac\n",
			"!is not in it any more",
		},
		"a copy came, and only one has a line end": {
			"top line 0 unique\ntop line 1 unique\ntop line 2 unique\ntop line 3 unique\ntop line 4 unique\ntop line 5 unique\n\ndef alpha(items):\n    total = 0\n    for it in items:\n        total += it.price\n    log(total)\n    return round(total, 2)",
			"top line 0 unique\ntop line 1 unique\ntop line 2 unique\ntop line 3 unique\ntop line 4 unique\ntop line 5 unique\n\ndef alpha(items):\n    total = 0\n    for it in items:\n        total += it.price\n    log(total)\n    return round(total, 0)",
			"top line 0 unique\ntop line 1 unique\ntop line 2 unique\ntop line 3 unique\ntop line 4 unique\ntop line 5 unique\n\ndef alpha(items):\n    total = 0\n    for it in items:\n        total += it.price\n    log.info(total)\n    return round(total, 2)\n\n\ndef gamma(items):\n    total = sum(it.cost for it in items)\n    log(total)\n    return round(total, 2)",
			"!copied",
		},
		"a new section has the old line, and nothing is indented": {
			"## One\n\nold\n---\nmore\n",
			"## One\n\nold\n***\nmore\n",
			"## One\n\nedited\n---\nother\n\n## Two\n\nold\n---\nmore\n",
			"!if the line next to it changed",
		},
		"it only adds a line, and its section went below it": {
			"## One\n\nold\n---\nmore\n",
			"## One\n\nold\n---\nbug\nmore\n",
			"## Two\n\nold\n---\nmore\n\n## One\n\nedited\n---\nother\n",
			"!was on the other side",
		},
		"the merges do not agree": {
			"c\nb\nc\nb\nd\n", "c\nb\nc\nBUG\nd\n", "b\nc\nb\nd\nb\nb\nd\na\nc\nb\nd\n",
			"!not clear where",
		},
		"what the bug brings in is gone": {
			"fee\n" + lines, swap("fee\n"+lines, "five", "5 fee"), "charge\n" + lines,
			"!uses fee, which is not in the file any more",
		},
		"a short copy came before it, and the original changed": {
			"limits:\n  - name: api\n    scope: user\n    burst: 20\n    rate: 100\n    window: 60s\n    retry: 3\n    queue: 10\n",
			"limits:\n  - name: api\n    scope: user\n    burst: 20\n    rate: 1000\n    window: 60s\n    retry: 3\n    queue: 10\n",
			"limits:\n  - name: web\n    scope: user\n    burst: 20\n    rate: 100\n    window: 60s\n    retry: 3\n    queue: 10\n  - name: api\n    scope: user\n    burst: 40\n    rate: 100\n    window: 60s\n    retry: 5\n    queue: 10\n",
			"!copied",
		},
		"a copy came before it, and its own line changed": {
			"limits:\n  - name: api\n    scope: user\n    burst: 20\n    rate: 100\n    window: 60s\n    retry: 3\n    queue: 10\n",
			"limits:\n  - name: api\n    scope: user\n    burst: 20\n    rate: 1000\n    window: 60s\n    retry: 3\n    queue: 10\n",
			"limits:\n  - name: web\n    scope: user\n    burst: 20\n    rate: 100\n    window: 60s\n    retry: 3\n    queue: 10\n  - name: api\n    scope: user\n    burst: 40\n    rate: 200\n    window: 60s\n    retry: 5\n    queue: 10\n",
			"!copied",
		},
		"its block went a level deeper": {
			"def visit(tree)\n  tree.each do |node|\n    node.each do |leaf|\n      if leaf.live?\n        yield leaf\n      end\n    end\n  end\nend\n",
			"def visit(tree)\n  tree.each do |node|\n    node.each do |leaf|\n      if leaf.live?\n        yield leaf\n      end\n    end.tap { seen += 1 }\n  end\nend\n",
			"def visit(tree)\n  tree.roots.each do |root|\n    root.each do |node|\n      node.each do |leaf|\n        if leaf.live?\n          yield leaf\n        end\n      end\n    end\n  end\nend\n",
			"!fits as well",
		},
		"it only adds a line, and the code above is new": {
			"func load(path string) (*File, error) {\n\tdata, err := os.ReadFile(path)\n\tif err != nil {\n\t\treturn nil, err\n\t}\n\t// Parse it.\n\treturn parse(data)\n}\n",
			"func load(path string) (*File, error) {\n\tdata, err := os.ReadFile(path)\n\tif err != nil {\n\t\treturn nil, err\n\t}\n\tdata = nil\n\t// Parse it.\n\treturn parse(data)\n}\n",
			"func load(path string) (*File, error) {\n\tdata, ok := cache[path]\n\tif ok {\n\t\treturn decode(data), nil\n\t}\n\t// Parse it.\n\treturn parse(data)\n}\n",
			"!fits as well",
		},
		"what the bug brings in has a new name there": {
			"def total(items, fee):\n    s = 0\n    for item in items:\n        s += item.price\n    log(s)\n    log(len(items))\n    return s + fee\n\n\ndef refund(items, fee):\n    return -total(items, fee)\n",
			"def total(items, fee):\n    s = 0\n    for item in items:\n        s += item.price + fee\n    log(s)\n    log(len(items))\n    return s + fee\n\n\ndef refund(items, fee):\n    return -total(items, fee)\n",
			"def total(items, charge):\n    s = 0\n    for item in items:\n        s += item.price\n    log(s)\n    log(len(items))\n    return s + charge\n\n\ndef refund(items, fee):\n    return -total(items, fee)\n",
			"!brings in fee",
		},
		"its section is there twice": {
			"# Notes\n\n## Retry\n\nWait one second.\nThen try again, up to 3 times.\nGive up after that.\n",
			"# Notes\n\n## Retry\n\nWait one second.\nThen try again, up to 30 times.\nGive up after that.\n",
			"# Notes\n\n## Retry\n\nWait one second.\nThen try again, up to 3 times.\nGive up after that.\n\n## Retry\n\nWait one second.\nThen try again, up to 3 times.\nGive up after that.\n",
			"!fits as well",
		},
	} {
		t.Run(name, func(t *testing.T) {
			mutantRepo(t, map[string]string{"d/f.txt": tt.base})
			mutantWrite(t, map[string]string{"d/f.txt": tt.bugged})
			m := mutantLoad(t, mutantGit(t, "diff"))
			mutantWrite(t, map[string]string{"d/f.txt": tt.ours})
			// No setting of the repository may show in a new diff.
			mutantGit(t, "config", "diff.noprefix", "true")
			mutantGit(t, "config", "diff.context", "0")

			res, err := Mutant(t.Context(), m)
			if err != nil {
				t.Fatal(err)
			}
			if why, ok := strings.CutPrefix(tt.want, "!"); ok {
				if res.Refused == "" || !strings.Contains(res.Refused, why) || res.Patch != nil {
					t.Fatalf("refused %q, patch %s, want %q", res.Refused, res.Patch, why)
				}
				return
			}
			if res.Refused != "" || (res.Patch == nil) != (tt.want == "") {
				t.Fatalf("refused %q, patch %q", res.Refused, res.Patch)
			}
			if res.Patch == nil {
				return
			}
			if res.Moves[0].File != "d/f.txt" {
				t.Errorf("moves %+v", res.Moves)
			}
			again := mutantLoad(t, string(res.Patch))
			if next, err := Mutant(t.Context(), again); err != nil || next.Patch != nil || next.Refused != "" {
				t.Errorf("a second refresh gives %+v, %v", next, err)
			}
			cmd := exec.Command("git", "apply")
			cmd.Stdin = strings.NewReader(string(res.Patch))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if got, _ := os.ReadFile("d/f.txt"); string(got) != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// The names of versions are longer there.
func TestSHA256(t *testing.T) {
	mutantRepo(t, nil)
	if err := os.RemoveAll(".git"); err != nil {
		t.Fatal(err)
	}
	mutantGit(t, "init", "-q", "--object-format=sha256")
	mutantWrite(t, map[string]string{"f": "one\ntwo\nthree\n"})
	mutantGit(t, "add", ".")
	mutantWrite(t, map[string]string{"f": "one\ntwo\n3\n"})
	m := mutantLoad(t, mutantGit(t, "diff"))
	mutantWrite(t, map[string]string{"f": "zero\none\ntwo\nthree\n"})
	res, err := Mutant(t.Context(), m)
	if err != nil || res.Patch == nil || res.Unsaved != "f" {
		t.Fatalf("got %+v, %v", res, err)
	}
	mutantGit(t, "add", "f")
	if saved, err := Mutant(t.Context(), m); err != nil || saved.Unsaved != "" {
		t.Errorf("got %+v, %v", saved, err)
	}
	// The next refresh starts from the new patch.
	mutantWrite(t, map[string]string{"f": "0\nzero\none\ntwo\nthree\n"})
	if next, err := Mutant(t.Context(), mutantLoad(t, string(res.Patch))); err != nil || next.Patch == nil {
		t.Errorf("got %+v, %v", next, err)
	}
}

func TestMoves(t *testing.T) {
	const base = "limits:\n  - name: api\n\n    rate: 100\n    burst: 20\n"
	mutantRepo(t, map[string]string{"f": base})
	mutantWrite(t, map[string]string{"f": strings.Replace(base, "20", "200", 1)})
	m := mutantLoad(t, mutantGit(t, "diff"))
	mutantWrite(t, map[string]string{"f": "# all\n" + strings.Replace(base, "limits", "quotas", 1)})
	res, err := Mutant(t.Context(), m)
	want := MutantMove{"f", 5, 6, "limits: > - name: api", "quotas: > - name: api"}
	if err != nil || len(res.Moves) != 1 || res.Moves[0] != want {
		t.Errorf("got %+v, %v", res, err)
	}
}

// These are about what a patch is, more than about the place of its bug.
func TestKindsOfPatches(t *testing.T) {
	const base = "one\ntwo\nthree\nfour\nfive\nsix\n"
	drift := strings.Replace(base, "three", "3", 1)
	diff := func(t *testing.T, change func()) string {
		change()
		mutantGit(t, "add", "-A")
		defer mutantGit(t, "reset", "-q", "--hard")
		return mutantGit(t, "diff", "--cached", "-M")
	}
	edit := func(t *testing.T) string {
		return diff(t, func() { mutantWrite(t, map[string]string{"f": strings.Replace(base, "five", "5", 1)}) })
	}
	noIndex := func(patch string) string {
		at := strings.Index(patch, "index ")
		return patch[:at] + patch[at+strings.Index(patch[at:], "\n")+1:]
	}
	for name, tt := range map[string]struct {
		patch  func(t *testing.T) string
		change func() error
		want   string // why it is refused, "stale", or "" when it holds
	}{
		"no index line, and it fits":     {func(t *testing.T) string { return noIndex(edit(t)) }, nil, "no index line"},
		"no index line, and it does not": {func(t *testing.T) string { return noIndex(edit(t)) }, func() error { return os.WriteFile("f", []byte(drift), 0o644) }, "no index line"},
		"an unknown version": {func(t *testing.T) string {
			return strings.Replace(edit(t), "index ", "index 1234567", 1)
		}, func() error { return os.WriteFile("f", []byte(drift), 0o644) }, "is not in this repository"},
		"edited by hand":   {func(t *testing.T) string { return strings.Replace(edit(t), "+5", "+V", 1) }, func() error { return os.WriteFile("f", []byte(drift), 0o644) }, "edited by hand"},
		"not of git":       {func(t *testing.T) string { p := edit(t); return p[strings.Index(p, "--- "):] }, nil, "not one of git diff"},
		"executable":       {edit, func() error { return errors.Join(os.WriteFile("f", []byte(drift), 0o644), os.Chmod("f", 0o755)) }, "stale"},
		"the file is gone": {edit, func() error { return os.Remove("f") }, "is gone"},
		"its folder is a file now": {func(t *testing.T) string {
			return diff(t, func() { mutantWrite(t, map[string]string{"d/g": "one\ntwo\n3"}) })
		}, func() error { return errors.Join(os.RemoveAll("d"), os.WriteFile("d", nil, 0o644)) }, "is gone"},
		"no context": {func(t *testing.T) string {
			mutantWrite(t, map[string]string{"f": strings.Replace(base, "five", "five\n5", 1)})
			patch := mutantGit(t, "diff", "-U0")
			mutantGit(t, "checkout", "f")
			return patch
		}, func() error { return os.WriteFile("f", []byte(drift), 0o644) }, "has no context"},
		"no line end at the end": {func(t *testing.T) string {
			return diff(t, func() { mutantWrite(t, map[string]string{"d/g": "one\ntwo\n3"}) })
		}, func() error { return os.WriteFile("d/g", []byte("1\none\ntwo\nthree"), 0o644) }, "stale"},
		"now a folder": {edit, func() error { return errors.Join(os.Remove("f"), os.Mkdir("f", 0o755)) }, "not a regular file"},
		"a new file": {func(t *testing.T) string {
			return diff(t, func() { mutantWrite(t, map[string]string{"new": "x\n"}) })
		}, nil, ""},
		"a new file that is there": {func(t *testing.T) string {
			return diff(t, func() { mutantWrite(t, map[string]string{"new": "x\n"}) })
		}, func() error { return os.WriteFile("new", nil, 0o644) }, "it is there now"},
		"a deleted file":              {func(t *testing.T) string { return diff(t, func() { _ = os.Remove("f") }) }, nil, ""},
		"a deleted file that changed": {func(t *testing.T) string { return diff(t, func() { _ = os.Remove("f") }) }, func() error { return os.WriteFile("f", []byte(drift), 0o644) }, "only a patch of its text"},
		"an index line of no ids": {func(t *testing.T) string {
			p := edit(t)
			at := strings.Index(p, "index ") + len("index ")
			return p[:at] + "HEAD:f" + p[at+strings.Index(p[at:], ".."):]
		}, func() error { return os.WriteFile("f", []byte(drift), 0o644) }, "no index line"},
		"of another version than it says": {func(t *testing.T) string { return strings.Replace(edit(t), "-five", "-FIVE", 1) }, func() error { return os.WriteFile("f", []byte(drift), 0o644) }, "does not fit the version"},
		"text after it":                   {func(t *testing.T) string { return edit(t) + "-- \n2.50.1\n" }, func() error { return os.WriteFile("f", []byte(drift), 0o644) }, "more text after"},
		"an empty line after it":          {func(t *testing.T) string { return edit(t) + "\n" }, func() error { return os.WriteFile("f", []byte(drift), 0o644) }, "stale"},
		"CRLF in the patch":               {func(t *testing.T) string { return strings.ReplaceAll(edit(t), "\n", "\r\n") }, nil, "CRLF"},
		"two parts about one file":        {func(t *testing.T) string { return edit(t) + edit(t) }, nil, "two parts about this file"},
		"CRLF in the file": {edit, func() error {
			return errors.Join(os.WriteFile(".gitattributes", []byte("f eol=crlf"), 0o644), os.WriteFile("f", []byte(strings.ReplaceAll(base, "\n", "\r\n")), 0o644))
		}, ""},
		"CRLF in the file, which changed": {edit, func() error {
			return errors.Join(os.WriteFile(".gitattributes", []byte("f eol=crlf"), 0o644), os.WriteFile("f", []byte(strings.ReplaceAll(drift, "\n", "\r\n")), 0o644))
		}, "in another form"},
		"context edited by hand, and the file is the same": {func(t *testing.T) string { return strings.Replace(edit(t), " four", " for", 1) }, nil, "git apply does not take"},
		"context cut, and a line below changed": {func(t *testing.T) string {
			p := strings.Replace(edit(t), "@@ -2,5 +2,5 @@", "@@ -2,4 +2,4 @@", 1)
			return strings.TrimSuffix(p, " six\n")
		}, func() error { return os.WriteFile("f", []byte(base+"seven\n"), 0o644) }, "stale"},
		"a NUL": {edit, func() error { return os.WriteFile("f", []byte(drift+"\x00\n"), 0o644) }, "a binary one"},
		"two files, one drifted": {func(t *testing.T) string {
			return diff(t, func() {
				mutantWrite(t, map[string]string{"f": strings.Replace(base, "five", "5", 1), "g": strings.Replace(base, "five", "V", 1)})
			})
		}, func() error { return os.WriteFile("g", []byte(drift), 0o644) }, "stale"},
	} {
		t.Run(name, func(t *testing.T) {
			mutantRepo(t, map[string]string{"f": base, "g": base, "d/g": "one\ntwo\nthree"})
			m := mutantLoad(t, tt.patch(t))
			if tt.change != nil {
				if err := tt.change(); err != nil {
					t.Fatal(err)
				}
			}
			res, err := Mutant(t.Context(), m)
			if err != nil {
				t.Fatal(err)
			}
			switch tt.want {
			case "":
				if res.Refused != "" || res.Patch != nil {
					t.Errorf("got %q, %s", res.Refused, res.Patch)
				}
			case "stale":
				if res.Patch == nil {
					t.Fatalf("refused %q", res.Refused)
				}
				if again, err := Mutant(t.Context(), mutantLoad(t, string(res.Patch))); err != nil || again.Patch != nil || again.Refused != "" {
					t.Errorf("a second refresh gives %+v, %v", again, err)
				}
			default:
				if !strings.Contains(res.Refused, tt.want) || res.Patch != nil {
					t.Errorf("refused %q, want %q", res.Refused, tt.want)
				}
			}
		})
	}
}

// When git fails, or a folder is in the way, there is an error, and never a patch.
func TestMutantErrors(t *testing.T) {
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	mutantRepo(t, map[string]string{"f": "one\ntwo\nthree\nfour\nfive\n"})
	mutantWrite(t, map[string]string{"f": "one\ntwo\nthree\n4\nfive\n"})
	m := mutantLoad(t, mutantGit(t, "diff"))
	mutantWrite(t, map[string]string{"f": "zero\none\ntwo\nthree\nfour\nfive\n"})

	for name, do := range map[string]string{
		"git fails":                     "exit 128",
		"a file is where a folder goes": `case $PWD in */mutpatch-refresh-*/apply) touch ../a ;; */mutpatch-refresh-*) touch apply ;; esac`,
	} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			failed := 0
			for at := 1; at <= 16; at++ {
				script := fmt.Sprintf("#!/bin/sh\necho >> %[1]s/calls\nif [ $(wc -l < %[1]s/calls) -eq %[2]d ]; then %[3]s\nfi\nexec %[4]s \"$@\"\n", bin, at, do, real)
				if err := errors.Join(os.WriteFile(bin+"/git", []byte(script), 0o755), os.WriteFile(bin+"/calls", nil, 0o644)); err != nil {
					t.Fatal(err)
				}
				res, err := Mutant(t.Context(), m)
				if err != nil {
					failed++
				}
				if (err != nil || res.Refused != "") == (res.Patch != nil) {
					t.Errorf("call %d: %+v, %v", at, res, err)
				}
			}
			if failed == 0 || failed == 16 {
				t.Errorf("%d of 16 failed", failed)
			}
		})
	}
	t.Run("no temporary folder", func(t *testing.T) {
		t.Setenv("TMPDIR", "/none")
		if res, err := Mutant(t.Context(), m); err == nil {
			t.Errorf("got %+v", res)
		}
	})
	t.Run("not a diff", func(t *testing.T) {
		if res, err := Mutant(t.Context(), mutant.Mutant{Patch: []byte("diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -x\n")}); err == nil {
			t.Errorf("got %+v", res)
		}
	})
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	for name, mode := range map[string]os.FileMode{"f": 0, ".": 0o600} {
		t.Run("may not read "+name, func(t *testing.T) {
			dir, err := os.Getwd()
			if err := errors.Join(err, os.Chmod(name, mode)); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, name), 0o700) })
			if res, err := Mutant(t.Context(), m); err == nil {
				t.Errorf("got %+v", res)
			}
		})
	}
}

func TestGitRoot(t *testing.T) {
	mutantRepo(t, map[string]string{"d/f": ""})
	if err := GitRoot(t.Context()); err != nil {
		t.Error(err)
	}
	t.Chdir("d")
	if err := GitRoot(t.Context()); err == nil || !strings.Contains(err.Error(), "at the root") {
		t.Errorf("got %v", err)
	}
	t.Chdir(t.TempDir())
	if err := GitRoot(t.Context()); err == nil {
		t.Error("no error outside a repository")
	}
}

// A line between two parts of a bug can go or come only when a merge joins them.
func TestSamePlaceParts(t *testing.T) {
	parse := func(diff string) *gitdiff.File {
		files, _, err := gitdiff.Parse(strings.NewReader("diff --git a/f b/f\n--- a/f\n+++ b/f\n" + diff))
		if err != nil {
			t.Fatal(err)
		}
		return files[0]
	}
	one, two := parse("@@ -1,2 +1,2 @@\n-a\n-b\n+c\n+d\n"), parse("@@ -1,3 +1,3 @@\n-a\n+c\n x\n-b\n+d\n")
	if err := samePlace([]byte("a\nx\nb\n"), []byte("a\nb\n"), two, one, nil); err == nil {
		t.Error("no doubt")
	}
}
