# Command line

`gosqlpackage` takes the command line of Microsoft's sqlpackage, so that one
which works there works with `gosqlpackage` in its place. Today the actions are
`Extract`, `Import` and `Inspect`, which is ours; the others are read and checked in full, then
refused (exit 2) until their step of `docs/plan.md`.

## Syntax

- A parameter is `/Name:value`, `-Name:value` or `--Name:value`, by its name or
  short name, in any case. The dashes are for Git Bash on Windows, which rewrites
  a word that starts with a slash as a path. A switch is `:True` or `:False`,
  alone for true, or `/Quiet+` and `/Quiet-`.
- `/p:Name=Value` is a property, `/v:Name=Value` a SQLCMD variable. Of a variable
  given twice the first value counts, as with Microsoft's, with a warning; any
  other parameter given twice is an error, as is an unknown one.
- What gosqlpackage knows but does not support is accepted at its default and refused at
  any other value. `/ThreadMaxStackSize:` and `/p:Storage=` are accepted
  without effect, with a warning.
- With `/SourceFile:`, a source connection string, or a source server and database
  together, is an error. Any other source parameter, and beside `/TargetFile:` any
  target one but the database's name, has no effect and gives a warning. A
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

The rules for the actions that need a server.

- **Sign-in.** `/SourceUser:` with a password is a SQL Server login. Without a user it is
  Windows authentication: that of the session on Windows, Kerberos (`kinit`) elsewhere.
  `/AccessToken:` is for Microsoft Entra, and not beside a login.
- **Encryption** is on by default and the certificate is checked, as with Microsoft's:
  `/SourceTrustServerCertificate:True` for a self-signed one, `/SourceEncryptConnection:Optional`
  for none beyond the login.
- **A connection string** is one of Microsoft.Data.SqlClient: its keywords and synonyms,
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
the schema of a database, without rows (`/p:ExtractAllTableData=` and `/p:TableData=` are refused until W22).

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
- `/p:CommandTimeout=` is for each query. `/MaxParallelism:`, `/p:LongRunningCommandTimeout=` and `/p:TempDirectoryForTableData=`
  change nothing: one session reads it all.

Record: `file`, `database`, `name`, `version`, `platform`, `objects`. Set: `objects` (`type`, `count`).

**With `/SourceFile:<file>.dacpac`** it unpacks that into the folder `/TargetFile:`, with a script `model.sql` that creates the
schema; no server, and no property applies. A file that is there is never replaced (`BLOCKED`), as with Microsoft's.
What gosqlpackage has no T-SQL for is in a comment at the head of the script, and in the set `unsupported`.
Logins and contained users have in the script the password that is in the package. Record: `file`, `folder`. Set: `files` (`name`).

## Import

`gosqlpackage /Action:Import /SourceFile:<file>.bacpac /TargetServerName:… /TargetDatabaseName:…`:
a database made from a BACPAC, its constraints as trusted as those of the source.

- **The database** is made with the collation of the package. One that is there is taken when it
  has no objects, and keeps its collation; users, schemas and types may be there, but none
  that the package has too. Anything else is `BLOCKED` (7).
- **What gosqlpackage cannot create in full** is `UNSUPPORTED` (11), all of it in the set
  `unsupported` (`type`, `object`, `problem`), before anything is changed.
  `/p:AllowUnsupportedObjects=True` leaves it out, with its rows and what needs it.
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
