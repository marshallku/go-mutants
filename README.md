# go-mutants

go-mutants is a mutation testing tool for Go. It makes small changes (mutants) to your code, runs your tests
against each one, and lists the mutants that no test noticed. A mutant that survives points to behavior your
tests do not check. Three things set it apart from other Go tools:

- **Statement- and field-level mutants as well as token mutants.** Besides swapping operators, it deletes calls,
  `defer`s and `append`s, drops fields from struct literals, disables `if err != nil` branches, returns zero
  values and detaches contexts. Token swaps miss these gaps.
- **It never writes a mutant to your working tree.** Every mutant is built and tested with `go test -overlay`,
  so the tool itself changes none of your source files and has nothing to restore, also after an interrupt. Your tests still run in
  their package directories, and what a test writes there under a mutant is its own doing (see
  [Limitations](#limitations)).
- **It reports survivors, sorted, instead of a score.** Survivors are grouped by file and function, split into
  real gaps and "output not verified", and the exit code says whether there is a gap.

## Install

```sh
go install github.com/marshallku/go-mutants/cmd/go-mutants@latest
```

Replace `@latest` with a release tag such as `@v0.1.0` to pin a version. Each release on the GitHub releases
page also has prebuilt binaries for Linux and macOS (amd64 and arm64) as `go-mutants_<tag>_<os>_<arch>.tar.gz`,
with a `checksums.txt`.

Or install from a clone:

```sh
git clone https://github.com/marshallku/go-mutants
cd go-mutants && go install ./cmd/go-mutants
```

Building it needs Go 1.27.5 or later, the version in `go.mod`. `diff` mode also needs `git`.

`go-mutants version` prints the installed version: the release tag for a release binary or a `go install ...@tag`,
otherwise a pseudo-version from git, or `devel` when the build has no version information.

## Quick start

Run it from anywhere inside the module you want to test. To mutate only the lines you changed against `HEAD`:

```console
$ go-mutants diff -j 3
Gaps (7):
  stock/stock.go: Store.Take (7)
    stock/stock.go:Store.Take:ERROR_BRANCH_SKIP:1  LIVED
      stock/stock.go:98
      @@ -98 +98 @@
      -	if err != nil {
      +	if err != nil && false {
    stock/stock.go:Store.Take:RETURN_BOOL_FLIP:1  NOT_COVERED
      stock/stock.go:99
      no test of the package executes the mutated code
      @@ -99 +99 @@
      -		return false, err
      +		return true, err
    ...
    stock/stock.go:Store.Take:COND_BOUNDARY:1  LIVED
      stock/stock.go:101
      @@ -101 +101 @@
      -	if item.Quantity < qty {
      +	if item.Quantity <= qty {
    ...
    stock/stock.go:Store.Take:ARITH:1  LIVED
      stock/stock.go:104
      @@ -104 +104 @@
      -	item.Quantity -= qty
      +	item.Quantity += qty

10 mutants: KILLED 3, LIVED 4, NOT_COVERED 3
$ echo $?
1
```

To mutate whole packages, with no git diff involved:

```sh
go-mutants all -j 3 ./...
go-mutants all -j 3 ./money ./cart
```

How to read an entry:

- `stock/stock.go:Store.Take:ARITH:1` is the mutant ID: file, function, kind, and ordinal within that
  function. Use it with `show`, `run` and the config file.
- `LIVED` means every test passed with the mutant in place. `NOT_COVERED` means it was not run because no test
  executes that code. Both count as gaps.
- `stock/stock.go:104` is where the mutant is. A line under it, if there is one, gives the reason for the
  status, or the `why:` of a [patch mutant](#mutants-proposed-by-an-llm).
- The hunk is the change itself, with no context lines. Sometimes there is an extra hunk, such as `"log"`
  becoming `_ "log"`. That is a repair that keeps the mutant compiling after a deletion (see
  [What it does not generate](#what-it-does-not-generate)).

The example above is a new `Take` method whose only test checks that `Take("nut", 2)` returns `true, nil`. The
survivors say that no test checks the quantity left, the boundary, the "not enough" branch, or the unknown-SKU
error.

## Fixing a survivor

Print a single mutant:

```console
$ go-mutants show --id stock/stock.go:Store.Take:ARITH:1
--- a/stock/stock.go
+++ b/stock/stock.go
@@ -104 +104 @@
-	item.Quantity -= qty
+	item.Quantity += qty
```

Make the test check what the mutant breaks:

```go
	if item, _ := s.find("nut"); item.Quantity != 3 {
		t.Errorf("quantity = %d, want 3", item.Quantity)
	}
```

Run only that mutant again:

```console
$ go-mutants run -j 3 --id stock/stock.go:Store.Take:ARITH:1
1 mutants: KILLED 1
$ echo $?
0
```

`--id` can be given more than once. `run` then runs one baseline for all the IDs and prints one report. An ID
that names no mutant stops the command with exit code 2 before any test runs:

```console
$ go-mutants run -j 3 --id stock/stock.go:Store.Take:ARITH:1 --id stock/stock.go:Store.Take:ARITH:7
go-mutants: no mutant stock/stock.go:Store.Take:ARITH:7: stock/stock.go generates no such ID
$ echo $?
2
```

`run` and `show` keep no state file. They regenerate the mutants of the IDs' files and look the IDs up, so
they work in a fresh shell, on another machine, or in CI. Add `--json` to see which test caught a mutant:

```json
{"id":"stock/stock.go:Store.Take:ARITH:1","status":"KILLED","kind":"ARITH","file":"stock/stock.go","line":104,"diff":"@@ -104 +104 @@\n-\titem.Quantity -= qty\n+\titem.Quantity += qty\n","tests":["./stock"],"hint":null,"elapsedMs":106,"killedBy":["TestTake"]}
```

To see which mutants would run without running any tests, use `--list`. Listed mutants have the status
`PENDING`. The exit code is 0, or 2 if the `--patch` file has a rejected line.

```console
$ go-mutants diff --list --mutators ast
Pending (5):
  stock/stock.go: Store.Take (5)
    stock/stock.go:Store.Take:ERROR_BRANCH_SKIP:1  PENDING
      stock/stock.go:98
      @@ -98 +98 @@
      -	if err != nil {
      +	if err != nil && false {
    ...

5 mutants: PENDING 5
```

## Working through a large package

`--filter <regexp>` keeps only the mutants whose ID matches. It is an unanchored Go regexp, and the IDs stay
the same as without it. These examples use a module with the packages `money`, `cart`, `checkout` and
`receipt`, where `cart` calls `money.Clamp` and `money.Percent`.

See the size first. `--list` groups the mutants by file and function:

```console
$ go-mutants all --list | grep '^  [^ ]'
  cart/cart.go: Cart.Add (3)
  cart/cart.go: Cart.Total (2)
  checkout/checkout.go: Charge (3)
  money/money.go: Clamp (7)
  money/money.go: Percent (3)
  money/money.go: IsDebt (3)
  receipt/receipt.go: Format (3)
```

Take one function or file at a time:

```console
$ go-mutants all -j 3 --filter 'Percent|IsDebt' ./money
Gaps (4):
  money/money.go: Percent (1)
    money/money.go:Percent:ARITH:1  LIVED
    ...
  money/money.go: IsDebt (3)
    money/money.go:IsDebt:COND_BOUNDARY:1  NOT_COVERED
    ...

6 mutants: KILLED 2, LIVED 1, NOT_COVERED 3
```

After adding a test for `IsDebt`, re-check its survivors together:

```console
$ go-mutants run -j 3 --id money/money.go:IsDebt:COND_BOUNDARY:1 \
    --id money/money.go:IsDebt:COND_NEGATE:1 --id money/money.go:IsDebt:RETURN_ZERO:1
3 mutants: KILLED 3
```

`money` has no test for `Clamp`, so all 7 of its mutants are `NOT_COVERED`. `Clamp` is tested through `cart`.
`--dependents` runs those tests too:

```console
$ go-mutants all -j 3 --dependents --filter 'money\.go:Clamp:' ./money
Gaps (2):
  money/money.go: Clamp (2)
    money/money.go:Clamp:COND_BOUNDARY:1  LIVED
      money/money.go:5
      @@ -5 +5 @@
      -	if n < lo {
      +	if n <= lo {
    ...

7 mutants: KILLED 5, LIVED 2
```

The two survivors return the same value either way (`n == lo` returns `lo`), so they belong in `[[skip]]` (see
[Configuration](#configuration)).

When the filter matches nothing, go-mutants says so and the exit code is 0:

```console
$ go-mutants all -j 3 --filter Refund
go-mutants: no mutant ID matches --filter "Refund"
go-mutants: nothing to mutate
```

An invalid regexp is a usage error (exit code 2).

## What it mutates

| `--mutators` name | Kind | Group | Change | Catches tests that |
|---|---|---|---|---|
| `error-branch` | `ERROR_BRANCH_SKIP` | ast | `if err != nil {` becomes `if err != nil && false {` when `err` has type `error` | never take the error path |
| `call-drop` | `CALL_DROP` | ast | deletes a call statement whose result is unused (never `panic` or a `sync` method) | miss a lost side effect: a write, an invalidation, a flag |
| `field-drop` | `FIELD_DROP` | ast | removes one keyed element of a struct or map literal | miss a field or option that is not passed on |
| `return-flip` | `RETURN_BOOL_FLIP` | ast | `return true` and `return false` swap | check only one outcome of a predicate |
| `return-zero` | `RETURN_ZERO` | ast | a returned value becomes the zero value of its type (`0`, `""`, `false`, `nil`, `T{}`) | never check the result |
| `append-skip` | `APPEND_SKIP` | ast | deletes `s = append(s, ...)` | miss an item missing from a list |
| `ctx-detach` | `CTX_DETACH` | ast | a `context.Context` argument becomes `context.Background()` | miss a cancellation or deadline that is not passed on |
| `defer-drop` | `DEFER_DROP` | ast | deletes a `defer` statement | miss a missing `Close`, `Unlock` or restore |
| `loop-break` | `LOOP_BREAK` | ast | adds `; break` after the last statement of a `for` or `range` body | look only at the first element |
| `cond-boundary` | `COND_BOUNDARY` | token | `<` and `<=` swap, `>` and `>=` swap | never test the boundary value |
| `cond-negate` | `COND_NEGATE` | token | `==`/`!=`, `<`/`>=`, `>`/`<=` swap | test a condition one way only |
| `arith` | `ARITH` | token | `+`/`-` and `*`/`/` swap, `%` becomes `*`, and the same for `+=` and similar (not string `+`) | miss a wrong calculation |
| `logical` | `LOGICAL` | token | `&&` and `\|\|` swap | test only cases where both operands agree |
| `incdec` | `INCDEC` | token | `++` and `--` swap | miss a counter going the wrong way |
| `negation` | `NEGATION` | token | `-x` becomes `x` | miss a sign error |
| `bitwise` | `BITWISE` | token | `&`/`\|` and `<<`/`>>` swap, `^` and `&^` become `&`, and the same for `&=` and similar | miss a wrong mask or shift |
| `loop-ctrl` | `LOOP_CTRL` | token | unlabeled `break` and `continue` swap (a `break` only when it leaves a loop) | miss a loop that stops early or runs too long |
| `assign-op` | `ASSIGN_OP` | token | `x op= y` becomes `x = y` | miss an accumulation that overwrites |

`--mutators` takes a comma-separated list of names and the groups `all` (the default), `ast`, `token` and
`none`, for example `--mutators ast,cond-boundary`. `none` together with `--patch` runs only patch mutants.

go-mutants never mutates `_test.go` files, generated files (`// Code generated ... DO NOT EDIT.`), files that
import `"C"`, or files that the current build constraints exclude.

### What it does not generate

Some mutants are known to behave exactly like the original code, so no test could catch them. go-mutants does
not generate these. They still use up an ordinal, so the IDs of the other mutants stay the same:

- token mutants inside the capacity argument of `make(T, len, cap)`;
- `ERROR_BRANCH_SKIP` on an error from writing to `os.Stdout` or `os.Stderr` (`fmt.Print*`,
  `fmt.Fprint*(os.Stdout, ...)`, `os.Stdout.Write*`), set in the `if` statement's init or in the statement
  just before it;
- `FIELD_DROP` of a struct field set to `nil` or to a constant equal to its zero value (`Burst: unlimited`
  where `unlimited = 0`);
- `DEFER_DROP` of `defer cancel()` for a `context.CancelFunc`, unless the function starts a goroutine;
- `COND_BOUNDARY` on a clamp such as `if total > limit { total = limit }`;
- `RETURN_ZERO` of a value that is already the zero literal, and of `true`/`false` (`return-flip` covers those);
- `LOOP_BREAK` when the body already ends in `return`, `break`, `continue`, `goto` or `panic`;
- `CTX_DETACH` of an argument that is already `context.Background()` or `context.TODO()`.

Every mutant also goes through an in-process type check before any test runs. When a deletion leaves an import
or a local variable unused, the check repairs it: the import becomes `_ "pkg"`, or `_ = v` is added. The repair
shows up in the diff. Mutants that still do not compile are dropped, and the summary line counts them
("Pre-filter discarded N candidates.").

### The output hint

A mutant that only removes a print or log call, or only changes the condition of an `if` whose body only
prints or logs, gets the hint `output`. Calls that count as output are `fmt.Print*`, `fmt.Fprint*` to
`os.Stdout`/`os.Stderr`, the `log` and `log/slog` packages, and functions named like `print`, `Logf` or
`printReport`. When such a mutant is `LIVED` or `NOT_COVERED`, it is listed under "Output not verified" instead
of "Gaps" and does not affect the exit code. The HTML report does the same. You can change this with the
`output` config key.

```text
Output not verified (3):
  quota.go: Remaining (3)
    quota.go:Remaining:COND_BOUNDARY:1  LIVED
      quota.go:37
      @@ -37 +37 @@
      -	if left <= 0 {
      +	if left < 0 {
    ...
```

## Results

| Status | Meaning | Counts as |
|---|---|---|
| `KILLED` | a test failed (a failure that may come from local ports running out is run again; see Re-runs) | caught |
| `LIVED` | every test passed | gap, except with the `output` hint (see `output` in the config) |
| `NOT_COVERED` | not run: the package has no tests, or no baseline test executes the changed code | gap, except with the `output` hint |
| `TIMED_OUT` | the test binary started and ran past its timeout, also when run again alone at the end (unless `--no-recheck`) | caught |
| `NOT_VIABLE` | the build failed although the type check accepted the mutant | ignored |
| `ERROR` | the mutant could not be judged; the reason is on the line under the mutant | unmeasurable |
| `SKIPPED` | suppressed by `[[skip]]` in the config; not run | ignored |
| `PENDING` | listed with `--list`; not run | ignored |

| Exit code | Meaning |
|---|---|
| `0` | no gaps |
| `1` | at least one gap |
| `2` | could not measure: a usage or config error, an unknown `--id`, a failing baseline, an `ERROR` result, a rejected `--patch` line, an interrupt, no Go module, or `diff` outside a git repository |

Before running any mutant, go-mutants runs the tests of the affected packages once without mutants. If that
baseline fails, it stops with exit code 2 and prints the failing output. Nothing is mutated in that case.

The text report always has the same order: gaps, then survivors that only affect output, then errors, then
pending mutants. Within each section, mutants are grouped by file and function. After the sections come the
count per status and, when the pre-filter dropped any, "Pre-filter discarded N candidates." Killed, timed-out,
non-viable and skipped mutants are only counted.

### JSON lines

With `--json`, stdout has one object per mutant, sorted by file, line and ID. Info lines and warnings go to
stderr.

```json
{"id":"cmd/stockctl/main.go:main:CALL_DROP:2","status":"NOT_COVERED","kind":"CALL_DROP","file":"cmd/stockctl/main.go","line":13,"diff":"@@ -5 +5 @@\n-\t\"fmt\"\n+\t_ \"fmt\"\n@@ -13 +12,0 @@\n-\tfmt.Println(store.InStock(\"bolt\"))\n","tests":[],"hint":"output","elapsedMs":0,"detail":"the package has no test files"}
```

| Field | Content |
|---|---|
| `id`, `kind`, `file`, `line` | the mutant; `file` is relative to the module root |
| `status` | one of the statuses above |
| `diff` | unified diff hunks without context, repairs included |
| `tests` | the package patterns whose tests ran against the mutant; `[]` when nothing ran |
| `hint` | `null` or `"output"` |
| `elapsedMs` | time spent on the mutant, build included |
| `killedBy` | `KILLED` only: the failing test and its parent tests, prefixed with the package when several packages ran. Tests run with `-failfast`, so this is the first failure of each package that ran |
| `failure` | `KILLED` only: the last 2 KiB at most of what the first failing test printed, its own subtest's output for a subtest. When the test binary died without failing a test (a panic outside a test, `os.Exit`), the end of the package's output instead. With several packages, the first package in `tests` that failed. Read it to check that the test failed because of the mutant, not because of its environment |
| `detail` | the reason for `NOT_COVERED`, `ERROR` or a kill by the memory limit; for a `KILLED` mutant whose tests failed with the address error in all 3 runs, that it did (see Re-runs); the `why` of a `SKIPPED` mutant |
| `why` | patch mutants only |

### Report files

`diff` and `all` can also write report files, alongside the text or JSON on stdout:

- `--report-html <path>`: one self-contained HTML page with no external assets. It shows each file's
  source, its mutants by status, and their diffs. It groups gaps and "Output not verified" the same way as
  the text report, `output = "gap"` included. A `KILLED` mutant shows the `failure` output of the JSON lines.
- `--report-json <path>`: the [mutation-testing-report-schema](https://github.com/stryker-mutator/mutation-testing-elements)
  format (`schemaVersion` 2) that Stryker's JSON reporter writes. It can be opened with tools that read that
  schema. Statuses map to `Killed`, `Survived`, `NoCoverage`, `Timeout`, `CompileError`, `RuntimeError`,
  `Ignored` and `Pending`. `statusReason` holds the `detail` of the JSON lines and, for `Killed`, the
  `failure` output after it. The schema requires a `thresholds` field, so the file contains fixed thresholds,
  but go-mutants computes no score.

While mutants run, a terminal shows a `[done/total]` line. When stderr is not a terminal (CI, a redirect), a
plain line is printed at most every 30 seconds instead:

```text
go-mutants: 18/27 mutants done, 31s elapsed
```

`--no-progress` turns both off.

## Scope and execution

**Which lines.** `diff` mutates the lines that `git diff <base>` adds or modifies. By default it compares the
working tree against `HEAD`; use `--base origin/main` to compare against another ref. `--staged` compares the
index against `HEAD` instead. Lines that were only deleted are not mutated. A mutant counts as being on its
first changed line (for `LOOP_BREAK`, the line of the loop's `{`). `all` mutates every line of the packages
that match the patterns (default `./...`). In `diff` mode, go-mutants only loads the packages that contain a
changed file, so unrelated packages that do not compile do not matter. Outside a git repository, `diff` stops
with exit code 2 and points to `all`.

**Untracked files** do not show up in `git diff`, so `diff` ignores them. Run `git add -N <file>` (intent to
add) to include a new file.

**Staged mode.** Tests always run from the working tree. go-mutants warns about a test file of an affected
package that has unstaged changes. It skips a staged file that also has unstaged changes, because its line
numbers no longer match:

```text
go-mutants: warning: skipping stock/stock.go: its unstaged changes shift the staged line numbers
go-mutants: warning: stock/stock_test.go is not staged as it is in the working tree, and the tests run from the working tree
```

If every target file is skipped, the run stops with exit code 2.

**Which tests.** A mutant is tested with the tests of its own package. `--dependents` also runs the tests of
every package in the module that imports the mutated package, directly or indirectly, including packages that
import it only from test files. All of these run in one `go test` call. For example, this `ARITH` mutant of
`money.Percent` survives the tests of `./money`. With `--dependents`, the tests of three other packages catch
it:

```json
{"id":"money/money.go:Percent:ARITH:1","status":"KILLED","kind":"ARITH","file":"money/money.go","line":16,"diff":"@@ -16 +16 @@\n-\treturn cents * pct / 100\n+\treturn cents / pct / 100\n","tests":["./money","./cart","./checkout","./receipt"],"hint":null,"elapsedMs":137,"killedBy":["./cart:TestAdd","./checkout:TestChargeCountsAtLeastOne","./receipt:TestFormatDiscount"],"failure":"=== RUN   TestAdd\n    cart_test.go:10: Total(10) = 2498, want 2250\n--- FAIL: TestAdd (0.00s)\n"}
```

**Coverage.** The baseline also writes a cover profile. A mutant is reported as `NOT_COVERED` without running
it when no baseline test executed the statement where its change starts to run: for a change inside a
multi-line statement, the start of that statement; for an insertion, the code just before it. Mutants in a
function that contains `goto` always run. `--no-coverage` runs every mutant anyway. Patch mutants always run.

**Timeouts.** By default, each test binary gets 3 times its package's baseline time plus 5 seconds. With
`--dependents`, the slowest package in the set is used. `--timeout 30s` sets the timeout yourself. A separate
deadline also covers the build.

**Memory.** On Linux, each mutant's test binary runs with its address space limited to `--memory-limit`
(default `4GiB`; `0` turns the limit off). Sizes are whole numbers with an optional unit: `B`, `KB`, `MB`,
`GB`, `TB`, `KiB`, `MiB`, `GiB`, `TiB`. A mutant that runs out of memory is `KILLED`, and `detail` says so. A
limit too low for the test binary to start makes the mutant an `ERROR` ("the test binary died before any test
started"). The baseline runs without the limit. On other platforms, the flag is accepted and ignored.

**Parallelism.** `-j` sets how many mutants are tested at once. The default is half the CPUs. Each mutant is
its own `go test` process, which already compiles in parallel.

**Re-runs.** Two verdicts can come from the machine rather than the mutant, so they are checked again:

- A `TIMED_OUT` mutant runs once more after every mutant has a verdict, one at a time with nothing else
  running, and the second verdict replaces the first. `--no-recheck` keeps the first.
- A `KILLED` verdict is suspect when the output of a failed package contains `cannot assign requested address`
  (Linux) or `can't assign requested address` (macOS), or when a probe connection on 127.0.0.1 finds no free
  local port right after the run. Tests that open many connections can use up the local ports, which a closed
  connection holds for 30 s on macOS and 60 s on Linux, and then unrelated tests fail. After a suspect
  verdict no new mutant run starts for 75 s. The suspect mutant runs again, up to 3 runs in all, with no
  other mutant running: its second run starts at least 75 s after the last parallel run ended, its third at
  least 75 s after its second. Second runs of several suspect mutants can follow each other without a wait,
  so that many suspects do not cost 75 s each. The first verdict that is not suspect counts. Still suspect after 3 runs, it is `ERROR` when the probe finds no free port, and `KILLED` with a
  `detail` that says so otherwise. Every run also waits until the probe finds a free port, and the mutant is
  an `ERROR` ("no free local port for 1m15s") when none frees up within 75 s. `elapsedMs` runs from the start
  of the first run to the end of the last, the waits between them included.

**Temporary files.** Every `go test` gets `TMPDIR`, `TMP`, `TEMP` and `GOTMPDIR` inside the run's own
temporary directory, which is removed at the end. Files that tests create there, also those of a test stopped
by a timeout, do not stay behind.

**Home directory.** Every `go test` gets an empty home directory of its own, next to its temporary
directory and removed with it: `HOME` and the XDG base directories (`XDG_CONFIG_HOME`, `XDG_CACHE_HOME`,
`XDG_DATA_HOME`, `XDG_STATE_HOME`) point into it, and on Windows `USERPROFILE`, `APPDATA` and
`LOCALAPPDATA`. A mutant that turns a path into one below the home directory (`os.UserHomeDir`,
`os.UserConfigDir`, `~/...` built from `$HOME`) then writes into that throwaway directory, not into yours. The
baseline runs the same way. The go command inside the tests keeps your settings: go-mutants reads `GOCACHE`,
`GOMODCACHE`, `GOPATH` and `GOENV` once with your environment and passes them on, so what you set with
`go env -w` (`GOFLAGS`, `GOPROXY`, `GOPRIVATE`, ...) still applies and nothing is built or downloaded again.
Package loading runs with your environment unchanged.

If your tests need your real home, for example for credentials in `~/.netrc`, pass `--keep-home` or set
`keep_home = true`. When the baseline fails, the error ends with that hint.

This isolates the paths that programs find through these variables. It is not a sandbox: `os/user.Current()`
reads the home directory from the user database, an absolute path stays writable, and all tests of one `go
test` call share the same home.

**Build cache.** Every mutant's build lands in the Go build cache, and a build per mutant adds up: 600 to
1,000 mutants of a large project added 8 to 21 GB. `--cache-limit <size>` gives every `go test` of the run,
the baseline included, a private build cache in `go-mutants/` below your user cache directory (`~/.cache` on
Linux, `~/Library/Caches` on macOS), which is removed when the run ends, also after an interrupt or an error.
The default is `10GiB` for `all` and `0` for `diff` and `run`; `0` uses your own build cache as `go test` does.
Package loading always uses your own cache.

After the baseline, go-mutants records the files in the private cache: the standard library and dependencies,
which every mutant build reuses. About once a minute it measures the cache; when it is over the limit, it waits
until none of its `go test` processes is running and removes every file that was not there after the baseline.
This is best effort: the cache can grow past the limit between two checks, and when the baseline alone leaves
more than the limit, a warning names both sizes and the cache is trimmed back to what the baseline left.

The first build into the empty private cache compiles the standard library and the dependencies, which takes
seconds to minutes once per run. For a few mutants, `--cache-limit 0` is faster.

A run killed without a chance to clean up (`kill -9`, a crash) leaves its cache behind; the next run with a
cache limit removes it. On Linux, macOS and the BSDs every run holds a lock on its cache, so a cache that
another live run uses is never removed. There, the file `go-mutants/lock` below your user cache directory,
the lock that guards the caches, stays between runs. Elsewhere, leftover caches stay until you remove them.

**Interrupts.** On Ctrl-C or SIGTERM, go-mutants stops the running `go test` processes and still writes the
results so far, on stdout and to the report files. Mutants without a verdict are listed as `PENDING`; a
`TIMED_OUT` mutant whose recheck had not finished keeps `TIMED_OUT`. stderr
says how many, and the exit code is 2:

```text
go-mutants: interrupted with 11 of 27 mutants not judged
```

## Configuration

`.go-mutants.toml` in the module root. Every key is optional, and flags given on the command line override
config values.

```toml
output = "hint"          # hint | gap | skip: how to treat survivors that only affect output
mutators = "all"         # default for --mutators
exclude = ["cmd/**"]     # module-relative globs never mutated; ** matches any number of directories
jobs = 3                 # default for -j
timeout = "20s"          # default for --timeout; must be a duration string
memory_limit = "4GiB"    # default for --memory-limit; a string with a unit, or a whole number of bytes
dependents = false       # default for --dependents
keep_home = false        # default for --keep-home
cache_limit = "10GiB"    # default for --cache-limit; without it, 10GiB for all and 0 for diff and run

[[skip]]
id = "stock/stock.go:Store.Restock:CALL_DROP:2"
why = "the log line is for operators; no test reads the log"
```

`output = "hint"` lists output-only survivors separately and keeps them out of the exit code.
`output = "gap"` counts them as gaps. `output = "skip"` does not generate them at all.

A `[[skip]]` suppresses one mutant by ID, and `why` is required. A suppressed mutant is not run and counts as
`SKIPPED`. Use this for survivors that are equivalent but that no rule above detects, such as the guard
`if n < lo { return lo }`, where `n <= lo` returns the same value. This repository's own
[`.go-mutants.toml`](.go-mutants.toml) is a real example: 54 skips, each with its reason. If a skipped ID's
file is mutated in a run and no longer produces that ID, you get a warning:

```text
go-mutants: warning: .go-mutants.toml skips stock/stock.go:Store.Restock:CALL_DROP:9, which is no longer generated
```

An unknown key, a bad value, a malformed glob, an unknown mutator name, or a skip without `id` or `why` stops
the run with exit code 2. An ID passed explicitly to `run` or `show` still works when `[[skip]]`, `exclude` or
`output = "skip"` would hide it.

## Mutants proposed by an LLM

Rules cannot catch every kind of mistake. `--patch <file>` reads extra mutants from a JSON lines file. Each line
holds exactly three keys: `file` (relative to the module root), `diff` (a unified diff of that one file;
`---`/`+++` headers are optional) and `why`. These mutants go through the same type check, runner and report as
the built-in ones.

```json
{"file":"stock/stock.go","diff":"@@ -38 +38 @@\n-\tentry := fmt.Sprintf(\"restock %s +%d\", sku, qty)\n+\tentry := fmt.Sprintf(\"restock %s\", sku)\n","why":"no test reads the history entry, so a wrong entry text goes unnoticed"}
```

A line is rejected when it:

- is not a JSON object with exactly `file`, `diff` and `why`, or one of them is empty;
- names a file outside the module (after resolving symlinks), a test file, an excluded file, generated code,
  or any file that is not a mutation target of the loaded packages;
- has a malformed diff, headers that name another file or several files, hunks that do not apply exactly at
  their line numbers, or no change at all;
- in `diff` mode, changes a line outside the diff. Every line it removes must be a target line. A pure
  insertion needs a target line right before or right after it;
- repeats an earlier line.

Each rejected line is reported on stderr. The other lines still run, and the exit code is 2:

```console
$ go-mutants all -j 3 --patch ../llm.jsonl --mutators none ./stock
go-mutants: ../llm.jsonl:3: patch rejected: file stock/stock_test.go is a test file
go-mutants: ../llm.jsonl:4: patch rejected: diff does not apply: line 38 is "\tentry := fmt.Sprintf(\"restock %s +%d\", sku, qty)\n", the diff expects "\tentry := 1\n"
go-mutants: ../llm.jsonl:5: patch rejected: why is missing
Gaps (1):
  stock/stock.go: Store.Restock (1)
    stock/stock.go:Store.Restock:PATCH:d8b5f2ac  LIVED
      stock/stock.go:38
      why: no test reads the history entry, so a wrong entry text goes unnoticed
      @@ -38 +38 @@
      -	entry := fmt.Sprintf("restock %s +%d", sku, qty)
      +	entry := fmt.Sprintf("restock %s", sku)

2 mutants: KILLED 1, LIVED 1
$ echo $?
2
```

A patch mutant's ID ends in `PATCH:` followed by the first 8 hex digits of the diff's SHA-256, so the same diff
always gets the same ID. `run` and `show` need the same `--patch` file to find it. The workflow:

1. `go-mutants diff --json > mutants.jsonl`, then give the LLM that file and the changed code.
2. Ask it for mutants that the rules did not produce, written as `llm.jsonl` in the format above.
3. `go-mutants diff --patch llm.jsonl --mutators none`
4. Fix the tests, then re-check the survivors with `go-mutants run --id <id> --id <id> ... --patch llm.jsonl`.

## CI

An example GitHub Actions job for pull requests. It was not run in CI.

```yaml
name: mutants
on: pull_request

jobs:
  mutants:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0 # diff --base needs the base branch
      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
      - run: go install github.com/marshallku/go-mutants/cmd/go-mutants@latest
      - run: go-mutants diff --base origin/main --report-html mutants.html
      - if: always()
        uses: actions/upload-artifact@v4
        with:
          name: mutants
          path: mutants.html
```

The job fails when a gap survives (exit 1) or when nothing could be measured (exit 2). The report files are
written whenever the mutants ran, gaps or not, and after an interrupt. The log gets a progress line at most every
30 seconds.

## Limitations

- **Flaky tests.** Each mutant runs once. If a test depends on timing or map iteration order, the same mutant
  can be `KILLED` in one run and `LIVED` in the next.
- **Machine load.** Verdicts of timing-sensitive tests depend on load: on a busy machine a survivor can run past
  its timeout. The recheck at the end runs it again alone, which settles most of these; a mutant that times out
  twice stays `TIMED_OUT`. Raise `--timeout` or lower `-j` if many do. A test that fails, rather than times
  out, under load is not run again.
- **Running out of local ports.** A failure is only recognized as caused by exhausted local ports when the
  test output contains the address error text, or when the probe finds no free port right after the run.
  Missed: a test that wraps the error away when the ports free up again before the probe looks. Not detected
  at all: failures from a full disk or too many open files. The probe opens one connection on 127.0.0.1; it
  does not check the addresses your tests connect to. On macOS a connect to port 0 prints the same address
  error, so a mutant that makes a test do that is run 3 times and then reported `KILLED` with a `detail`.
- **Deadlocks cost a full timeout.** Removing `defer mu.Unlock()` usually ends as `TIMED_OUT` after the whole
  timeout. When your tests are fast, set a shorter `--timeout`.
- **Speed.** Each mutant runs its own `go test`, which compiles that package's test binary again and runs all
  of its tests. A slow test suite is paid once per mutant. On a 27-mutant fixture package with `-j 3`, a full
  run took 6 s; with one 3-second test added it took 28 s, and 70 s with `-j 1`. Use `diff` and `--filter` in
  everyday work and save `all` for scheduled runs.
- **Child processes.** Code that only runs in a re-executed child process (a test that runs its own binary
  again) does not show up in the cover profile, so its mutants are `NOT_COVERED`. Use `--no-coverage`.
- **Process groups.** A tested program that starts its own process group can outlive a stopped run.
- **The empty home is not a sandbox.** It only redirects what programs find through `HOME`, the XDG variables
  and their Windows counterparts. `os/user.Current()` still returns your real home directory, absolute paths
  stay writable, and the tests of one `go test` call share one home.
- **Tests can still change the working tree.** Tests run in their package directory, so a mutant can make a
  test create, change or delete files there. In a git work tree go-mutants compares `git status` of the module
  before and after the run and lists every changed entry on stderr; it does not undo them, and the exit code
  stays the same:

  ```text
  go-mutants: warning: the working tree changed during the run (a mutant can make a test write to its package directory):
    ?? stock/out.txt
  ```

  A second edit to a file that was already modified before the run, and changes to ignored files, are not seen;
  edits you make yourself while it runs are reported too.
- **The cache limit is best effort.** The cache is checked about once a minute, so it can grow past the limit
  in between, and what the baseline leaves in it is never removed, even when that alone is over the limit.
- **IDs are positional.** An ID gives a position (the ordinal within the function), not the content of the
  mutant. If you edit a function, an ID can point to a different mutant, so check your `[[skip]]` entries
  afterward. The stale-skip warning only catches IDs that disappear.
- **Untracked files** are not in `diff` mode until you `git add` them (or `git add -N`).
- **Build constraints.** Only files that build for the current OS, architecture and tags are mutated. To include
  tagged files and tests, set the tags, e.g. `GOFLAGS=-tags=integration go-mutants all`.
- **The overlay only applies to compilation.** A test that reads `.go` source files at run time sees the
  original files.
- **The memory limit works on Linux only.**
- **There is no mutation score**, by design. The exit code and the list of gaps are the result.

## Flags

| Flag | Commands | Default | Meaning |
|---|---|---|---|
| `--base <ref>` | `diff` | `HEAD` | diff the working tree against `ref` |
| `--staged` | `diff` | off | diff the index against `HEAD`; cannot be combined with `--base` |
| `--mutators <list>` | `diff`, `all` | `all` | kinds and groups to generate |
| `--filter <regexp>` | `diff`, `all` | | keep only the mutants whose ID matches (unanchored) |
| `--list` | `diff`, `all` | off | list the mutants without running tests |
| `--report-html <path>` | `diff`, `all` | | also write the HTML report |
| `--report-json <path>` | `diff`, `all` | | also write the mutation-testing-report-schema JSON |
| `-j <n>` | `diff`, `all`, `run` | half the CPUs | mutants tested at once |
| `--no-progress` | `diff`, `all`, `run` | off | no progress output on stderr |
| `--timeout <duration>` | `diff`, `all`, `run` | from the baseline | test timeout per mutant |
| `--memory-limit <size>` | `diff`, `all`, `run` | `4GiB` | address space limit of a mutant's test binary, `0` for none (Linux) |
| `--dependents` | `diff`, `all`, `run` | off | also run the tests of packages that import the mutated package |
| `--keep-home` | `diff`, `all`, `run` | off | run the tests with your home directory instead of an empty one |
| `--cache-limit <size>` | `diff`, `all`, `run` | `10GiB` for `all`, `0` otherwise | size of a private build cache for the tests, held near it by best effort; `0` uses your own |
| `--no-coverage` | `diff`, `all`, `run` | off | run mutants that no test executes |
| `--no-recheck` | `diff`, `all`, `run` | off | keep the first verdict of a `TIMED_OUT` mutant instead of running it again alone at the end |
| `--json` | `diff`, `all`, `run` | off | one JSON object per mutant on stdout |
| `--patch <file>` | all four | | also read mutants from a JSON lines file |
| `--id <mutant-id>` | `run`, `show` | required | a mutant to run or show; repeat for several |

Package patterns (`./...`, `./money`) follow the flags in `diff` and `all`. `go-mutants <command> -h` prints the
flags of one command.

## Releasing

Add a `## vX.Y.Z` section to `CHANGELOG.md`, commit it and push `master`. Then `scripts/release.sh 0.2.0` (or
`patch`, `minor`, `major`; `--dry-run` to only check) runs gofmt, vet and the tests and pushes the tag `v0.2.0`.
The Release workflow builds the four Linux and macOS archives with the tag as their version, writes
`checksums.txt`, and publishes them as a GitHub release whose notes are that changelog section.
