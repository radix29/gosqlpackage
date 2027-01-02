# Architecture

```text
cmd/gosqlpackage     main: hands the process's streams to internal/cli
internal/cli         the reader of Microsoft's command line (read.go) over its
                     tables of parameters and properties (params.go,
                     properties.go), help, Main (cli.go), connections
                     (connection.go, connstring.go), the codes of errors
                     (failure.go), the diagnostic log and the actions
internal/output      result, error codes, the text and JSON renderers
internal/version     build version
dac/…                the engine, public: see below
```

One command line, one action, one exit code. `cli.Main` reads the line, runs
the action under a context that Ctrl+C cancels, and renders what it answers; an
action never writes to stdout. An action is a row in `actions` (params.go),
whose `run` is nil until it is built.

Extract writes through `fileutil.Stream` of gokit, so that the file is there only when it is whole.

An action that needs a server takes it from `Request.database("Source")` and opens it with
`connection.open`; Import opens `master`. It gives `Request.timeouts` to the engine, which limits
each statement.
It returns errors as they are, and `failure` gives them their code. It logs with `slog`, any
name as an `objectName`, never in the text.

`dac` imports gosmo (also `tsql` and `deporder`) and gokit. `internal` is the
program, which connects with gosmo; nothing in `dac` imports it.

## Data-tier packages (`dac`, `dac/dacpac`, `dac/model`, `dac/bcp`, `dac/ddl`, `dac/compare`)

The container of a DACPAC or BACPAC, read and written without a server or the
driver: `dacpac.Open` lists the parts and the tables' data files, reads
`DacMetadata.xml` and `Origin.xml`, and gives out the model only after its
checksum; `dacpac.NewWriter` writes a package that Microsoft's sqlpackage reads,
taking data files compressed in parallel (`dacpac.Compress`). `dacpac.Limits` and
the checks in `Open` are for packages from untrusted places.

`model.Read` turns `model.xml` into a graph of elements and `Model.Write` writes it
back, byte for byte as Microsoft does, elements of unknown types included.
`model.View[model.Table](e)` gives an element as a struct with its defaults filled
in, and fails on anything it does not know; `Model.Check` lists all of that at
once. `Model.Index` follows references.

```go
r, err := p.OpenModel() // p is a *dacpac.Package
m, err := model.Read(r)
for _, e := range m.Elements {
    if e.Type == "SqlTable" {
        t, err := model.View[model.Table](e)
        // t.Name, t.Schema.Name, t.IsMemoryOptimized, t.Columns …
    }
}
```

`bcp` reads and writes the row files. `Reader` cuts a file into values, checked
against the columns that `Index.DataColumns` gives; `Layout.Decode` and `Encode`
turn a value into a Go one and back without loss, and `Layout.AppendRow` writes
rows as Microsoft's tool does.

```go
columns, err := m.Index().DataColumns(table) // table is a *model.Element
cols := make([]bcp.Column, len(columns))
for i, c := range columns {
    cols[i] = bcp.Column(c)
}
layout, err := bcp.NewLayout(cols)
r := bcp.NewReader(file, layout)
r.OpenFile = func(id string) (io.ReadCloser, error) { // a large varbinary(max)
    if part := data.Blob(id); part != nil { // data is the table's *dacpac.TableData
        return part.Open()
    }
    return nil, nil
}
for {
    row, err := r.Read() // io.EOF after the last row
    v, err := layout.Decode(0, row[0])
}
```

`ddl.New(m, target).Create(e)` gives the batches that create one element on a
version of SQL Server: the options of the database, logins, users, roles, permissions,
extended properties, schemas, types, tables (temporal and graph too), constraints,
indexes, partitioning, filegroups, modules, triggers, sequences, synonyms, XML
schemas, rules, defaults, security policies, full-text search, memory-optimized tables and native modules so far. It refuses with
`ddl.ErrUnsupported` what it cannot write in full, an attribute as much as an
object. `CreateAll` gives the batches of many elements in the order that they need, those
marked `AfterRows` behind the others, and `ddl.Run` runs them. A `Statement` marked
`Secret` holds a password, one marked `Master` runs in `master` (a login of Azure SQL Database).
`Drop` gives those that drop an element. `Work.Around` (`around.go`) tells what goes along, what cannot go, and what has to be dropped and created again around a change,
`Work.Refreshes` which modules the server has to read again, `Work.Alteration` (`alter.go`, `alter_index.go`, `alter_object.go`) what a change asks to make way, or that it is a drop and a creation, `Work.Settle` what tables have to do for
all this (versioning off for a while), and `Migrate` puts all of it in one order, in the same stages. `Advance` gives the batch for a sequence's last value. A full-text index, and a module that searches one, is `AfterRows`.
The keys and indexes of a memory-optimized table have no batch of their own: that of the table has them (`inlineParts`).

A `tableLoader` (`dac/load.go`) loads the files of rows of one table with gosmo's bulk load,
each file one transaction, several at a time. It runs between the batches before the rows
and the `AfterRows` ones. The rows of a table that go-mssqldb would load wrong go through a
temporary table (`staging`, `dac/stage.go`), with the constraints off until `finish`.

`dac.Import(ctx, server, p, name, options)` (`dac/import.go`, `dac/import_rows.go`) puts all of it
together. It plans first, with `Generator.Supported` parting what can be created from what
cannot, and refuses before the first change; from then on there is a result, also with an error.
The schema, disabling the nonclustered indexes, the loaders, rebuilding, giving the constraints
back the state that they were created in, identities, the `AfterRows` batches.
For a database that is there, `importer.adapt` (`dac/import_existing.go`) puts the statements of a `Plan` in the place of those that create the
schema, with the options of a Publish that drops all that the package does not have; the triggers of the database go before all else.

`dac.Extract(ctx, db, w, options)` (`dac/extract.go`) reads the catalog, refuses what the package cannot have
(the same `UnsupportedError`) or, with `Verify`, names that stand for nothing (`UnresolvedError`), and then writes: `w` gets
nothing before. `dac/verify.go` has that check, and the one of Export (`NotExportableError`). `dac.Unpack` (`dac/unpack.go`) writes the parts of a package and a script of `ddl` into a folder, through an `os.Root`.

A `tableReader` (`dac/export_rows.go`) reads the rows of one table for Export, as the values that `bcp.Layout.AppendRow` takes: its query has
the server convert every column to binary. `writeRows` (`dac/export_parts.go`) runs as many of them at once as the options say, cuts the rows
into files in memory, compresses these in goroutines of their own and adds them to a `dacpac.Writer`, one at a time. What is in memory is bounded by
the number of readers, not by the database.

`dac.Export` (`dac/export.go`) puts these together, and `dac.Extract` when rows are asked for: both read the catalog (`readCatalog`), choose the tables, check
(`checkExport`, `checkRows`) and hand a `contents` (`dac/extract.go`) what to write. In `internal/cli`, `Request.writePackage` (export.go) does the same for the file.

`dac/internal/module` reads the head of a module's text (`module.Parse`): what the catalog
does not have, and where the head, the body and the foot of a package begin. `module.Names`
lists the names in a body, and `module.Calls` the calls in an expression.

`dac/internal/catalog` reads a live database into a `model.Model` (`catalog.Read`), one query
for each kind of thing, all on one session, written as
Extract does. What depends on what is written last (`dependency.go`), when all columns are known, and
then the numbers that tell elements of one name apart (`number.go`).
What a package of ours cannot have is found by `searches` (`inventory.go`) or on the way, and refused or left out with all
that needs it (`refused.go`): `Options.AllowUnsupportedObjects`.
The other options leave out what the properties of Extract do.
`catalog.MissingColumns` finds the modules that name a column that is not there: the server binds them all. `catalog.UnreadableTables` finds
the tables with a disabled clustered index.

`compare.Compare(ctx, source, target, options)` (`dac/compare`) lists the differences of two models, without a server if need be: a `Create`, `Drop` or `Alter` for each
object, and for the last each property with both values. `match.go` pairs the objects, constraints that the server named by their table and contents; `element.go`
compares elements of any type by name of property, so that a new one needs no code; `options.go` has the tables of what an `Ignore…` option hides and of what is derived.
A `Change` whose expressions alone differ is `Uncertain`, unless `Options.Normalize` has a server to ask: `normal.go` chooses what to ask and `trial.go`
writes the `#temp` table for one expression. The expressions come from packages that may be untrusted: `module.Calls` refuses one that could end before its closing parenthesis. What to do about a change is for the planner.
`dac.ReadModel` and `dac.ReadPackageModel` (`dac/read.go`) give the two models, of a database and of a package; `/Action:Compare` is no more than these and the tables that it prints.

`dac.NewPlan` (`dac/plan.go`) puts both together: it compares two models, takes what `PublishOptions` leave alone out of the changes, has `Work.Around` see to what only the target
has and to what is in the way, `Work.Settle` add what tables have to do for these, and `Migrate` write the statements.
An alteration of a table has up to four parts with places of their own in the order: versioning off, columns dropped, the rest, versioning on.
What the server cannot alter makes the table anew (`Change.Rebuild`, `dac/ddl/rebuild.go`): one batch makes another, copies the rows, counts them and gives it the name. What is on the old one goes with that, and so has no drop of its own,
but where the table has to let go of something first (`Change.free`, `freeScheme`): a type, a function or a partition scheme that is replaced.
`Work.Alerts` tells from the same changes what the rows can lose, and `Work.Guards` makes of it the batches that come first and end the plan if there are rows.
When `Migrate` answers with a `CycleError`, an alteration of the cycle becomes a drop and a creation, and it starts again.
`Plan.Restored` is what does not differ but is dropped and created again, `Plan.Kept` what the options would drop but stays, and why.

The rename log of a package (`RefactorLog`, `dac/refactor.go`) comes before the comparison: `NewPlan` renames in a copy of the target (`model.Rename`), has `Generator.MakeWay` (`dac/ddl/rename.go`) write the
renames and what has to go for them, and compares the source with that copy, without what is gone. What has to come back is then no more than something to create. SQLCMD variables have their values in a copy of the
source (`Model.Substitute`), which notes what it replaced, so that the script can have the names again.
`Plan.Script` (`dac/script.go`) writes the plan for sqlcmd and `Plan.Report` (`dac/report.go`) as a DeployReport. `Statement.Alone` is what cannot be in a transaction. `internal/cli/script.go` is the two actions: it
reads both sides, the package's scripts and `dbo.__RefactorLog`, and maps the properties, `profile.go` the publish profile.

`Plan.Run` (`dac/run.go`) makes the changes itself. Before the first it reads the target again and compares it with the one of the plan, and asks the guards; up to there, and after a backup that failed, there is no result. Then all is on one
session, which single-user mode and temporary tables of the package's scripts need: `ddl.Run` over the statements, or, in transactions, one after the other. Whatever ends it, `giveBack` rolls back, switches the triggers on and lets all users in, on
another session if its own is gone. The rows of a package (`RowsOfPackage`, `RunOptions.Rows`) are for a `rowsPhase` (`dac/replace_rows.go`), on sessions of its own: it switches off what is in the way, empties the tables in
one transaction, and goes on with the loaders, indexes and constraints of `importer`; whatever ends it, its own `giveBack` switches all on again. `batchesOf` (`dac/sqlcmd.go`) does what sqlcmd does with the package's scripts.
`internal/cli/publish.go` is the action: the `deployment` of `script.go`, whose connection it goes on with, and the codes of what ends a run.

`dac.Register` (`dac/register.go`) keeps the schema of a database in `msdb`, as a package in the form of Microsoft's registration (`asRegistered`), and `dac.ReadRegistration` reads what either tool put there. `dac.FindDrift` (`dac/drift.go`) compares
that with the database and sorts what differs into what Microsoft's calls drift (`drifts`) and `Others`; `Drift.Report` writes the DriftReport. `internal/cli/drift.go` is the action, and the two steps of a Publish that registers: one before the files
and the changes, one after them.

`dac/internal/permission` has the numbers that a package gives to permissions, for `ddl` and `catalog`.

`dac.Inspect(ctx, p)` does all of this to check a package: the checksum, every
row, every other part to its end. It lists the damage it finds, what of the model is
not known, and the rows of each table.

## Behaviour

### Targets

SQL Server 2016 SP1 and later, and Azure SQL Database and Managed Instance by
design. **Azure cannot be tested today** (`docs/plan.md` S4); until it is, it is labelled
untested and recorded in `docs/unverified.md`. Synapse and Fabric: refused.
Publishing to an older version than the package's platform is refused unless
`AllowIncompatiblePlatform`.

### Large data and memory

- Export: N readers (default 8, `MaxParallelism`), each encoding and compressing
  a part of about 4 MiB in memory; one writer appends finished parts to the zip
  (`zip.CreateRaw`). **No temporary copy of the data**, where Microsoft needs up
  to the size of the database.
- Every column is cast on the server to binary: text, `xml` and `json` to UTF-16 bytes, so the
  reader copies; the rest to the server's own bytes, which are exact and hardly ever slower than
  the driver's values (`docs/format.md` § Reading rows with go-mssqldb).
- Import: parts are independent, so each is one bulk load and one commit; N at a
  time. The zip is read through its index; parts stream.
- Limit: `N × (part + the largest single value)`, because the driver holds a
  whole `(max)` value. Target: under 300 MB for a 10 GB database whose values
  are under 1 MB. A 2 GB value needs that much memory; documented.
- `sql_variant` columns, and `varchar` columns whose code page is not the
  database's, cannot go through the driver. Those tables load into a `#stage`
  table (`nvarchar`, `varbinary`) and are moved by `INSERT … SELECT`.
  This keeps `sql_variant` types that Microsoft's own Import loses.

### Consistency

Export reads each table by itself, as Microsoft's does. If the database allows
snapshot isolation, `/p:SnapshotIsolation=True` makes all readers use it, still not at one common instant. A
database snapshot, made by the user and exported instead, gives one instant on SQL Server.
The default is Microsoft's behaviour, stated in the output (`docs/plan.md` S3).

### Cancellation, progress, failure

- Every call takes a context. Output goes to a temporary name and is renamed
  when complete, so a cancelled Export leaves no file.
- Progress: phase, object, rows and bytes done, total from the catalog.
- Import that fails or is cancelled leaves the new database and says so, with
  what was loaded. It never drops it by itself.
- Import refuses an existing database that has objects. All else that it has gives way to the package, and is listed.
- Publish runs batch by batch; on failure it reports the step, the statement and
  what is already applied, and points at `IncludeTransactionalScripts`.

### Data-loss safeguards on Publish

1. `BlockOnPossibleDataLoss=True` by default: Microsoft's guard before each
   risky step, in Script and Publish. Publish also checks before **anything**
   runs, so a blocked publish changes nothing. With a pre-deployment script,
   which may legitimately move the rows first, that early check only warns, and a
   guard can then stop a publish that is part-way.
2. Dropping a table or column, narrowing or converting a type, a NOT NULL column
   without a default, and a rebuild are each an alert, in the report, the
   script's head and the plan's alerts.
3. `DropObjectsNotInSource=False` by default. Constraints, indexes, DML
   triggers, statistics and extended properties are dropped by default, as by
   Microsoft, so each such drop is listed as an alert too. Objects of a type we
   do not support are never dropped, and **a table carrying an object or
   attribute we do not model is never rebuilt or dropped**: `DROP TABLE` takes a
   full-text index with it without a word.
4. A rebuild counts rows in the old and new table before dropping the old one,
   inside its transaction. Ours, additional.
5. An `Uncertain` change never causes a rebuild or a drop of data.
6. Publish reads the target's model again just before running, compares it with
   the one the plan was made from, and stops on any difference. Modification
   dates would miss grants, role members, statistics and extended properties.
7. Rows of the package replace those of the target, by all tables or none until the load begins, and never if that would
   leave a row of another table without what it refers to. No guard: that is what such a package is for.
8. `CreateNewDatabase=True` over an existing database emits `DROP DATABASE`. It
   goes ahead, with a warning of ours; `/ConfirmDatabase:` with another
   name refuses it (`docs/plan.md` S2).

### Comparison

Matching: by type family and name, by the database's collation. Unnamed
constraints match by table and column, or by content, and by name if only one side has the name as made up. Then, per property, in
order, stopping at the first equal: exact text; tokens, ignoring what the
options ignore; the server's normal form, from a `#temp` table; else a change,
marked `Uncertain` when only an expression's text differs.

The `#temp` step is what makes project-built packages usable. It writes only to
tempdb. It cannot call user functions, so a column of the type that the function
gives stands in for each call, and the call is put back afterwards. Offline, or where that fails, the change is reported as uncertain rather
than hidden. Publish applies it, and lists it, since skipping could leave a real
change out.
