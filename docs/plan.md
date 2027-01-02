# Plan: SqlPackage in pure Go

Status: every feature step is done, and W45 to W52, but for macOS. Next: W53. Known bugs are in
`docs/open-threads.md`, checks that could not be run in `docs/unverified.md`,
facts about the formats in `docs/format.md`.

Goal: a **drop-in replacement** for Microsoft's sqlpackage, with the same
functionality and command line, and **much faster** than the original
(§ Verification measures it). `gosqlpackage` is a command-line program: one portable executable for the
targets of gossms (Linux, macOS, Windows; amd64 and arm64). No CGO, no .NET,
DacFx, sqlpackage or bcp at run time. It uses the gosmo and gokit libraries;
the `dac` packages here are public, so another program can import them.
Packages interoperate with Microsoft's in both directions.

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

## Steps

Sizes: S, M, L relative to each other. Listed in the order to do them; a number is
only a name (W01 to W44 are done or dropped). Every step carries unit tests; "MS" is
Microsoft's sqlpackage. Detail of a named item is in `docs/open-threads.md`.

- **W45 (L)** Done. Publish of a DACPAC with rows (`dac/replace_rows.go`): they take the place of those of the
  target, as MS does. With it `PreserveIdentityLastValues` and the three index properties of the data phase.
- **W46 (S)** Done. `VerifyDeployment`, `TreatVerificationErrorsAsWarnings`,
  `UnmodifiableObjectWarnings`: seen what MS does with each (`docs/format.md`); the first two warn.
- **W47 (S)** Done. Publish speed run: time and peak memory against MS (`docs/testing.md` § Speed of Publish).
  It found two bugs of W45 (`docs/open-threads.md` § Publish).
- **W48 (S)** Done. A disabled constraint that the server named is paired with the one that Publish made of it
  (`compare.matchUnnamed`), and no longer dropped and created each time.
- **W49 (M)** Done. Import into a database that has a user, role, schema or type: what differs is changed and what only
  it has is dropped, as MS does, with `dac.NewPlan` (`dac/import_existing.go`).
- **W50 (S)** Done. `TestLiveExtract/names` failed (error 5030): a pooled connection of the
  test was in the empty copy.
- **W51 (S)** Done. The 10 GB runs of Import and Export from Linux and Windows, watching memory and cancellation
  (`docs/testing.md` § Speed of Import and Export). Large values take more memory than Microsoft's (`docs/open-threads.md` § Export).
- **W52 (S)** Run the program and its tests on Windows (win11cli) and macOS. Windows done; macOS waits for a Mac (`docs/unverified.md`).
- **W53 (M)** Releases: version tag and packaging; `scripts/build.sh` builds the six
  targets by hand. A GitHub workflow only when asked.
- **W54 (L)** Signatures of modules, after certificates and keys (`docs/decisions.md`).
- **W55 (M)** Azure, by another developer (S4): `docs/unverified.md` § Azure.
- **W56 (S)** Sign-in with Windows authentication, Kerberos and Entra. Needs a domain
  and a tenant.

## Feature matrix

What is **not** implemented; all else of sqlpackage is. Later = wanted. Never = with the reason.

### Parameters

| Parameter | Mark | Reason |
|---|---|---|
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
| `Storage` | never | our memory model differs; accepted and ignored with a warning |
| `AzureStorage…` (5), `AzureSharedAccessSignatureToken` | never | Parquet to blob storage, for Synapse and Fabric |
| `ExtractTarget` = `File`, `Flat`, `ObjectType`, `Schema`, `SchemaObjectType` | later | cheap once the generator exists; overlaps Generate Scripts |
| `ExtractTarget=SqlProject`, `ScriptSortElementsByName` | later | after the file targets |
| `ExtractUsageProperties` | later | statistics nobody reads back |
| `ExtractApplicationScopedObjectsOnly=False` | later | server objects |
| `VerifyFullTextDocumentTypesSupported`, `IgnoreIndexesStatisticsOnEnclaveEnabledColumns` | later | follow full-text and Always Encrypted |
| `ImportContributors`, `…Paths`, `…Arguments` | never | loads .NET assemblies |
| `IgnoreFullTextCatalogFilePath`, `IgnoreRouteLifetime`, `IgnoreCryptographicProviderFilePath` | later | with their object types |
| `IncludeCompositeObjects`, `NoAlterStatementsToChangeClrTypes`, `AllowDropBlockingAssemblies`, `IsAlwaysEncryptedParameterizationEnabled`, `EnclaveAttestation…` (2) | later | composite projects, CLR, Always Encrypted |
| `AllowExternalLibraryPaths`, `AllowExternalLanguagePaths` | never | R/Python/Java libraries; out of scope |
| `AdditionalDeploymentContributor…` (3), `RunDeploymentPlanExecutors` | never | loads .NET assemblies |
| `DoNotDropDatabaseWorkloadGroups`, `DoNotDropWorkloadClassifiers`, `IgnoreDatabaseWorkloadGroups`, `IgnoreWorkloadClassifiers` | never | Synapse |
| `ExtractReferencedServerScopedElements` for audits and credentials | later | logins of mapped users are written |
| `DoNotAlterReplicatedObjects=False`, `DoNotAlterChangeDataCaptureObjects=False` | later | such objects are refused |

### Object types

A database holding such an object is refused with a list.

| Type | Mark | Reason |
|---|---|---|
| Assemblies, CLR types, aggregates, CLR modules | later | binaries, trust settings, and a driver panic on their columns |
| Column master and encryption keys, encrypted columns | later | the metadata is easy; moving encrypted rows needs its own design |
| Certificates, asymmetric and symmetric keys, database credentials, encryption keys, master keys | later | secrets are not in packages; a stub needs a decision |
| Signatures of modules | later | each needs a certificate or a key |
| External tables, data sources, file formats | later | PolyBase; little to test on |
| Ledger tables, JSON and vector indexes | later | no packages seen yet |
| Database audit specifications, event sessions, event notifications | later | gosmo reads the first two; rarely packaged |
| FILESTREAM columns, FileTables | later | on-premises only, not exportable to a bacpac |
| Server objects: endpoints, linked servers, server triggers, roles, audits, credentials, messages, resource governor | later | only with `ExtractApplicationScopedObjectsOnly=False` |
| External libraries, languages, streams, streaming jobs, workload groups and classifiers; HTTP, SOAP, mirroring endpoints | never | Synapse, SQL Edge, or removed features |
| Encrypted modules (`WITH ENCRYPTION`) | never | the text cannot be read; refused by name |

## Verification

Each comparison uses a tool other than the code under test.

| Check | How |
|---|---|
| Schema equal: the **strict oracle** | MS `Script` with every `Drop…NotInSource=True`, every `Ignore…=False`, collation and compatibility scripted, permissions extracted. It must plan nothing. A default `Script` misses lost tables and permissions |
| Both directions | MS extracts both databases and the two `model.xml` are compared as sorted elements, system-made names left out: finds what no deployment option looks at |
| Rows equal | MS exports both databases; the parts are compared as sorted rows, by a small script independent of our codec. `rowversion` left out; `sql_variant` compared by value where MS did the import, and by type with a query otherwise |
| Faster than the original | time and peak memory of the same action by both tools, same server, database and options, alternating runs; also of a 10 GB database for Import and Export. Not being faster is a defect: `docs/open-threads.md` |
| Generator right | our DDL and gosmo's `Scripter` DDL, run into two empty databases, compared by the strict oracle |

- The corpus must hold what small samples miss: nullable columns with defaults,
  a computed column calling a function, unpaired surrogates, foreign code pages,
  untrusted constraints, dependency cycles, change tracking, trigger order,
  names with `]`, `.`, quotes and line breaks, a case-sensitive database.
- Upgrade pairs: small before-and-after schemas, one change each, with rows.
  Checked for final schema, rows kept, and that a second Publish plans nothing.
- AdventureWorks and WideWorldImporters round-trip both ways (`TestLiveSamples`).
- Hostile input: zip bombs, path escapes, truncated parts, wrong lengths.
- The live jobs run one after another, in disposable databases.

## Settled questions

Decided by the author on 2026-12-31.

- **S1. Passwords.** `/SourcePassword:` (`/sp:`) and `/TargetPassword:` (`/tp:`)
  are accepted, for this command only: a warning on stderr, masked in every
  log. `/SourcePasswordEnv:`, `/TargetPasswordEnv:` and stdin are
  the advised forms.
- **S2. Permission to write.** Import and Publish need no `--allow admin`: the
  action names the intent. `CreateNewDatabase=True` over an existing database needs
  no confirmation, so that a sqlpackage command line runs as it is: Publish warns
  first. With `/ConfirmDatabase:<name>`, a name that is not the target's is refused
  before anything runs.
- **S3. Export consistency.** As Microsoft's by default, and the output says so;
  `/p:SnapshotIsolation=True` is opt-in.
- **S4. Azure.** Another developer tests Azure SQL Database later. Until then it
  ships labelled untested, in `docs/unverified.md`, with the list of what to run.
  Nothing waits for it.
- **S5. SQL-project packages.** Built on win11cli, where .NET SDK 10.0.405 was
  installed on 2026-12-31 and proved with a Microsoft.Build.Sql project. Only for
  test packages; never a dependency of the program.
- **S6. Driver gaps.** we stage those columns now; the `COLLATE` fix goes
  upstream to go-mssqldb separately, and nothing waits for it.
- **S7. Column order.** Microsoft's `IgnoreColumnOrder=False`.
- **S8. Its own program.** Not a gossms command: a separate repository, CLI only,
  with no TUI. The engine lives here, not in gosmo.
- **S9. No saved connections.** `/SourceProfile:` and `/TargetProfile:` are dropped,
  and gossms's `config.json` is not read: a connection string and the password
  parameters of S1 do.
- **S10. No audit log and no ceiling** on what a connection may do, unlike gossms.

- **S11. What Extract loses** (2027-01-01). An attribute that Microsoft's Extract loses without a word is left out with a
  warning, so that a sqlpackage command line goes on working; the extended property on the index of a named key is one. An object that we
  cannot have, or an attribute that Extract writes, is refused still.
- **S12. What Extract writes and we do not** comes before `Extract` is there; but that a table is replicated is a warning.
