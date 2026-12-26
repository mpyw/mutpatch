# mutpatch

[![CI](https://github.com/mpyw/mutpatch/actions/workflows/ci.yml/badge.svg)](https://github.com/mpyw/mutpatch/actions/workflows/ci.yml)
[![Codecov](https://codecov.io/gh/mpyw/mutpatch/graph/badge.svg)](https://codecov.io/gh/mpyw/mutpatch)
[![Go Reference](https://pkg.go.dev/badge/github.com/mpyw/mutpatch.svg)](https://pkg.go.dev/github.com/mpyw/mutpatch)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)

Mutation testing with bugs you write yourself, as patch files.

## Overview

You save a bug as a patch, together with the command that should fail because of it. `mutpatch` applies each patch to a copy of your repository, runs the command, and complains if it still passes.

The bugs can be in any language. [Go gets some extra help](#other-languages).

A patch (a "mutant") is plain `git diff` output with a few lines on top:

```diff
100 gets no discount

Check: go test -count=1 .

diff --git a/price.go b/price.go
index c8cf3c6..747ba3a 100644
--- a/price.go
+++ b/price.go
@@ -2,7 +2,7 @@ package price
 
 // Total takes 10% off from 100 up.
 func Total(n int) int {
-	if n >= 100 {
+	if n > 100 {
 		return n * 9 / 10
 	}
 	return n
```

If the tests never try exactly 100, this bug gets through:

```console
$ mutpatch
baseline  0:01  passes  go test -count=1 .
1/2  0:01  MISSED        mutants/boundary.patch: 100 gets no discount  0.7s
2/2  0:02  caught        mutants/rate.patch: the discount is 20%  by TestTotal  1.0s

MISSED        mutants/boundary.patch: 100 gets no discount
    the check passed with the bug seeded

1 of 2 caught, 1 not as asked
```

`mutpatch` doesn't come up with bugs for you. If you want to find untested code, use a tool that flips operators automatically, and save the interesting ones here as patches.

## Install

| Method | Command | Needs |
| --- | --- | --- |
| **[mise](https://mise.jdx.dev/)** *(recommended)* | `mise use "github:mpyw/mutpatch@0.2.0"` | Nothing, it downloads a binary |
| `go tool` | `go get -tool github.com/mpyw/mutpatch/cmd/mutpatch@latest` | Go 1.27+ |
| `go install` | `go install github.com/mpyw/mutpatch/cmd/mutpatch@latest` | Go 1.27+ |

Then run `mutpatch`, or `go tool mutpatch` if you installed it that way. It runs on macOS and Linux and needs `git`.

<details>
<summary>Pinning a version, and installing from an archive</summary>

`mise use` writes the version to the project's `mise.toml`, so CI runs the same one as you do. With `-g` it is installed for your whole machine instead.

```toml
[tools]
"github:mpyw/mutpatch" = "0.2.0"
```

To install from a release archive and check its checksum:

```bash
VERSION=0.2.0
BASE="https://github.com/mpyw/mutpatch/releases/download/v${VERSION}"
curl -LO "${BASE}/mutpatch_${VERSION}_darwin_arm64.tar.gz"
curl -LO "${BASE}/checksums.txt"
shasum -a 256 -c checksums.txt --ignore-missing
tar xzf "mutpatch_${VERSION}_darwin_arm64.tar.gz"
```

</details>

## Write a mutant

1. Put the bug in the code.
2. Save `git diff` to `mutants/<name>.patch`. Subfolders are fine.
3. Revert the bug.
4. At the top of the patch, write a name, a blank line, and at least a `Check:` line.

<table>
<tr><th>Trailer</th><th>Meaning</th><th>Example for Go</th></tr>
<tr>
<td><code>Check</code></td>
<td><strong>Required.</strong> The shell command that should fail</td>
<td>

```
Check: go test -run TestTotal ./price
```

</td>
</tr>
<tr>
<td><code>Expect</code></td>
<td>A regular expression that the output of the failing check has to match</td>
<td>

```
Expect: Total\(100\) = 100, want 90
```

</td>
</tr>
<tr>
<td><code>Build</code></td>
<td>A command that has to pass even with the bug, run before the check</td>
<td>

```
Build: go build ./...
```

</td>
</tr>
<tr>
<td><code>Open</code></td>
<td>Why nothing catches this bug yet, for example an issue number</td>
<td>

```
Open: #12
```

</td>
</tr>
</table>

You can write an explanation between the name and these lines. One patch can touch several files.

## Outcomes

| Outcome | Meaning | Passes |
| --- | --- | :---: |
| `caught` | The check failed with the bug | ✅ |
| `open` | The check passed, and the mutant has an `Open` trailer | ✅ |
| `MISSED` | The check passed with the bug | ❌ |
| `STALE` | The mutant has an `Open` trailer, but the check does catch it | ❌ |
| `INCONCLUSIVE` | The patch does not apply, the check did not fail by itself, or it printed nothing that `Expect` matches | ❌ |
| `BROKEN` | The check fails without the bug, or the bug does not build | ❌ |

`mutpatch` exits with 0 if every mutant passes, 1 if one doesn't, and 2 if something went wrong.

Patches are applied with git, which looks at the surrounding lines. If your code has moved and those lines appear twice in the file, the bug can end up in the wrong one.

## Options

| Option | Meaning |
| --- | --- |
| `--run REGEXP` | Run only the mutants whose path or text matches |
| `--shard K/N` | Run part K of N, to split the work over CI jobs. The part depends on the path, so adding a mutant never moves the others |
| `--jobs N`, `-j N` | Run N mutants at once. The default is the number of CPUs |
| `--timeout DURATION` | Stop a command after this long. The default is `10m` |
| `--fail-fast` | Pass `-failfast` to `go test`. Faster, but the result may not name every test that catches a bug |
| `--cache-dir FOLDER` | Where to keep results. The default is `mutpatch` in your cache folder. You can also set `MUTPATCH_CACHE_DIR` |
| `--no-cache` | Run every mutant and save nothing |
| `--list` | Only list the mutants |

## Configure

It works without any settings. Add a `.mutpatch.yaml` at the root if your checks need [something that isn't in git](#prepare-the-copies), or if you want to [run less after each edit](#say-what-a-check-reads).

### Prepare the copies

Each mutant gets its own copy of the repository. If your checks need more than what is in git, set it up here.

This is a typical setup for a project with a [Lean](https://lean-lang.org/) model in `proof`, whose tests compare the code with the model:

```yaml
copy: [proof/.lake]
build: cd proof && lake build model
env:
  LEAN_MODEL: $MUTPATCH_ROOT/proof/.lake/build/bin/model
```

Lake keeps its build in `proof/.lake`, which git ignores, so `copy` brings it along. `build` then only has to compile what the bug changed. The tests find the finished program through `LEAN_MODEL`, a variable that this project made up.

| Key | Meaning |
| --- | --- |
| `copy` | Ignored files and folders to copy as well |
| `build` | A command to run once without a bug, and then before each check with the bug in place |
| `env` | Environment variables for the commands |

`$MUTPATCH_ROOT` is the folder of the copy. Using a variable that isn't set is an error. For a literal dollar sign, write `$$`.

### Say what a check reads

By default, editing any file runs every mutant again. `checks` tells `mutpatch` which files a check depends on:

```yaml
checks:
  - match: go test .*\./price$
    packages: [./price]
```

Now mutants whose `Check` is `go test ... ./price` only run again when the `price` package or something it imports changes.

You don't need an entry for every package. Capture the name in `match` and use it as `$1`:

```yaml
checks:
  - match: go test .*\./(\S+)$
    packages: [./$1]
    files: [golden/$1]
```

For `go test ./cart`, that means the package `./cart` and the folder `golden/cart`. A check that matches no entry, such as `make lint`, still depends on every file.

An entry can have these keys:

<table>
<tr><th>Key</th><th>Meaning</th><th>Example for Go</th></tr>
<tr>
<td><code>match</code></td>
<td><strong>Required.</strong> A regular expression for the <code>Check</code> trailer. The first entry that matches is used</td>
<td>

```yaml
match: go test .*\./(\S+)$
```

</td>
</tr>
<tr>
<td><code>packages</code></td>
<td>The Go packages under test. Their imports and <code>testdata</code> are included automatically</td>
<td>

```yaml
packages: [./$1]
```

</td>
</tr>
<tr>
<td><code>files</code></td>
<td>Anything else the check reads</td>
<td>

```yaml
files: [golden/$1, schema.sql]
```

</td>
</tr>
<tr>
<td><code>exclude</code></td>
<td>Globs of files and folders to leave out. They match whole paths, and <code>*</code> does not match <code>/</code></td>
<td>

```yaml
exclude: ["*.md", docs]
```

</td>
</tr>
<tr>
<td><code>tags</code></td>
<td>Go build tags for <code>packages</code></td>
<td>

```yaml
tags: integration
```

</td>
</tr>
<tr>
<td><code>build</code>, <code>copy</code></td>
<td>Replace the <code>build</code> or <code>copy</code> at the top. <code>build: ""</code> and <code>copy: []</code> turn them off</td>
<td>

```yaml
build: go generate ./...
copy: []
```

</td>
</tr>
<tr>
<td><code>serial</code></td>
<td>With <code>true</code>, only one of these checks runs at a time, for checks that need a lot of memory. Other checks still run alongside</td>
<td>

```yaml
serial: true
```

</td>
</tr>
<tr>
<td><code>overlay</code></td>
<td>With <code>true</code>, bugs in Go code run faster, but not every check can use it. See <a href="#overlay">Overlay</a></td>
<td>

```yaml
overlay: true
```

</td>
</tr>
</table>

The copy then contains only these files. If you forget one, the check usually fails even without the bug, and you see `BROKEN`. The exception is a test that skips itself when a file is missing, because then nobody notices.

A package brings in every file in its folder. For a package at the root that includes `README.md`, so you may want to leave some files out:

```yaml
checks:
  - match: ^go test .* \.$
    packages: [.]
    exclude: ["*.md", docs]
```

`exclude` wins over `files`, and a glob that matches nothing is an error.

> [!WARNING]
> Watch out for files that a check reads only when the bug is there. If such a file is excluded or missing from `files`, the check fails for that reason, and the bug counts as `caught`.

## Other languages

A check is just a shell command, so you can use `mutpatch` for any language, even without Go installed. With Go, `mutpatch` recognizes compile errors, finds the files a check reads from `packages`, and names the tests that caught a bug. For other languages you do a bit more yourself:

- Add a `Build` trailer. Without it, a syntax error counts as `caught`, although no test ever ran.
- List what the check reads in `files`.
- List ignored dependencies, such as `node_modules`, in `copy`.

There is a small [example](examples) project for [JavaScript](examples/javascript), [TypeScript](examples/typescript), [PHP](examples/php), [Go](examples/go), [Rust](examples/rust), [Java](examples/java), [Kotlin](examples/kotlin), [Swift](examples/swift), and [C#](examples/csharp).

A JavaScript mutant looks like this:

```diff
the total ignores the tax

Check: node --test test/total.test.js
Build: node --check src/total.js

diff --git a/src/total.js b/src/total.js
```

And its settings:

```yaml
copy: [node_modules]
checks:
  - match: node --test test/(\S+)\.test\.js$   # $1 is total
    files: [src, test/$1.test.js, package.json, package-lock.json]
```

`mutpatch` can't tell which version of `node` or `php` you have. Pin it in `mise.toml` or `.tool-versions`, and changing it there runs the mutants again.

## Cache

Once a mutant passes, it doesn't run again until something it depends on changes. Its line says `cached`.

By default it depends on every file except the other mutants. [`checks`](#say-what-a-check-reads) narrows that down. The patch itself, `env`, the `copy` files, the Go version and settings, and the platform always count.

`mutpatch` can't see changes to other tools, other environment variables, the network, or files at absolute paths. After one of those, run it with `--no-cache`.

A flaky check counts as `caught` whenever it happens to fail, and that result is cached too. Fix flaky checks first.

## GitHub Actions

The action runs `mutpatch` and keeps the results for the next run.

```yaml
jobs:
  mutants:
    runs-on: ubuntu-latest
    strategy:
      fail-fast: false
      matrix:
        shard: [1/4, 2/4, 3/4, 4/4]
    steps:
      - uses: actions/checkout@v7
      - uses: jdx/mise-action@v4   # installs go and mutpatch from mise.toml
      - uses: mpyw/mutpatch@v0.2.0
        with:
          shard: ${{ matrix.shard }}
```

It uses the installed `mutpatch`. If there isn't one, it builds it, which needs Go 1.21 or later on the runner.

| Input | Meaning |
| --- | --- |
| `args` | Arguments for `mutpatch`, one per line, with options written as `--jobs=4` |
| `shard` | The part to run, as `K/N`. The default is all |
| `working-directory` | The root of the repository to check |
| `cache` | Whether to keep results. The default is `true` |

## How it works

1. `mutpatch` copies your checkout, including uncommitted changes. You can keep editing while it runs.
2. It runs each check once without any bug. A check that already fails would "catch" everything.
3. It applies each mutant in a fresh copy and commits it there. That way a check like `go generate && git diff --exit-code` works.
4. It runs the check and deletes the copy.

Your checkout is only read. The checks run with your permissions though, so they can still write to absolute paths.

A check has to fail by itself to catch a bug. If it times out, is killed, or calls a command that doesn't exist, the mutant is `INCONCLUSIVE`. If `go test`, `go build`, or `go vet` says the code doesn't compile, it is `BROKEN`. When that is the failure you want, put the message in `Expect`, and it counts as `caught`. Only a timeout is always `INCONCLUSIVE`.

On APFS, Btrfs, and XFS the copies share their data on disk, so they are cheap. On other file systems, a large folder in `copy` is copied in full for every mutant.

### Overlay

Normally every mutant has its own copy. With `overlay: true`, mutants share one copy, and `mutpatch` passes the bug to Go with its `-overlay` flag. This works for `.go` files outside `testdata`.

> [!CAUTION]
> Don't use it for checks that read Go source files from disk, such as a test that compares generated code with its generator. The compiled code has the bug but the file doesn't. The check can fail because of that, and the mutant is wrongly `caught`.

Mutants caught this way are marked `via overlay`. The rest run again in their own copy, to be sure. If a check writes to the shared copy, `mutpatch` notices and goes back to one copy per mutant.

### Go flags

`mutpatch` adds two flags to `GOFLAGS` for `go test`. `-vet=off` lets a bug reach the tests even if vet would complain about it. `-count=1` stops Go from answering with a cached result from before the bug.
