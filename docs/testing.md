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
- A closed `sql.Conn` goes back to the pool and stays in its database. A test that only needs a
  database there, for another tool to change, makes it with `create`, not `session` (`dac/live_load_test.go`).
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
- A change to `dac/import.go`, `dac/import_existing.go` or `dac/import_rows.go` runs the `TestLiveImport` tests of `./dac`, on every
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

## Speed of Publish

Measured 2027-01-02 (W47): a release build on Linux against sqlpackage 170.4.83.3, `/usr/bin/time` (seconds, and the largest resident memory), at least three runs of each
with the tools taking turns, the same start for both (a new database, or a restored backup) and only default options. Least and most seconds, then the highest peak in MB.

| Case | 2025: ours | 2025: MS | 2017: ours | 2017: MS |
|---|---|---|---|---|
| AdventureWorks, new database | 2.7–3.0, 27 | 10.1–24.1, 228 | 2.5–2.7, 29 | 12.6–12.9, 225 |
| WideWorldImporters, new database | 8.8–9.0, 28 | 15.4–27.4, 229 | 5.3–5.6, 28 | 9.5–15.0, 226 |
| AdventureWorks, nothing to change | 5.1–5.2, 30 | 21.8–24.4, 238 | 1.9, 32 | 11.0–11.2, 241 |
| AdventureWorks, 8 changes, one a rebuild of 121,317 rows | 6.8–9.1, 30 | 23.8–25.6, 238 | 2.9–3.1, 33 | 12.3–12.7, 238 |
| AdventureWorks with 760,000 rows, new database | 26.9–31.0, 46 (a) | 52.5–53.3, 330 (a) | 20.1–21.8, 45 | 32.1–36.1, 322 |
| The same, over the rows that are there | 41.2–43.7, 41 | 69.2–69.9, 324 | 27.0–28.5, 43 | 42.0–43.1, 333 |

- (a) With the package of 2017 and `AllowIncompatiblePlatform=True`: that of 2025 fails with ours, as do the rows of WideWorldImporters on both (`docs/open-threads.md` § Publish). Microsoft's takes
  the latter in 62 to 65 s with 943 MB on 2025, and 47 to 48 s with 1,079 MB on 2017.
- Checked: Microsoft's DeployReport finds nothing to do after the new WideWorldImporters and after the 8 changes, by either tool, and the tables have as many rows as the source.
- On 2025 a `DELETE` of many rows can wait long for `PAGELATCH_EX`, with either tool: 104 s (ours) and 124 s (MS) were seen over rows, outside of these runs.

## Speed of Import and Export

Measured 2027-01-02 (W51) on 2025, sqlpackage 170.4.83.3, default options, two runs of each, one after another. The database has 10.5 GB: 40 million rows with two indexes, a foreign key and a check, a heap of
5 million, 200,000 rows with a `varbinary(max)` of 12 KB, and two values of 262 MB. Seconds, then the highest peak in MB. All imports are of our package (3.7 GB), also Microsoft's.

| Case | Ours, Linux | Ours, Windows (win11cli) | MS, Linux |
|---|---|---|---|
| Export | 138, 2,635 | 313–317, 2,620 | 170–187, 781 |
| Import | 252–290, 1,318 | 328–365, 1,566 | 433–444, 872 |

- The peaks are those of the two large values (`docs/open-threads.md` § Export); after them Export stays at about 140 MB and Import at 60, however long it runs.
- Checked: after an import from each system the server finds the same row counts, checksums, trust of the constraints and indexes as in the source.
- Ctrl+C on both systems, at 3, 8 and 40 s of Export and at 5, 60 and 200 s and in the index rebuild of Import: exit 130 after 0.02 to 2.8 s, no file left by Export, the database online and the warning that it is incomplete.
  The server can still be rolling back for a moment after an Import that is cancelled in its first large value.

## Fuzzing

A change to the container reader runs `FuzzOpen` in `./dac/dacpac`; one to
`dac/model`'s reader or `dac/bcp`, `FuzzRead` there; to `dac/internal/module`, `FuzzParse`
(`go test -run XXX -fuzz FuzzRead -fuzztime 60s -fuzzminimizetime 0 ./dac/bcp`).
A crasher's `testdata/fuzz/` file stays as the regression seed.
