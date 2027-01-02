# Settled: do not re-raise

Decisions about the design are in `docs/plan.md` § Decisions the plan makes and
§ Settled questions. Others and accepted limitations go here.

- **The command-line reader is hand-written**: Microsoft's syntax, as observed.
- **A password may be given on the command line** (`docs/plan.md` S1).
- **From SQL Server 2016, a sequence that gave only its first value starts again
  with it**: the package does not tell it from an unused one.
- **A boundary value with a fraction of a second is written whole**, where Microsoft's
  Extract drops the fraction and so moves rows to another partition. Their Script then
  sees a difference between such a function and our package of it. The same for the value of an
  extended property.
- **The current value of a sequence beyond 2^96 is not in the package**, as in Extract's: it starts
  again with its first value.
- **Our packages say less than Microsoft's of what modules depend on**: not the server's own types and
  procedures, temporary tables, CTEs, table variables (`DynamicObjects` too) and the columns of `CHANGETABLE`, nor which column a
  view's column comes from. That needs a T-SQL parser. Script finds no difference, and no order of
  creation rests on it.
- **What the Query Store has gathered is not schema**: forced plans and query hints are neither in the package nor refused.
- **That `public` may no longer read a view in `sys` is not seen when it was a `REVOKE`**, only as a `DENY`: every new
  database grants these, and the catalog does not have what was taken away.
- **Export refuses a table with a column that the login sees masked**, where Microsoft's only warns and exports the masks. The server masks what we convert a
  column to, which gives no value of its type, and a package of masks is a loss. The login needs `UNMASK`.
- **Compare sees some things that Microsoft's Script does not** (`deviations` in `dac/compare/cases_test.go`): a literal that changed its case only, that a
  constraint is not trusted, the SID of a login and a login that is gone. That "no compression" is written out and made-up names of disabled constraints are no difference.
- **Compare does not see that only the order of an ordered columnstore index changed**: Microsoft's packages do not have it, so each would differ from its own database.
- **Publish keeps what something that stays needs, and says so** (`Plan.Kept`), where Microsoft's drops or alters that too: with `DoNotDropObjectTypes=Views` it drops the views of a
  table that goes, with `Tables` the columns of a type or function that goes, and with `DropConstraintsNotInSource=True` the full-text index on the key. Data is lost there that the options were to protect.
- **Publish puts back what only the target has when it takes it off around a change**, such as an index on a column or a permission on a view. Microsoft's Publish loses it, also with
  `DropIndexesNotInSource=False`, and leaves a view that was bound to the schema unbound.
- **A module that is bound to the schema and in the way is dropped and created again**, with its indexes, permissions and properties, where Microsoft's alters it twice: once without
  `SCHEMABINDING`, for which its text would have to be rewritten.
- **A module that only the target has is not refreshed**, as with Microsoft's, nor one with a signature, which `sp_refreshsqlmodule` drops without a word. The first may read a column that is gone, and the server refuses it then.
- **With a user or role go the permissions that they granted, and those on them**, also without `DropPermissionsNotInSource`: the server refuses the drop otherwise. Microsoft's drops only the members of a role.
- **Publish alters a table in place where Microsoft's makes it anew**, if the server can: another clustered key, versioning, the compression of a heap, a stored column that becomes computed.
  The rows stay where they are, and the result is the same to both tools.
- **A table that is made anew gets its indexes and keys after the rows**, where Microsoft's fills its clustered key in order.
- **Its identity goes on after the last value of the old one**, also if that row is gone; Microsoft's goes on after the highest that is left. Not for a memory-optimized table, for which the server has no `RESEED`.
  A `rowversion` gets other values, and change tracking starts again, as with Microsoft's.
- **The rows of a memory-optimized table wait in `gosqlpackage_rebuild`** while it is made anew, as it can neither be made in a transaction nor be renamed on 2016. They stay there if that fails, and what others write
  between the copy and the drop is lost. A disk table is locked all the time.
- **Masks are never copied for values**: without `UNMASK` the table is not made anew.
- **Nothing that needs a dropped column is dropped along silently**: an index that only the target has, with `DropIndexesNotInSource=False`, makes the plan an error.
- **An alteration that would take something unknown along is refused**: the signature of a module, or a permission that cannot be written when a schema gets another owner. Microsoft's loses both.
- **A sequence with another first value goes on where it was**, so that it gives no value twice. On 2016, which does not tell an unused one, that leaves one value out.
- **A login with another SID, or of another kind, is not altered**: a new one would lose its rights on the server.
- **On 2016 a new column `NOT NULL` whose default calls a function bound to its schema is refused**: the server ends the session over it.
- **Something new in the place of what stays is refused** before anything runs (`ddl.ErrInTheWay`). Microsoft's Script writes the `CREATE`, which fails.
- **`AllowUnsupportedObjects=True` of Export leaves out what no BACPAC can hold** (Windows users most), not only what ours cannot.
- **What Microsoft's has no guard for gets an alert only** (`Alert.Blocks`), also where values change without a word, such as a `datetime` that becomes a `date`: a command line that works has to go on
  working, as in S11. What it does guard is guarded also where nothing can be lost.
- **A guard asks for the number of rows too if a security policy is on the table**, which Microsoft's does not: a filter hides them from the guard, not from the `ALTER`.
- **The columns of a new period get their values from us**, so they have no guard; Microsoft's Publish stops if there are rows.
- **A smart default is a value of the new type**: an `int` that becomes a `varchar` gets an empty text, where Microsoft's gives `0`.
- **A computed column that becomes a stored one keeps its values**, as with Microsoft's: the table is made anew for it.
- **The DeployReport has our alerts too**, in our words: the kind `DroppedPart`, for what the defaults drop, and each `DataIssue` that Microsoft's lacks. A `PRIMARY KEY` or `UNIQUE` without a name is an item of its own.
- **A rename whose new name the source does not have is skipped**, where Microsoft's does it: the rows would stay under a name that nobody knows. So is one of an excluded object.
- **Renames that follow each other are done one by one**, not as one.
- **What a rename needs out of the way, and only the target has, comes back** if its text does not have the old name; otherwise it is refused, as with Microsoft's.
- **New constraints are checked before the triggers of the database are on again**, where Microsoft's does it after: one for `ALTER_TABLE` can refuse that.
- **The script switches off the triggers of the database by name**, where Microsoft's has `ALL`, so that one that was left out as not supported does not stay off. It can refuse the script.
- **A script that creates a database drops one of that name only with `CreateNewDatabase=True`**. Microsoft's does so also when the target was only not there when it was planned.
- **The pre- and post-deployment scripts are outside the transaction** of `IncludeTransactionalScripts`, as with Microsoft's, and our transaction ends at the first error with the script.
- **With `DeployDatabaseInSingleUserMode` all users are let in before the first full-text index**: the server fills none in that mode (7656).
- **A profile's target server has no effect beside `/TargetFile:`**, with a warning. Microsoft's takes the server.
- **A batch with a `$(` that is no variable goes to the server as a literal** in `EXEC`, as sqlcmd would ask for its value. Microsoft's Script writes it as it is, and fails.
- **Import drops what only the database that is there has, as Microsoft's does**, and lists it (`ImportResult.Dropped`). There is no option against it, as there is none there. What we do not know, such as a
  certificate, stays, where Microsoft's drops it.
- **Modules with a signature are still refused, or lose it with `AllowUnsupportedObjects=True`**: a signature needs its certificate or key, which are for later, and what Extract writes of one cannot be
  deployed by Microsoft's either (SQL74502).
- **Routes are left alone as Microsoft's leaves them**: created if the target has none of that name, never altered or dropped, and no difference if only the target has them. Extract warns that it loses them, where Microsoft's is silent.
- **A service keeps its conversations when its contracts change**: `ALTER SERVICE`, where Microsoft's drops and creates it. A contract with other messages is taken out of the services that have it and put back, so that
  only its own conversations end, for which there is an alert.
- **Publish stops if the target is no longer as it was when the plan was made** (`ErrChanged`), also for a grant or a statistic. What goes with the rows, such as the last value of a sequence, does not count.
- **A failed or cancelled Publish opens the database to all again and switches its triggers on**. The transaction that is open is rolled back, and nothing else is undone.
- **`LongRunningCommandTimeout` is the limit of each statement that Publish runs**, and of the package's scripts, as any of them can go through rows; `CommandTimeout` is for reading the catalog and for the guards.
- **With `CreateNewDatabase=True`, `BackupDatabaseBeforeChanges` backs up the database that goes**. The script has no backup then.
- **A package's script that leaves a transaction open ends Publish with an error**: what it did would be rolled back without a word. So does a pre-deployment script that ends with `SET NOEXEC ON`. After either script the settings of the
  session and its database are ours again; its temporary tables stay.
- **What is wrong with the sqlcmd commands of a package's script is an error before anything runs**, `:r` and a variable without a value among them. `:on error ignore` has no effect: Microsoft's goes on then, but fails at the end all the same.
- **Publish refuses to replace rows that others refer to before it changes anything**, where Microsoft's ends half way; and it empties the tables in one transaction, which needs room in the log for a `DELETE` of a large table that a foreign key
  names. New constraints are checked after the rows, where Microsoft's checks them over the rows that go.
- **`PreserveIdentityLastValues=True` counts in Publish too**, for the tables whose rows are replaced, and for all of a new database. Microsoft's Publish passes over it.
- **DriftReport has whole objects where Microsoft's has parts of them** (`docs/format.md` § Registration and drift): the queue rather than its columns, the columnstore index rather than columns without a name; no columns of views. What Microsoft's
  does not count is only in the answer (`others`), and does not block: a command line that works has to go on working.
- **A registration has no more than one of Microsoft's**: not the login of a user, so that another one is no drift. Its tool sees drift in it otherwise. The history in `msdb` is not written.
- **A view `FOR SYSTEM_TIME ALL` is drift to the one tool when the other registered the database**, as Microsoft's loses the clause. Registering again settles it.
- **Nobody looks for drift with `CreateNewDatabase=True`**: the database goes anyway.
- **Message types let go of a schema collection that is made anew** (`VALIDATION = NONE`), and hold it again afterwards.
- **A queue whose activation procedure is gone is refused** by what creates it: the server takes none that is not there.
- **`VerifyDeployment=False` and `TreatVerificationErrorsAsWarnings=True` have no effect but a warning**: Microsoft's then loses what only the target has, where ours puts it back or refuses.
