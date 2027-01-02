# Unverified

Checks that could not be run. Those that need Azure are in § Azure.

- A contained database and user, and a user of Microsoft Entra ID: the statements of
  `dac/ddl` were not run, only compared with those of Microsoft's Script.
- `catalog.Read` of a contained database (its languages, users with a password) and of a user of Microsoft Entra ID.
- What `catalog.Read` refuses but was not seen: change data capture, Stretch Database, data retention, external tables, file formats,
  libraries, languages and streams, event sessions of Azure SQL Database, an index on an expression, and the options that only a
  contained database has. The queries run; no database had one.
- Publish of rows into a table that is replicated or tracked by change data capture (`delete` in `dac/replace_rows.go`): the server truncates neither, so a `DELETE` is used.
- The program and its tests have not been run on macOS, there being none to run them on. They build, and `go vet` is clean, for both of its architectures. Of interest: `go test ./...`, Ctrl+C, and the sign-in without a user (Kerberos).
- On Windows (W52) what was not run: the arm64 program, and of the live tests those of `dac` on 2016, those of the packages below `dac`, and in `dac` `TestLiveScript…` (no `sqlcmd` there), `TestLivePlan…`, `TestLiveAlter…`, `TestLiveLoad…` and a few more.
- Signing in with Windows authentication, Kerberos or Microsoft Entra: only the refusals
  were seen, there being no domain or tenant to test with.
- The scoped configuration `LEDGER_DIGEST_STORAGE_ENDPOINT`, which the server takes only with an Azure storage account: refused. The versions in which the
  others came (`configurations` in `dac/ddl/options.go`) are from Microsoft's documentation, but for what 2017 and 2025 have.
- The backup of `BackupDatabaseBeforeChanges` in a script: the path that it makes was seen on 2025, the `BACKUP` itself not run.
- A script in SSMS in its SQLCMD mode: all runs were with the ODBC `sqlcmd` 18.
- Registering, and reading a registration, with a login that is neither `sysadmin` nor the owner: `ErrRegistrar` was written from the text of the procedures in `msdb`.
- Whether Microsoft's Publish looks for drift with `CreateNewDatabase=True`.

## Azure

For who tests it (`docs/plan.md` S4). Nothing here was ever run against Azure. Delete a line when it holds; a bug goes to `docs/open-threads.md`.

**Needed**: a logical server of Azure SQL Database where databases may be made, one of them Premium or Business Critical for memory-optimized tables; a Managed Instance; Microsoft's sqlpackage (170.4 made the corpus).
Only databases made for this, never one that is in use. The `livedb` tests do not run there as they are: they go from one database to another with `USE`, which Azure SQL Database refuses, and take the version 12 that both
report for that of the corpus. So this is by hand, with the built program and `dac/testdata/packages/17`.

**The judge** of each "no difference" is Microsoft's: `sqlpackage /a:Script` from the package to the database with the properties in `strict` (`dac/internal/oracle/oracle.go`) plans nothing. Then ours too: `/a:Compare` says `equal: true`.
Rows: Microsoft's Export of both databases, the parts compared as sorted rows (`docs/plan.md` § Verification).

### Azure SQL Database

Signing in:

1. A SQL login, in `master` and as a contained user of the one database, which cannot open `master`: Export, Extract, and Publish to a database that is there.
2. Microsoft Entra: `/AccessToken:`, and in a connection string each of `Active Directory Default`, `Password`, `Integrated`, `Service Principal` and `Managed Identity`, with and without `/TenantId:`. A wrong secret is `AUTH_FAILED` (4).
3. A client that the firewall of the server refuses, and a serverless database that is paused: which code and hint come.

Reading:

4. Extract of a database made by Microsoft's Publish of `schema`, `types`, `names`, `heads` and `memory.dacpac`: `model.xml` against that of Microsoft's Extract. Of interest: the platform (`SqlAzureV12`), the compatibility level,
   `OPTIMIZED_LOCKING`, which is always on there and which we leave out, the Query Store, and the filegroup for memory-optimized tables, which there should be none of.
5. A user of a login, a contained user with a password and a user and a group of Microsoft Entra ID: we leave out the login of a user, as it is in `master`. What does Microsoft's Extract write?
6. Each query of `catalog.Read` with a login that is `db_owner` only, and that nothing is refused that Microsoft's takes: an event session of the database, an external table, a ledger table, `LEDGER_DIGEST_STORAGE_ENDPOINT`.
7. Export of it, also with `/p:SnapshotIsolation=True`: Microsoft's Import takes the file, to Azure and to SQL Server 2025; rows equal.

Import:

8. `empty`, `names`, `schema`, `types` and `memory.bacpac` into a database that is not there, and `schema` into an empty one that is: no difference, rows equal. `memory` needs no filegroup (`dac/ddl/storage.go`).
9. `/p:DatabaseEdition=`, `/p:DatabaseServiceObjective=` and `/p:DatabaseMaximumSize=`, alone and together: `DATABASEPROPERTYEX` has them. `CREATE DATABASE` can take minutes: `/p:LongRunningCommandTimeout=` is its limit.
10. A login of the package is made in `master`, with its SID, by `EXEC ('CREATE LOGIN …')`, and one that is there is left alone.
11. `attributes.bacpac` is `UNSUPPORTED`, for its filegroups; with `/p:AllowUnsupportedObjects=True` the rest arrives.
12. The time of Import and Export against Microsoft's, and what happens when the service tier throttles or the connection breaks: an error with its code, never a database that looks whole.

Publish, Script and DriftReport:

13. `schema.dacpac` to a new database, and to one that is there; a second Publish plans nothing. So also with `/p:IncludeTransactionalScripts=True`.
14. Some of the pairs of `dac/testdata/alter.sql`: Publish from the first to the second, with rows; a table that is made anew among them. The guards: a change that loses rows is `BLOCKED`.
15. Script for a database that is there: it has a check of `DB_NAME()` in the place of `USE`; `sqlcmd -d <database> -b` runs it. One for a new database is `UNSUPPORTED`.
16. `/p:CreateNewDatabase=True` over a database that is there: it is dropped and made again.
17. `/p:DeployDatabaseInSingleUserMode=True` and `/p:BackupDatabaseBeforeChanges=True`, which Azure SQL Database refuses by its documentation: an error before the first change? What does Microsoft's do?
18. Publish with pre- and post-deployment scripts, and with the triggers of the database off: `dac/run.go` sends `USE` with the name of the database it is in, which has to be allowed.
19. `/p:RegisterDataTierApplication=True`, then `/a:DriftReport`: we look for the registration in `master` (`registry` in `dac/register.go`), as its procedures suggest. Microsoft's DriftReport reads ours, and ours Microsoft's.
20. Compare with expressions that differ in their text only: the `#temp` tables and the catalog of `tempdb` (`dac/compare/trial.go`) need no more than `db_owner`.

### Managed Instance

Taken for the newest SQL Server, whatever version it reports (`dac.PlatformOf`).

21. Steps 4, 7, 8, 13, 14 and 19 (there in `msdb`), and `fulltext`, `broker` and `options.dacpac`, which an instance can have. `options` sets what it may refuse, such as the recovery model.
22. A filegroup, with a file without a path: we write one from `InstanceDefaultDataPath` (`filegroup` in `dac/ddl/storage.go`), and an instance takes none. The same for the one of memory-optimized tables in Import.
23. `/p:BackupDatabaseBeforeChanges=True`: an instance has no backup to disk, only to a URL.
24. An instance whose update policy is that of 2022: an object that only 2025 has is refused by the server, not by us. Is it before the first change?
25. A Windows login and a login of Microsoft Entra ID with its user: Extract and Publish.
