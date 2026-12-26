# Examples

Each folder is a small project with two bugs in `mutants`. Its `mise.toml` pins the language and `mutpatch`, so [mise](https://mise.jdx.dev/) is all you need:

```bash
cd examples/rust
mise install
mise x -- mutpatch
```

```console
baseline  0:02  passes  cargo test --test total
1/2  0:03  caught        mutants/boundary.patch: 100 gets no discount  1.3s
2/2  0:04  caught        mutants/rate.patch: the discount is 20%  1.6s

2 of 2 caught, 0 not as asked
```

| Language | `Check` | `Build` | Before the first run |
| --- | --- | --- | --- |
| [JavaScript](javascript) | `node --test test/total.test.js` | `node --check src/total.js` | |
| [TypeScript](typescript) | `node --test test/total.test.ts` | `npx tsc` | `mise x -- npm ci` |
| [PHP](php) | `php vendor/bin/phpunit tests/PriceTest.php` | `php -l src/Price.php` | `mise x -- composer install` |
| [Go](go) | `go test ./price` | Not needed | |
| [Rust](rust) | `cargo test --test total` | `cargo build` | |
| [Java](java) with Maven | `mvn -q -Dtest=PriceTest test` | `mvn -q compile` | |
| [Kotlin](kotlin) with Gradle | `gradle -q test --tests PriceTest` | `gradle -q classes` | |
| [Swift](swift) | `swift test --filter PriceTests` | `swift build` | |
| [C#](csharp) | `dotnet test --project tests --filter-class PriceTests` | `dotnet build src` | |
| [Lean](lean) | `lake build PriceProof` | `lake build Price` | |

> [!WARNING]
> `Build` is not a formality. In every language here but Go, a syntax error without it counts as `caught`.

## Worth copying

| Point | See |
| --- | --- |
| Dependencies that git ignores go into `copy` | [TypeScript](typescript/.mutpatch.yaml), [PHP](php/.mutpatch.yaml) |
| Build daemons are off. One would outlive the copy that it was started in | [Kotlin](kotlin/gradle.properties), [C#](csharp/.mutpatch.yaml) |
| A proof can be the check, in place of a test | [Lean](lean/PriceProof.lean) |
| `overlay` makes Go mutants faster | [Go](go/.mutpatch.yaml) |
| `files` keeps the results of a test when another test changes | All but Go, which uses `packages` |
