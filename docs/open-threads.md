# Open threads

Known bugs and deferred work. Only actionable items; delete one when fixed. The
planned features are in `docs/plan.md`, its open questions there too.

## Blocked on go-mssqldb (v1.12.0 is the latest release)

- Bulk load cannot send a character outside the database code page to a varchar
  column whose code page has it (`makeDecl` writes no COLLATE); needs an
  upstream PR. W11 stages such tables meanwhile.
- CLR user-defined type columns other than hierarchyid/geometry/geography panic
  in `ColumnTypeLength` (microsoft/go-mssqldb#364).

## Model

- A numbered procedure (`dbo.P;2`) makes the package refused: `ParentProc` is not
  known to `model.Procedure`. Its text would do; the corpus needs one first.
