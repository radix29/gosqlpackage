# Verifying a change

Read when writing or running tests, and before calling anything done.
Commands: `CLAUDE.md` § Build & verify.

- `go test ./...` passing is not "the change works": run the built binary on a
  real package.
- A database change is verified on a real SQL Server, not a mock (details not
  in the repo; ask). Create throwaway databases, exercise the real write, drop
  them — never mutate pre-existing ones.
- Each comparison uses a tool other than the code under test
  (`docs/plan.md` § Verification). Microsoft's sqlpackage is the oracle of tests,
  never a dependency.
- Tests assert an outcome, not "nothing panicked". Mutate the covered code and
  confirm the new test fails.
- Cancel at an actual driver or read boundary and assert the caller's result.
- Match fake catalog state to SDK invariants; impossible fixtures are not bug
  evidence.

## Corpus and live tests

`dac/testdata/README.md`. Live tests need `-tags livedb` and `-livedb '<dsn>'`.

- A change to connections or error codes runs
  `go test -tags livedb ./internal/cli -run TestLive` on every version.
- A field of a `dac/model` view is a name seen in a package: add what writes it
  to `dac/testdata/corpus` first, then run
  `go test -tags livedb ./dac/model -run TestLiveDefaults`.
- A change to `dac/load.go` or `dac/stage.go` runs `go test -tags livedb ./dac -parallel 4 -run TestLive` on
  every version: Microsoft's sqlpackage exports the rows that were loaded.
- A change to `dac/ddl` runs `go test -tags livedb ./dac/ddl -run TestLiveCreate`
  on every version: Microsoft's sqlpackage reads back what was created. What the
  corpus lacks goes into `dac/ddl/testdata/extra.sql`, for options, principals,
  permissions and extended properties into `database.sql` there, for objects that need
  each other into `order.sql`. A statement that the server refuses at first fails the test,
  but for the `blind_` cases, whose packages have no dependencies.

## Fuzzing

A change to the container reader runs `FuzzOpen` in `./dac/dacpac`; one to
`dac/model`'s reader or `dac/bcp`, `FuzzRead` there
(`go test -run XXX -fuzz FuzzRead -fuzztime 60s -fuzzminimizetime 0 ./dac/bcp`).
A crasher's `testdata/fuzz/` file stays as the regression seed.
