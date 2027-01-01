# Unverified

Checks that could not be run.

- Azure SQL Database and Managed Instance: untested (`docs/plan.md` S4).
- Import into Azure: the service tier of `CREATE DATABASE`, and logins, made in `master` with
  `EXEC ('CREATE LOGIN …')`, are only tested against a fake server.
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
