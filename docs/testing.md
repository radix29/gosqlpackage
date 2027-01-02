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
- A change to `dac/import.go` or `dac/import_rows.go` runs the `TestLiveImport` tests of `./dac`, on every
  version.
- A change to `dac/extract.go` runs the `TestLiveExtract` tests of `./dac`, on every version: Microsoft's Script compares the
  package with its source, and Publish makes a database of it.
- A change to `dac/verify.go` runs `TestLiveExtractVerify` and the `TestLiveExportCheck` tests of `./dac`, on every version: they compare
  what is refused with what Microsoft's Extract and Export refuse. A new case goes into `toVerify`.
- A change to `dac/export_rows.go` runs the `TestLiveReadRows` tests and `TestLiveUnreadable` of `./dac`, on every version: they compare each
  value with Microsoft's Export.
- A change to `dac/export_parts.go` runs `TestLiveWriteRows` of `./dac`, on every version: it compares the files with Microsoft's Export, and
  has its Import take them.
- At the end of a phase, `go test -tags livedb ./dac -run TestLiveSamples -timeout 40m` on 2017 and 2025: AdventureWorks and WideWorldImporters there and
  back, 4 to 10 minutes each.
- A change to what is done for memory-optimized tables runs the `TestLiveMemory` tests of `./dac`, on every version.
- A change to `dac/export.go` or to `contents` runs the `TestLiveExport`, `TestLiveTableData` and `TestLiveMasked` tests of `./dac`, on every version.
- A change to `dac/compare` needs no server: `go test ./dac/compare` compares with what sqlpackage answered. A new case goes into `cases`, and
  `go test -tags livedb ./dac/compare -run 'TestLiveCases/all/<name>' -update-options` asks it. A new sqlpackage, or a change to the corpus, runs
  `go test -tags livedb ./dac/compare -run 'TestLive(Options|Cases)' -timeout 60m`.
- A change to `dac/compare/normal.go` or `trial.go` runs `go test -tags livedb ./dac/compare -parallel 4 -run TestLiveNormal`, on every version. A new kind of
  expression goes into the lists of `TestLiveNormal`.
- A change to `dac/read.go` or `internal/cli/compare.go` runs `go test -tags livedb ./dac ./internal/cli -p 1 -parallel 4 -run TestLiveCompare`, on every version.
- A change to `dac/plan.go`, or to `drop.go`, `around.go`, `refresh.go`, `migrate.go`, `migrate_order.go`, `broker.go`, `settle.go`, `rebuild.go`, `owner.go`, `alert.go`, `convert.go` or the `alter….go` of `dac/ddl`, runs `go test -tags livedb ./dac -parallel 4 -run 'TestLive(Alter|AlterDatabase|AlterKept|RebuildLarge|Plan|PlanAround|Replace|DropOptions|Guards)$'`,
  all but the last on every version. A new kind of alteration goes into `dac/testdata/alter.sql` as a pair of schemas.
  Add `|Script|ScriptNew|ScriptOwn` to them for `dac/script.go`, `dac/refactor.go` and `rename.go` of `dac/ddl`, on every version: these need `sqlcmd`, and a new kind of rename goes into `rename.sql`.
  What rows can lose goes into `guards.sql` there, and the answer for a pair of types into `dac/ddl/testdata/types.txt`.
  The parts that it goes through are random: try other seeds (`rand.NewPCG`) after a change to the order.
- A change to `dac/run.go` or `dac/sqlcmd.go` runs `go test -tags livedb ./dac -parallel 4 -run 'TestLiveRun(|New|Own|Changed|Fails|Backup)$'`, on every version.
- A change to `dac/replace_rows.go` or `dac/import_rows.go` runs `go test -tags livedb ./dac -parallel 4 -run TestLiveRunRows`, on every version.
- A change to `internal/cli/publish.go` or `script.go` runs `go test -tags livedb ./internal/cli -run TestLivePublish`, on every version.
- A change to `dac/internal/module` runs `go test -tags livedb ./dac/internal/module -run TestLive`
  on every version: it reads every module of the server.
- A change to `dac/internal/catalog` runs `go test -tags livedb ./dac/internal/catalog -parallel 4 -run TestLive`
  on every version: it compares with Microsoft's Extract. What the corpus and `dac/ddl/testdata` lack goes
  into its `testdata/extra.sql`, of modules and dependencies into `modules.sql`, of full-text search with names that change into `fulltext.sql`, of principals, permissions,
  properties, sequences, synonyms and security policies into `principals.sql`, what is refused into `refused.sql`,
  with its message in `refused.txt` (`lost`: a warning). A query there gives each view an alias of its own: `TestLiveColumns` finds
  by it which columns are read. It fails for one that is neither read nor in `passed_over.txt`, as a new version of SQL Server brings.
- A change to `dac/ddl` runs `go test -tags livedb ./dac/ddl -run TestLiveCreate`
  on every version: Microsoft's sqlpackage reads back what was created. What the
  corpus lacks goes into `dac/ddl/testdata/extra.sql`, for options, principals,
  permissions and extended properties into `database.sql` there, for objects that need
  each other into `order.sql`. A statement that the server refuses at first fails the test,
  but for the `blind_` cases, whose packages have no dependencies.

- A change to `dac/drift.go` or `dac/register.go` runs the `TestLiveDrift` tests of `./dac` and `TestLiveRegister` of `./internal/cli`, on every version: each tool reads what the other registered.

## Fuzzing

A change to the container reader runs `FuzzOpen` in `./dac/dacpac`; one to
`dac/model`'s reader or `dac/bcp`, `FuzzRead` there; to `dac/internal/module`, `FuzzParse`
(`go test -run XXX -fuzz FuzzRead -fuzztime 60s -fuzzminimizetime 0 ./dac/bcp`).
A crasher's `testdata/fuzz/` file stays as the regression seed.
