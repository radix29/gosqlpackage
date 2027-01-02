# DACPAC and BACPAC: what the formats are

Research for `docs/plan.md`, 2026-12-31. Every claim is marked:

- **[D]** documented by Microsoft (source in § Sources).
- **[O]** observed: in a package written by Microsoft's sqlpackage 170.4.83.3,
  or in what that tool did with a package we altered. Source databases were
  disposable ones on SQL Server 2016 SP3, 2017 and 2025.
- **[I]** inferred; to be proved by the step that depends on it.
- **[T]** reported by a third-party project, not checked here.

Nothing here comes from decompiling DacFx, and implementation work must keep to
that: the tool is a black box we feed and observe.

## Published specifications

- **[MS-DACPAC] does not describe today's files.** [D] It covers the DAC 1.x/2.x
  XML (namespaces `…/RelationalEngine/Serialization/2009/08`, `2010/11`,
  `2011/03`, root element `Instances`; SQL Server 2008 R2 and 2012 era).
  Current packages use root `DataSchemaModel` in
  `http://schemas.microsoft.com/sqlserver/dac/Serialization/2012/02`. [O]
- [MS-DPDACPAC] is an overview of the same older format. [D]
- `schemas.microsoft.com/sqlserver/dac/Serialization/2012/02` returned no
  schema document when fetched. [O] Microsoft's `dacpac.xsd` (2012, "all rights
  reserved": not copied here) is in `tests/fixtures` of
  [rust-sqlpackage](https://github.com/bethmaloney/rust-sqlpackage). It gives the
  structure of the XML parts, not the names of element types and properties.
- No Microsoft document was found for `model.xml`'s vocabulary, `Origin.xml`,
  or the row encoding. The bcp native-format page describes bcp, and **the
  BACPAC encoding differs from it** (§ Row data).
- `github.com/microsoft/DacFx` (MIT) holds the Microsoft.Build.Sql project SDK,
  templates and release notes, not the source of DacFx or sqlpackage. [O]
- The public API reference (`Microsoft.SqlServer.Dac.Model`) is the best
  documented source for object types, property names and enum numbers. The
  numbers match the XML where checked: `PermissionType` Select 2, Connect 1035,
  Execute 1070, ViewDefinition 1088. [D][O]

## Container

A zip in Open Packaging form. [O]

| Part | dacpac | bacpac | Contents |
|---|---|---|---|
| `model.xml` | yes | yes | the schema |
| `DacMetadata.xml` | yes | yes | `DacType`: `Name`, `Version` (bacpac: `0.0.0.0`), optional description |
| `Origin.xml` | yes | yes | provenance, versions, checksum |
| `[Content_Types].xml` | yes | yes | `xml` → `text/xml`; bacpac adds `BCP` and `BIN` → `application/octet-stream`, `rels` |
| `_rels/.rels` | no | yes | two relationships per data file, types `table=<name>` and `schema=<name>` |
| `Data/<schema>.<table>/TableData-NNN-MMMMM.BCP` | optional | yes | rows |
| `Data/<schema>.<table>/BlobData-<GUID>.BIN` | [I] | yes | one large binary value (§ Files and sizes) |
| `predeploy.sql`, `postdeploy.sql` | optional | no | deployment scripts |
| `refactor.xml` | optional | no | rename log |

- XML parts are UTF-8; some start with a byte-order mark. Deflate. [O]
- Table folder names are percent-encoded: `dbo.[we ird.$%/x]` →
  `dbo.we%20ird.%24%25%2Fx`. [O]
  All but ASCII letters, digits and `-_.~` is encoded, as UTF-8 bytes. [O]
- **A folder does not name its table**: `[a.b].[c]` and `[a].[b.c]` share
  `a.b.c`. Export fails when both have rows; with one, only `_rels/.rels` tells
  whose they are. [O]
- **A table with no rows has no folder.** [O]
- **Export fails when two tables with rows differ only in case** (`dbo.Item`,
  `dbo.ITEM`): "Bacpac package part already exists". [O]
- `BlobData` files have no relationship. [O]
- `Script` accepts a package without `DacMetadata.xml`, with parts it does not
  know, with folder entries, with `origin.xml` for `Origin.xml`, and with a
  lower-case checksum. Without `[Content_Types].xml` it finds no part at all. [O]
- `_rels/.rels` may be empty: Import still loaded every table. We write it
  anyway. [O]
- Part order in the zip does not matter; Go's `archive/zip` output, both
  streamed (data descriptors) and `CreateRaw` with pre-compressed data, is
  accepted. [O]
- `predeploy.sql`, `postdeploy.sql` and `refactor.xml` are the names a
  project-built package uses; hand-added to an extracted package they were
  honoured too, SQLCMD variables included. Content types gain `sql` →
  `text/plain`. In `refactor.xml` the root `Operations` has **no namespace**
  while each `Operation` has the 2012/02 one. [O]
- Zip64 for entries or archives over 4 GiB: expected to work, not tested. [I]

### Origin.xml

`DacOrigin` holds `PackageProperties` (`Version` 3.0.0.0 for most dacpacs, 3.1.0.0
for a bacpac, a project-built package and the corpus's `14/server.dacpac`; `ContainsExportedData`; `StreamVersions` with
`Data` 2.0.0.0 and `DeploymentContributors` 1.0.0.0), `Operation` (identity
GUID, start, end, product name, version, schema), `Server` (`@@VERSION` text and
`ObjectCounts`), `ExportStatistics` (`SourceDatabaseSize`,
`TableRowCountTotalTag`), `Checksums`, `ModelSchemaVersion`. [O]

- **A DACPAC with rows says `ContainsExportedData` false**, at `Version` 3.1.0.0. With true, Publish refuses it: "Cannot create a DAC package from
  a file that contains exported data". A bacpac has true also without a row. [O]
- **The checksum is mandatory and enforced**: upper-case hex SHA-256 of the raw
  `model.xml` bytes. Wrong: "calculated checksum … is different". Absent:
  "missing or corrupted". [O]
- Only `model.xml` has a checksum. **Row data has none.** [O]
- **`ProductVersion` has two to four numbers with dots, or is absent**: with `1`, `v1.2` or `1.2-rc1` the package is refused,
  "missing or corrupted". `ProductName` is free. [O]
- `ObjectCounts` counts the parts of elements too, but for the types that end in `Specifier`, `SqlIndexedColumnSpecification` and
  `SqlDynamicColumnSource`. `SourceDatabaseSize` is in KB: the pages of `sys.allocation_units` and the whole size of the log files. [O]
- No signature or secret is involved, so any tool can write a valid package. [O]

## model.xml

```xml
<DataSchemaModel FileFormatVersion="1.2" SchemaVersion="3.5"
  DspName="Microsoft.Data.Tools.Schema.Sql.Sql170DatabaseSchemaProvider"
  CollationLcid="1033" CollationCaseSensitive="False" xmlns="…/2012/02">
  <Header>…</Header>?
  <Model> <Element Type="SqlTable" Name="[dbo].[T]"> … </Element> … </Model>
</DataSchemaModel>
```

A generic graph, not a schema per object type. [O]

- `Element` (`Type`, `Name`, sometimes `Disambiguator`) holds `Property`,
  `Relationship`, `Annotation`, `AttachedAnnotation`.
- `Property` is `Name` + `Value` attribute, or a `<Value>` child with CDATA for
  scripts, carrying `QuotedIdentifiers` and `AnsiNulls` for module bodies.
- `Relationship` holds `Entry`s, each a nested `Element` or a `References`
  (`Name`, `ExternalSource="BuiltIns"` for system types, `[dbo]`, `[PRIMARY]`).
- `DspName` tracks the platform: `Sql130` (2016), `Sql140`, `Sql170` seen;
  `SqlAzureV12` for Azure SQL Database [T].
- **`SchemaVersion` rises with the features used**: the same tool wrote 2.9,
  3.3, 3.5 and 3.6 for different databases. A 3.5 model relabelled 2.9 was
  accepted; 9.9 was refused as "not supported". [O]
- Most defaults are left out: `IsNullable` appears only when `False`, a clustered
  primary key has no `IsClustered`; table types reverse both. [O] The table of
  defaults is the tags in `dac/model/views_*.go`; written out in full, they
  make no difference to `Script`. [O]
- `Script` refuses a property name that its element type does not have, so it can
  check a name. [O]
- `Header` holds `CustomData` (`Category`) with `Metadata` name and value:
  `AnsiNulls`, `QuotedIdentifier`, `CompatibilityMode`, `SqlCmdVariables`. Only
  the project-built package had one; a variable's default was **not** carried. [O]
  A reference to another project is there too, `Category="Reference"
  Type="SqlSchema"` with `FileName` (the **absolute path on the build host**),
  `LogicalName` and `ExternalParts` (`[$(ShopDb)]`). [O]

### Observed element types

Schema objects: `SqlTable`, `SqlSimpleColumn`, `SqlComputedColumn`,
`SqlColumnSet`, `SqlTypeSpecifier`, `SqlXmlTypeSpecifier`,
`SqlVectorTypeSpecifier`, `SqlPrimaryKeyConstraint`, `SqlUniqueConstraint`,
`SqlForeignKeyConstraint`, `SqlCheckConstraint`, `SqlDefaultConstraint`,
`SqlIndex`, `SqlColumnStoreIndex`, `SqlXmlIndex`, `SqlSpatialIndex`,
`SqlIndexedColumnSpecification`, `SqlDataCompressionOption`, `SqlStatistic`,
`SqlView`, `SqlProcedure`, `SqlScalarFunction`,
`SqlInlineTableValuedFunction`, `SqlMultiStatementTableValuedFunction`,
`SqlScriptFunctionImplementation`, `SqlSubroutineParameter`, `SqlDmlTrigger`,
`SqlDatabaseDdlTrigger`, `SqlUserDefinedDataType`, `SqlTableType` (with its own
`SqlTableType…` children), `SqlSequence`, `SqlSynonym`, `SqlSchema`, `SqlRole`,
`SqlRoleMembership`, `SqlUser`, `SqlPermissionStatement`,
`SqlExtendedProperty`, `SqlPartitionFunction`, `SqlPartitionScheme`,
`SqlPartitionValue`, `SqlFilegroupSpecifier`, `SqlXmlSchemaCollection`,
`SqlSecurityPolicy`, `SqlSecurityPredicate`, `SqlRule`, `SqlDefault`,
`SqlMessageType`, `SqlContract`, `SqlQueue`, `SqlService`,
`SqlRemoteServiceBinding`, `SqlBrokerPriority`, `SqlRoute`,
`SqlApplicationRole`, `SqlSelectiveXmlIndex`, `SqlDatabaseOptions`. [O]

### Details that will bite

- **Module text is split.** `BodyScript`/`QueryScript` holds what follows `AS`;
  the `CREATE … AS` head is in a `SysCommentsObjectAnnotation`
  (`HeaderContents`, `FooterContents`, `Length`). With it, the original text is
  replayed; without it, DacFx regenerates a head from the model. [O]
- Parameters, their defaults, and a multi-statement function's returned table
  are modelled apart from the text. The catalog does not expose T-SQL parameter
  defaults, so **the head must be parsed**. [O]
- **Nor does it have the expressions of a returned table's computed columns**: the
  `definition` in `sys.computed_columns` is NULL. The model has them as written, without a
  comment behind them. [O]
- The head ends behind `AS`, which a function can leave out: then behind its `RETURNS` or
  `WITH` clause. That of an inline function ends behind `RETURN`. `FooterContents` is only
  of a view and an inline function: the semicolons at the end, or `WITH CHECK OPTION`, and
  all behind them. A comment with nothing behind it stays in the body. [O]
- `CreateOffset` is where `CREATE` begins, in UTF-16 units, if not at 0. `StartLine` and `StartColumn` are 1. [O]
- After `ALTER PROC DBO.palter`, Extract names the procedure `[DBO].[PAlter]`. We write `[dbo]`. [O]
- An encrypted module has `IsEncrypted`, a made-up body and an `UndeployableElementAnnotation`. [O]
- Extract leaves out the procedures and functions of the diagrams as it does their table. [O]
- `Script` ends with a failed cast when the clauses of an equal edge constraint are in another order. [O]
- A default is as written (`- 1`, `{d '2024-01-02'}`, `abc`), `NULL` included. [O]
- **`IsInline` is `True` for `INLINE = OFF` too**; only the head has which it is. [O]
- The catalog has no `RECOMPILE` for a procedure `FOR REPLICATION`; a `cursor` parameter is an
  `int` there, with `is_cursor_ref`. [O]
- System-named constraints are elements with no `Name`; the real name sits in a
  `SqlInlineConstraintAnnotation`, tied to its column or table by
  `Disambiguator`. [O]
- An identity column records its current value (`OnlinePropertyAnnotation`
  `[LastValue]`), a sequence its `[CurrentValue]`. [O]
- An unresolved reference is a `PersistedResolvableAnnotation`; one `Entry` can
  hold several, one for each kind of object it could be. An `Entry` can be
  empty: a dependency without an element. [O]
- **Line ends in a script are kept raw inside the CDATA**, CR LF and lone CR
  alike, and Publish restores them. In an attribute they are `&#xD;&#xA;`. An
  XML reader that normalises line ends, Go's `encoding/xml` among them, loses
  them. White space at the end of a module is dropped. [O]
- A control character is written as `&#x1;`, outside the CDATA
  (`]]>&#x1;<![CDATA[`), which XML 1.0 forbids and Go refuses. `]]>` is split into two
  sections. Half a surrogate pair in a module makes Extract fail. [O]
- `Length` counts the UTF-16 units of `HeaderContents` + body +
  `FooterContents`. [O]
- A reference is spelled as its target is declared, also in a project whose
  source spells it otherwise. [O]
- **An absent `Scale` is 0**, not the type's default: `datetime2` has `Scale="7"`,
  `datetime2(0)` has none. [O]
- **A module that was renamed, or moved to another schema, has its present name in
  `HeaderContents`**, which the server's own text does not: `dbo.[NewProc]`, and
  `[s].P` for one made without a schema in another than `dbo`. So has a trigger the
  present name of its table, both parts of it: `[dbo].[T]`. A name without a schema stays so
  in `dbo`. Of the module's own name only the part that changed is replaced. [O]
- The order of a database trigger is an `Order` for each event (1 first, 2 last),
  that of a DML trigger `InsertOrderRestriction` and its like. An event has its number
  in `sys.trigger_event_types`; Extract leaves out those from 297 on, without a word. [O]
- `BoundTargets` of a rule or a default has every column that has the binding, also
  one that took it over from its type. A comment after the expression is lost, and so
  is whether `QUOTED_IDENTIFIER` was off. [O]
- A sequence that was used has a `[LastUsedValue]` beside its `[CurrentValue]`, but not
  on 2016. Unused, its current value is its start value. MS's Import and Publish carry
  it over, but leave an exhausted sequence unused. [O]
- A numbered procedure (`dbo.P;2`) is an `SqlProcedure` `[dbo].[P].[2]` with a
  `ParentProc`. [O]
- An absent sequence `StartValue` is the server's default, the lowest value of an
  ascending sequence and the highest of a descending one. [O]
- An automatic spatial grid has no `Tessellation` and four densities of 0; a
  manual one leaves out densities of `MEDIUM`. [O]
- `RetentionUnit` is numbered as in `sys.tables`: 3 day to 6 year. [O]
- Whether an absent `QueryStoreDesiredState` is off or on depends on the
  platform. An absent `ServiceBrokerOption` is `DISABLE_BROKER`. [O]
- **Extract loses, without a word**: that a unique constraint is disabled, and
  its compression then; that an index inside a table type is clustered, its filter, `IGNORE_DUP_KEY`, and that a column is
  only included (it becomes the first of the key); `ANSI_PADDING OFF` of a column; the collation of a partition
  function's parameter; `SUPPRESS_MESSAGES`, `PERSIST_SAMPLE_PERCENT`, `AUTOGROW_ALL_FILES`, `MIXED_PAGE_ALLOCATION`,
  `AUTOMATIC_TUNING`, incremental statistics of a unique constraint (not of a primary key), `ALLOW_ENCRYPTED_VALUE_MODIFICATIONS`; the order of the columns of an ordered columnstore index;
  `SIZE_BASED_CLEANUP_MODE`, `WAIT_STATS_CAPTURE_MODE` and the capture policy of the Query Store; plan guides, database
  scoped credentials, that change data capture is on, the database's master key; and that a column of an alias type kept its collation when that of the database was changed. [O]
- **A scoped configuration but the usual four** is an element `SqlGenericDatabaseScopedConfigurationOptions`, when its value is not the
  default or the secondaries have one of their own, and the options refer to it. `GenericValueType` is 2, a word (`ON`, `WHEN_SUPPORTED`, also the
  `1` of `FULLTEXT_INDEX_VERSION`), or absent for an `int`. Without `GenericValue` there is only a `GenericSecondaryValue`. [O]
- **Microsoft's Import fails** on a read-only filegroup, which it makes read-only before the tables in it, and on a procedure with a `float16`
  vector, which it creates before it sets `PREVIEW_FEATURES`. Ours has both. [O]
- `TextInRowSize` is in bytes, 256 for `ON`. `XmlCompressionOptions` has a partition each, as `DataCompressionOptions`, also of an XML
  index, which takes its partitions from its table without a word of them. [O]
- **`OrderedColumns` is in the order of the table**, not of `ORDER (b, a)`: Microsoft's Publish makes another index of it. We write the order
  that counts; its `Script` sees no difference. [O]
- A vector in a table type has neither `Dimension` nor `BaseType`, and we refuse to create `vector(0)`. In a function's returned table
  the column has no type at all. `BaseType` 1 is `float16`. [O]
- Extract writes these, and we refuse them: `NonTransactedFileStreamAccess`, `FileStreamDirectoryName`, `IsFileStream`. `IsReplicated` of a table or a
  procedure is left out with a warning: the package has no publication. [O]
- With `QUERY_CAPTURE_MODE = CUSTOM` Extract writes `QueryStoreCaptureMode="4"`, which its own Publish refuses. [O]
- **A boundary value of a date type is written `'02/03/2024 04:05:06'`, month
  first**, so a session in German or `DATEFORMAT dmy` creates another partition
  function without an error. Extract also drops its fraction of a second. [O]
- `Filegroup` is written for all that is not in the default filegroup, and for an
  index in the default one when its table is elsewhere. `FilegroupForTextImage` is
  written even if it is the table's own; without it the texts are in the default
  one, where `CREATE TABLE … ON fg2` alone would not put them. [O]
- `MaskingFunction` has its quotes doubled, as in a literal; so has `sys.masked_columns`. [O]
- An XML index can have `FillFactor`, `IsPadded`, `DoAllowRowLocks`, `DoAllowPageLocks` and
  `IsDisabled`, a spatial one also `DoRecomputeStatistics`, `Filegroup` and `DataCompression`,
  a number and not a list of partitions. [O]
- `CellsPerObject` is left out when it is the server's default: 16, and 8 (geometry) or 12
  (geography) for an automatic grid. [O]
- Numbers are as .NET writes them: `1E-05`, `0.0001`, `10000000000000000`, `1E+17`. `Script` compares
  boundary values and XML schemas as text, line breaks included: an XML schema collection is indented by two spaces. [O]
  The lines of the latter end with CR LF when Microsoft's tool ran on Windows, and with LF elsewhere (both 170.4.83.3). Its DeployReport
  finds a package from Windows equal to the database, from Windows and from Linux, but two packages that differ so different. Ours takes all for equal. [O]
- A table with the extended property `microsoft_database_tools_support` (`dbo.sysdiagrams`) is left out,
  with its constraints. [O]
- An edge constraint that is disabled and has no name of its own stays without a `Name`. [O]
- Inside a table type the constraints are in the order unique, primary key, check, default, and
  `IsPersistedNullable` is there for a computed column that is not persisted too. [O]
- A `date` column has `IsMax="True"` in some packages; it means nothing. [O]
- A disabled constraint has a `Name` also when the server made it up; the inline
  annotation with the same name tells. Created again, the name is the user's. [O]
- `RetentionUnit="-1"` is written for an infinite temporal retention on 2017 and
  2025, not on 2016. [O]
- An XML schema collection is stored as the server's rewritten XSD. [O]
- Permission element names encode grant, permission, class, grantee, grantor and
  object: `[Grant.Select.Object].[app_role].[dbo].[dbo].[Customer]`. [O]
- `SqlLogin` and `SqlApplicationRole` have a `Password`: random text, new in each
  package, never the real one. The latter has a `DefaultSchema` if it is not `dbo`, unresolved if it is gone. [O]
- An extracted login has nothing else but `IsDisabled`; a Windows one has
  `IsMappedToWindowsLogin` and its language. Export refuses a Windows login (SQL71627). [O]
- **Only the `Name` of a permission or an extended property tells the class of its
  object** (`Schema` or `Role`, of one name). For a permission on anything but an object
  or a user the `Grantor` is left out, and only the `Name` has it: Microsoft's script
  then grants as the owner. [O]
- A grant `AS` another principal needs that one's grant option for the same permission on
  the same object, or on the table of the column. CONTROL does not do, nor the permission
  on the schema or the database (Msg 15151). [O]
- Lost by Extract: the owner of a table that is not its schema's, the owner of a fixed
  schema such as `db_datareader`, permissions on `sys` objects, and extended properties
  on the index of a key, unless the server made up its name: then the host is unresolved. The last value of a sequence
  beyond the largest .NET `decimal` too, 2^96 - 1. [O]
- **Extract fails on a permission on a security policy** ("Unable to cast object"). We write it as one on an object. [O]
- A column that is taken out of a permission on its table (`REVOKE SELECT ON t (a)`) is in the
  `ExcludedColumns` of that permission. [O]
- **Elements of different kinds can share a name**: a login and its user, a user and a schema, a type and a table, an index and a
  column. One has no `Disambiguator`; the others have one, and each reference to them repeats it. [O]
- A reference to a built-in schema or user has a `Type`, but only as the object of a permission. [O]
- `ChangeTrackingRetentionUnit` is 1 for minutes and 2 for hours, left out for days. A user of a certificate or a key has
  a `Certificate` or `AsymmetricKey` in the place of `IsWithoutLogin`. [O]
- A synonym's `ForObjectScript` is without the name of this database: `[dbo].[t]`, and `.[t]` for `db..t`. A target
  that is not there has two annotations, for `SqlTable` and `ISqlSynonymTarget`; without a schema and in another than
  `dbo` it has four. [O]
- The catalog has no dependencies of a security policy that is not schema-bound; Extract writes them all the same. [O]
- A default schema or a login that is not there, or that who extracts cannot see, is an unresolved entry. A user whose
  login was dropped has an `UndeployableElementAnnotation`. [O]
- An extended property on a constraint without a name uses the one the server made up, and the constraint
  then has it as its `Name`. The note of a key is on the table then, tied to the key. [O]
- An extended property's date is the text `'02/03/2024 04:05:06'` (month first), the type
  and the fraction lost. [O]
- `QueryStoreDesiredState` left out is off up to 2019 and read-write from 2022;
  `QueryStoreCaptureMode` and `QueryStoreMaxStorageSize` left out are `ALL` and 100 on
  every version. `CompatibilityMode` left out is the platform's own level. [O]
- A node or edge table's hidden index is there as `GRAPH_UNIQUE_INDEX_<32 hex>`,
  a new name in each database. [O]
- A key or included column of an index names a graph column `[dbo].[Likes].[$from_id]`.
  **A unique constraint or a statistic names the internal columns** (`graph_id_<hex>`,
  `from_obj_id_<hex>` and `from_id_<hex>`) in an unresolved entry, and Export refuses
  such a constraint (SQL71501). [O]
- The clauses of an edge constraint come in an order of the database's own, not that
  of its text: they are a set. [O]
- The `Columns` of a view with `SELECT *` over a temporal table have its hidden
  columns, which the view does not. [O]
- `rowversion`, not `timestamp`; geography is `[sys].[geography]`. [O]

### Service Broker, selective XML indexes, classifications

Extract on 2016, 2017 and 2025, and packages of projects. [O]

- Each kind of Service Broker has names of its own, so one name can be a user, a message type, a contract and a service
  (`Disambiguator`). Permissions and properties have the kind in their `Name`, as `[Grant.Send.Service]` and `[SqlMessageType].[m].[p]`; those of a queue are as of an object.
- `SqlMessageType`: `ValidationMethod` 2 empty, 3 well-formed, 4 valid by its `XmlSchemaCollection`; absent is none. `SqlContract`: its `Messages` have `SentBy`
  1 initiator, 2 target, 3 any. The message type `[DEFAULT]` is a built-in with `IsDefault`; the contract `[DEFAULT]` is `UseDefaultContract` of a service, and a built-in of a priority.
- `SqlQueue` has all its columns, the last one as a `date` with `IsMax`. `IsActivationOn` and `MaxQueueReaders` are there, also as `False` and 0, whenever there is an `ActivationProcedure`, which
  is unresolved if it was dropped. Who runs it is `IsOwner` or a `User`; `EXECUTE AS SELF` is `IsSelf` in a project and the user in a database. `Script` takes `IsSelf` for `dbo`. The owner is lost.
- `SqlBrokerPriority`: what is not there is `ANY`, and a `PriorityLevel` of 5.
- **Extract loses routes without a word**, with their permissions and properties, but with `ExtractApplicationScopedObjectsOnly=False`; a project has them. Publish creates one whose name is not there, and never
  alters or drops any, also with `DropObjectsNotInSource=True`.
- In the body of a module, `BodyDependencies` has the service after `FROM SERVICE`, the contract, the message type and the queue, but not the columns that `RECEIVE` takes. It does not find a queue behind a synonym.
- `SqlSelectiveXmlIndex`: the primary has `IsPrimary`, `XmlNamespaces` (no `Prefix` is the default one) and `PromotedPaths` with names `[s].[t].[index].[path]`, the secondary `UsingPrimarySelectiveXmlIndex` and
  `ForPrimaryPromotedPath`. Both can have the options of an index. **Microsoft's Publish writes the name of a path without brackets**, and fails on one with a space.
- A classification is `SensitivityLabel`, `SensitivityInformationType`, each with an `Id`, and `SensitivityRank` (0 none, 10 to 40) of a column. Without a rank the last is absent.
- A signature (`SqlSignature`) has an `UndeployableElementAnnotation`, and Microsoft's Script of that package fails (SQL74502).

What the server does: [O]

- A message type stays while a contract has it, a contract while a service or a priority has it, a queue while a service has it, a schema collection while a message type has it (6328), the user of a binding (33015) or of a queue (15136).
  The procedure of a queue can go, but none can be given that is not there (2812).
- Of a contract nothing can be altered but its owner, and that takes away the permissions on it, as on a message type, a service or a binding. `ALTER SERVICE` adds and drops contracts, and conversations go on. Microsoft's Publish drops the service for that.
- **`DROP CONTRACT` ends its conversations and deletes the messages that wait**, without a word. `ALTER SERVICE … (DROP CONTRACT …)` and another queue do not.
- Two priorities cannot be for the same contract and services (33303), nor two bindings for the same service (9619). A column takes one selective XML index (6379), which needs `QUOTED_IDENTIFIER ON` and takes its secondary ones along.
- `ADD SENSITIVITY CLASSIFICATION` writes over all of the one that is there. It survives `ALTER COLUMN` and `sp_rename`.

### Dependencies

`BodyDependencies` of modules, filtered indexes and predicates, `QueryDependencies` of views,
`ExpressionDependencies` and `CheckExpressionDependencies` of the rest. [O]

- They are the names of the text in its order, with repeats: objects, columns, parameters, types
  of the server (`ExternalSource="BuiltIns"`) and, under `DynamicObjects`, temporary tables and CTEs.
- `SELECT *` gives the object alone. A column reached through a synonym is that of the object behind it,
  beside the synonym; `inserted.a` is that of the trigger's table. The index of a hint is there too.
- A name that is not resolved has `TargetTypeStorage`: `ISqlColumnSource` (table or view), `SqlSubroutine`
  (`EXEC`), `ISqlScalarModule`, `SqlTableValuedFunction`, `SqlSequence`, `SqlColumn`; and mostly an `Affinity`,
  whose meaning is not known. `Script` does without. In a schema other than `dbo`, a name without one
  has two annotations, `[dbo].[x]` and `[s].[x]`. Procedures and views in `sys` are unresolved as well.
- **A name with a database is unresolved, `[db]|[dbo].[T]`, also if it is this database.** `db..x` of an
  `EXEC` is `[db]|[].[x]`, of all else `[db]|[dbo].[x]`.
- `$PARTITION.pf` is not there, though `pf` has to exist first. We write it. Nor is a parameter in
  `FOR SYSTEM_TIME AS OF @at`.
- The check and default constraints of a table type have none.

`sys.sql_expression_dependencies`: [O]

- **No system object with a database**: `master..xp_cmdshell`, `msdb.sys.objects`. Extract has them, we take them from the text.
- Columns only if `is_schema_bound_reference`, which every expression of a table is.
- An `EXEC` without a schema has no `referenced_id` even if the procedure is there. `x.value(…)`, a method
  of a column, looks like a missing function, with `is_ambiguous`. `inserted` and `deleted` are
  there, objects in `sys` are not.

### Memory-optimized tables

- `IsMemoryOptimized` and, for `SCHEMA_ONLY`, `Durability="1"`; `ContainsMemoryOptimizedData` of the filegroup. `FilegroupForTextImage` names
  that filegroup when the table has a `(max)` column, though no statement can. [O]
- Every key and index is noted as written inside its table, one added later too, and so is a default with a name. The note is on the
  one of the two that comes first by name. Annotations and attached ones are mixed there. [O]
- `IsHash` and `BucketCount` are on primary keys, unique constraints and indexes, and on those of table types. The count is the one that the
  server made of it, the next power of two. Row and page locks are always `False`, and the server refuses both options. [O]
- The indexes of a table type come in the reverse order of their making, so each trip of Microsoft's turns them round. [O]
- `IsNativeCompiled` is on procedures, scalar and inline functions and triggers; `IsNullable="False"` on a parameter that is `NOT NULL`. [O]
- `TableRowCountTotalTag` leaves out the rows of such a table with a columnstore index, as `sys.partitions` does. [O]
- **The server takes no such table without an index, nor a durable one without a primary key** (Msg 41327, 41321). Defaults, checks, foreign
  keys, a period and versioning can come later, with a native module on the table too. [O]
- **A package without the filegroup**, as from Azure, is one that Microsoft's Import fails on (Msg 41337). A database takes one such filegroup (Msg 10797). [O]
- Not for them: extended properties on the table or its parts, `ALTER INDEX`, `DBCC CHECKIDENT`, the hint `TABLOCKX`, a session in snapshot isolation (Msg 41332),
  also for the history table. So Microsoft's Import drops `PreserveIdentityLastValues` for them, without a word. [O]

### Full-text search

- `ChangeTrackingOption` is 1 for `AUTO`, left out, 2 for `MANUAL`, 3 for `OFF` and 4 for `OFF, NO POPULATION`; Extract writes 3
  for the last too. `IsStopListOff` comes with `DoUseSystemStopList="False"`, as a `StopList` does. [O]
- **The words of a stoplist are not in the package**, without a word of it. [O]
- `Filegroup` is left out only for the default one, wherever the table is. Without `FILEGROUP` the server takes that of the table,
  and `FILEGROUP [default]` is the same: Microsoft's Publish moves such an index, we name the filegroup. [O]
- A key that the server named has its name in the package, as with an extended property. Its note is on the key or on the table,
  whichever comes first by name, and tied to the other. [O]
- `LanguageId` is always there, and the columns are in the order of the table. `IsAccentSensitive` is always there too. [O]
- **The server creates a module with `CONTAINS`, `FREETEXT` and the like only if the full-text index is there** (Msg 7601), a procedure
  too, but for one that reads a synonym or a missing table. A disabled index does. The dependencies do not tell. [O]
- None of these statements runs in a transaction (Msg 574). Without the component the server takes catalogs, stoplists and property lists,
  and fails at the index (Msg 7609, severity 17). [O]
- Export refuses search property lists with their properties (SQL71626), and an index with `STATISTICAL_SEMANTICS` (SQL71627). [O]

### Returned tables

- A check or default is in its author's words, `b > 1` where the catalog has `([b]>(1))`, without the comments at
  its ends; `COLLATE` belongs to the default. The annotation has no name, and is tied to the column
  that the constraint is written behind, or to the function. [O]
- A key there that is not clustered because an index is has no `IsClustered`. We write `False`. [O]
- `IsPersistedNullable` is there only if `NOT NULL` is. [O]

### Packages built from a SQL project

Microsoft.Build.Sql 2.2.0 and 2.0.0, .NET SDK 10.0.405;
`dac/testdata/projects`. [O]

- Expressions are the author's text (`qty between 1 and 5`, `1`, `qty*2`), where
  an extracted package has the server's (`[qty]>=(1) AND [qty]<=(5)`, `((1))`).
- Unnamed constraints have an inline annotation with a `Disambiguator` and no
  name at all.
- `SysCommentsObjectAnnotation` adds `Offset`.
- Database options are the project's defaults, not a server's.
- A view or a scalar function with a CTE has `DynamicObjects`; an extracted table function too.
- An element's `Annotation`s and `AttachedAnnotation`s come mixed. We write the first
  kind before the second; they are found by number.
- A permission on schema `dbo` refers to it with `Type="SqlSchema"`.
- A history table that the project names but does not declare is in the model, with
  `IsAutoGeneratedHistoryTable`. Without a name the build fails (SQL70015).
- Publish leaves such a history table to the server, which gives its index
  `DATA_COMPRESSION = PAGE`, but not with sparse columns. The model does not say so.
- A graph table has its pseudocolumns, but the index that the server makes for it is
  not there. An edge constraint without a name has no annotation.
- **A login has the password of the source, in clear**, and a `GloballyScoped`
  annotation.
- `WITH NOCHECK` is ignored, with a warning (SQL70588).
- A user's `DefaultSchema` has, beside the reference, an annotation of where the name is
  in the source.
- A contained user has its password in clear. A user is there without `CONNECT` unless
  the project grants it, and Publish then revokes it, if `IgnorePermissions=False`.

### Where Microsoft's Script alters a module that is equal

A database against its own package. [O]

- With a persisted computed column in the returned table.
- Seen under the strict settings below: with a constraint there that is not written as the
  server would (`CHECK (a>1)`), or an index; `RECOMPILE` with `FOR REPLICATION`; a renamed
  procedure with parameters.

### How exact must a writer be?

Tested by altering an extracted package, fixing its checksum, and asking
sqlpackage to `Script` it against the database it came from. "No difference"
means it planned nothing. The four "no difference" rows were repeated under the
strict settings below. [O]

| Removed from model.xml | Result |
|---|---|
| nothing (re-zipped only) | no difference |
| all dependency relationships (`BodyDependencies`, `QueryDependencies`, `ExpressionDependencies`, …) | no difference against the source, but **creating from empty can fail**, below |
| `SysCommentsObjectAnnotation` | no difference; a create script regenerates module heads |
| inline-constraint annotations | no difference; constraints print as `<unnamed>` |
| view columns | **refused** when an index references `[dbo].[V].[id]` |
| module parameters, dependencies kept | **refused**: dangling reference to `[@a]` |
| module parameters and dependencies | accepted, but **every such module is altered** |
| queue columns | accepted, but the queue is altered on every publish |

So every reference must resolve, and parameters and columns must be complete.

**Dependencies are needed for creation order.** A table whose computed column
and check constraint call `dbo.Zf` publishes with its dependency relationships
and fails without them: "Creating Table", Msg 4121, function not found. DacFx
recovers some order by itself (the 60 KB model above still created), not all. [O]

**A default `Script` is a weak judge.** It planned nothing for a package from
which a table, a procedure and every permission had been removed: drops of
objects, permissions and role members are off by default, and many `Ignore…`
options are on. With every `Drop…NotInSource=True` and every `Ignore…=False` the
missing table and permissions were reported, and an unaltered package still
showed no difference. [O]

Two false reports of the strict settings, against the database a package came
from: a multi-statement function is altered when its returned table has a `CHECK`
or a numeric `DEFAULT`; and `EXECUTE sys.sp_db_selective_xml_index …, 'ON'` is
written whenever the package has a selective XML index. [O]

`Script` also takes a second package as the target (`/TargetFile:`,
`/TargetDatabaseName:` still required), which needs no server and takes about 3 s
instead of 20 to 45. [O]

Attributes of supported objects travel too, and are easy to miss:
`IsChangeTrackingOn`, `IsTrackColumnsUpdatedOn`,
`ChangeTrackingRetentionPeriod`, `SensitivityLabel`,
`SensitivityInformationType`, `LockEscalation`, `InsertOrderRestriction`
(trigger order). [O]

### What Export refuses

Export validates and fails (exit 1) where Extract does not. With `VerifyExtraction=True`, its default: [O]

- a view or an inline function that names a missing object or column (SQL71501), or a synonym for something that is not there;
- **a name of another database in any module or synonym** (SQL71561, SQL71562), of this one by its name too, and of a system object
  such as `master..xp_cmdshell`; not one in `tempdb`, but for a view over a synonym for it. Missing objects and columns in
  procedures, scalar and multi-statement functions and triggers are taken;
- a user whose login is gone, an encrypted module (SQL71564);
- a unique constraint or a statistic on a graph pseudocolumn. Our package names the pseudocolumn, and Microsoft's Publish creates the
  constraint, so we take that one.

And whatever `VerifyExtraction` is, for Azure SQL Database does not have it: [O]

- Service Broker but for routes, event notifications, certificates and keys, signatures, search property lists, `STATISTICAL_SEMANTICS`, FileTables (SQL71626), FILESTREAM;
- a Windows user or login, a procedure `FOR REPLICATION` (SQL71627), `CONNECT` for `guest` (SQL71624; every other permission is taken),
  an extended property of a security policy (SQL70539; those of all else are taken);
- a trigger for one of 22 events of a database (SQL46010), of libraries, languages, streams, classifications and keys most
  (`eventsNotInBacpac` in `dac/verify.go`).

Filegroups, application roles, selective XML indexes, rules and defaults are taken. An index that includes a graph pseudocolumn
ends Export with "Object reference not set to an instance of an object". A disabled clustered index of a table fails it at the rows, also when there are none. [O]

### Choosing tables

`/p:TableData=` of Export and Extract, seen on 2025: [O]

- A name has two parts, each with or without brackets, and is found as the collation compares it. One that is not there is an error, as is a view.
  The same text twice is refused, and the same table in another case fails at the rows; we take it once.
- **A foreign key from a table that is listed to one that is not** is refused (SQL71564), a disabled one too. Extract refuses it the other way round as well.
- `ExtractAllTableData=True` beside `TableData` is an error. Extract with rows refuses nothing else that it takes without: not what § What Export refuses has.
- A masked column and a security policy give a warning whoever the login is, and the policy filters the rows of sysadmin too.
- `TargetEngineVersion=V11` refuses more: tables without a clustered index, masked columns, security policies. `V12` is as `Latest`.

## Row data (`.BCP`)

Rows only: no header, count, delimiter or trailer. Columns are in `model.xml`
order. [O] Encoding was **identical from 2016, 2017 and 2025**. [O]

Prefix = little-endian byte length. All bits set = NULL, but for `sql_variant`.
Length 0 = empty.

| Type | Prefix, nullable | Prefix, NOT NULL | Value |
|---|---|---|---|
| `tinyint` `smallint` `int` `bigint` | 1 | none | little-endian |
| `real`, `float(1-24)` / `float` | 1 | none | IEEE 4 / 8 bytes |
| `money` / `smallmoney` | 1 | none | 8 bytes, high dword first / 4 bytes; ×10⁻⁴ |
| `bit` | 1 | **1** | 1 byte |
| `decimal` `numeric` | 1 | **1** | always 0x13: precision, scale, sign (1 = positive), 16-byte LE magnitude |
| `uniqueidentifier` | 1 | **1** | 16 bytes, SQL Server order |
| `date` | 1 | none | 3 bytes, days since 0001-01-01 |
| `time(n)` | 1 | none | **always 5 bytes at scale 7** |
| `datetime2(n)` | 1 | none | **always 8 bytes at scale 7**: time, then date |
| `datetimeoffset(n)` | 1 | none | **always 10 bytes at scale 7**: UTC time, UTC date, offset in minutes (int16) |
| `datetime` / `smalldatetime` | 1 | none | days int32 + 1/300 s uint32 / days uint16 + minutes uint16 |
| `char(n)` | 2 | **none** | UTF-16LE, exactly 2n bytes, space-padded |
| `nchar(n)` `varchar(n)` `nvarchar(n)` `sysname` | 2 | 2 | **UTF-16LE, `varchar` too** |
| `binary(n)` `varbinary(n)` `rowversion` | 2 | 2 | bytes |
| `text` `ntext` / `image` | 4 | 4 | UTF-16LE / bytes |
| `varchar(max)` `nvarchar(max)` `xml` `json` `vector` | 8 | 8 | UTF-16LE text; `xml` with no BOM; `vector` as `[1,2,3]`, each the shortest text of the `float32`, but of `float16` the server's own (`1.0000000e+000`) |
| `varbinary(max)` `geometry` `geography` `hierarchyid` | 8 | 8 | bytes, the CLR serialization |
| `sql_variant` | 4, **NULL is length 0** | 4 | type byte, property-length byte, properties, value |
| alias type | as its base type | | the alias's own nullability applies |

[O] for every row, from chosen values. `dac/bcp` reads every data file of
the corpus and writes the same bytes again.

- **All character data is UTF-16LE**, whatever the collation, UTF-8 and
  double-byte ones included. No code page is needed to decode. [O]
- `char(n)` NOT NULL is 2n bytes even where the column's n counts bytes:
  `N'日本'` in a Japanese `char(8)` is 2 characters and 6 spaces. An importer
  must drop the surplus spaces. [O]
- **8-byte prefix, chunked form**: `FE FF FF FF FF FF FF FF`, then chunks of
  4-byte length + data, ended by a zero length. Microsoft uses it, with 4 MiB
  chunks, for `varchar(max)`, `nvarchar(max)` and `xml` of **more than 5 MiB**
  (5,242,880 bytes of UTF-16 is still plain). [O] `json` and `vector` the same [I].
  `image` (12 MB) and `geometry` (6.4 MB) stay plain. [O]
  **Import accepts both forms** at 24 MB, and 2-byte chunks. [O]
- `sql_variant`: `38` int, `7F` bigint, `34` smallint, `30` tinyint, `32` bit,
  `6A`/`6C` decimal/numeric (precision, scale; value sign + 16 bytes), `3C`
  money, `7A` smallmoney, `3E` float, `3B` real, `28` date, `29` time (scale;
  value 5 bytes at scale 7), `2A` datetime2, `2B` datetimeoffset, `3D` datetime,
  `3A` smalldatetime, `AF` char, `A7` varchar, `EF` nchar, `E7` nvarchar
  (5-byte collation, 2-byte length: the value's own, not the declared one),
  `AD` binary, `A5` varbinary (2-byte
  length), `24` uniqueidentifier. [O]
- **`char` and `varchar` in a `sql_variant` are bytes in the Windows code page of the
  collation's locale**, not in that of the collation. `é` of `SQL_Latin1_General_CP850_BIN2`
  is `E9`, not `82`, and Import reads it so. What that page lacks is lost at export: `М` of
  `SQL_Latin1_General_CP1251_CI_AS` is `?`. [O]
  - All of traditional Chinese (950) is written in 936. Serbian, Bosnian and Azeri Cyrillic
    get a page without Cyrillic. The same on Linux (170.4.83.3) and Windows (162.5.57.1). [O]
  - Kazakh and Georgian are UTF-8 on Linux and lost (`?`) or 1252 on Windows. [O]
  - Collations with and without `_SC` or `_VSS` have the same five bytes. [O]
  - Export fails when a value has an `_SC` or version 140 collation: "The given key … was
    not present in the dictionary". [O] `_UTF8` was not tried.
  - Half a surrogate pair in an `nvarchar` becomes U+FFFD, in a column of any Unicode text type too. Ours keeps it. [O]

### Which columns are present

| Column | In the data? |
|---|---|
| identity | yes; Import keeps the values [O] |
| computed, persisted or not | no [O] |
| `rowversion` | yes; Import discards it, the server assigns new ones [O] |
| sparse, table has a column set | no; the column set XML carries them [O] |
| temporal period columns, hidden or not | yes; the history table is a table of its own [O] |
| graph `$node_id`, `$from_id`, `$to_id` | yes, as JSON text, 2-byte prefix, before the user columns [O] |

### Files and sizes

- A table's rows are split into `TableData-NNN-…` files of roughly 4 MiB each
  (4.0 to 6.7 MB seen); a file always ends at a row end, so one 24 MB row makes
  one 24 MB file. [O] `MMMMM` counts on within one `NNN`: `000-00001` followed a 24 MB value. [O]
- **A large binary value is a file of its own.** The `varbinary(max)` cell then
  holds the ASCII text `!BIN_FILE!:<GUID>` (47 bytes) and the value is
  `BlobData-<GUID>.BIN` in the same folder, raw. It starts at exactly **4,116,480
  bytes** (512 × 8040), whatever else is in the row, and only for
  `varbinary(max)`. A real value of that text is exported as it is, and Import
  keeps it when there is no such file. [O]
- Files of one table are independent of each other and unordered. [O]
- sqlpackage buffers table data in a temporary directory "relative to the full
  size of the database". [D] Azure documents up to three times the database. [D]
- Export is **not** transactionally consistent unless nobody writes. [D]

### Import, as Microsoft does it

1. Create the database and the whole schema, constraints included. [O]
2. For each temporal table, `SYSTEM_VERSIONING = OFF`, `DROP PERIOD`. [O]
3. Bulk load, up to 8 at a time by default, with indexes disabled first
   (`DisableIndexesForDataPhase`, default true). [D]
4. Rebuild those indexes. [D]
5. Re-add the period, restore `HIDDEN`, turn versioning on with
   `DATA_CONSISTENCY_CHECK = OFF`. [O]

Seen in a trace, on 2025 with 170.4.83.3: [O]

- Between 1 and 3, triggers are disabled and every check and foreign key constraint is switched off
  (`NOCHECK CONSTRAINT`). At the end they are switched on `WITH CHECK`, or `WITH NOCHECK`
  if untrusted in the package.
- Of a table with rows the nonclustered indexes are disabled, keys and the hidden ones of graph tables
  too, and rebuilt `ONLINE` where that can be. **The server forgets the compression of a
  disabled index**, in `sys.partitions`, and a plain `REBUILD` gives none; fill factor, `NORECOMPUTE`
  and `COMPRESSION_DELAY` stay. A foreign key to a disabled key is disabled with it.
- A database that is there is refused if it has objects (SQL71659); users, roles, schemas and
  types do not count. **What these are is compared with the package, as by a Publish with `DropObjectsNotInSource`, `DropPermissionsNotInSource`
  and `DropRoleMembersNotInSource`**: what differs is altered or made anew, and what only the database has is dropped, a certificate, a symmetric key
  and a DDL trigger too (`DISABLE TRIGGER ALL` comes first). A filegroup, a route, a master key and a database scoped credential stay, and so
  does a login as it is, with a message. The options of the database are those of the package. It keeps its collation. A case-insensitive package into a case-sensitive
  database is refused (SQL72030), the other way round is not.
- The file must be named `.bacpac`. `DatabaseEdition` and `DatabaseMaximumSize` are ignored on SQL Server,
  without a word.
- `PreserveIdentityLastValues=True` runs `DBCC CHECKIDENT (…, RESEED, <LastValue>)`, on every
  table. One that has had no row gives that value to its first row, so it comes twice, and an
  unused column starts at 0.
- `[LastValue]` of an identity is `0` for a column that was never used, and is left out when it is the
  seed.

A login that the server has is left as it is, by name, and the user mapped to it. One that
it does not have is created with the random password of the package, enabled unless
`IsDisabled`. `CONNECT` of a user, and the two `VIEW ANY COLUMN … KEY DEFINITION` of
`public`, are revoked when the package has no grant of them. The database options are set,
`TRUSTWORTHY` and `DB_CHAINING` included; a 2016 package gets level 130 and Query Store
off on 2025, and a 2025 one level 130 on 2016. [O]

**Microsoft's Import loses `sql_variant` types**: decimal(5,2) and money came
back `numeric(38,…)`, date and datetime2 as `datetime`, varchar as `nvarchar`,
binary as `varbinary`. [O] Our row comparisons must expect it.

It has other faults, all seen on 2025 with 170.4.83.3: [O]

- An edge constraint (graph) comes back disabled and untrusted.
- `COLUMNSTORE_ARCHIVE` on a partitioned, filtered nonclustered columnstore index
  is lost.
- Of two tables whose names differ only in case, one gets the other's rows:
  "Parsing error", or wrong data if the layouts agree [I].
- A table or column named like a SQLCMD variable (`[$(var)]`) fails: "The variable
  var could not be found". Export wrote it without complaint.
- A table with two `json` and two `vector` columns never loads: "The incoming
  tabular data stream (TDS) protocol stream is incorrect", retried for more than
  17 minutes. Two columns of either type, or one of each, load.

## Publish, as Microsoft does it

From scripts and reports generated against drifted databases. [O] unless noted.

- The script is SQLCMD-mode: `:setvar`, `:on error exit`, a mode check, `USE`,
  then steps separated by `GO`, each preceded by a `PRINT`.
- Data-loss guard: `IF EXISTS (select top 1 1 from T) RAISERROR(…, 16, 127)`, one for each table, **all of them before the first
  change**, for a dropped column, a dropped table, some changes of a type, a column that is to take no `NULL`, also if it has a default, and a new
  `NOT NULL` column with no default. **It tests for any row, not for rows that would lose data.**
- **Which change of a type has a guard** (`dac/ddl/testdata/types.txt`, 2,600 pairs): not what is plainly lossy. `int` to any `decimal` has one; `datetime` to `date`, `datetime2(7)` to `(0)`, `money` to
  `decimal(5,0)`, `float` to `varchar(50)`, `varchar(max)` to `varchar(5)` and another code page have none and no alert. A text or binary counts as long enough from the bytes of
  the value: 4 for an `int`, 17 for a `decimal`. Nor has one what an alias type stands for.
- `ALTER COLUMN` **changes values without an error** there: the time of day, digits after the point, all but 6 digits of a `float`, and a character that the code page lacks. Too long a text is an error.
- Reordered or mid-table columns cause a **table rebuild**: `tmp_ms_xx_T`,
  copy with `IDENTITY_INSERT`, drop, `sp_rename` of table and constraints,
  serializable transaction. `IgnoreColumnOrder=True` gives `ALTER TABLE`.
- `GenerateSmartDefaults` adds a temporary default to a new column, then drops it, and updates the `NULL`s of one that is to take none: 0, `''`, 1900-01-01, the zero GUID, also if the column has a
  default of its own. Nothing for `sql_variant`, `json`, `hierarchyid`, `geometry` and `geography`: these keep the guard. The value is put in before the type changes, so that an
  `int` that becomes a `varchar` gets `0`. It fails on a memory-optimized table (41333), and on a computed column with a `NULL` that becomes a stored one (515).
- `IncludeTransactionalScripts` wraps each step in `@@ERROR`/`@@TRANCOUNT`
  bookkeeping through `#tmpErrors`.
- New constraints go in `WITH NOCHECK` and are checked in a final cursor loop.
- A rebuild of a table under row-level security is refused unless
  `AllowUnsafeRowLevelSecurityDataMovement` (SQL71616), any rebuild with `AllowTableRecreation=False` (SQL74503).
- A new column has its default in the rebuilt table, also if it takes `NULL`; `ALTER TABLE … ADD` leaves `NULL` in the rows that are there.
- An alias type or XML schema collection that a column has: the column becomes the type under it (`UnbindTable` in the report), and its own again afterwards
  (`RebindTable`). A partition scheme or function: each table is made twice, first without partitions.
- A memory-optimized table is copied to another and back, without a transaction. Edges may lose the nodes of a rebuilt node table: a message (SQL72002).
- DDL triggers are disabled for the run and only those meant to be on are
  re-enabled.
- **The order of the script**: a comment, `SET`s, the variables (`/v:` and the profile's first, then `DatabaseName`, `DefaultFilePrefix`, `DefaultDataPath`, `DefaultLogPath`, then those of the package
  without a value as `""`), `:on error exit`, the mode check, `ScriptDeployStateChecks`, `CreateNewDatabase`, `BackupDatabaseBeforeChanges`, `USE`, single user, triggers off, options of the database, the script
  before, renames that are skipped (as messages), guards, renames, the changes, `__RefactorLog`, the script after, triggers on, the check of new constraints, `Update complete.`
- **Variables**: the comparison takes the values, the text keeps `$(Name)`. A name counts in any case. `DoNotEvaluateSqlCmdVariables=False` refuses a missing value. In sqlcmd a `$(x)` of a text
  is a variable wherever it stands but in a line comment; `GO` and commands in a literal or a comment are none.
- **Rename log** (`refactor.xml`): `Rename Refactor` becomes `sp_rename`, `Move Schema` (`NewSchema`, `IsNewSchemaExternal`) `ALTER SCHEMA … TRANSFER`. One whose element is missing, or whose new name is taken, is skipped.
  `ElementType` is not looked at, names count in any case, and one without brackets is an error. Several for one column become one; it is done also if the source does not have the new name. Roles, users,
  statistics, schemas and parameters are not renamed. Each key goes into `dbo.__RefactorLog (OperationKey uniqueidentifier)`, also of a skipped one, and is not looked at again. Neither
  Script nor Extract shows that table. What is in the way is dropped and created again; only in the target, it is an error (SQL72031, SQL72032).
- **What the server does in a rename**: it refuses a column that a check, a computed column, a filter, a policy bound to the schema or such a module names (15336, 4922), and a `TRANSFER` of what these name (15348). Triggers and
  other modules keep the old name in their text. A column of a versioned table gets it in the history too. `TRANSFER` takes constraints and triggers along and **loses all permissions**. In a memory-optimized table
  columns have no other name (12352), and the rest from 2017.
- **What sqlpackage refuses** is a source for a newer version than the target, or for SQL Server with a target in Azure, unless `AllowIncompatiblePlatform`; Azure to SQL Server is taken. And one that ignores the case of names for a target that
  does not (SQL72030), unless `VerifyCollationCompatibility=False`.
- **What Publish does with the package's own scripts** (2025): `GO 3` runs the batch three times; `:setvar` counts; `:on error ignore` goes on after an error, and sqlpackage fails at the end; `:r` is "not supported"; `!!` goes to the
  server, which refuses it; `GO;` is a call of a procedure `GO`. A variable without a value is an error, but not in a comment. `DatabaseName`, `DefaultFilePrefix`, `DefaultDataPath` and `__IsSqlCmdEnabled` have values. A batch goes on after
  a `RAISERROR`, and no other batch runs after it. Messages of `PRINT` are shown. Not seen: what it leaves after a failure in single-user mode or with the triggers off.
- Without an effect on the script: `RegisterDataTierApplication`, `DatabaseEdition` and its like, `UnmodifiableObjectWarnings`, `PreserveIdentityLastValues`, `ScriptFileSize`, `IgnoreFileSize`; and rows in the package.
- **The verification of the plan** (170.4, on 2025; the schema-bound view on 2016 too) is about what only the target has and is in the way: an index or a foreign key that would be "dropped and not re-created" (SQL72032), a schema-bound view (SQL72030, SQL72031).
  By default these end Publish and Script. `TreatVerificationErrorsAsWarnings=True` shows them as messages and goes on, `VerifyDeployment=False` goes on without a word, with the same script: the index or key is dropped and stays gone,
  the view loses its `SCHEMABINDING`. Neither changes `AllowTableRecreation=False` (SQL74503), another platform, or the collation (SQL72030 too). An index or foreign key on a column that goes is not noticed: the server refuses the `DROP COLUMN` (5074).
- `UnmodifiableObjectWarnings=False` leaves out two messages for a database file (`SqlFile`, only in packages of projects) that has another definition in the target: it "will not be altered". The script is the same, and
  `IgnoreFileSize=False`, `IgnoreFileAndLogFilePath=False` and `ScriptFileSize=True` change nothing of that.
- **Publish loads the rows of a DACPAC** (`ExtractAllTableData=True`), after the changes and with the nonclustered indexes disabled, and **they replace those of the table** (2025): a row that only the target had was gone,
  a changed one was as in the package, without a word or a guard. A trace on 2025 with 170.4:
  - It comes after both scripts of the package, the check of the new constraints and the end of single-user mode, and outside the transaction of `IncludeTransactionalScripts`.
  - A table that the package has no rows for keeps its own. `ExcludeObjectTypes=Tables` changes nothing of it.
  - Of the tables with rows, the triggers and then the constraints that are on are switched off, then versioning and the period. `TRUNCATE`, or `DELETE TOP (1000)` in a loop for one that a foreign key of another table or an
    indexed view names. Then as Import: indexes off but for the primary key of a table with change tracking, bulk loads, `REBUILD WITH (ONLINE = ON)`, the period, constraints `WITH CHECK`, triggers.
  - **A row of another table that refers to an emptied one ends it half way** (547): other tables are empty then, and their triggers, constraints and versioning off. A foreign key that cascades takes those rows along
    without a word; one that is disabled does nothing.
  - The identity goes on after the last row that is loaded, or after what it was where `DELETE` was used. `PreserveIdentityLastValues=True` does nothing.
- **DeployReport**: `DeploymentReport` (`…/dac/DeployReport/2012/02`) with
  `Alerts` (`DataMotion`, `CreateClusteredIndex`, `DropClusteredIndex`, `DataIssue`; that a column is to take no `NULL` is only in the script) and `Operations`
  (`Drop`, `Create`, `Alter`, `Rename`, `MoveSchema`, `TableRebuild`, `Refresh`, `UnbindTable`, `RebindTable`, `UnbindSchemabinding`, `RebindSchemabinding`) of `Item Value Type`. An `Issue` of an item has the `Id` of a `DataIssue`. A new
  constraint without a name is `Check Constraint: unnamed constraint on [s].[t]`, or `Default Constraint:`, `Foreign Key:`; a permission is only `Permission`. Options of the database are not in it.
- **DriftReport** and what it needs: § Registration and drift.
- Defaults that destroy: constraints, indexes, DML triggers, statistics and
  extended properties missing from the package **are dropped** by default.
  `CreateNewDatabase=True` emits `DROP DATABASE`.
- A pre-deployment script may move rows away so that a guarded drop then passes.
- **Which option drops what**, asked of `Script` with two packages: `DropConstraintsNotInSource` all six kinds of constraints, `DropIndexesNotInSource` XML, spatial, columnstore and
  full-text indexes too. What is on a table that stays although only the target has it stays as well. Logins and filegroups are never dropped. `DoNotDropObjectTypes` needs
  `DropObjectsNotInSource=True`, and is refused beside a `True` of the option for the same type. `ExcludeObjectTypes` leaves alone what is on an excluded object too; `IgnorePermissions=False` and
  `IgnoreRoleMembership=False`, when given, win over `Permissions` and `RoleMembership` in it. Names are taken in any case; `Schemas`, constraints and indexes have none.
- **Publish profile**: an MSBuild `Project` whose `PropertyGroup` elements are
  the `/p:` names plus `TargetDatabaseName`, and whose `ItemGroup` holds
  `SqlCmdVariable Include` + `Value`; a `DefaultValue` alone is no value. Unknown elements are accepted, a wrong value is an error, and without the
  namespace of MSBuild the whole file is passed over. `TargetConnectionString` counts when the command line names no server, even beside `/tf:`. `<ExcludeTables>True` is there for
  `/p:ExcludeObjectType=Tables`; `ExcludeObjectTypes` in a profile does nothing.

### Registration and drift

Seen with 170.4.83.3 on 2025, and in `TestLiveDrift` on every version. [O]

- `RegisterDataTierApplication=True` stores a DACPAC in `msdb.dbo.sysdac_instances_internal.type_stream`, by `sp_sysdac_add_instance`, and the next time by `sp_sysdac_update_instance`: the same `instance_id` and `date_created`.
  `type_name`, `type_version` and `description` are of `DacMetadata.xml`; `instance_name` is the database. Each run is in `sysdac_history_internal` too, and one that was stopped stays `pending` there. The view `sysdac_instances` shows the stream
  only to `sysadmin` and the owner of the database. Dropping the database leaves the row.
- **The package is not the one that was published**, but made of the database afterwards, and not as Extract makes it: the permissions, routes and files are in it; `Login` of a user, and a `DefaultSchema` that is not there, are an empty `Entry`;
  `EXECUTE AS SELF` is the `User`; `IsInline` and `IsInlineable` of a function are what the server would do; `SqlTriggerType` of `AFTER` is 2. With names in place of these, DriftReport sees drift where there is none.
- **`BlockWhenDriftDetected` (True by default) only counts beside `RegisterDataTierApplication=True`**: "Database has drifted from its registered data-tier application", before the first change. A Publish without it goes on over any drift, and
  leaves the older registration. Script looks at neither. An extended property is enough to block.
- **The report**: `DriftReport` (`…/dac/DriftReport/2012/02`) with `Additions`, `Removals` and `Modifications` of `Object Name Parent Type`, `Permission SecurableName SecurableParent SecurableType Count` and `ExtendedProperty HostName HostParent HostType Count`.
  `Name` is the last part, `Parent` the schema, the table or the role; `Name` is empty for a member and for a constraint that the server named. A column that changed is an item beside its table.
- **No drift**: options, files, filegroups, partition schemes and functions, DDL triggers, permissions and extended properties of the database, XML schema collections, XML and selective XML indexes, edge constraints, rules, defaults, full-text catalogs, search property lists,
  security policies, message types, contracts and services; fill factor and padding, white space, and that a constraint is not trusted. The order of columns is drift. Of a new or dropped queue it has the columns, and of a columnstore
  index and a changed key `SqlIndexedColumnSpecification` without a name, which blocks as well.
- **`FOR SYSTEM_TIME ALL` is missing in the text of a view**, in the registration and in Extract's package: `SELECT id FROM dbo.t`.

### What the server does beside a drop

Seen on 2016, 2017 and 2025 while building `dac/ddl/migrate.go`, mostly without an error or a warning: [O]

- `GRANT`, `DENY` or `REVOKE` on a table takes away what the user has or is denied on its columns. `REVOKE` on a column makes it an exception of a `DENY` on the table.
- `REVOKE … CASCADE` of a grant option takes along what was granted by it. `REVOKE … AS u` fails once `u` has neither that option nor `CONNECT` (15151, 916), so the order is the reverse of the grants.
- To create or drop a clustered index enables the disabled ones of the table. One that is disabled itself lets no other be created (1987).
- A user or role cannot go while it granted a permission or one is on it (15284), nor a role that has members; being a member or a grantee is no matter.
- A type is held by the parameters of a procedure, not by the variables in its body. A security policy holds its tables also with `SCHEMABINDING = OFF`.
- A primary key stays while its table is system-versioned (13557) or has change tracking (3735), a memory-optimized table needs an index (41327), and a graph table the last unique one on `$node_id` (13925, 2017).

### What ALTER takes

Asked of 2016, 2017 and 2025 for 22 alterations of a column and 24 things that refer to it, all with the same answers, while building `dac/ddl/alter.go`: [O]

- `ALTER COLUMN` to a longer `varchar`, `nvarchar` or `varbinary`, or to `NULL`, leaves keys, indexes, statistics, checks and defaults alone, but for a foreign key (longer) and a primary key (`NULL`).
  To `NOT NULL` only checks, defaults and the foreign key of the column itself stay. Any other type, collation or `SPARSE` wants all of them gone. A filter, a computed column and what is
  `WITH SCHEMABINDING` are in the way of each of these, and of a mask. `ROWGUIDCOL` and triggers are in the way of none, nor is a rule; a bound default is, also of `DROP COLUMN`. On a memory-optimized table every index is.
- **`ALTER COLUMN` loses what it does not say**: the collation, `SPARSE` and the mask. It keeps `IDENTITY`, and refuses a `ROWGUIDCOL` (4928).
- An index `WITH (DROP_EXISTING = ON)`, and a clustered index or key on a heap, **take over the compression** of what was there. A heap keeps that of the clustered index that it had.
- `ALTER TABLE … REBUILD` of a heap enables its disabled indexes; the rebuild of a clustered index does not. With a disabled clustered index no column can change (1974).
- `SYSTEM_VERSIONING = OFF` is refused (3729) while a view, a function or a security policy is bound to the table; to one bound to the history it is no matter, nor for `ON`, the period or change tracking.
- A period is only added to rows that end at the last moment of the type: a column with more digits after the point has another (13575).
- `IGNORE_DUP_KEY` of a key cannot be altered (1979), nor any option of a disabled index (1973). There is no way back to a fill factor of 0 but to create the index again.
- SQL Server 2016 **ends the session** when a column `NOT NULL` is added with a default that calls a function `WITH SCHEMABINDING`.

Of a table that is made anew, asked of 2016, 2017 and 2025 while building `dac/ddl/rebuild.go`, with the same answers:

- **A view that is not bound holds the type of the columns that it reads** (3732), until `sp_refreshsqlmodule` has read it again; so do inline functions.
- `INSERT … WITH (TABLOCK) SELECT … FROM t WITH (TABLOCKX)` of many rows, in a transaction, runs in parallel and **ends as a deadlock with itself** (1205), each time. With the lock on `t` taken by a statement before, it does
  not.
- `DBCC CHECKIDENT … RESEED` takes a variable. A table that never had a row then gives that value itself, any other the next one.
- A rule goes from a type to each new column, and is checked for the rows that are copied; `ALTER COLUMN` keeps the rule of a column, and wants a bound default gone.
- A table with `ANSI_NULLS OFF` has no persisted computed column (1935). A memory-optimized table has no alias type (10794).
- The last moment of a `datetime2` is cut, not rounded, when it gets fewer digits.

Of what is no table, asked of 2016, 2017 and 2025 while building `dac/ddl/alter_object.go`, with the same answers:

- **`ALTER AUTHORIZATION` takes away all permissions on a schema, role or full-text catalog, and on what is in the schema**, without a word.
- `ALTER VIEW` drops the indexes of the view, and keeps its triggers. Permissions and properties on columns and parameters follow these by name, and go with them.
- A function in use by a constraint, a computed column or what is bound to the schema cannot be altered (3729), nor can a trigger go to another table (2110).
- `ALTER TRIGGER` loses the order, not that it is disabled. It fires a trigger of the database that listens to it.
- A `GRANT` without the option leaves the option there. `REVOKE GRANT OPTION FOR` wants `CASCADE` once something was granted by it (4611).
- `ALTER SEQUENCE` has no type (11711); `RESTART WITH` sets the first value and the next. The first and the current value have to be in the range (11703, 11704).
- `ALTER USER` cannot give a user without a login one (33016), and `DEFAULT_SCHEMA = NULL` is for groups only.
- `ALTER SECURITY POLICY` changes predicates and the state, but not `SCHEMABINDING` or `NOT FOR REPLICATION`. One statement cannot drop and add the same predicate (33262).
- A scheme needs a `NEXT USED` filegroup for each split (7710), which that uses up. The partition of a boundary is on its left for `RANGE LEFT`, on its right for `RANGE RIGHT`.
- A type goes although a rule is bound to it, and comes back without. `sp_bindrule` and `sp_bindefault` replace what is bound.
- `CHANGE_TRACKING = ON` is refused when it is on (5088); without `= ON` its options change. `COLLATE` is refused while something is bound to the schema (5075).
- Microsoft's `ScriptDatabaseOptions=False` leaves the compatibility level alone too, also with `ScriptDatabaseCompatibility=True`.

What Microsoft's Script does: it makes the table anew for another order of the columns, a new column that is not the last, a clustered key or index with other columns, versioning that
begins or ends, the compression of a heap, an identity, and a stored column that becomes a computed one. It drops columns that only the target has, whatever `DropObjectsNotInSource` says. [O]

### Normalising expressions

The catalog stores rewritten expressions (`BETWEEN` becomes two comparisons,
`IN` an `OR` list in reverse, `CONVERT` gains brackets). A project-built package
holds the author's text, so a text comparison reports false differences. Creating
the same constraint, default, computed column or filtered index on a `#temp`
table and reading `tempdb.sys.*` back returned **the server's own form, identical
on 2016 and 2025**. [O] It needs a connection, and an
expression calling a user function fails (Msg 4121, 2016 and 2025). [O]

Seen on 2016, 2017 and 2025 while building `dac/compare/normal.go`: [O]

- Every expression of the corpus, written by any of the three, comes back as it was. Only the right to connect is needed.
- A call is written as a column is, so that one can stand in for the other: `[dbo].[Fn]([a]+(1),DEFAULT)`. An argument is written as the
  expression of a computed column, without the pair of parentheses around that. The name of a function stays as the author wrote it, also its case.
- `IN` stays in a filter, `([a] IN ((1), (2)))`, of an index and of a statistic alike. `NEXT VALUE FOR Sq` stays without a schema.
- `CAST` and `CONVERT` take no alias type (Msg 243), so that only columns and results of functions can have one.
- A default with a call is written the same as a computed column. `NEWSEQUENTIALID()` can be in a default only.

### What counts as a difference

Asked of `Script` with two packages, every `Ignore…` off and then one on at a time; the answers are in `dac/compare/testdata`. [O]

- **With none of `IgnoreWhitespace`, `IgnoreComments`, `IgnoreKeywordCasing` and `IgnoreSemicolonBetweenStatements` on, text is compared
  as it is. Any one of them on also hides** CR LF against LF, `[a]` against `a`, and in a database that ignores case the case of names, of words
  that are not reserved (`getdate`, `nocount`) **and of literals**, so that a changed `'x'` to `'X'` is not published. `"a"` against `a`, `PROC` against
  `PROCEDURE` and `!=` against `<>` are always a difference.
- White space around a comment counts by itself: a new comment is hidden only by `IgnoreComments` with `IgnoreWhitespace`.
- In an expression any of the four hides spaces, comments, case, brackets and the parentheses that the server adds.
- `IgnoreIndexOptions` covers fill factor, padding, lock hints and compression too. `IgnoreTableOptions` covers compression, text in row and bulk load locks, not
  lock escalation or change tracking. `IgnoreWithNocheckOn…` hides that a constraint is **disabled**; that one is not trusted is never seen between packages.
- `IgnoreUserSettingsObjects` hides what changed in a user, and `IgnorePartitionSchemes` in a function or scheme, but not that one is missing.
  `IgnorePermissions`, `IgnoreExtendedProperties` and `IgnoreRoleMembership` hide that too.
- The source's collation decides whether `[T]` is `[t]`. A view's columns and the order of included columns are not compared, and a login is not dropped.
- A constraint with a name and one that the server named are two, also if they are otherwise equal, unless the `Name` of both is the same,
  as of a disabled one after Publish has created it. [O]

## The command line of sqlpackage

Seen with 170.4.83.3; its help is wrong or silent on most of it. [O]

- The prefix is `/` or `-`; `--` is refused. The value follows a colon; `=` is
  refused. A switch may have no value, or end in `+` or `-`; `yes` and `1` are
  refused.
- A parameter given twice is refused, but for `/p:TableData`, `ExcludeObjectType`,
  `DoNotDropObjectType` and `/v:`, where the **first** value of a variable counts.
  `/p:Name=` without a value is refused.
- With `/sf:`, a source server or database name alone is accepted without a word; both
  together, or `/scs:`, are refused. With `/tf:`, Script takes target parameters or
  `/tcs:` too, and uses only the database's name. `/tcs:` with any other target
  parameter is refused, `/tf:` or not.
- `/a:Extract /sf:x.dacpac /tf:y` makes a folder `y` of all the parts but
  `[Content_Types].xml`, the rows too, and `model.sql`. It replaces no file, whatever `/of:` says, and checks the checksum. A bacpac is refused. With `/p:ExtractTarget=Flat` it says that
  options are not applicable to a dacpac source.
- A response file is `@file`. The `/@file` of the help is refused. Words are parted
  by white space, double quotes group and are dropped, a backslash is literal, `#`
  at the start of a word begins a comment, and files nest, relative to the
  working directory. One that names itself ends in a stack overflow.
- The properties of Extract: `IgnorePermissions` is True by default. `IgnoreUserLoginMappings=True` gives the users of logins `IsWithoutLogin`, and
  the logins are still there. `ExtractReferencedServerScopedElements=False` leaves the logins out, and the users name them as unresolved.
  With `IgnoreExtendedProperties=True` a constraint without a name of its own still gets its name from having a property.
- `VerifyExtraction=True` of Extract fails for a view or an inline function that names a missing object (SQL71501), or another database, be it
  by the name of this one, `tempdb`, or through a synonym (SQL71561, SQL71501); **for a missing column in any module**, a procedure and a trigger
  too; for a user whose login is gone and an encrypted module (SQL71564). It takes missing objects and other databases in
  procedures, scalar and multi-statement functions, triggers, and synonyms, and default schemas that are not there. That of Export is another
  (§ What Export refuses).
- Extract wants a file `.dacpac` (in any case) in a folder that is there, and a `DacMajorVersion` of 0 or more. The name in the package is the
  database's as the command line has it.
- `TableRowCountTotalTag` of `Origin.xml` is also in a DACPAC without data, so it is
  the catalog's count and not one of the rows written.

## go-mssqldb bulk copy (v1.12.0)

Probed live on 2025. [O]

| Case | Result |
|---|---|
| identity values, `hierarchyid`/`geometry` as bytes, `xml`, `json`, `vector` as text, extremes of `decimal`, `money`, `datetime2`, `datetimeoffset` | loaded exactly |
| column set of a sparse table | loaded |
| graph `$node_id` | loaded, using the real `$node_id_<hex>` name |
| `nvarchar` from raw UTF-16 bytes, unpaired surrogate included | loaded exactly |
| `rowversion` | refused by the server, as expected: leave it out |
| `sql_variant` | **panics** (`makeDecl` for type 0x62) |
| `varchar` whose code page differs from the database's | **wrong characters**: no `COLLATE` in the bulk declaration (`docs/open-threads.md` § Blocked on go-mssqldb) |
| sparse columns by name when a column set exists | not visible to the driver |
| NULL into a nullable column with a default | **stores the default** unless `KeepNulls` is set |
| 8 parallel loads into one table (clustered, unique, GUID key; heap with `TABLOCK`) | no deadlock, no lost rows |
| parallel loads into a table with a trusted CHECK or FOREIGN KEY constraint | **the first load marks them untrusted, and others at that moment fail**: Msg 4891, "schema change of the target table", or a deadlock (1205); seen on 2016, 2017, 2025. Once one load is done the others run undisturbed |
| rows that an index with `IGNORE_DUP_KEY` drops | no error; the count of rows is lower |
| 200,000 rows of 1 KB | 1.2 s, 3 MB heap: it streams |

### Reading rows with go-mssqldb

The driver decodes `nvarchar` through Go strings, so an unpaired surrogate is lost on read; `CONVERT(varbinary, …)` returns the
exact bytes that the file wants. Seen with v1.12.0 while building `dac/export_rows.go`, on 2016, 2017 and 2025, the times on 2025: [O]

- Four columns of one type, 200,000 rows, through `database/sql`, the driver's value against the cast to binary: `int` 170 and 167 ms, `bit` 134 and 166,
  `float` 220 and 186, `decimal` 362 and 189, `money` 244 and 176, `datetime2` 239 and 181, `uniqueidentifier` 197 and 209, `nvarchar(100)` 267 and
  283. Without `database/sql`, on the driver's own rows, the casts take 5 to 20 % less.
- **A cast to `varbinary(max)` takes almost four times as long as one to `varbinary(n)`** for short values: 1028 ms against 283. `hierarchyid`, which the
  driver reads as such a value, 873 ms against 163.
- The bytes of numbers, `money`, `datetime` and `smalldatetime` have the high byte first. `decimal` is precision, scale, 0, sign and 4 to 16 bytes of digits;
  `time`, `datetime2` and `datetimeoffset` begin with the scale and count in its units.
- A `sql_variant` comes without its type, and `SQL_VARIANT_PROPERTY` has it. `COLLATIONPROPERTY(name, 'TDSCollation')`, not
  documented, gives the five bytes of a collation. 200,000 rows of two: 3.4 s.
- **A `vector` can be converted to text only**, with 8 digits, or through `json` with 10 places behind the point; a `float32` can need 9 digits. Both together are
  exact but for numbers under 0.001, where the neighbour can come out. `json` fails from 1E28 on, with `TRY_CONVERT` too. 3,000 rows of 1536 dimensions: 7.7 s.

A temporary table takes the bytes of its `varchar` in the code page of tempdb, not of the
session's database. [O]

## `sql_variant` through T-SQL

Seen on 2016, 2017 and 2025 while building `dac/stage.go`. [O]

- `CONVERT(varchar(n), 0x…)` reads the bytes in the code page of the database.
  `ISNULL(CONVERT(varchar(n), NULL) COLLATE X, 0x…)` reads them in that of X.
- A float written with 17 digits comes back as another float for about one in 10,000, all
  seen between 1E16 and 1E18, and a denormal as 0.
- The five bytes of a collation are only in `tdscollation` of `sys.syscolumns`.
- `INSERT` takes `$node_id`, `$from_id` and `$to_id`, not in brackets.

## Other implementations

| Project | Language, license | Covers | Wrong or missing |
|---|---|---|---|
| [gsiems/bac-tract](https://github.com/gsiems/bac-tract) | Go, MIT | reads an **unzipped** bacpac; CSV, DDL, Oracle, PostgreSQL output | Infers widths by stripping trailing zeros and special-cases "adulterated" columns through a hand-written exceptions file. All four "anomalies" in its README are the prefix rules above misread: `bit` NOT NULL has a prefix, and six stray `00` or `FF` bytes are the rest of an 8-byte `(max)` prefix read as 2. No `nchar`, `sql_variant`, `xml`, `image`, `datetimeoffset`, `hierarchyid`, `geometry` reader. No writing |
| [StefanMaron/BusinessCentral.DbReader](https://github.com/StefanMaron/BusinessCentral.DbReader) | C#, MIT | reads bacpac and bak; checks `Origin.xml`; framing proved value by value against sqlpackage | Refuses types it never saw (`money`, `smalldatetime`, `datetimeoffset`, `xml`, CLR). Read only. Its provenance notes agree with our table everywhere they overlap |
| [kineco-au/bacpac-importer](https://github.com/kineco-au/bacpac-importer) | TypeScript (Bun), MIT | to SQLite, PostgreSQL, MySQL | Refuses `sql_variant`, spatial, `hierarchyid`; its README lists many types as unconfirmed; decodes `varchar` with a code page option, though the data is UTF-16 |
| [SchizoDuckie/BCPview](https://github.com/SchizoDuckie/BCPview) | C++, no license file found | views one `.BCP` file | Tries layouts until one parses; tested on synthetic files. **No license: do not copy** |
| [Elfsquad/bacpac2sqlite](https://github.com/Elfsquad/bacpac2sqlite), [AdamRossWalker/BACPACToD](https://github.com/AdamRossWalker/BACPACToD) | C# MIT; D, no license | readers | source not examined |
| [rr-wfm/MSBuild.Sdk.SqlProj](https://github.com/rr-wfm/MSBuild.Sdk.SqlProj), DacpacMerge, dacpac-diff and similar | C#, mostly MIT | build, merge, diff | wrappers over DacFx or XML edits, by their descriptions |

**No implementation found writes a bacpac, or publishes a dacpac, without
DacFx.** A search of GitHub and the web, so absence is not proof. We take facts,
not code, from the MIT projects; the table above was derived from our own bytes.

## What gosmo has

Checked against the source on 2026-12-31.

| Need | In gosmo | Gap |
|---|---|---|
| Catalog reads | per-object readers for nearly every type in the model | many are one or more round trips per object; Extract needs set-based reads |
| Dependency order | `orderObjects`, `readOrderEdges` (unexported) | works on live catalog keys; needs a form that takes a model |
| DDL text | `Scripter`, `ScriptDatabaseObjectList` | reads the server as it writes; cannot script from a file. Useful as a cross-check of the new generator |
| Bulk load | `Database.BulkInsert`, `PrepareBulkInsert` for many loads into one table: streaming, exact value checks | one batch per call; the two driver gaps above |
| `sql_variant` text | `variantExprs`, `variantLiteral` (unexported) | for scripts; the staging path has its own |
| A session across calls | `Database.InSession`, and `BulkInsertOn` for its temporary tables | none |
| Lexer | `tsql.Spans` | finds literals, comments, names; no grammar |
| Quoting, version gates, retry, script capture | yes | none |
| Packages, model, comparison, deployment plan | none | all new |

gokit has `fileutil.CreateStream` for an atomic streamed output file.

## Sources

- SqlPackage docs: [overview](https://learn.microsoft.com/en-us/sql/tools/sqlpackage/sqlpackage),
  [Extract](https://learn.microsoft.com/en-us/sql/tools/sqlpackage/sqlpackage-extract),
  [Publish](https://learn.microsoft.com/en-us/sql/tools/sqlpackage/sqlpackage-publish),
  [Export](https://learn.microsoft.com/en-us/sql/tools/sqlpackage/sqlpackage-export),
  [Import](https://learn.microsoft.com/en-us/sql/tools/sqlpackage/sqlpackage-import),
  [Script](https://learn.microsoft.com/en-us/sql/tools/sqlpackage/sqlpackage-script),
  [DeployReport and DriftReport](https://learn.microsoft.com/en-us/sql/tools/sqlpackage/sqlpackage-deploy-drift-report),
  [troubleshooting](https://learn.microsoft.com/en-us/sql/tools/sqlpackage/troubleshooting-issues-and-performance-with-sqlpackage);
  property lists and defaults from `sqlpackage /?` 170.4.83.3
- [[MS-DACPAC]](https://learn.microsoft.com/en-us/openspecs/sql_data_portability/ms-dacpac/c62984e2-0ab5-430d-b0e1-9b38835cc244),
  [[MS-DPDACPAC]](https://learn.microsoft.com/en-us/openspecs/sql_data_portability/ms-dpdacpac/2490dbe5-6197-493e-ac67-7a46521d2ea5)
- [Data-tier applications and the SSMS wizards](https://learn.microsoft.com/en-us/sql/relational-databases/data-tier-applications/data-tier-applications)
- [Microsoft.SqlServer.Dac.Model](https://learn.microsoft.com/en-us/dotnet/api/microsoft.sqlserver.dac.model),
  [microsoft/DacFx](https://github.com/microsoft/DacFx)
- [Azure SQL export limits](https://learn.microsoft.com/en-us/azure/azure-sql/database/database-export)
