# Unverified

Checks that could not be run.

- Azure SQL Database and Managed Instance: untested (`docs/plan.md` S4).
- Import into Azure: the service tier of `CREATE DATABASE`, and logins, made in `master` with
  `EXEC ('CREATE LOGIN …')`, are only tested against a fake server.
- Memory-optimized tables in Azure: that a package from there has no filegroup for them, and that a database there needs none (`dac/ddl/storage.go`).
- A contained database and user, and a user of Microsoft Entra ID: the statements of
  `dac/ddl` were not run, only compared with those of Microsoft's Script.
- `catalog.Read` of a contained database (its languages, users with a password), of a user of Microsoft Entra ID,
  and of Azure SQL Database, where the login of a user is left out.
- What `catalog.Read` refuses but was not seen: change data capture, Stretch Database, data retention, external tables, file formats,
  libraries, languages and streams, event sessions of Azure SQL Database, an index on an expression, and the options that only a
  contained database has. The queries run; no database had one.
- The program has not been run on Windows or macOS.
- Signing in with Windows authentication, Kerberos or Microsoft Entra: only the refusals
  were seen, there being no domain or tenant to test with.
- What Extract writes of `OPTIMIZED_LOCKING` in Azure, where it is always on: `catalog.Read` leaves it out there.
- The scoped configuration `LEDGER_DIGEST_STORAGE_ENDPOINT`, which the server takes only with an Azure storage account: refused. The versions in which the
  others came (`configurations` in `dac/ddl/options.go`) are from Microsoft's documentation, but for what 2017 and 2025 have.
- A script for Azure SQL Database: only the statements in place of `USE` were read through. The backup of `BackupDatabaseBeforeChanges` in a script: the path that it makes was seen on 2025, the `BACKUP` itself not run.
- A script in SSMS in its SQLCMD mode: all runs were with the ODBC `sqlcmd` 18.
- Registration in Azure SQL Database: that it is in `master` there, as its procedures suggest (`registry` in `dac/register.go`).
- Registering, and reading a registration, with a login that is neither `sysadmin` nor the owner: `ErrRegistrar` was written from the text of the procedures in `msdb`.
- Whether Microsoft's Publish looks for drift with `CreateNewDatabase=True`.
- `Plan.Run` in Azure SQL Database: a new database with its service tier, logins in `master`, and that it refuses single-user mode and a backup, by its documentation.
