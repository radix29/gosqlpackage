# Plan: SqlPackage in pure Go

Status: questions settled 2026-12-31 (§ Settled questions, S1–S12; § Open
questions). W01 (`dac/testdata/README.md`), W02 (`dac/dacpac`), W03
(`dac/model`), W04 (`dac/bcp`) and W05 (`internal/cli`, `dac`) done 2026-12-31,
and with them phase 1; W06, W07, W43, W08 and W09 (`dac/ddl`), W42 (`internal/cli`),
W10 and W11 (`dac/load.go`, `dac/stage.go`) and W12 (`dac/import.go`) the same day, and with them
phase 2 but for its 10 GB run (`docs/open-threads.md`); W13 (`dac/internal/module`), W14 and
W15 and W16 (`dac/internal/catalog`) the same day; W17 (there too), W44 and W18 (`dac/extract.go`,
`dac/unpack.go`) 2027-01-01, and with them phase 3; W19 (`dac/verify.go`), W20 (`dac/export_rows.go`) and W21
(`dac/export_parts.go`) and W22 (`dac/export.go`) the same day, and with them phase 4 but for its 10 GB run (`docs/open-threads.md`); W23 and W24 the same day,
and with them phase 5; W26 and W27 (`dac/compare`) and W28 (`internal/cli/compare.go`) the same day, and with them phase 6; W29 (`dac/plan.go`, `dac/ddl/drop.go`, `dac/ddl/migrate.go`) and W30 (`dac/ddl/around.go`, `dac/ddl/refresh.go`) and W31 (`dac/ddl/alter.go`, `dac/ddl/alter_index.go`, `dac/ddl/settle.go`) and W32 (`dac/ddl/alter_object.go`, `alter_value.go`, `owner.go`) and W33 (`dac/ddl/rebuild.go`) and W34 (`dac/ddl/alert.go`, `dac/ddl/convert.go`) the same day; W35 (`dac/script.go`, `dac/report.go`, `dac/refactor.go`, `internal/cli/script.go`) 2027-01-02; W36 (`dac/ddl/broker.go`, `dac/internal/catalog/broker.go`) the same day, and with it phase 8, without signatures; W37 (`dac/run.go`, `dac/sqlcmd.go`) and W38 (`internal/cli/publish.go`) the same day, but for the rows of a package (`docs/open-threads.md`). W39 (`dac/drift.go`, `dac/register.go`, `internal/cli/drift.go`) and W41 (`docs/cli.md`, `docs/unverified.md` § Azure) the same day, and with them phase 9, but for those rows and its speed run (`docs/open-threads.md`). Every step is done; next is what `docs/open-threads.md` has. Facts it rests on: `docs/format.md`.

Goal: a **drop-in replacement** for Microsoft's sqlpackage, with the same
functionality and command line, and **much faster** than the original
(§ Verification measures it). `gosqlpackage` is a command-line program: one portable executable for the
targets of gossms (Linux, macOS, Windows; amd64 and arm64). No CGO, no .NET,
DacFx, sqlpackage or bcp at run time. It uses the gosmo and gokit libraries;
the `dac` packages here are public, so another program can import them.
Packages interoperate with Microsoft's in both directions.

The work started inside gossms and gosmo and moved here on 2026-12-31 (S8).

## Decisions the plan makes

1. **The model is a generic element graph with typed views over it**, as the
   file format is. An element we do not know is kept, reported, and never
   silently dropped.
2. **Fail closed.** Extract, Export, Import and Publish stop, listing every
   object they cannot carry faithfully, before anything is written. Leaving
   objects out takes an explicit option. The same holds for an attribute of a
   supported object, such as change tracking on a table, **unless Microsoft's Extract
   loses it too: that is a warning** (S11).
3. **One DDL generator, from the model.** Import, Script and Publish all start
   from a file, so gosmo's `Scripter`, which reads the live catalog as it
   writes, cannot serve them. It stays as an independent cross-check in tests.
4. **Comparison is its own package**, knowing nothing of deployment, so a
   schema compare view in another program can use it directly.
5. **No T-SQL parser.** Module heads get a small parser, module text a token
   comparison, expressions the server's own normaliser (§ Comparison).
6. **Microsoft's sqlpackage is the test oracle**, never a dependency.

## Feature matrix

v1 = in the W steps below. Later = wanted, after v1. Never = with the reason.

### Actions

| Action | Mark | Reason |
|---|---|---|
| Extract | v1 | the model writer everything else needs |
| Export, Import | v1 | the first goal |
| Script, DeployReport, Publish | v1 | needed; after Import, on the same generator |
| DriftReport | v1 | small once comparison exists; needs registration in msdb |
| Inspect *(ours)* | v1 | offline contents, checksum and row check of a package |
| Compare *(ours)* | v1 | the comparison result itself, as text or JSON |

### Parameters

| Parameter | Mark | Reason |
|---|---|---|
| `Action`, `SourceFile`, `TargetFile`, `OutputPath`, `OverwriteFiles`, `Properties`, `Variables`, `Profile`, `DeployScriptPath`, `DeployReportPath`, `Quiet`, `MaxParallelism`, `Help`, `Version`, `@file` | v1 | core |
| `Source…`/`Target…` `ServerName`, `DatabaseName`, `User`, `Password`, `Timeout`, `EncryptConnection`, `TrustServerCertificate`, `HostNameInCertificate`, `ConnectionString` | v1 | connection; password handling is S1 |
| `AccessToken`, `TenantId` | v1 | gosmo has both: `ConnectionOptions.AccessToken`, `TenantID` (W42) |
| `Diagnostics`, `DiagnosticsFile`, `DiagnosticsLevel` | v1 | our own log lines, not Microsoft's text |
| `ModelFilePath` | v1 | Import/Publish with an edited model; trivial, and useful for support |
| `SourceFile` on Extract | v1 | unpacks a DACPAC into a folder, as Microsoft's does |
| `SourceFile` naming a schema compare `.scmp` file, for Publish and Script | later | in Microsoft's help; not yet observed |
| `UniversalAuthentication` | later | no interactive sign-in yet |
| `ReferencePaths` | later | composite projects |
| `AzureKeyVaultAuthMethod`, `ClientId`, `Secret` | later | only for Always Encrypted data migration |
| `AzureCloudConfig` | later | sovereign clouds; no way to test |
| `DiagnosticsPackageFile` | never | Microsoft's support format |
| `ThreadMaxStackSize` | never | a .NET stack setting; accepted and ignored with a warning |

### Properties

Defaults are Microsoft's throughout. An unknown
`/p:` is an error. An unknown element of a publish profile is a warning, since
Visual Studio writes some of its own. A "later" or "never" property is accepted
at its default value and refused at any other.

| Property | Mark | Reason |
|---|---|---|
| **All actions:** `CommandTimeout`, `LongRunningCommandTimeout`, `DatabaseLockTimeout`, `HashObjectNamesInLogs` | v1 | plain settings |
| `Storage` | never | our memory model differs; accepted and ignored with a warning |
| `AzureStorage…` (5), `AzureSharedAccessSignatureToken` | never | Parquet to blob storage, for Synapse and Fabric |
| **Extract:** `ExtractAllTableData`, `TableData`, `CompressionOption`, `DacApplicationName`, `…Description`, `DacMajorVersion`, `DacMinorVersion`, `ExtractApplicationScopedObjectsOnly=True`, `IgnoreExtendedProperties`, `IgnorePermissions`, `IgnoreUserLoginMappings`, `VerifyExtraction` | v1 | |
| `ExtractReferencedServerScopedElements` | v1 | logins of mapped users; audits and credentials later |
| `ExtractTarget` = `File`, `Flat`, `ObjectType`, `Schema`, `SchemaObjectType` | later | cheap once the generator exists; overlaps Generate Scripts |
| `ExtractTarget=SqlProject`, `ScriptSortElementsByName` | later | after the file targets |
| `ExtractUsageProperties` | later | statistics nobody reads back |
| `ExtractApplicationScopedObjectsOnly=False` | later | server objects |
| `TempDirectoryForTableData` | v1 | accepted; unused unless spooling is on (§ Large data) |
| **Export:** `TableData`, `CompressionOption`, `VerifyExtraction`, `TargetEngineVersion` | v1 | |
| `VerifyFullTextDocumentTypesSupported`, `IgnoreIndexesStatisticsOnEnclaveEnabledColumns` | later | follow full-text and Always Encrypted |
| **Import:** `DatabaseEdition`, `DatabaseServiceObjective`, `DatabaseMaximumSize` | v1 | the `CREATE DATABASE` options of Azure |
| `DisableIndexesForDataPhase`, `DisableParallelismForEnablingIndexes`, `RebuildIndexesOfflineForDataPhase`, `PreserveIdentityLastValues` | v1 | |
| `ImportContributors`, `…Paths`, `…Arguments` | never | loads .NET assemblies |
| **Publish safety:** `BlockOnPossibleDataLoss`, `BackupDatabaseBeforeChanges`, `AllowTableRecreation`, `AllowIncompatiblePlatform`, `VerifyDeployment`, `TreatVerificationErrorsAsWarnings`, `DeployDatabaseInSingleUserMode`, `IncludeTransactionalScripts`, `AllowUnsafeRowLevelSecurityDataMovement`, `VerifyCollationCompatibility`, `BlockWhenDriftDetected`, `UnmodifiableObjectWarnings` | v1 | the point of the tool |
| **Publish scope:** all `Drop…NotInSource` (8), `DoNotDropObjectType(s)`, `ExcludeObjectType(s)` | v1 | |
| **Publish comparison:** `Ignore…` for whitespace, comments, keyword casing, semicolons, quoted identifiers, ANSI nulls, column order, column collation, index options, padding, fill factor, lock hints, identity seed, increment, not-for-replication, authorizer, default schema, permissions, role membership, extended properties, table options, trigger state and order (DML, DDL), `WITH NOCHECK` (check, foreign key), partition schemes, partition options, placement on a partition scheme, filegroup placement, file size, file path, login SIDs, user settings objects; `CompareUsingTargetCollation` | v1 | each is one row of the option table |
| `IgnoreFullTextCatalogFilePath`, `IgnoreRouteLifetime`, `IgnoreCryptographicProviderFilePath` | later | with their object types |
| `IgnoreSensitivityClassifications` | v1 | with classifications, phase 8 |
| **Publish script:** `CreateNewDatabase`, `GenerateSmartDefaults`, `ScriptDatabaseOptions`, `ScriptDatabaseCollation`, `ScriptDatabaseCompatibility`, `ScriptNewConstraintValidation`, `ScriptRefreshModule`, `ScriptDeployStateChecks`, `CommentOutSetVarDeclarations`, `DoNotEvaluateSqlCmdVariables`, `DisableAndReenableDdlTriggers`, `RestoreSequenceCurrentValue`, `PreserveIdentityLastValues`, `PerformIndexOperationsOnline`, `ScriptFileSize`, `PopulateFilesOnFileGroups`, `IgnorePreDeployScript`, `IgnorePostDeployScript`, `RegisterDataTierApplication`; the Azure `Database…` three and the data-phase index three | v1 | |
| `DoNotAlterReplicatedObjects`, `DoNotAlterChangeDataCaptureObjects` | v1 | true only: such objects are refused. False is later |
| `IncludeCompositeObjects`, `NoAlterStatementsToChangeClrTypes`, `AllowDropBlockingAssemblies`, `IsAlwaysEncryptedParameterizationEnabled`, `EnclaveAttestation…` (2) | later | composite projects, CLR, Always Encrypted |
| `AllowExternalLibraryPaths`, `AllowExternalLanguagePaths` | never | R/Python/Java libraries; out of scope |
| `AdditionalDeploymentContributor…` (3), `RunDeploymentPlanExecutors` | never | loads .NET assemblies |
| `DoNotDropDatabaseWorkloadGroups`, `DoNotDropWorkloadClassifiers`, `IgnoreDatabaseWorkloadGroups`, `IgnoreWorkloadClassifiers` | never | Synapse |

### Object types

v1 A comes with the first Import and Extract, v1 B in phase 5, v1 C in phase 8,
before Publish. Until its phase, a database holding such an object is refused
with a list.

| Type | Mark | Reason |
|---|---|---|
| Schemas, tables, columns (identity, computed, sparse, column set, masked, rowguid, collation), alias types, table types | v1 A | |
| Primary key, unique, foreign key, check, default constraints; trusted and disabled state | v1 A | |
| Indexes: rowstore, filtered, included, columnstore, XML, spatial, view indexes; compression; statistics | v1 A | |
| Views, procedures, functions, DML and database triggers | v1 A | |
| Sequences, synonyms, rules, defaults, XML schema collections | v1 A | |
| Partition functions and schemes, filegroups | v1 A | |
| Temporal, graph (node, edge, edge constraint) | v1 A | |
| Roles, users, memberships, permissions, logins of mapped users | v1 A | a SQL user's password is never in a package |
| Extended properties, database options, scoped configuration in the model | v1 A | |
| Row-level security policies | v1 A | |
| Attributes: change tracking, trigger order, lock escalation, `ANSI_NULLS`/`QUOTED_IDENTIFIER` per module | v1 A | carried on supported objects; lost silently if not modelled |
| Sensitivity classifications | v1 C | the same, less common |
| `json`, `vector` columns | v1 A | seen in real packages; SQL Server 2025 |
| Full-text catalogs, indexes, stoplists, search property lists | v1 B | common, AdventureWorks included; gosmo reads them |
| Service Broker: message types, contracts, queues, services, routes, bindings, priorities | v1 C | Microsoft's Extract writes them |
| Memory-optimized tables, native modules | v1 B | WideWorldImporters; needs a filegroup on import |
| Selective XML indexes, application roles | v1 C | small |
| Assemblies, CLR types, aggregates, CLR modules | later | binaries, trust settings, and a driver panic on their columns |
| Column master and encryption keys, encrypted columns | later | the metadata is easy; moving encrypted rows needs its own design |
| Certificates, asymmetric and symmetric keys, database credentials, encryption keys, master keys | later | secrets are not in packages; a stub needs a decision |
| Signatures of modules | later | each needs a certificate or a key (W36) |
| External tables, data sources, file formats | later | PolyBase; little to test on |
| Ledger tables, JSON and vector indexes | later | no packages seen yet |
| Database audit specifications, event sessions, event notifications | later | gosmo reads the first two; rarely packaged |
| FILESTREAM columns, FileTables | later | on-premises only, not exportable to a bacpac |
| Server objects: endpoints, linked servers, server triggers, roles, audits, credentials, messages, resource governor | later | only with `ExtractApplicationScopedObjectsOnly=False` |
| External libraries, languages, streams, streaming jobs, workload groups and classifiers; HTTP, SOAP, mirroring endpoints | never | Synapse, SQL Edge, or removed features |
| Encrypted modules (`WITH ENCRYPTION`) | never | the text cannot be read; refused by name |

## Packages

```text
dac            Extract, Export, Import, Plan, Publish, Drift; options, progress
dac/dacpac     the container: Open, Create, Origin, metadata, checksum, data parts
dac/model      the element graph, typed views, defaults, XML read and write
dac/bcp        the row codec; standard library only
dac/ddl        model to T-SQL, and creation order
dac/compare    two models to a Diff
internal/cli   the command line: reader, help, actions
```

`dac` imports gosmo (the root package and `tsql`) and gokit; neither imports
this module. `dacpac`, `model`, `bcp`, `compare` need no connection, so a
package can be read or compared offline. Names follow gosmo's rules: context
first, one form, `%w` errors.

```go
// package dac
func Extract(ctx context.Context, db *gosmo.Database, w io.Writer, o ExtractOptions) (*Result, error)
func Export(ctx context.Context, db *gosmo.Database, w io.Writer, o ExportOptions) (*Result, error)
func Import(ctx context.Context, s *gosmo.Server, p *dacpac.Package, name string, o ImportOptions) (*Result, error)
func ReadModel(ctx context.Context, db *gosmo.Database, o ReadOptions) (*ReadResult, error) // with what is left out
func ReadPackageModel(ctx context.Context, p *dacpac.Package) (*model.Model, error)

// Plan compares and orders; it changes nothing. A Plan renders and runs.
func NewPlan(ctx context.Context, source, target *model.Model, o PublishOptions) (*Plan, error)
func (p *Plan) Script(w io.Writer) error       // SQLCMD script
func (p *Plan) Report(w io.Writer) error       // DeployReport XML
// Plan.Alerts: data loss, rebuilds; the statements of Plan begin with the guards
func (p *Plan) Run(ctx context.Context, s *gosmo.Server, o RunOptions) (*RunResult, error)

// package compare
func Compare(ctx context.Context, source, target *model.Model, o Options) (*Diff, error)
type Diff struct { Changes []Change }
type Change struct {
	Kind           ChangeKind       // Create, Drop, Alter; Rename later
	Source, Target *model.Element   // nil on the missing side
	Properties     []PropertyChange // which property, both values
	Uncertain      string           // why the two may in fact be equal
}
```

- `Options.Normalize` is an interface, implemented in `dac` over a connection,
  so `compare` stays offline and testable.
- `compare` works between any two of file and database. Schema Compare later
  adds a view and a choice of changes; `NewPlan` takes a filter for that.
- What gosmo lacks is added to gosmo, only extending its surface: `BulkInsert`
  gets a reusable prepared loader, and the ordering code a form that takes nodes
  and edges.

## Command line

`gosqlpackage /Action:Export /SourceServerName:srv /TargetFile:db.bacpac`

- Same names, short forms (`/a:`, `/ssn:`, `/p:Name=Value`, `/v:Name=Value`),
  case-insensitive, `True`/`False` values. A working sqlpackage command line
  should run with `gosqlpackage` in place of `sqlpackage`.
- It needs its own argument reader ahead of the ordinary parser, which knows
  only `--name`. `@file` is read in Microsoft's form.

| Difference | Why |
|---|---|
| `-a:` and `--Action:` are accepted too | Git Bash on Windows rewrites `/a:…` as a path |
| `/SourcePasswordEnv:`, `/TargetPasswordEnv:`; `/SourcePasswordStdin`, `/TargetPasswordStdin` | the advised way to pass a password (S1) |
| `/Action:Inspect`, `/Action:Compare`, `/OutputFormat:json` | ours |
| `/ConfirmDatabase:<name>` | optional check for `CreateNewDatabase=True` over an existing database (S2) |
| A warning for a parameter that a package beside it leaves without effect | Microsoft's says nothing |
| Exit codes are ours, those of gossms (`docs/cli.md`), 0 on success, non-zero otherwise | one table for every command |
| Messages and progress are ours; `SQL7xxxx` numbers are not imitated | not a documented contract |
| `/p:` extras: `AllowUnsupportedObjects`, `SnapshotIsolation` | listed under their own heading in `docs/cli.md` |

## Behaviour

### Targets

SQL Server 2016 SP1 and later, and Azure SQL Database and Managed Instance by
design. **Azure cannot be tested today** (S4); until it is, it is labelled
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
The default is Microsoft's behaviour, stated in the output (S3).

### Cancellation, progress, failure

- Every call takes a context. Output goes to a temporary name and is renamed
  when complete, so a cancelled Export leaves no file.
- Progress: phase, object, rows and bytes done, total from the catalog.
- Import that fails or is cancelled leaves the new database and says so, with
  what was loaded. It never drops it by itself.
- Import refuses an existing database that is not empty.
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
7. `CreateNewDatabase=True` over an existing database emits `DROP DATABASE`. It
   goes ahead, with a warning of ours; `/ConfirmDatabase:` with another
   name refuses it (S2).

### Comparison

Matching: by type family and name, by the database's collation. Unnamed
constraints match by table and column, or by content. Then, per property, in
order, stopping at the first equal: exact text; tokens, ignoring what the
options ignore; the server's normal form, from a `#temp` table; else a change,
marked `Uncertain` when only an expression's text differs.

The `#temp` step is what makes project-built packages usable. It writes only to
tempdb. It cannot call user functions, so a column of the type that the function
gives stands in for each call, and the call is put back afterwards. Offline, or where that fails, the change is reported as uncertain rather
than hidden. Publish applies it, and lists it, since skipping could leave a real
change out.

## Phases and steps

Sizes: S, M, L relative to each other. Each phase ends in something usable.
Every step carries unit tests; "MS" is Microsoft's sqlpackage. Steps are listed in
the order they are done; a number is only a name, so a later addition has a high one.

Import comes before Extract: Microsoft's packages prove our reading of the model
and the generator before we write a model of our own, and it needs no catalog
reader.

### Phase 1: read any package, offline

- **W01 (M)** Done. Test corpus and **strict oracle** (§ Verification): source databases
  on 2016, 2017, 2025; small MS-made packages checked in, extracted, exported and
  built from SQL projects (S5); the comparisons; and a
  mutation test that removes each element and property type in turn from a
  package and requires the oracle to notice.
- **W02 (S)** Done. `dacpac`: open, list, checksum, metadata, create; size and path
  limits against hostile files.
- **W03 (M)** Done. `model`: graph, XML both ways, defaults table, typed views. Test:
  read and rewrite an MS model, MS sees no difference. The views list what is
  known: `View` refuses an element with more, `Model.Check` reports them all. A
  name is added only once a package in the corpus has it.
- **W04 (M)** Done. `bcp`: decode and encode, every type, both `(max)` forms and the
  `BlobData-….BIN` files (MS writes one from 4,116,480 bytes); fuzzed.
  Test: decode every MS part and re-encode it to the same bytes; rows are as many
  as `Origin.xml` says. `model.Index.DataColumns` gives a table's columns for it.
- **W05 (M)** Done. The argument reader, passwords as in S1, help,
  and `Inspect` (`docs/cli.md`; the check itself is `dac.Inspect`). The
  tables of parameters and properties are complete for every action, each marked as
  above. An action's step gives it a `run` in `actions`, its required parameters, its
  connection (W42, from `Request.SourcePassword`, `TargetPassword`).

*Usable:* inspect and validate any dacpac or bacpac. *Done:* every corpus
package decodes with row counts equal to `Origin.xml`.

### Phase 2: Import

- **W06 (M)** Done. `ddl`: schemas, types, tables, columns, constraints, indexes,
  partitioning, filegroups, by target version. `Generator.Create` gives the batches
  of one element, unordered, and refuses an attribute that belongs to a later step.
  A batch that disables an index is marked `AfterRows`. Test: MS extracts what we
  created, on all three versions, and the models are equal.
- **W07 (M)** Done. `ddl`: views, procedures, functions, DML and database triggers with
  their order and disabled state, sequences, synonyms, XML schemas, rules, defaults
  and their bindings. Module text is `Element.ModuleText`; without it, refused.
  Triggers are `AfterRows`: the staging path of W11 inserts with `INSERT … SELECT`,
  which fires them, and a database trigger would fire on our own `CREATE`s.
  Bindings are too: a rule would refuse old rows. A database trigger is switched on in a
  batch marked `Last`. `Generator.Advance` takes a sequence to its last value, apart
  from `Create` for `/p:RestoreSequenceCurrentValue`. What MS writes for a renamed module
  and for trigger order: `docs/format.md`.
- **W43 (M)** Done. `ddl`: temporal, graph (edge constraints too), row-level security. A
  table is created without its period, which would refuse the rows of the period columns;
  period, `HIDDEN` and versioning are `AfterRows`, as in MS's Import
  (`docs/format.md`). So are security policies, which can block rows, and the modules
  that read a temporal table, with the indexes on them: made earlier, `FOR SYSTEM_TIME`
  is refused and `SELECT *` shows the hidden columns, without an error. A graph index is
  created with its own name and options, and the server's automatic one dropped.
- **W08 (M)** Done. `ddl`: principals, permissions, extended properties, database
  options, change tracking. A login is created only if the server has none of that name,
  with the package's password, as MS's Import does (`docs/format.md`). A batch with a
  password is marked `Secret`: no message or log may show it. Options that others depend
  on, or that need the database alone, come first; the rest are `Last`, since some change
  how other batches run. Change tracking is `AfterRows`, as are the modules with
  `CHANGETABLE`, all permissions and all extended properties. The collation is left to
  `CREATE DATABASE` (W12).
- **W09 (M)** Done. `Generator.CreateAll` gives all batches in order, `ddl.Run` runs
  them. The order is that of the dependencies, bound or unbound, so that a cycle is broken
  only where SQL Server resolves late (`gosmo/deporder`, which gosmo's scripts use too).
  An element without dependencies has the names in its text instead, and Run tries again
  what the server refused, where going on cannot give a wrong result without an error.
  Stages have what no dependency tells: filegroups, database options, the rest; after the
  rows tables, bindings, modules, triggers and policies, disabled indexes, permissions,
  extended properties, `Last`. A table whose computed column calls a function that waits
  for the rows is refused. W12 calls Run twice, for the batches before and `AfterRows`.
- **W42 (M)** Done. Connections: the `Source…` and `Target…` parameters, connection
  strings, `AccessToken` and `TenantId` to `gosmo.ConnectionOptions`; the timeouts,
  `Diagnostics…`, `HashObjectNamesInLogs`; exit codes 3, 4, 6 and 9 (`docs/cli.md`
  § Connecting, § Diagnostics). Every action after this uses it (`ARCHITECTURE.md`); Import
  opens its connection with `master` in place of the new database.
- **W10 (M)** Done. Loader (`tableLoader`): parts to bulk load, prepared once per table
  by gosmo's `PrepareBulkInsert`; identity, graph, temporal, `char` padding;
  **`KeepNulls` on**, or a NULL becomes the column's default; triggers off. Parts load at
  the same time, but the first of a table alone (`docs/format.md` § go-mssqldb bulk copy).
  A table that a bulk load cannot fill takes the way of W11. Every load
  leaves the constraints untrusted: W12 checks them again.
- **W11 (M)** Done. Staging path (`staging`) for `sql_variant` and foreign code pages, with
  `IDENTITY_INSERT`: a file goes into a `#stage` table and on with `INSERT … SELECT`, in one
  transaction. A `sql_variant` keeps type, precision, scale and collation. An `INSERT` checks
  constraints, so they are off from `newTableLoader` to `finish`. W12 makes the loaders of
  all tables before the first load, since switching off a foreign key locks the table it
  refers to, and calls `finish` after the last.
- **W12 (M)** Done. `Import` (`dac.Import`, `docs/cli.md` § Import): unknown elements refused before
  the database is created; schema, data, indexes, constraints re-checked `WITH CHECK` and left
  trusted as the model says; then the `AfterRows` batches; failure report; Azure options;
  `ModelFilePath`, `AllowUnsupportedObjects` (`Generator.Supported`), `MaxParallelism`. The state
  to give back to a constraint is the one the server had after creating it. What Microsoft's
  does: `docs/format.md` § Import, as Microsoft does it.

*Usable:* `/Action:Import` of Microsoft's bacpacs. *Done when* rows and schema
equal those of the source, on all three versions, for the corpus's `empty`, `names`,
`schema` and `types`. `memory` is refused by name until W24;
`unimportable` holds what MS's own Import fails on, and is checked against its source.

### Phase 3: Extract

- **W13 (M)** Done. Module head parser (`dac/internal/module`): name, parameters, defaults, options,
  returned table, events; head, body and foot as in a package. `TestLive` checks it against the
  catalog on every module of a server, some 2,900 in msdb. What it does not know is `ErrSyntax`.
- **W14 (M)** Done. Set-based catalog reads to model (`catalog.Read` in `dac/internal/catalog`): tables,
  types, XML schema collections, constraints, indexes, statistics, partitioning, filegroups; the options
  of memory-optimized tables too, for W24. `TestLive` compares it with Extract. 3,000 tables, 24,000
  elements, on 2025: 2.3 s.
- **W15 (M)** Done. The same: modules with parameters and columns, returned tables with their constraints,
  rules and defaults, and **dependencies, always written**. The objects come from
  `sys.sql_expression_dependencies`; so do the columns, where the text is schema-bound, else from the names
  in the text (`module.Names`), which can be one too many, but only of what the module needs anyway (`docs/format.md`
  § Dependencies). `TestLive` has Microsoft's Script compare the result too. 1,000 tables and 3,000
  procedures of 4 KB, on 2025: 3 s; Extract as a whole takes 38 s. An encrypted module is refused, `ErrEncrypted`.
- **W16 (S)** Done. The same: principals, permissions, options, properties; sequences, synonyms, schemas and
  security policies, which no other step has. `TestLive` compares all that Read makes with Extract. A user of
  a certificate or a key, and a permission without a number, are refused, `ErrNotKnown`. 13,500 elements, 7,500 permissions and 4,500 properties
  among them, on 2025: 1.9 s.
- **W17 (M)** Done. Inventory (`inventory.go`, `refused.go` there): refuse every object type **and every non-default
  attribute** the model does not hold. A test lists the catalog columns of each
  view we read, and fails when one is neither read nor marked ignorable.
  `AllowUnsupportedObjects` leaves out what is listed. `catalog.Read` gives a `RefusedError` with all of it, or with
  its option the list and a model without: an object goes with all that needs it, an attribute alone. `TestLiveRefused` has
  some 100 of them, and Microsoft's Publish creates the rest; `TestLiveColumns` is the test of the columns. For
  W18: give the list as Import does, and `UNSUPPORTED` (11). What Extract was seen to lose is `Refused.Lost` and stops nothing (S11):
  W18 gives a warning for each, also when nothing is refused.
- **W44 (M)** Done. The attributes that Extract writes and we refuse (`docs/format.md` § Details that will bite), through the corpus,
  the views, reading and DDL: scoped configurations, the table options, incremental statistics and `AUTO_DROP`, `XML_COMPRESSION`, ordered
  columnstore indexes, `OPTIMIZED_LOCKING`, read-only filegroups. Not FILESTREAM (later).
  Also `float16` vectors, which need the scoped configuration `PREVIEW_FEATURES`; replication is a warning. Corpus: `attributes.sql`. Read-only filegroups and
  `ELEVATE_ONLINE` come last, after the rows.
- **W18 (M)** Done. `Extract` (`dac/extract.go`) and its properties, `VerifyExtraction` and `OverwriteFiles`
  included, table data excepted. With `/SourceFile:` it unpacks a DACPAC into the
  folder `/TargetFile:` names (`dac/unpack.go`): its parts and `model.sql`; no property applies.
  `TestLiveExtract` has Script compare and Publish create. `VerifyExtraction`: W19.

*Usable:* `/Action:Extract`. *Done when* the strict oracle finds no difference
between our dacpac and its source, and MS publishes it to an empty database.

### Phase 4: Export

- **W19 (M)** Done. Validation (`dac/verify.go`): unresolved references, missing columns (`catalog.MissingColumns`: the
  server's binder finds them), cross-database names, what a bacpac cannot hold; `VerifyExtraction` of Extract. Export calls
  `checkExport`, which finds what Microsoft's refuses, with its `VerifyExtraction` and without
  (`docs/format.md` § What Export refuses); `TestLiveExportCheck` compares the two.
- **W20 (S)** Done. Row SELECT per table (`tableReader` in `dac/export_rows.go`), in model column order, with casts, measured. A table whose
  clustered index is disabled cannot be read, and Microsoft's Export fails at its rows: `checkExport` says so before the file is
  begun. `TestLiveReadRows` compares the values with Microsoft's Export, byte for byte. 500,000 rows of 8 columns (58 MB), on 2025, one reader: 1.2 s.
- **W21 (L)** Done. `writeRows` (`dac/export_parts.go`): parallel readers, each with one session and one table at a time, the largest
  first; part cutting, values in files of their own, compression behind the readers, single writer; `snapshot` for `SnapshotIsolation`.
  `TestLiveWriteRows` compares the rows with Microsoft's Export, and with what its Import makes of ours. 2,700,000 rows of 8 columns in
  5 tables (570 MB), on 2025, 8 readers: 5.5 to 5.9 s with 165 MB of memory, against 28 and 39 s with 393 MB of Microsoft's; one reader 11.6 s
  with 56 MB. 960 values of 1 MB in 8 tables: up to 287 MB of memory.
- **W22 (S)** Done. `Export` (`dac/export.go`) and its properties; `ExtractAllTableData` and `TableData` of Extract. A warning for values that
  lost characters and for rows that a security policy filters; masked tables are refused. `AllowUnsupportedObjects` leaves out also what no
  BACPAC can hold (`catalog.Options.LeaveOut`), but not names that stand for nothing: `VerifyExtraction=False` is for these. `TestLiveExport`
  has our Import make the source again, and Microsoft's make what it makes of its own package; `TestLiveTableData` compares what is refused.

*Usable:* `/Action:Export`; a full move between servers. *Done when* MS imports
our bacpac and rows and schema match.

### Phase 5: real databases

- **W23 (M)** Done. v1 B: full-text, through reading (`dac/internal/catalog/fulltext.go`), writing and DDL (`dac/ddl/fulltext.go`): catalogs,
  indexes, stoplists, search property lists, permissions on them. The words of a stoplist are lost by Extract: a warning. Import makes the
  indexes, and the modules that search them, after the rows, and refuses them where full-text search is not installed. Facts:
  `docs/format.md` § Full-text search.
- **W24 (M)** Done. v1 B: memory-optimized tables and table types, hash indexes, native modules, the filegroup
  (`dac/ddl/memory.go`). The keys and indexes are in the `CREATE TABLE`. Import makes the filegroup when a package from Azure has
  none. Facts: `docs/format.md` § Memory-optimized tables.

*Usable:* Extract, Export and Import of real databases. *Done when*
AdventureWorks and WideWorldImporters round-trip both ways: done on 2017 and 2025, `TestLiveSamples`. WideWorldImporters (4,700,000
rows) on 2025: Export 12.6 s against 20.5 s of Microsoft's, Import 39.9 s against 62.6 s. (W25 and W40 were
TUI dialogs and are gone; the numbers are not reused.)

### Phase 6: Compare

- **W26 (M)** Done. `dac/compare`: matching (`match.go`), property comparison (`element.go`), option table (`options.go`), tokens of
  modules (`module.Same`). Any element is compared, by the defaults of the views of `dac/model`. Which option hides what was asked of
  sqlpackage, for each property and type of element of the corpus taken out of a package and for 140 pairs of small models
  (`dac/compare/testdata`); the offline tests compare with that, and name where we differ on purpose. `TestLiveExtract` finds our packages
  equal to Microsoft's. A rename as a change comes with the rename log (W35).
- **W27 (M)** Done. `Options.Normalize` (`dac/compare/normal.go`, `trial.go`): the expressions of a table that has others in the two models go
  to the server, 100 in a batch, each on a `#temp` table of its own; 500 take about 1 s. Alias types are replaced by what is under them, calls of
  functions and sequences by columns. What the server tells apart is no longer `Uncertain`; what it does not take is, with its message.
  `TestLiveNormal` compares with what it makes of the same text in a database, and `TestLiveNormalProjects` packages of projects with databases made of them.
- **W28 (S)** Done. `/Action:Compare`, text and JSON (`internal/cli/compare.go`, `docs/cli.md` § Compare), over `dac.ReadModel` and `dac.ReadPackageModel`
  (`dac/read.go`). `TestLiveCompare` finds each database of the corpus equal to Microsoft's package of it, `TestLiveCompareSeeded` each of 15 changes and nothing else, nor anything in 2 that only write the same in another way.

*Usable:* compare any two of package and database; the base of Schema Compare.
*Done when* a database compares equal to its own package, MS-made or ours, and
seeded changes are all found, and nothing else.

### Phase 7: Script and DeployReport

- **W29 (M)** Done. `dac.NewPlan` of two models: what the `Drop…NotInSource`, `DoNotDropObjectTypes` and `ExcludeObjectTypes` options choose (`dac/plan.go`),
  what goes along or cannot go (`ddl.Work.Around`), its statements (`Drop`), and one order of drops, alterations and creations (`ddl.Migrate`). An
  alteration has its place in the order. What the server would undo without a word is done again: permissions on a table
  and its columns, and disabled indexes. `TestLiveDropOptions` compares the choice with Microsoft's Script; `TestLivePlan` takes databases from one random part
  of their objects to another, where no statement may fail at first and nothing may differ. The data-loss guards of a drop come with W34.
- **W30 (M)** Done. Planner: what is in the way of a change is dropped and created again (`ddl.Work.Around`), with all that goes along, such as the permissions
  on a view; what only the target has comes back from its own model. Never a table, nor what could not be created again: then the change stays undone (`Plan.Kept`) or is refused.
  Changes that wait for each other are done by dropping first what would be altered. Modules that read what changes are refreshed (`Work.Refreshes`, `ScriptRefreshModule`).
  `TestLiveReplace` replaces random objects, after which nothing may differ, and takes off what is on a column, which the server has to drop then; `TestLivePlanAround` goes through `NewPlan`.
- **W31 (M)** Done. `ALTER` for tables, columns, constraints and indexes (`dac/ddl/alter.go`, `alter_index.go`). `Work.Alteration` tells by `Change.Replace` and
  `Change.Columns` what has to make way, by what the server holds on to for each kind of change (`Touch`), so that an index stays when its column only gets longer. In place where
  Microsoft's makes the table anew: another key, versioning, the compression of a heap, a stored column that becomes a computed one. A computed column makes way for the function that it
  calls, or the column that it reads, if it is among the last; versioning and change tracking are off for as long as the key or the history changes (`Work.Settle`). What needs the table made anew is
  refused until W33: another order of the columns, `IDENTITY`, `rowversion`, the type of a period or of the partitioning column. `TestLiveAlter` takes each pair of
  `dac/testdata/alter.sql` there and back, with rows; Microsoft's Script finds no difference. `TestLivePlan` drops and adds columns too.
- **W32 (S)** Done. `ALTER` for modules, principals, permissions, options, the rest (`dac/ddl/alter_object.go`, `alter_value.go`, `owner.go`). Where the server has none, or none while something
  rests on it, the object is dropped and created again with all that is on it (`replacesObject`): a view with indexes, a function in use, a synonym, a type. A sequence goes on from its value, partitions are
  split and merged, permissions come back after another owner. `ScriptDatabaseOptions`, `ScriptDatabaseCollation` and `ScriptDatabaseCompatibility` choose the options. Refused until W33: another alias type, XML schema
  or partition scheme that a table uses. `TestLiveAlter` has a pair for each, `TestLiveAlterDatabase` the options, `TestLiveAlterKept` what only the target has.
- **W33 (M)** Done. Table rebuild (`dac/ddl/rebuild.go`, `Change.Rebuild`): a new table takes the rows and then the name, in one transaction that counts them (safeguard 4). What is on the
  table or refers to it goes along and comes back (`Work.Around`); something there that is not known refuses it (safeguard 3), and an `Uncertain` change never asks for it (5, `Plan.Kept`). When a type or an XML schema
  collection is replaced, the columns have the type under it meanwhile; for a partition scheme the table is made twice. `AllowTableRecreation` and `AllowUnsafeRowLevelSecurityDataMovement`
  are options of `NewPlan`, `Plan.Rebuilt` lists the tables. Graph tables are refused (`docs/open-threads.md`). `TestLiveAlter` has the pairs, with rows; `TestLivePlan` and `TestLiveReplace` get to it at random.
- **W34 (M)** Done. Alerts (`Plan.Alerts`, `dac/ddl/alert.go`), with what the defaults drop (safeguard 3); the guards (`Statement.Guard`), which come before all else as Microsoft's do and end `ddl.Run` at once; the changes
  of a type (`convert.go`); `GenerateSmartDefaults`. `TestLiveGuards` finds the guards of Microsoft's Script for the pairs of `alter.sql` and `guards.sql`, and the rows of its Publish. For W35: the kind
  `DroppedPart`, and each `DataIssue` that its report lacks, are ours (`docs/decisions.md`).
- **W35 (M)** Done. SQLCMD script and DeployReport writers (`dac/script.go`, `report.go`); profiles (`internal/cli/profile.go`), variables,
  pre- and post-deployment scripts, rename log (`dac/refactor.go`, `dac/ddl/rename.go`), and the options that only a script shows. `TestLiveScript` has sqlcmd run our scripts for the
  pairs of `alter.sql`, also in transactions, and of `rename.sql`; `TestLiveScriptNew` for new databases of the whole corpus; `TestLiveScriptOwn` the package's scripts and variables. Microsoft's strict script finds no difference.

*Usable:* `/Action:Script`, `/Action:DeployReport`: reviewed and run by hand.
Nothing here writes to a target. *Done when* our script, run by sqlcmd, leaves a
database in which the strict oracle finds no difference.

### Phase 8: the remaining object types

- **W36 (M)** Done. v1 C: Service Broker, application roles,
  selective XML indexes, classifications, through every layer. Signatures wait for certificates and keys: `docs/decisions.md`.

*Usable:* those databases stop being refused by every action so far.

### Phase 9: Publish and DriftReport

- **W37 (M)** Done. Runner (`Plan.Run`, `dac/run.go`): our own batches, not the SQLCMD text; early check of the guards, target re-read (`ReadTarget`, `ErrChanged`),
  `RunOptions.Confirm` for `/ConfirmDatabase:`, cancellation, failure report (`RunResult`), backup first, single user. The package's scripts go through `dac/sqlcmd.go`. `TestLiveRun` runs the pairs
  of `alter.sql`, also in transactions, after which Microsoft's strict script and a second plan find nothing; `TestLiveRunFails` ends it in the middle in seven ways. For W38: the value of
  `$(DatabaseName)` in `PublishOptions.Variables`, and the SQL of no `Statement` that is `Secret`.
- **W38 (S)** Done. `/Action:Publish` (`internal/cli/publish.go`, `docs/cli.md` § Publish), over the `deployment` of Script. `DatabaseName` and the other variables that every script has get their values before the
  comparison. A package with rows is refused: Microsoft's replaces those of the target, which is work of its own (`docs/open-threads.md`). `TestLivePublish` makes, repeats, blocks and replaces; `TestLivePublishVariable` has a second Publish
  find nothing.
- **W39 (M)** Done. Registration (`dac/register.go`), `BlockWhenDriftDetected`, `/Action:DriftReport` (`dac/drift.go`, `internal/cli/drift.go`, `docs/cli.md` § DriftReport). `TestLiveDrift` takes the pairs of `alter.sql` from the first to
  the second, registered by either tool, and finds what Microsoft's report has; `TestLiveDriftNone` has both tools see no drift in the corpus, whoever registered it.
- **W41 (S)** Done. Documentation: `docs/cli.md` (§ Properties of Publish, § Not supported, which servers), README line; the list of Azure checks
  for the later test (S4): `docs/unverified.md` § Azure.

*Usable:* all of SqlPackage's actions. *Done when* the upgrade pairs pass.

## Verification

Each comparison uses a tool other than the code under test.

| Check | How |
|---|---|
| Schema equal: the **strict oracle** | MS `Script` with every `Drop…NotInSource=True`, every `Ignore…=False`, collation and compatibility scripted, permissions extracted. It must plan nothing. A default `Script` misses lost tables and permissions |
| Both directions | MS extracts both databases and the two `model.xml` are compared as sorted elements, system-made names left out: finds what no deployment option looks at |
| Rows equal | MS exports both databases; the parts are compared as sorted rows, by a small script independent of our codec. `rowversion` left out; `sql_variant` compared by value where MS did the import, and by type with a query otherwise |
| Faster than the original | time and peak memory of the same action by both tools, same server, database and options, alternating runs, at the end of phases 2, 3, 4, 7 and 9; the 10 GB database in 2 and 4. Not being faster is a defect: `docs/open-threads.md` |
| Generator right | our DDL and gosmo's `Scripter` DDL, run into two empty databases, compared by the strict oracle |

| Phase | MS package, ours reads | Our package, MS reads | Versions |
|---|---|---|---|
| 1 | every part byte-exact | rewritten model, no difference | 2016, 2017, 2025 |
| 2 | our Import; schema and rows | – | all, plus 2016 to 2025 |
| 3 | – | no difference; publish to empty | all, plus 2016 package to 2025 |
| 4 | – | Import; schema and rows; our own round trip | all, plus 2016 to 2025 |
| 5, 8 | the above for the new types | the same | all |
| 6 | compare to source: equal | the same | all |
| 7, 9 | our script or Publish of MS package; no difference left | MS Publish of ours | all; upgrade pairs |

- The corpus must hold what small samples miss: nullable columns with defaults,
  a computed column calling a function, unpaired surrogates, foreign code pages,
  untrusted constraints, dependency cycles, change tracking, trigger order,
  names with `]`, `.`, quotes and line breaks, a case-sensitive database.
- Upgrade pairs (phases 7 and 9): about 60 small before-and-after schemas, one
  change each, with rows. Checked for final schema, rows kept, and that a second
  Publish plans nothing.
- AdventureWorks and WideWorldImporters from phase 5 on, once per phase; before
  it they are refused for their full-text and memory-optimized objects.
- Large data once in phases 2 and 4: 10 GB, watching memory and cancellation.
- Hostile input: zip bombs, path escapes, truncated parts, wrong lengths.
- The live jobs run one after another, in disposable databases.

## Risks

| Risk | Answer |
|---|---|
| False differences make Publish rebuild or alter things needlessly | normaliser, `Uncertain`, "second publish plans nothing" as a test |
| Publish destroys data | the seven safeguards; Script ships two phases before Publish |
| `model.xml` is undocumented and changes with releases | black-box tests per release; unknown elements kept and refused |
| A check passes while something was lost | strict oracle, its mutation test, and the catalog-column test of W17 |
| Dependencies the catalog does not report (dynamic SQL, unresolved names) | as Microsoft: a warning on Extract, refused by Export |
| Module head parsing | small grammar, checked against the catalog on every module read |
| Scope: the matrix is long | tiers A, B and C; each phase is usable alone |
| Driver gaps | staging now; an upstream fix may later remove it (S6) |
| Packages built from SQL projects differ (author's text, references, no constraint names) | samples from W01 (S5); the normaliser, W27 |
| License | no code from unlicensed projects, no decompiling of DacFx |

Unknown until tested: zip64 with MS; AlwaysOn or read-only targets; Azure in general.

## Settled questions

Decided by the author on 2026-12-31.

- **S1. Passwords.** `/SourcePassword:` (`/sp:`) and `/TargetPassword:` (`/tp:`)
  are accepted, for this command only: a warning on stderr, masked in every
  log. `/SourcePasswordEnv:`, `/TargetPasswordEnv:` and stdin are
  the advised forms. (W05)
- **S2. Permission to write.** Import and Publish need no `--allow admin`: the
  action names the intent. `CreateNewDatabase=True` over an existing database needs
  no confirmation, so that a sqlpackage command line runs as it is: Publish warns
  first. With `/ConfirmDatabase:<name>`, a name that is not the target's is refused
  before anything runs. (W12, W37)
- **S3. Export consistency.** As Microsoft's by default, and the output says so;
  `/p:SnapshotIsolation=True` is opt-in. (W21, W22)
- **S4. Azure.** Another developer tests Azure SQL Database later. Until then it
  ships labelled untested, in `docs/unverified.md`, with the list of what to run.
  Nothing waits for it. (W12, W41)
- **S5. SQL-project packages.** Built on win11cli, where .NET SDK 10.0.405 was
  installed on 2026-12-31 and proved with a Microsoft.Build.Sql project. Only for
  test packages; never a dependency of the program. (W01)
- **S6. Driver gaps.** we stage those columns now; the `COLLATE` fix goes
  upstream to go-mssqldb separately, and nothing waits for it. (W11)
- **S7. Column order.** Microsoft's `IgnoreColumnOrder=False`. (W26)
- **S8. Its own program.** Not a gossms command: a separate repository, CLI only,
  with no TUI. The engine lives here, not in gosmo.
- **S9. No saved connections.** `/SourceProfile:` and `/TargetProfile:` are dropped,
  and gossms's `config.json` is not read: a connection string and the password
  parameters of S1 do.
- **S10. No audit log and no ceiling** on what a connection may do, unlike gossms.

- **S11. What Extract loses** (2027-01-01). An attribute that Microsoft's Extract loses without a word is left out with a
  warning, so that a sqlpackage command line goes on working; the extended property on the index of a named key is one. An object that we
  cannot have, or an attribute that Extract writes, is refused still. (W17, W18)
- **S12. What Extract writes and we do not** comes before `Extract` is there; but that a table is replicated is a warning. (W44)

## Open questions

Came with the move.

- **O3. Releases.** No workflow, packaging or version tag yet; `scripts/build.sh`
  builds the six targets by hand.
