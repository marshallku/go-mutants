# Changelog

All notable changes to go-mutants are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## Unreleased

### Added

- A `KILLED` mutant carries the end of what its failing test printed, up to 2 KiB: `failure` in `--json`,
  the `statusReason` in `--report-json` and a Failure entry in `--report-html`. It shows why the test failed,
  so a test that failed for a reason unrelated to the mutant can be told apart.
- `--no-recheck` keeps the first verdict of a `TIMED_OUT` mutant.

### Changed

- Every `TIMED_OUT` mutant runs once more at the end, alone, and the second verdict counts. On a loaded machine
  a survivor often runs past its timeout once; a later rerun of 62 such mutants gave 13 `LIVED`.

### Fixed

- A test that failed because the local ports ran out no longer kills the mutant. Tests that open many
  connections use up the ports, which a closed connection holds for 30 s on macOS and 60 s on Linux, and
  unrelated tests then fail with `can't assign requested address`; one macOS run reported 471 of 1,587 mutants
  `KILLED` that survive. A `KILLED` verdict with that error in the output, or with no free local port right
  after the run, now runs again with no other mutant running, at least 75 s after the last parallel run
  ended, up to 3 times (each again 75 s after the one before), and ends as `ERROR`
  when the ports are still gone, or `KILLED` with a `detail` that says it failed that way every time. Every
  run also waits for a free local port first.

## v0.1.0 - 2026-12-11

The first release.

### Added

- `go-mutants diff` mutates the lines changed against `HEAD`, another ref (`--base`) or the index (`--staged`);
  `go-mutants all` mutates whole packages. Every mutant is tested with `go test -overlay`, so the working tree is
  never touched.
- `go-mutants run --id` re-runs given mutants and `go-mutants show --id` prints their diff, without a state file.
- `go-mutants version` and `--version` print the version.
- 18 mutators in two groups: `ast` (error-branch, call-drop, field-drop, return-flip, return-zero, append-skip,
  ctx-detach, defer-drop, loop-break) and `token` (cond-boundary, cond-negate, arith, logical, incdec, negation,
  bitwise, loop-ctrl, assign-op), selected with `--mutators`. Known-equivalent mutants are not generated, and an
  in-process type check repairs or drops mutants that would not compile.
- `--patch` reads extra mutants, such as ones proposed by an LLM, from a JSON lines file of `{file, diff, why}`.
- Statuses `KILLED`, `LIVED`, `NOT_COVERED`, `TIMED_OUT`, `NOT_VIABLE`, `ERROR`, `SKIPPED` and `PENDING`, with
  survivors that only affect output listed apart. Exit code 0 means no gaps, 1 at least one gap, 2 nothing
  could be measured.
- A text report grouped by file and function, one JSON object per mutant with `--json`, a self-contained HTML
  report with `--report-html` and a mutation-testing-report-schema file with `--report-json`.
- Mutants that no baseline test executes are `NOT_COVERED` without running (`--no-coverage` runs them).
  `--dependents` also runs the tests of the packages that import the mutated one, `--filter` keeps the mutants
  whose ID matches a regexp, and `--list` lists them without running tests.
- Per-mutant timeouts derived from the baseline (`--timeout` to set one), an address space limit per test binary
  on Linux (`--memory-limit`, default 4GiB), `-j` for parallelism, and progress on stderr (`--no-progress`).
  An interrupt still writes the results so far, with unjudged mutants as `PENDING`.
- `.go-mutants.toml` sets `output`, `mutators`, `exclude`, `jobs`, `timeout`, `memory_limit`, `dependents`
  and `[[skip]]` entries with a required reason.
