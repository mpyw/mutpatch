# Repository instructions

mutpatch seeds bugs, each a patch file, and requires a check to catch each one. A wrong `caught` is worse than a slow run.

- A slot is used once. Resetting one was tried, and build output of one bug reached the next.
- Bugs go through the `-overlay` of go only where a rule asks for it. As the default it was wrong: a test that compares its source with what is compiled saw half of the bug, and checks shared a copy that they wrote to.
- All that a run knows of the checkout comes from its snapshot. Reading the checkout again would let an edit during the run into the cache.
- `TestEachMutantIsAsAlone` holds each outcome to that of a plain run alone. Extend its steps when a feature adds a way for mutants to meet.
- `refresh` refuses what leaves a doubt. `TestSamePlaceInSmallFiles` tries its rules on all small files, and `TestRounds` tries all of it with the real git. Both hold only for edits that bring in no line like an old one. Two versions of a file cannot tell a copy whose original was deleted from a move, so do not look for a rule that is right without that limit.

Run `./coverage.sh`, which runs the tests and fails on a statement that none covers, and `go run ./cmd/mutpatch` for the mutants of mutpatch itself. When a refactoring moves the lines of a mutant, make its patch again. Keep the README in sync with the behavior. A folder in `examples` runs with the tools of its own `mise.toml`, in CI too, so the commands that its README shows are ones that ran.

This repository runs declscope with `qualify: ondemand` and `exported: true`. Read `.agents/skills/declscope-authoring/SKILL.md` before adding, naming, or moving a declaration. Do not add `//declscope:core` to silence a naming report: put the code in a file named for its concept.
