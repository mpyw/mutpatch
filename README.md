# mutpatch

[![CI](https://github.com/mpyw/mutpatch/actions/workflows/ci.yml/badge.svg)](https://github.com/mpyw/mutpatch/actions/workflows/ci.yml)
[![Codecov](https://codecov.io/gh/mpyw/mutpatch/graph/badge.svg)](https://codecov.io/gh/mpyw/mutpatch)
[![Go Reference](https://pkg.go.dev/badge/github.com/mpyw/mutpatch.svg)](https://pkg.go.dev/github.com/mpyw/mutpatch)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)

Seeds bugs that you write as patch files, and requires a check to catch each one.

## Overview

A test that still passes with a bug in the code proves nothing about that bug. `mutpatch` applies one bug at a time and runs the check that must fail.

It works with any language, and does more on its own [for Go](#other-languages).

A mutant is a `git diff` with a few lines above it:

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

```console
$ mutpatch
baseline  0:01  passes  go test -count=1 .
1/2  0:01  MISSED        mutants/boundary.patch: 100 gets no discount  0.7s
2/2  0:02  caught        mutants/rate.patch: the discount is 20%  by TestTotal  1.0s

MISSED        mutants/boundary.patch: 100 gets no discount
    the check passed with the bug seeded

1 of 2 caught, 1 not as asked
```

> [!NOTE]
> `mutpatch` generates no mutants. To search for untested code, use a tool that flips operators for you. Then keep the bugs that matter as patches.

## Install

| Method | Command | Needs |
| --- | --- | --- |
| **[mise](https://mise.jdx.dev/)** *(recommended)* | `mise use "github:mpyw/mutpatch@0.2.0"` | Nothing. Installs the prebuilt binary |
| `go tool` | `go get -tool github.com/mpyw/mutpatch/cmd/mutpatch@latest` | Go 1.27+ |
| `go install` | `go install github.com/mpyw/mutpatch/cmd/mutpatch@latest` | Go 1.27+ |
| Release archive | See below | Nothing |

```bash
mutpatch          # or: go tool mutpatch
```

It runs on macOS and Linux, and calls `git`.

<details>
<summary>Pin a version, or install from an archive</summary>

`mise use` pins the version in the project's `mise.toml`, so every checkout and CI run the same one. Add `-g` to install it for every project on your machine instead.

```toml
[tools]
"github:mpyw/mutpatch" = "0.2.0"
```

From a release archive, verified against the published checksums:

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

1. Edit the code to add the bug.
2. Save `git diff` to `mutants/<name>.patch`. Folders below `mutants` are fine.
3. Take the bug out of your checkout.
4. Add the name, a blank line, and the trailers above the diff.

| Trailer | Meaning |
| --- | --- |
| `Check` | **Required.** The shell command that must fail with the bug |
| `Expect` | A regular expression that the output of the failed check must match |
| `Build` | A command that must still pass with the bug. It runs before the check |
| `Open` | Why no check catches the bug yet, such as an issue number |

Prose may stand between the name and the trailers. A patch may change several files, in any language.

## Outcomes

| Outcome | Meaning | Passes |
| --- | --- | :---: |
| `caught` | The check failed with the bug | ✅ |
| `open` | The check passed, and the mutant has an `Open` trailer | ✅ |
| `MISSED` | The check passed with the bug | ❌ |
| `STALE` | The mutant has an `Open` trailer, but the check catches it | ❌ |
| `INCONCLUSIVE` | The patch does not apply, the check did not fail by itself, or it printed nothing that `Expect` matches | ❌ |
| `BROKEN` | The check fails without the bug, or the bug does not build | ❌ |

The exit status is 0 when all pass, 1 when one does not, and 2 on an error.

> [!WARNING]
> git finds the place of a patch by the lines around it. If the same lines occur twice and the code moved, the bug may land in the other place.

## Options

| Option | Meaning |
| --- | --- |
| `--run REGEXP` | Run only the mutants whose path or text matches |
| `--shard K/N` | Run part K of N. Use it to split CI jobs. The path of a mutant decides its part, so new mutants move no others |
| `--jobs N`, `-j N` | Run N mutants at once. The default is the number of CPUs |
| `--timeout DURATION` | Stop a command after this long. The default is `10m` |
| `--fail-fast` | Pass `-failfast` to `go test`. It is faster, but may not name every test that catches a bug |
| `--cache-dir FOLDER` | Keep results here. The default is `mutpatch` in your cache folder. `MUTPATCH_CACHE_DIR` sets it too |
| `--no-cache` | Run every mutant, and keep no result |
| `--list` | Print the mutants and run nothing |

## Configure

You need no settings to start. Add `.mutpatch.yaml` at the root for one of these reasons:

| You want to | Write |
| --- | --- |
| Give the commands something that git ignores, a build, or a variable | [`copy`, `build`, `env`](#prepare-the-copies) |
| Keep cached results when an unrelated file changes | [`checks`](#say-what-a-check-reads) |

### Prepare the copies

Each mutant runs in its own copy of the repository. These keys at the top of the file prepare it:

```yaml
copy: [proof/.lake]
build: cd proof && lake build model
env:
  LEAN_MODEL: $MUTPATCH_ROOT/proof/.lake/build/bin/model
```

| Key | Meaning |
| --- | --- |
| `copy` | Files and folders that git ignores, but the commands need |
| `build` | A command that runs once without a bug, and again before each check with the bug in place |
| `env` | Environment variables for the commands |

In `env`, `$MUTPATCH_ROOT` is the folder of the copy. A variable that is not set is an error. Write `$$` for a dollar sign.

### Say what a check reads

Without `checks`, an edit to any file runs every mutant again. An entry in `checks` says which files matter to a check:

```yaml
checks:
  - match: go test .*\./price$
    packages: [./price]
```

It reads: "If the `Check` of a mutant matches `go test .*\./price$`, only the package `./price` matters." An edit to another package then keeps the result.

One entry can serve every package. Put a group in `match`, and use it as `$1`:

```yaml
checks:
  - match: go test .*\./(\S+)$
    packages: [./$1]
    files: [golden/$1]
```

| `Check` of the mutant | `$1` | `packages` | `files` |
| --- | --- | --- | --- |
| `go test -run TestTotal ./price` | `price` | `./price` | `golden/price` |
| `go test ./cart` | `cart` | `./cart` | `golden/cart` |
| `make lint` | No match | All files matter | All files matter |

These keys can stand in an entry:

| Key | Meaning |
| --- | --- |
| `match` | **Required.** A regular expression for the `Check` trailer. The first entry that matches is used |
| `packages` | The Go packages that the check tests. Their imports and `testdata` are added for you |
| `files` | Other files and folders that the check reads |
| `exclude` | Files and folders that the check does not read, as globs of whole paths. A `*` does not match a `/` |
| `tags` | Go build tags for `packages`, such as `tags: integration` |
| `build`, `copy` | Used in place of the `build` or `copy` at the top. Write `build: ""` or `copy: []` for none |
| `serial` | `true` runs one such check at a time, beside the others. Use it for checks that need much memory |
| `overlay` | `true` is faster for bugs in Go code, but not safe for every check. See [Overlay](#overlay) |

> [!IMPORTANT]
> The check runs with only these files. If you forget one, most checks fail without a bug, and the mutant is `BROKEN`. A check that skips a test when a file is missing hides the mistake.

A package counts with all files in its folder. If it is at the root, an edit to `README.md` runs its mutants again. Exclude such files:

```yaml
checks:
  - match: ^go test .* \.$
    packages: [.]
    exclude: ["*.md", docs]
```

If the check needs one of them after all, it fails without a bug, and the mutant is `BROKEN`. A glob that matches no file is an error. A file that is in `files` too is excluded.

> [!WARNING]
> Do not exclude a file that only a bug makes the check read. The check then fails because the file is missing, and the bug counts as `caught`. A file that you forgot in `files` does the same.

## Other languages

A bug can be in any file, and a check is any shell command. Go does not have to be installed. These parts are only automatic for Go:

| | Go | Other languages |
| --- | --- | --- |
| A bug that does not build | Seen in the output of `go` | **Write a `Build` trailer** |
| The files that a check reads | Found from `packages` | Write them in `files` |
| The tests that caught a bug | Named in the result | Not named |
| Dependencies that git ignores | Not in the repository | Write them in `copy` |

> [!WARNING]
> Without `Build`, a syntax error counts as `caught`. The check fails, but it never judged the bug.

[`examples`](examples) has a small project to copy from for each of these: [JavaScript](examples/javascript), [TypeScript](examples/typescript), [PHP](examples/php), [Go](examples/go), [Rust](examples/rust), [Java](examples/java), [Kotlin](examples/kotlin), [Swift](examples/swift), and [C#](examples/csharp).

A mutant for JavaScript looks like this:

```diff
the total ignores the tax

Check: node --test test/total.test.js
Build: node --check src/total.js

diff --git a/src/total.js b/src/total.js
```

The settings give each copy `node_modules`, and say what such a check reads:

```yaml
copy: [node_modules]
checks:
  - match: node --test test/(\S+)\.test\.js$   # $1 is total
    files: [src, test/$1.test.js, package.json, package-lock.json]
```

The cache does not see which `node` or `php` runs. Write its version in `mise.toml` or `.tool-versions`. A change there runs the mutants again.

## Cache

A mutant that passed is not run again while its inputs are the same. Its line then says `cached`.

By default the inputs are all files except the mutants, so any edit runs everything again. To keep more, [say what a check reads](#say-what-a-check-reads).

These are part of the inputs too: the patch and its trailers, `env`, the `copy` files, the Go version and settings, and the platform.

> [!WARNING]
> `mutpatch` cannot see a change in other tools, other environment variables, the network, or absolute paths. Use `--no-cache` after one.

## GitHub Actions

The action runs `mutpatch`, and keeps the results for the next run.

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

It uses the `mutpatch` that is installed. If there is none, it builds its own version, which needs Go 1.21 or later on the runner.

| Input | Meaning |
| --- | --- |
| `args` | Arguments for `mutpatch`, one on each line. Write an option as `--jobs=4` |
| `shard` | The part to run, as `K/N`. The default is all |
| `working-directory` | The root of the repository to check |
| `cache` | `false` keeps no results. The default is `true` |

## How it works

1. Your checkout is copied once, uncommitted changes included. An edit during the run changes nothing.
2. Each distinct check first runs without a bug. A check that fails there would catch everything.
3. Each mutant gets a new copy, which is thrown away after it. Nothing that a check writes reaches another mutant.
4. The bug is committed in that copy. So a check may ask git for changes, such as `git diff --exit-code` after `go generate`.

Only a check that fails by itself catches a bug. These are not `caught`:

| What happened | Outcome |
| --- | --- |
| The check timed out, was killed, or calls a command that is missing | `INCONCLUSIVE` |
| `go test`, `go build`, or `go vet` says that the code does not build | `BROKEN` |

If the bug is meant to do one of these, name what the check prints with `Expect`. A match is `caught`. Only a timeout stays `INCONCLUSIVE`.

### Overlay

With `overlay: true`, a bug in a `.go` file outside `testdata` reaches the go command through its `-overlay` flag. The mutants then share one copy of the repository.

> [!CAUTION]
> Use it only for checks that do not read Go source files from disk. Such a check sees the bug in the compiled code, but not in the file. It can fail for that alone, and the mutant is wrongly `caught`. A test that compares generated code with its generator is one example.

- The line of a mutant ends with `via overlay` when it was caught that way.
- A mutant that is not `caught` through the overlay runs again in its own copy.
- If a check writes to the shared copy, `mutpatch` notices. It then uses a copy for each mutant.

### Go flags

`GOFLAGS` gets two flags for `go test`:

| Flag | Why |
| --- | --- |
| `-vet=off` | A bug that vet reports would not get to the tests |
| `-count=1` | Go could answer from a result without the bug |

> [!WARNING]
> A check that fails at random counts as `caught` when it does so. That result is kept too. Fix such a check first.

> [!NOTE]
> The copies clone file blocks where the file system can, as on APFS, Btrfs, and XFS. Elsewhere a large folder in `copy` is copied in full for each mutant.

> [!IMPORTANT]
> Your checkout is only read. A check still runs with your permissions, so it can write to absolute paths.
