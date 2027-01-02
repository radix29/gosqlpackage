# Command line

`gosqlpackage` takes the command line of Microsoft's sqlpackage, so that one
which works there works with `gosqlpackage` in its place. Today the actions are
`Extract`, `Export`, `Import`, `Publish`, `Script`, `DeployReport`, `DriftReport`, and ours, `Inspect` and `Compare`.
What is missing is in § Not supported.

**Servers**: SQL Server 2016 SP1 and later. Azure SQL Database and Managed Instance are meant to work but are **untested**
(`docs/unverified.md` § Azure): try them on a copy. Synapse and Fabric are refused.

## Syntax

- A parameter is `/Name:value`, `-Name:value` or `--Name:value`, by its name or
  short name, in any case. The dashes are for Git Bash on Windows, which rewrites
  a word that starts with a slash as a path. A switch is `:True` or `:False`,
  alone for true, or `/Quiet+` and `/Quiet-`.
- `/p:Name=Value` is a property, `/v:Name=Value` a SQLCMD variable. Of a variable
  given twice the first value counts, as with Microsoft's, with a warning; any
  other parameter given twice is an error, as is an unknown one.
- What gosqlpackage knows but does not support is accepted at its default and refused at
  any other value (§ Not supported). `/ThreadMaxStackSize:` and `/p:Storage=` are accepted
  without effect, with a warning.
- With `/SourceFile:`, a source connection string, or a source server and database
  together, is an error. Any other source parameter, and beside `/TargetFile:` any
  target one but the database's name (that too for Compare), has no effect and gives a warning. A
  connection string takes no other parameter of its side.
- `@file` (or `/@file`) is a response file in Microsoft's form: words are parted by white space, `"…"` around those that hold any,
  `#` at the start of a word for a comment. A backslash is only a backslash. A file
  can name another, relative to the working directory.
- `/?` is help, `/Action:Inspect /?` that of an action, `/version` the version.
- Ours: `/OutputFormat:text|json`;
  `/SourcePasswordEnv:<VAR>`, `/SourcePasswordStdin` and the same for the target;
  `/ConfirmDatabase:`; `/p:AllowUnsupportedObjects`, `/p:SnapshotIsolation`.
- **Secrets.** `/SourcePassword:`, `/TargetPassword:`, `/AccessToken:` and a
  connection string with a password are accepted, with a warning on stderr. No
  message shows one, nor the text after one that was cut at a space. The password
  from a variable or from the first line of stdin is the better way.

## Connecting

The rules for the actions that need a server. Each `/Source…` here is there as `/Target…` too.

- **Sign-in.** `/SourceUser:` with a password is a SQL Server login. Without a user it is
  Windows authentication: that of the session on Windows, Kerberos (`kinit`) elsewhere.
  `/AccessToken:` is for Microsoft Entra, and not beside a login.
- **Encryption** is on by default and the certificate is checked, as with Microsoft's:
  `/SourceTrustServerCertificate:True` for a self-signed one, `/SourceEncryptConnection:Optional`
  for none beyond the login, `/SourceHostNameInCertificate:` for another name in the certificate.
- **A connection string**, `/SourceConnectionString:`, is one of Microsoft.Data.SqlClient: its keywords and synonyms,
  quotes, the last of a keyword given twice. Those of its pool and retries are ignored,
  the language of the session and `Column Encryption Setting` too, with a warning; a
  database file and a user instance are refused. `Authentication=` takes SQL Password and
  the Active Directory methods Default, Integrated, Password, Service Principal and Managed
  Identity; `/TenantId:` goes with those, where Microsoft's wants `/UniversalAuthentication:`.
- **Timeouts**, in seconds: `/SourceTimeout:` to connect (15; 0 is no limit),
  `/p:CommandTimeout=` (60), `/p:LongRunningCommandTimeout=` (0, no limit),
  `/p:DatabaseLockTimeout=` (60; negative is no limit). A failed connection is not tried again,
  where Microsoft's goes on for minutes.

## Diagnostics

`/Diagnostics:True` logs to stderr, `/DiagnosticsFile:` appends to a file, for the actions
that connect; both may be given. `/DiagnosticsLevel:` is the least of what is logged; `None`
is everything, as with Microsoft's, and `Off` nothing. Secrets are masked, and of a SQLCMD
variable there is only the name. With `/p:HashObjectNamesInLogs=True` names and paths are
hashes, which differ from run to run, and an error is only its code. The answer and the
errors on stderr still have the names.

## Extract

`gosqlpackage /Action:Extract /SourceServerName:… /SourceDatabaseName:… /TargetFile:<file>.dacpac`:
the schema of a database, and rows when asked for.

- **What the package cannot have in full** is `UNSUPPORTED` (11), all of it in the set `unsupported`
  (`type`, `object`, `problem`). `/p:AllowUnsupportedObjects=True` leaves it out, with what needs it. What
  Microsoft's Extract loses without a word is lost here too, with a warning for each.
- **The file** appears when it is whole: after an error or Ctrl+C an older one is as it was.
  `/OverwriteFiles:False` refuses one that is there, `BLOCKED` (7).
- **Permissions are left out** unless `/p:IgnorePermissions=False`, as with Microsoft's.
  `/p:IgnoreExtendedProperties=True` leaves out extended properties.
- `/p:IgnoreUserLoginMappings=True` makes each user of a login one without; the logins stay.
  `/p:ExtractReferencedServerScopedElements=False` leaves those out.
- `/p:VerifyExtraction=True` refuses a database with a view or an inline function that names an object that is missing or in
  another database, with a module of any kind that names a missing column, or with a user whose login is gone: `BLOCKED` (7), with the set `unresolved`.
- `/p:DacApplicationName=` (the name of the database), `/p:DacApplicationDescription=`, `/p:DacMajorVersion=` (1),
  `/p:DacMinorVersion=` (0), `/p:CompressionOption=`.
- **Rows**: `/p:ExtractAllTableData=True`, or `/p:TableData=` as for Export. A foreign key between a table whose rows are in
  the package and one whose rows are not is `BLOCKED` (7), as with Microsoft's, whichever refers to the other.
- `/p:CommandTimeout=` is for each query. `/MaxParallelism:` and `/p:LongRunningCommandTimeout=` are for the rows only.
  `/p:TempDirectoryForTableData=` changes nothing: there is no temporary file.

Record: `file`, `database`, `name`, `version`, `platform`, `objects`. Sets: `objects` (`type`, `count`) and, with rows, `tables` (`schema`, `table`, `rows`).

**With `/SourceFile:<file>.dacpac`** it unpacks that into the folder `/TargetFile:`, with a script `model.sql` that creates the
schema; no server, and no property applies. A file that is there is never replaced (`BLOCKED`), as with Microsoft's.
What gosqlpackage has no T-SQL for is in a comment at the head of the script, and in the set `unsupported`.
Logins and contained users have in the script the password that is in the package. Record: `file`, `folder`. Set: `files` (`name`).

## Export

`gosqlpackage /Action:Export /SourceServerName:… /SourceDatabaseName:… /TargetFile:<file>.bacpac`:
the schema and the rows of a database.

- **What the package cannot have in full** is `UNSUPPORTED` (11) as with Extract. What no BACPAC can hold, as Microsoft's
  Export refuses it, is `BLOCKED` (7), all of it in the set `notExportable` (`type`, `object`, `problem`):
  - Windows logins and their users, procedures `FOR REPLICATION`, `CONNECT` for `guest` and a few more.
    `/p:AllowUnsupportedObjects=True` leaves these out too, with what needs them;
  - names of another database or of nothing, and users whose login is gone. `/p:VerifyExtraction=False` takes them as they are;
  - a table that cannot be read, as its clustered index is disabled or the login lacks `UNMASK` for a masked column, and a foreign
    key from a table whose rows are in the package to one whose rows are not. No property takes these.
- `/p:TableData=dbo.t` or `=[dbo].[my table]`, once for each table, exports the rows of these only; the schema is whole.
- **Each table is read by itself**: what others write meanwhile can be in one table and not in another, or a row missing or there twice,
  as with Microsoft's. `/p:SnapshotIsolation=True` has each table as it was when the read of it began; the database has to allow it
  (`BLOCKED`). The history table of a memory-optimized one is read without it, as the server refuses that. For one instant, stop the writing or export a database snapshot. `consistency` in the record is `none` or `table`.
- A security policy that filters rows does so here too: a warning names each such table.
- `/MaxParallelism:` tables at a time (8). `/p:CompressionOption=`; `/OverwriteFiles:` and the file as with Extract.
- `/p:LongRunningCommandTimeout=` is for the rows of one table, `/p:CommandTimeout=` for any other query.
  `/p:TempDirectoryForTableData=` changes nothing, nor does `/p:TargetEngineVersion=`; `V11` gives a warning.

Record: `file`, `database`, `platform`, `objects`, `tables`, `rows`, `consistency`. Sets: `objects` (`type`, `count`), `tables` with
rows (`schema`, `table`, `rows`). The diagnostic log has the progress.

## Import

`gosqlpackage /Action:Import /SourceFile:<file>.bacpac /TargetServerName:… /TargetDatabaseName:…`:
a database made from a BACPAC, its constraints as trusted as those of the source.

- **The database** is made with the collation of the package. One that is there is taken when it
  has no objects, and keeps its collation. **All else in it becomes as in the package**, options too, and what the package does not have
  is dropped, as with Microsoft's Import: users, roles, schemas, types, permissions, triggers of the database. The set `dropped` (`type`, `object`) lists
  it, with a warning. What gosqlpackage does not know, such as a certificate, stays, with a warning. A database with objects is `BLOCKED` (7), and
  so is one with something that cannot be made like the package's.
- **What gosqlpackage cannot create in full** is `UNSUPPORTED` (11), all of it in the set
  `unsupported` (`type`, `object`, `problem`), before anything is changed.
  `/p:AllowUnsupportedObjects=True` leaves it out, with its rows and what needs it.
- **Memory-optimized tables** need a filegroup of their own, which a package from Azure does not have: Import makes one, `memory_optimized`,
  or uses that of the database that is there. `/p:PreserveIdentityLastValues=True` cannot move the identity of such a table: a warning.
- **Full-text indexes** are made after the rows, and fill in the background. A server without full-text search makes them
  `UNSUPPORTED`, with the modules that search them. Stoplists come without their words, which no package has.
- **A failure or Ctrl+C** later leaves the database as it is, with a warning and what is loaded.
- `/MaxParallelism:` files at a time (8). `/ModelFilePath:` is a `model.xml` in place of
  the package's; the checksum is not checked then.
- `/p:DisableIndexesForDataPhase=` (True): nonclustered indexes are rebuilt after the load. That is
  always offline, so `/p:RebuildIndexesOfflineForDataPhase=` changes nothing.
  `/p:DisableParallelismForEnablingIndexes=True` rebuilds on one processor.
- `/p:PreserveIdentityLastValues=True`: an identity goes on after the source's last value, not
  after the highest that is loaded.
- `/p:DatabaseEdition=`, `/p:DatabaseServiceObjective=` and `/p:DatabaseMaximumSize=` (GB) are for a new
  Azure SQL Database; without effect elsewhere, with a warning.
- Schema statements have `/p:CommandTimeout=`; loading, indexes, checks and what comes after the rows
  `/p:LongRunningCommandTimeout=`.

Record: `file`, `database`, `created`, `tables`, `rows`, `complete`. Set: `tables` with rows
(`schema`, `table`, `rows`). The diagnostic log has the progress.

## Inspect

`gosqlpackage /Action:Inspect /SourceFile:<file>`: a DACPAC or BACPAC, offline.

Record: `file`, `name`, `version`, `description`, `platform`, `schemaVersion`,
`collationLcid`, `caseSensitive`, `containsData`, `created`, `createdBy`,
`sourceServer`, `modelChecksum` (`ok`, `wrong`), `rows`, `dataBytes`, `sound`.
Sets: `objects` (`type`, `count`), `tables` with rows (`schema`, `table`,
`rows`, `files`, `large_values`, `bytes`), `parts` (`name`, `bytes`,
`compressed_bytes`), and when there are any `unknown` (`type`, `object`,
`problem`) and `damage` (`problem`).

**Inspect** reads the whole package: the checksum of the model, every row against
its table's columns, and every part to its end. A damaged one is `GENERAL_ERROR`,
exit 1, with what could be read still shown, `sound` false and all the damage in
its set. A model element that gosqlpackage does not know, or a row count other than that
of `Origin.xml` (the source catalog's count), is a warning.

## Compare

`gosqlpackage /Action:Compare /SourceFile:<file> /TargetServerName:… /TargetDatabaseName:…`: what would have to change in the
target to make it like the source. Each side is a DACPAC, a BACPAC or a database; nothing is changed. That they differ is no error: exit 0, `equal` false.

- **Properties**: the `Ignore…` ones and `CompareUsingTargetCollation` of Publish, with its defaults, so white space, fill factors, filegroups and more
  do not count; but `/p:IgnorePermissions=` is `True`, as Extract leaves permissions out. Not those that could change nothing here:
  `IgnoreFileSize`, `IgnoreFileAndLogFilePath`, `IgnoreTablePartitionOptions` and the ones that are not supported. `/p:CommandTimeout=` is for each query.
- **Uncertain** is a change of which only the text of an expression differs, as `BETWEEN` and two comparisons, where the server may take
  both for the same. With a database on either side its server is asked (the target's, of two), on `#temp` tables; what is then still uncertain it did not take. Two packages need no server.
- **What a package cannot have** of a database is `UNSUPPORTED` (11), as with Extract. `/p:AllowUnsupportedObjects=True` leaves
  it out of the comparison, with what goes with it, and lists it in the set `unsupported`.

Record: `source` and `target` (a file or a database), `sourceServer` and `targetServer` (null for a file), `sourcePlatform`, `targetPlatform`,
`equal`, `creates`, `alters`, `drops`, `uncertain` (of the alters). Sets: `changes` (`change`, which is `Create`, `Alter` or `Drop`, `type`, `object`, `uncertain`, the reason) and
`properties` of the alters (`type`, `object`, `property`, `source`, `target`, `uncertain`). Of a column or parameter that only one side has,
the value is its type there, and null on the other. Text shows of long values where they begin to differ; JSON has all of them.

## Script and DeployReport

`gosqlpackage /Action:Script /SourceFile:app.dacpac /TargetServerName:… /TargetDatabaseName:… /DeployScriptPath:deploy.sql /DeployReportPath:report.xml`:
what Publish would do, as a script for sqlcmd (or SSMS in its SQLCMD mode) and as a report in XML. **Nothing is changed.** The script is for the database as
it was then. Run it with `sqlcmd -b`, and look at the set `alerts` before.

- **Files**: `/OutputPath:` is the script, or for `DeployReport` the report. `Script` takes `/DeployScriptPath:` and `/DeployReportPath:` instead, one or both. The
  folder has to be there; a file that is there is replaced, unless `/OverwriteFiles:False`.
- **Source**: a `.dacpac` or a database. `/ModelFilePath:` is a `model.xml` to take in place of that in the package. **Target**: a database, or a `.dacpac` with
  `/TargetDatabaseName:` for the name in the script. A database that is not there is created by the script, but not in Azure SQL Database (`UNSUPPORTED`). `/p:CreateNewDatabase=True` drops one that is there first.
- **Properties** are those of Publish, with its defaults (§ Properties of Publish): so constraints, indexes, triggers, statistics and extended properties that the source does not have are dropped, and objects are not
  (`docs/format.md` § Publish). What a script has no use for gives a warning.
- **`/Profile:`** is a publish profile. The command line wins over it; an element that is not known is a warning. Its target server counts when the command line has no target.
- **SQLCMD variables** (`/v:Name=Value`, or the profile): the comparison takes their values, and the script has their names, with a `:setvar` for each. One without a value
  is empty, with a warning; `/p:DoNotEvaluateSqlCmdVariables=False` makes that an error.
- **The package's own scripts** are in the script, before and after the changes, unless `/p:IgnorePreDeployScript=True` or `/p:IgnorePostDeployScript=True`. Constraints on tables that
  are there are created without a look at the rows, and checked after the last of these.
- **Rename log** (`refactor.xml`): a column, table or other object that got another name or schema in the project gets it in the database too, and keeps its rows. Each is done once: its key goes
  into `dbo.__RefactorLog`. What is not there, or has its name already, is skipped with a warning.
- **Loss of data**: with `/p:BlockOnPossibleDataLoss=True`, the default, the script begins with guards that end it if a table has rows that a change could lose.
- **`/p:IncludeTransactionalScripts=True`**: one transaction for what the server takes in one, which is not filegroups, options of the database, full-text search and memory-optimized tables. It is
  committed before such a statement and begun again after.
- **Refused** (`BLOCKED`, 7): a source for a newer version than the target (`/p:AllowIncompatiblePlatform=True`), or one that ignores the case of names for a target that does not
  (`/p:VerifyCollationCompatibility=False`). What of the source is not supported is `UNSUPPORTED` (11), as with Import; such objects of the target stay as they are, with a warning.

Record: `database`, `createsDatabase`, `creates`, `alters`, `drops`, `renames`, `rebuilds`, `script`, `report`. Sets: `changes` (`change`, `type`, `object`), and if there are any
`alerts` (`kind`, `stops`, `alert`), `kept` (what differs and stays: `type`, `object`, `reason`) and `unsupported`.

## Publish

`gosqlpackage /Action:Publish /SourceFile:app.dacpac /TargetServerName:… /TargetDatabaseName:…`: the changes of § Script and DeployReport, made at once. The source, the properties, the
profile, the rename log and what is refused are as there; the target is a database. What is different:

- **Before the first change** the target is read again, and the guards are asked. Rows that could be lost, or a target that somebody changed meanwhile, are `BLOCKED` (7), and nothing was done. A
  pre-deployment script runs before the guards count, as it may see to the rows.
- **After it** Publish ends at the first error or Ctrl+C and **leaves the database as it is then**, open to all and with its triggers on. `applied` of `statements` are done, and the set `failed` has what the
  server refused. With `/p:IncludeTransactionalScripts=True` it rolls back the transaction that is open.
- `/p:CreateNewDatabase=True` drops a database of that name, **without a question**, and says so on stderr when it does. With `/ConfirmDatabase:<name>` another name than the target's is `BLOCKED`.
- `/p:BackupDatabaseBeforeChanges=True` puts a backup into the default folder of the server: `backup`.
- `/DeployScriptPath:` and `/DeployReportPath:` are written before the changes, and stay when these fail.
- A SQLCMD variable without a value is an error.
- **Rows in the package take the place of those of their tables**, as with Microsoft's, after the changes and the package's scripts; a warning names the tables that had some. A table that the package has no rows for keeps its own.
  - If rows of such a table refer to a table that is replaced, Publish is `BLOCKED` before the first change, or after the package's scripts if it has any, and all rows stay. A foreign key with `ON DELETE CASCADE` or `SET NULL`
    does that to them, with a warning.
  - The tables are emptied in one transaction, and then loaded, `/MaxParallelism:` files at a time (8). If that fails or is cancelled, they have a part of the rows: publish again. Triggers, constraints and versioning are on again.
  - `/p:DisableIndexesForDataPhase=` (True) rebuilds the nonclustered indexes after the load, online where the server can; `/p:RebuildIndexesOfflineForDataPhase=True` is faster, and has others wait.
    `/p:DisableParallelismForEnablingIndexes=` and `/p:PreserveIdentityLastValues=` are as with Import. Without rows these have no effect, with a warning.
- **`/p:RegisterDataTierApplication=True`** registers the database in `msdb` after the changes, with the schema that it has then and the name and version of the package. If it is registered already and has
  changed since (§ DriftReport), Publish is `BLOCKED` before the first change, with the set `drift`; `/p:BlockWhenDriftDetected=False` goes on. Only a Publish that registers looks, as with Microsoft's, and not with
  `/p:CreateNewDatabase=True`. A login that may not register is refused before the first change: a new registration needs `dbcreator`, another one `sysadmin` or the owner of the database.
- `/p:CommandTimeout=` is for reading the catalog and for the guards, `/p:LongRunningCommandTimeout=` for each statement and each batch of the package's scripts.

Record: that of Script (`script` and `report` are null without a file), and `backup`, `statements`, `applied`, `complete`, `rows` if the package has some, and `registered` when it was to be. Sets: those of Script, `tables` with the rows that were loaded (`schema`, `table`, `rows`), and if there are any `messages`
of the package's scripts (`phase`, `message`) and `failed` (`action`, `type`, `object`). The diagnostic log has the progress.

## Properties of Publish

`/p:Name=Value` for Publish, Script and DeployReport, in any case. The defaults are Microsoft's. Those of the sections around this one are not repeated.

- **What only the target has is dropped**, by default: `DropConstraintsNotInSource`, `DropDmlTriggersNotInSource`, `DropExtendedPropertiesNotInSource`, `DropIndexesNotInSource` (full-text ones too),
  `DropStatisticsNotInSource`. Only when asked for: `DropObjectsNotInSource` (all other objects), `DropPermissionsNotInSource`, `DropRoleMembersNotInSource`. Logins, filegroups and routes never are.
- **Types of objects**: `DoNotDropObjectTypes=Tables;Views`, or `DoNotDropObjectType=` once for each, keeps these from `DropObjectsNotInSource=True`. `ExcludeObjectTypes` and `ExcludeObjectType` leave the
  type alone altogether. The names are Microsoft's, such as `StoredProcedures`; an unknown one is an error.
- **Differences that do not count**, by default: `IgnoreAnsiNulls`, `IgnoreFilegroupPlacement`, `IgnoreFillFactor`, `IgnoreIndexPadding`, `IgnoreKeywordCasing`, `IgnoreLoginSids`, `IgnoreObjectPlacementOnPartitionScheme`,
  `IgnoreQuotedIdentifiers`, `IgnoreSemicolonBetweenStatements`, `IgnoreWhitespace`.
  Only when asked for: `IgnoreAuthorizer`, `IgnoreColumnCollation`, `IgnoreColumnOrder`, `IgnoreComments`, `IgnoreDdlTriggerOrder`, `IgnoreDdlTriggerState`, `IgnoreDefaultSchema`, `IgnoreDmlTriggerOrder`,
  `IgnoreDmlTriggerState`, `IgnoreExtendedProperties`, `IgnoreIdentitySeed`, `IgnoreIncrement`, `IgnoreIndexOptions`, `IgnoreLockHintsOnIndexes`, `IgnoreNotForReplication`, `IgnorePartitionSchemes`, `IgnorePermissions`,
  `IgnoreRoleMembership`, `IgnoreSensitivityClassifications`, `IgnoreTableOptions`, `IgnoreUserSettingsObjects`, `IgnoreWithNocheckOnCheckConstraints`, `IgnoreWithNocheckOnForeignKeys`.
  `CompareUsingTargetCollation` (False) compares names by the collation of the target.
- **Options of the database**: `ScriptDatabaseOptions` (True) alters them, but for the collation and the compatibility level, which need `ScriptDatabaseCollation` and `ScriptDatabaseCompatibility` (False).
- **Tables with rows**: `AllowTableRecreation` (True) makes a table anew, with its rows, when the server has no `ALTER` for a change; `AllowUnsafeRowLevelSecurityDataMovement` (False) does so also if a security
  policy filters its rows, and has the policy off meanwhile. `GenerateSmartDefaults` (False) puts a 0, an empty text or the like in the place of the `NULL`s of a column that is to take none.
- **How it is done**: `ScriptNewConstraintValidation` (True) checks the rows against new constraints; `ScriptRefreshModule` (True) refreshes the modules that read what changes; `RestoreSequenceCurrentValue` (True) has a new sequence go on
  after the value that it had in the source; `PopulateFilesOnFileGroups` (True) gives a new filegroup a file; `DisableAndReenableDdlTriggers` (True) has the triggers of the database off meanwhile;
  `DeployDatabaseInSingleUserMode` (False); `PerformIndexOperationsOnline` (False), which not every edition takes.
- **In a script only**: `ScriptDeployStateChecks` (False) begins it with a look at the state of the database, and `CommentOutSetVarDeclarations` (False) puts its `:setvar` lines in a comment.
- **Without effect, with a warning**: `VerifyDeployment=False`, `TreatVerificationErrorsAsWarnings=True` and `ScriptFileSize=True`. What cannot be done is always refused before the first change. With the first two Microsoft's goes on
  where something that only the target has is in the way: it drops a foreign key or an index, or takes the `SCHEMABINDING` of a view. Here that comes back as it was; if it cannot, as its column goes, Publish is refused:
  drop it first, or give `/p:DropObjectsNotInSource=True` or the option of its type.
- **Without effect, and without a warning**: `UnmodifiableObjectWarnings`, which silences Microsoft's messages on database files that differ, `IgnoreFileSize`, `IgnoreFileAndLogFilePath`: a package with files is refused.
  `IgnoreTablePartitionOptions` too.

## DriftReport

`gosqlpackage /Action:DriftReport /TargetServerName:… /TargetDatabaseName:… /OutputPath:drift.xml`: what changed in a database since it was registered, by Publish of either tool, in the XML of Microsoft's.
Nothing is changed. That there is drift is no error: exit 0, `drifted` true. A database that is not registered is `NOT_FOUND` (8). It takes no property; the login has to be `sysadmin` or the owner of the database.

- **What counts** is what Microsoft's counts: tables, views, modules, what is on tables, types, sequences, synonyms, schemas, users, roles, their members, and permissions and extended properties of these. What does not, such as
  options of the database, files, partition functions, triggers on the database and its own permissions, is in the set `others`, with a warning, and not in the report.
- What is on a new table, or was on one that is gone, has no item of its own.
- Objects that are not supported are in the set `unsupported`; no drift of them is seen.

Record: `database`, `name` and `version` as registered, `drifted`, `additions`, `removals`, `modifications`, `report`. Sets: `drift` (`change`, which is `Addition`, `Removal` or `Modification`, `type`, `object`), and if there are any
`others` (the same columns) and `unsupported`.

## Not supported

Of the command line of sqlpackage 170.4. Each is accepted at its default, and is a `USAGE_ERROR` (2) at any other value, so that no command line does something else than it says.

- **Not yet, parameters**: `/UniversalAuthentication:` (and the interactive, device code and workload identity methods of a connection string), `/ReferencePaths:`, `/AzureCloudConfig:`, and for Always Encrypted `/AzureKeyVaultAuthMethod:`, `/ClientId:`, `/Secret:`.
  A schema compare file (`.scmp`) as `/SourceFile:`.
- **Not yet, Extract and Export**: `ExtractTarget` but for `DacPac`, `ScriptSortElementsByName`, `ExtractUsageProperties`, `ExtractApplicationScopedObjectsOnly=False`, `VerifyFullTextDocumentTypesSupported`,
  `IgnoreIndexesStatisticsOnEnclaveEnabledColumns`.
- **Not yet, Publish**: `AllowDropBlockingAssemblies`, `NoAlterStatementsToChangeClrTypes`, `IncludeCompositeObjects`, `IsAlwaysEncryptedParameterizationEnabled`, `EnclaveAttestationProtocol`, `EnclaveAttestationUrl`,
  `DoNotAlterChangeDataCaptureObjects=False`, `DoNotAlterReplicatedObjects=False`, `IgnoreCryptographicProviderFilePath=False`, `IgnoreFullTextCatalogFilePath=False`, `IgnoreRouteLifetime=False`.
- **Never**: what loads .NET assemblies (`AdditionalDeploymentContributors`, `AdditionalDeploymentContributorPaths`, `AdditionalDeploymentContributorArguments`, `RunDeploymentPlanExecutors`, `ImportContributors`,
  `ImportContributorPaths`, `ImportContributorArguments`); Parquet files in Azure (`AzureStorageBlobEndpoint`, `AzureStorageContainer`, `AzureStorageKey`, `AzureStorageRootPath`, `AzureSharedAccessSignatureToken`);
  Synapse (`DoNotDropDatabaseWorkloadGroups`, `DoNotDropWorkloadClassifiers`, `IgnoreDatabaseWorkloadGroups`, `IgnoreWorkloadClassifiers`); `AllowExternalLibraryPaths`, `AllowExternalLanguagePaths`; `/DiagnosticsPackageFile:`.

Objects that are not supported are refused one by one, in the set `unsupported`; `docs/plan.md` § Object types lists them.

## Output

`/OutputFormat:text` (default) is `KEY: value` lines and `=== RESULT n: name (r
rows) ===` tables; `/Quiet` leaves out the header. `json` is one object:
`schemaVersion`, `status` (`ok`, `error`, `blocked`, `cancelled`), `command`
(the action), `durationMs`, `data` (the record), `resultSets` (`name`,
`columns`, `rows`, `rowCount`), `warnings`, `errors` (`code`, `message`,
`hint`). Errors also go to stderr, one line.

## Exit codes

| Exit | Code | Meaning |
|---|---|---|
| 0 | `OK` | Success |
| 1 | `GENERAL_ERROR` | Unexpected or internal error |
| 2 | `USAGE_ERROR` | Invalid or unknown arguments |
| 3 | `CONNECTION_FAILED` | Server unreachable, TLS or network error |
| 4 | `AUTH_FAILED` | Login failed or credentials are missing |
| 5 | `SQL_ERROR` | The server returned an error (severity 11 or higher) |
| 6 | `TIMEOUT` | Command or connect timeout |
| 7 | `BLOCKED` | Refused by a safeguard or a confirmation that does not match |
| 8 | `NOT_FOUND` | Connection, database or object does not exist |
| 9 | `PERMISSION_DENIED` | The login lacks the required permission |
| 10 | `PARTIAL` | Some batches succeeded and some failed |
| 11 | `UNSUPPORTED` | gosqlpackage, or the version or edition of the server, does not support it |
| 130 | `CANCELLED` | Ctrl+C or SIGINT |
