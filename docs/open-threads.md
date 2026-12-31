# Open threads

Known bugs and deferred work. Only actionable items; delete one when fixed. The
planned features are in `docs/plan.md`, its open questions there too.

## Blocked on go-mssqldb (v1.12.0 is the latest release)

- Bulk load cannot send a character outside the database code page to a varchar
  column whose code page has it (`makeDecl` writes no COLLATE); needs an
  upstream PR. `dac/stage.go` takes such tables another way meanwhile.
- CLR user-defined type columns other than hierarchyid/geometry/geography panic
  in `ColumnTypeLength` (microsoft/go-mssqldb#364).

## Model

- A numbered procedure (`dbo.P;2`) makes the package refused: `ParentProc` is not
  known to `model.Procedure`. Its text would do; the corpus needs one first.
- `dacpac.xsd` (`docs/format.md` § Published specifications) allows a `Position` in an
  `Element` or an `Entry`, and `Unattached` annotations in `Model`. `model.Read` refuses
  both, so such a package cannot be opened. None seen yet: find what writes them.
- `DynamicObjects` is not known to `model.InlineFunction` and `model.TableFunction`, so a
  project's function with a CTE is probably refused. The corpus needs one first.

## DDL

- A primary key, unique constraint or statistic on a graph pseudocolumn is refused, as
  damage (`model.ErrFormat`) rather than `ddl.ErrUnsupported`: the file has unresolved
  internal names (`docs/format.md` § Details that will bite), which `model.View` does
  not take. They map to `$node_id`, `$edge_id`, `$from_id` and `$to_id`. Seen in
  extracted dacpacs; Export refuses such a unique constraint, a statistic was not tried.

- An extended property on a constraint without a name of its own is refused: the file has
  the source's made-up name, and the new one has to be looked up by table and content.
- A login is refused for Azure SQL Database, which creates one only in `master`: W12 needs
  a second connection for it.

## Import

- A `varchar` with a byte that its code page leaves undefined, such as 0x81 in 1252, stops
  the bulk load of its table: `BulkColumn.Converter` of gosmo refuses U+0081, which SQL
  Server takes. The encoder there should map these as Windows does.

## Publish

- `REVOKE CONNECT` after `CREATE USER` is written also for a project that does not grant
  it. Publish must leave it out with `IgnorePermissions=True`, the default (W32).

- `refactor.xml` has a second operation, `Move Schema` (`NewSchema`,
  `IsNewSchemaExternal`), in `dacpac.xsd`. The corpus has only `Rename Refactor`: add one
  to `dac/testdata/projects/shop` and see what Microsoft's Script makes of it, for W35.
