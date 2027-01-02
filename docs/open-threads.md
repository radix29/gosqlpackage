# Open threads

Known bugs and deferred work. Only actionable items; delete one when fixed. The
planned steps are in `docs/plan.md` § Steps.

## Blocked on go-mssqldb (v1.12.0 is the latest release)

- Bulk load cannot send a character outside the database code page to a varchar
  column whose code page has it (`makeDecl` writes no COLLATE); needs an
  upstream PR. `dac/stage.go` takes such tables another way meanwhile.
- CLR user-defined type columns other than hierarchyid/geometry/geography panic
  in `ColumnTypeLength` (microsoft/go-mssqldb#364).
- It does not read a `vector` as binary, so Export takes it as text (`appendVector` in `dac/export_rows.go`): slow, and a number under 0.001, or any in
  a vector with one of 1E28 or more, can come out as the `float32` next to it. Microsoft's Export is exact.

## Model

- A numbered procedure (`dbo.P;2`) makes the package refused: `ParentProc` is not
  known to `model.Procedure`. Its text would do. `catalog.Read` writes one, as Extract does
  (`dac/internal/catalog/testdata/modules.sql`).
- `dacpac.xsd` (`docs/format.md` § Published specifications) allows a `Position` in an
  `Element` or an `Entry`, and `Unattached` annotations in `Model`. `model.Read` refuses
  both, so such a package cannot be opened. None seen yet: find what writes them.

## DDL

- A primary key, unique constraint or statistic on a graph pseudocolumn is refused, as
  damage (`model.ErrFormat`) rather than `ddl.ErrUnsupported`: the file has unresolved
  internal names (`docs/format.md` § Details that will bite), which `model.View` does
  not take. They map to `$node_id`, `$edge_id`, `$from_id` and `$to_id`. Seen in
  extracted dacpacs; Export refuses both.

- An extended property on a constraint without a name of its own is refused: the file has
  the source's made-up name, and the new one has to be looked up by table and content.

- An XML or a spatial index with an option that `model.XMLIndex` and `model.SpatialIndex` do not
  have is refused, in Microsoft's packages and in what `catalog.Read` gives (names:
  `docs/format.md` § Details that will bite). It needs the corpus, the views and `dac/ddl`.

- Seen in Extract's packages and written by `catalog.Read`, but not known to the views of `dac/model` or to
  `dac/ddl`, so refused: `ExcludedColumns` of a permission (`REVOKE` of a column), `ChangeTrackingRetentionUnit`,
  an extended property of a table type's column
  (`SqlTableTypeColumn`). `dac/internal/catalog/testdata/principals.sql` has all of them; the corpus needs them first.

- An XML schema collection of a project stays different from the database made of it, as `xsd:element name="a"` against the server's `type="xsd:anyType"`, and each Script makes it anew
  (`dac/testdata/projects/broker`). Microsoft's finds them equal. It needs a normal form, such as by the server in `compare.Options.Normalize`.

## Extract

- `catalog.Read` needs SELECT on `sys.sql_expression_dependencies`, which only `db_owner` has by default. Microsoft's Extract does
  with `VIEW DEFINITION`. Without it, Read could take the names from the texts, or say which permission is missing.

- `PERSIST_SAMPLE_PERCENT` is seen from 2019 on. Before, only `sys.dm_db_stats_properties` has it, one statistic at a time.

## Export

- **Large values take more memory than with Microsoft's** (W51, two `varbinary(max)` of 262 MB): 2.1 to 2.7 GB at the peak against 0.8 GB, and 1.5 GB with `GOMEMLIMIT=700MiB`, so it is not only garbage.
  Import has 1.3 to 1.6 GB against 0.9 GB. Without them it is about 140 and 60 MB. Suspected, not profiled: `readPLPType` and `makeRowData` of go-mssqldb, and `Reader.file` of `dac/bcp`, grow a buffer by doubling.
  Take a heap profile first.
- Export is slower from Windows (win11cli) than from Linux: 313 and 317 s against 138 s for 10 GB, with 29 MB/s received against 54. The antivirus was idle and the program used less processor time. Find what it waits for;
  Microsoft's was not run there, so whether ours is still the faster one on Windows is not known.

## Import

- `PreserveIdentityLastValues` does nothing for a memory-optimized table but warn, as `DBCC CHECKIDENT` does not take one. A row that is inserted with the
  last value under `IDENTITY_INSERT` and rolled back moves the identity (seen on 2025): it needs a value for each `NOT NULL` column that the checks take.
- Progress is only in the diagnostic log. Microsoft's prints phases and tables to stdout.
- A `varchar` with a byte that its code page leaves undefined, such as 0x81 in 1252, stops
  the bulk load of its table: `BulkColumn.Converter` of gosmo refuses U+0081, which SQL
  Server takes. The encoder there should map these as Windows does.

## Compare

- A package built from a project differs from the database made of it, as `TestLiveNormalProjects` logs: `StartValue` of a sequence that is its
  `MINVALUE`, which Extract leaves out; the compression of the index of a history table that the server made;
  the two grants to `public` that every database has. Ask sqlpackage which of them it notices, then hide those that are none.
- The boundary values of a partition function have no normal form, as they are not on a table: `'2023-01-01'` of a project against
  `'01/01/2023 00:00:00'` of Extract stays `Uncertain`. No project of the corpus has one.

## Publish

- `TestLivePublishVariable` fails on every version since W45: its package has an empty file of rows for `T`, so the row that the new constraint should refuse is gone before the check. It needs a package without rows.
- **Rows of a package, with a DDL trigger that is on in the target after the changes** (W47, AdventureWorks on 2025 into a new database): the trigger is on again, or just created, when the rows are loaded, and writes the `ALTER INDEX` and
  `ALTER TABLE` of that phase to `dbo.DatabaseLog`. Its rows take the keys of those of the package, and the primary key cannot be rebuilt (1505): the database is left with disabled indexes. In a table without such a key there
  would be extra rows, without an error. Microsoft's Publish succeeds. Keep the triggers off until the rows are in, also those that Publish creates.
- **Rows of a package, for a versioned table that a schema-bound module reads** (W47, WideWorldImporters on 2017 and 2025): "switch off the versioning of `[Application].[Cities]`" is refused (3729), because of
  `DetermineCustomerAccess`. Microsoft's Publish loads it, with the function and its security policy there: trace how. The speed run with these rows waits for it.
- A package of a project with a database file (`SqlFile`, `ALTER DATABASE … ADD FILE`) is refused. Microsoft's takes it, and leaves a file that is there as it is, with two messages that `UnmodifiableObjectWarnings=False` silences.
  See what it does with a new one; then it needs a view in `dac/model` and `dac/ddl`.
- A DML trigger that `ReadModel` left out, as an encrypted one, does not say on which table it is, so that `NewPlan` keeps all tables and views of its schema. `catalog.Refused` could have the table.
- A permission that a user granted for the whole database (`REVOKE VIEW DEFINITION FROM [taker] CASCADE AS [giver]`) can be taken away too late, when `giver` has no access to the database any more (916, 15151): `TestLivePlan/database`
  with the seed 11, on 2025, in step 6 (also before W33). `targetNeeds` has the edge to the `CONNECT` of who granted it: find what it does not see.
- A graph table cannot be made anew, so that a new column before others, or another order, is refused. An edge table could be copied with `$from_id` and `$to_id`; a node table gets other
  ids, so that its edges would have to be written again, which Microsoft's does not do.
- An index or key in a read-only filegroup cannot be dropped (3740, 1924), which `Work.Around` does not know: the plan fails when it runs. `IsReadOnly` of the filegroup tells.
- `TestLivePlan/attributes` failed once on 2025 (2027-01-02, one of eight runs, with all of the plan tests in parallel): after step 5 the three indexes of `dbo.XmlBoth` still differed in `XmlCompressionOptions`.
  The seed is fixed, so find what else changes from run to run: the order of the statements, or what the server does.
- A split partition takes over the compression of the one that it is cut from. When the source has another there, without a difference in the numbers of the partitions, only the next Publish sees it.
- With `ScriptDatabaseCollation=True` the columns that had the old collation by default keep it, and only the next Publish sees that.
- A rule or default that is also bound to a table that only the target has, and keeps, stays among `Plan.Changes` of each Publish, without a statement.

- A function or procedure that is gone, while a view that reads it stays and is read by it, cannot be created again: the server binds the view first (4413). `Work.Around` only sees
  such a circle when it takes the module off itself. The view has to make way (found by `TestLivePlan`, which does not go there).
