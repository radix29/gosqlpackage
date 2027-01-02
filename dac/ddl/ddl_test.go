package ddl

import (
	"errors"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/model"
)

func readPackage(t testing.TB, file string) *model.Model {
	t.Helper()
	p, err := dacpac.Open(file, dacpac.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	r, err := p.OpenModel()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	m, err := model.Read(r)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func corpusModel(t testing.TB, name string) *model.Model {
	return readPackage(t, filepath.Join("../testdata/packages", name+".dacpac"))
}

// written are the types that the generator writes.
var written = []string{
	"SqlSchema", "SqlFilegroup", "SqlPartitionFunction", "SqlPartitionScheme", "SqlUserDefinedDataType", "SqlTableType", "SqlTable",
	"SqlPrimaryKeyConstraint", "SqlUniqueConstraint", "SqlForeignKeyConstraint", "SqlCheckConstraint", "SqlDefaultConstraint", "SqlEdgeConstraint",
	"SqlIndex", "SqlColumnStoreIndex", "SqlXmlIndex", "SqlSpatialIndex", "SqlStatistic",
	"SqlFullTextCatalog", "SqlFullTextStopList", "SqlSearchPropertyList", "SqlSearchProperty", "SqlFullTextIndex",
	"SqlView", "SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction",
	"SqlDmlTrigger", "SqlDatabaseDdlTrigger", "SqlSequence", "SqlSynonym", "SqlXmlSchemaCollection", "SqlRule", "SqlDefault", "SqlSecurityPolicy",
	"SqlApplicationRole", "SqlSelectiveXmlIndex", "SqlMessageType", "SqlContract", "SqlQueue", "SqlService", "SqlRemoteServiceBinding", "SqlBrokerPriority", "SqlRoute",
	"SqlDatabaseOptions", "SqlGenericDatabaseScopedConfigurationOptions", "SqlLogin", "SqlUser", "SqlRole", "SqlRoleMembership", "SqlPermissionStatement", "SqlExtendedProperty",
}

func text(out []Statement) string {
	var s []string
	for _, x := range out {
		sql := x.SQL
		if !x.Settings.AnsiNulls {
			sql = "ANSI_NULLS OFF: " + sql
		}
		if !x.Settings.QuotedIdentifiers {
			sql = "QUOTED_IDENTIFIER OFF: " + sql
		}
		switch {
		case x.Last:
			sql = "last: " + sql
		case x.AfterRows:
			sql = "after rows: " + sql
		}
		s = append(s, sql)
	}
	return strings.Join(s, "\n")
}

// The expected texts are written by hand from the sources in testdata/corpus.
// Runs of white space count as one space.
func TestCreate(t *testing.T) {
	for _, c := range []struct{ file, element, want string }{
		{"17/schema", "[sales]", `CREATE SCHEMA [sales] AUTHORIZATION [app_owner];`},
		{"17/names", "[s]]br]", `CREATE SCHEMA [s]]br] AUTHORIZATION [dbo];`},
		{"projects/shop", "[stock]", `CREATE SCHEMA [stock] AUTHORIZATION [dbo];`},
		{"17/schema", "[app_role]", `CREATE ROLE [app_role] AUTHORIZATION [dbo];`},
		{"17/schema", "[app_user]", `CREATE USER [app_user] WITHOUT LOGIN;`},
		{"17/options", "[owner1]", `CREATE USER [owner1] WITHOUT LOGIN WITH DEFAULT_SCHEMA = [other];`},
		{"17/options", "[disabled]", `CREATE USER [disabled] FOR LOGIN [gosmo_dac_disabled] WITH DEFAULT_SCHEMA = [nowhere];`},
		{"17/options", "[guests]", `CREATE USER [guests] FOR LOGIN [BUILTIN\Guests];`},
		{"17/options", `[NT AUTHORITY\SYSTEM]`, `IF SUSER_ID(N'NT AUTHORITY\SYSTEM') IS NULL BEGIN
			CREATE LOGIN [NT AUTHORITY\SYSTEM] FROM WINDOWS WITH DEFAULT_LANGUAGE = [us_english]; END;`},
		{"projects/principals", `[options]`, `IF SUSER_ID(N'options') IS NULL BEGIN
			CREATE LOGIN [options] WITH PASSWORD = N'not-A-secret-1', SID = 0x5C1D0F2E7B3A4C4E9A1B2C3D4E5F6072, DEFAULT_LANGUAGE = [Deutsch], CHECK_POLICY = OFF; END;`},
		{"projects/principals", `[expires]`, `IF SUSER_ID(N'expires') IS NULL BEGIN
			CREATE LOGIN [expires] WITH PASSWORD = N'not-A-secret-1' MUST_CHANGE, CHECK_EXPIRATION = ON; END;`},
		{"projects/principals", `[CONTOSO\someone]`, `IF SUSER_ID(N'CONTOSO\someone') IS NULL BEGIN
			CREATE LOGIN [CONTOSO\someone] FROM WINDOWS WITH DEFAULT_DATABASE = [tempdb], DEFAULT_LANGUAGE = [Deutsch]; END;`},
		{"projects/principals", `[contained]`, `CREATE USER [contained] WITH PASSWORD = N'not-A-secret-1', DEFAULT_SCHEMA = [app], DEFAULT_LANGUAGE = [Deutsch];`},
		{"projects/security_objects", `[ExternalUser]`, `CREATE USER [ExternalUser] FROM EXTERNAL PROVIDER; REVOKE CONNECT FROM [ExternalUser];`},
		{"17/schema", "[Grant.Connect.Database].[app_user].[dbo]", `after rows: GRANT CONNECT TO [app_user];`},
		{"17/schema", "[Deny.Delete.Object].[app_role].[app_owner].[sales].[Customer]", `after rows: DENY DELETE ON OBJECT::[sales].[Customer] TO [app_role] CASCADE AS [app_owner];`},
		{"17/schema", "[Grant.Update.Object].[app_role].[app_owner].[sales].[Customer].[name]", `after rows: GRANT UPDATE ON OBJECT::[sales].[Customer] ([name]) TO [app_role] AS [app_owner];`},
		{"17/schema", "[Grant.Execute.Schema].[app_role].[app_owner].[sales]", `after rows: GRANT EXECUTE ON SCHEMA::[sales] TO [app_role] WITH GRANT OPTION AS [app_owner];`},
		{"17/schema", "[Grant.Execute.Type].[app_user].[app_owner].[sales].[Lines]", `after rows: GRANT EXECUTE ON TYPE::[sales].[Lines] TO [app_user] AS [app_owner];`},
		{"17/schema", "[Grant.Impersonate.User].[app_role].[app_user].[app_user]", `after rows: GRANT IMPERSONATE ON USER::[app_user] TO [app_role] AS [app_user];`},
		{"17/schema", "[Grant.References.XmlSchemaCollection].[app_role].[dbo].[dbo].[Orders]", `after rows: GRANT REFERENCES ON XML SCHEMA COLLECTION::[dbo].[Orders] TO [app_role];`},
		{"projects/security_objects", "[Grant.Select.Schema].[AdminRole].[dbo].[dbo]", `after rows: GRANT SELECT ON SCHEMA::[dbo] TO [AdminRole];`},
		{"17/schema", "[SqlDatabaseOptions].[MS_Description]", `after rows: EXEC sys.sp_addextendedproperty @name = N'MS_Description', @value = N'The database';`},
		{"17/schema", "[SqlConstraint].[sales].[PK_Customer].[n]", `after rows: EXEC sys.sp_addextendedproperty @name = N'n', @value = 5,
			@level0type = N'SCHEMA', @level0name = N'sales', @level1type = N'TABLE', @level1name = N'Customer', @level2type = N'CONSTRAINT', @level2name = N'PK_Customer';`},
		{"17/schema", "[SqlSubroutineParameter].[sales].[Place].[@customer].[p]", `after rows: EXEC sys.sp_addextendedproperty @name = N'p', @value = N'param',
			@level0type = N'SCHEMA', @level0name = N'sales', @level1type = N'PROCEDURE', @level1name = N'Place', @level2type = N'PARAMETER', @level2name = N'@customer';`},
		{"17/schema", "[dbo].[Code]", `CREATE TYPE [dbo].[Code] FROM char(4) NOT NULL;`},
		{"17/types", "[dbo].[Note]", `CREATE TYPE [dbo].[Note] FROM nvarchar(max) NULL;`},
		{"17/types", "[dbo].[Price]", `CREATE TYPE [dbo].[Price] FROM decimal(9, 3) NOT NULL;`},
		{"17/schema", "[pf_int]", `CREATE PARTITION FUNCTION [pf_int] (int) AS RANGE LEFT FOR VALUES (10, 20);`},
		{"17/schema", "[pf_year]", `CREATE PARTITION FUNCTION [pf_year] (datetime2(0)) AS RANGE RIGHT FOR VALUES ('2023-01-01T00:00:00', '2024-01-01T00:00:00');`},
		{"17/schema", "[ps_int]", `CREATE PARTITION SCHEME [ps_int] AS PARTITION [pf_int] TO ([PRIMARY], [PRIMARY], [PRIMARY], [PRIMARY]);`},
		{"17/schema", "[sales].[Lines]", `CREATE TYPE [sales].[Lines] AS TABLE (
			[n] int IDENTITY(1, 1) NOT NULL, [code] char(4) COLLATE Latin1_General_BIN2 DEFAULT ('none') NOT NULL, [qty] int NULL,
			[twice] AS ([qty]*(2)),
			UNIQUE CLUSTERED ([code], [n] DESC), PRIMARY KEY NONCLUSTERED ([n]), CHECK ([qty]>(0)), INDEX [ix_qty] ([qty]) );`},
		{"17/options", "[dbo].[Everything]", `CREATE TYPE [dbo].[Everything] AS TABLE (
			[id] int IDENTITY(7, 3) NOT NULL, [g] uniqueidentifier DEFAULT (newsequentialid()) ROWGUIDCOL NOT NULL, [a] int NOT NULL, [b] int NOT NULL,
			[twice] AS ([a]*(2)) PERSISTED NOT NULL, [half] AS ([a]/(2)) PERSISTED,
			UNIQUE NONCLUSTERED ([a]) WITH (IGNORE_DUP_KEY = ON), PRIMARY KEY CLUSTERED ([id]) WITH (IGNORE_DUP_KEY = ON), CHECK ([a]>[b]) );`},
		{"17/types", "[dbo].[Numbers]", `CREATE TABLE [dbo].[Numbers] ( [id] int IDENTITY(10, 5) NOT NULL,
			[ti] tinyint NOT NULL, [tin] tinyint NULL, [si] smallint NOT NULL, [sin] smallint NULL, [i] int NOT NULL, [inn] int NULL,
			[bi] bigint NOT NULL, [bin] bigint NULL, [b] bit NOT NULL, [bn] bit NULL, [r] real NOT NULL, [rn] real NULL,
			[f] float(53) NOT NULL, [fn] float(53) NULL, [f24] real NOT NULL,
			[d] decimal(38, 0) NOT NULL, [dn] decimal(38, 38) NULL, [d1] decimal(1, 0) NOT NULL, [n] numeric(18, 4) NOT NULL, [nn] numeric(18, 4) NULL,
			[m] money NOT NULL, [mn] money NULL, [sm] smallmoney NOT NULL, [smn] smallmoney NULL,
			[c] AS ([i]*(2)), [cp] AS (CONVERT([bigint],[i])+(1)) PERSISTED NOT NULL, [rv] rowversion NOT NULL );`},
		{"17/types", "[dbo].[Times]", `CREATE TABLE [dbo].[Times] ( [id] int NOT NULL, [d] date NOT NULL, [dn] date NULL,
			[t0] time(0) NOT NULL, [t3] time(3) NULL, [t7] time(7) NULL, [d20] datetime2(0) NOT NULL, [d23] datetime2(3) NULL, [d27] datetime2(7) NULL,
			[o0] datetimeoffset(0) NOT NULL, [o3] datetimeoffset(3) NULL, [o7] datetimeoffset(7) NULL,
			[dt] datetime NOT NULL, [dtn] datetime NULL, [sd] smalldatetime NOT NULL, [sdn] smalldatetime NULL );`},
		{"17/types", "[dbo].[Aliased]", `CREATE TABLE [dbo].[Aliased] ( [id] int NOT NULL, [p] [dbo].[Phone] NOT NULL, [pn] [dbo].[Phone] NULL,
			[n] [dbo].[Note] NULL, [nr] [dbo].[Note] NOT NULL, [pr] [dbo].[Price] NOT NULL, [prn] [dbo].[Price] NULL );`},
		{"17/types", "[dbo].[Sparse]", `CREATE TABLE [dbo].[Sparse] ( [id] int NOT NULL, [a] int SPARSE NULL, [b] nvarchar(20) SPARSE NULL,
			[every] xml COLUMN_SET FOR ALL_SPARSE_COLUMNS );`},
		{"17/attributes", "[dbo].[InRow]", `CREATE TABLE [dbo].[InRow] ( [id] int NOT NULL, [t] text NULL );
			EXEC sys.sp_tableoption N'[dbo].[InRow]', N'text in row', 500;`},
		{"17/attributes", "[dbo].[It's ]]odd]", `CREATE TABLE [dbo].[It's ]]odd] ( [id] int NOT NULL );
			after rows: EXEC sys.sp_tableoption N'[dbo].[It''s ]]odd]', N'table lock on bulk load', 1;`},
		{"17/attributes", "[dbo].[XmlParted]", `CREATE TABLE [dbo].[XmlParted] ( [id] int NOT NULL, [x] xml NULL ) ON [ps] ([id])
			WITH (DATA_COMPRESSION = PAGE ON PARTITIONS (2 TO 3), XML_COMPRESSION = ON ON PARTITIONS (1, 3 TO 4));`},
		{"17/attributes", "[dbo].[PK_XmlBoth]", `ALTER TABLE [dbo].[XmlBoth] ADD CONSTRAINT [PK_XmlBoth] PRIMARY KEY CLUSTERED ([id]) WITH (DATA_COMPRESSION = PAGE, XML_COMPRESSION = ON);`},
		{"17/attributes", "[dbo].[UQ_XmlBoth]", `ALTER TABLE [dbo].[XmlBoth] ADD CONSTRAINT [UQ_XmlBoth] UNIQUE NONCLUSTERED ([u]) WITH (XML_COMPRESSION = ON);`},
		{"17/attributes", "[dbo].[XmlIndexParted].[px]", `CREATE PRIMARY XML INDEX [px] ON [dbo].[XmlIndexParted] ([x]) WITH (XML_COMPRESSION = ON ON PARTITIONS (2 TO 3));`},
		{"17/attributes", "[dbo].[XmlBoth].[sx]", `CREATE XML INDEX [sx] ON [dbo].[XmlBoth] ([x]) USING XML INDEX [px] FOR PATH WITH (XML_COMPRESSION = ON);`},
		{"17/attributes", "[dbo].[Parted].[ix_incremental]", `CREATE NONCLUSTERED INDEX [ix_incremental] ON [dbo].[Parted] ([a])
			WITH (FILLFACTOR = 70, STATISTICS_NORECOMPUTE = ON, STATISTICS_INCREMENTAL = ON) ON [ps] ([id]);`},
		{"17/attributes", "[dbo].[PK_PartedKey]", `ALTER TABLE [dbo].[PartedKey] ADD CONSTRAINT [PK_PartedKey] PRIMARY KEY CLUSTERED ([id]) WITH (STATISTICS_INCREMENTAL = ON) ON [ps] ([id]);`},
		{"17/attributes", "[dbo].[Parted].[st_all]", `CREATE STATISTICS [st_all] ON [dbo].[Parted] ([id], [b]) WITH NORECOMPUTE, INCREMENTAL = ON, AUTO_DROP = ON;`},
		{"17/attributes", "[dbo].[OrderedNonclustered].[ncci]", `CREATE NONCLUSTERED COLUMNSTORE INDEX [ncci] ON [dbo].[OrderedNonclustered] ([a], [b], [c]) ORDER ([a], [c]) WHERE ([a]>(1))
			WITH (DATA_COMPRESSION = COLUMNSTORE_ARCHIVE);`},
		{"17/attributes", "[dbo].[Halves]", `CREATE TABLE [dbo].[Halves] ( [id] int NOT NULL, [h] vector(3, float16) NULL, [v] vector(4) NULL );`},
		{"17/attributes", "[CE_FEEDBACK]", `ALTER DATABASE SCOPED CONFIGURATION SET CE_FEEDBACK = OFF; ALTER DATABASE SCOPED CONFIGURATION FOR SECONDARY SET CE_FEEDBACK = ON;`},
		{"17/attributes", "[DOP_FEEDBACK]", `ALTER DATABASE SCOPED CONFIGURATION FOR SECONDARY SET DOP_FEEDBACK = OFF;`},
		{"17/attributes", "[PAUSED_RESUMABLE_INDEX_ABORT_DURATION_MINUTES]", `ALTER DATABASE SCOPED CONFIGURATION SET PAUSED_RESUMABLE_INDEX_ABORT_DURATION_MINUTES = 60;`},
		{"17/attributes", "[ELEVATE_ONLINE]", `last: ALTER DATABASE SCOPED CONFIGURATION SET ELEVATE_ONLINE = WHEN_SUPPORTED;`},
		{"17/types", "[dbo].[Vectors]", `CREATE TABLE [dbo].[Vectors] ( [id] int NOT NULL, [v] vector(3) NOT NULL, [vn] vector(3) NULL );`},
		{"17/schema", "[sales].[Order]", `CREATE TABLE [sales].[Order] ( [id] bigint NOT NULL, [customer] int NOT NULL, [placed] datetime2(0) NOT NULL,
			[state] tinyint NOT NULL, [note] nvarchar(max) NULL, [parent] bigint NULL ) ON [ps_year] ([placed]);
			ALTER TABLE [sales].[Order] SET (LOCK_ESCALATION = AUTO);`},
		{"17/options", "[dbo].[Heap]", `CREATE TABLE [dbo].[Heap] ( [id] int NOT NULL, [v] varchar(20) NULL ) WITH (DATA_COMPRESSION = PAGE);`},
		{"17/options", "[dbo].[TableNoAnsiNulls]", `ANSI_NULLS OFF: CREATE TABLE [dbo].[TableNoAnsiNulls] ( [id] int NULL );`},
		{"17/names", "[s.dot].[PK ]]'.x]", `ALTER TABLE [s.dot].[we ird.$%/x] ADD CONSTRAINT [PK ]]'.x] PRIMARY KEY CLUSTERED ([a]]b]);`},
		{"17/schema", "[sales].[PK_Customer]", `ALTER TABLE [sales].[Customer] ADD CONSTRAINT [PK_Customer] PRIMARY KEY CLUSTERED ([id]) WITH (PAD_INDEX = ON, FILLFACTOR = 80);`},
		{"17/schema", "[sales].[PK_Order]", `ALTER TABLE [sales].[Order] ADD CONSTRAINT [PK_Order] PRIMARY KEY NONCLUSTERED ([id]) ON [PRIMARY];`},
		{"17/options", "[dbo].[PK_Parts]", `ALTER TABLE [dbo].[Parts] ADD CONSTRAINT [PK_Parts] PRIMARY KEY CLUSTERED ([id]) ON [ps] ([id]);`},
		{"17/options", "[dbo].[UQ_a]", `ALTER TABLE [dbo].[Keys] ADD CONSTRAINT [UQ_a] UNIQUE NONCLUSTERED ([a]) WITH (PAD_INDEX = ON, FILLFACTOR = 60,
			STATISTICS_NORECOMPUTE = ON, ALLOW_ROW_LOCKS = OFF, ALLOW_PAGE_LOCKS = OFF);`},
		{"17/options", "[dbo].[UQ_e]", `ALTER TABLE [dbo].[Keys] ADD CONSTRAINT [UQ_e] UNIQUE NONCLUSTERED ([e]) WITH (DATA_COMPRESSION = PAGE) ON [fg2];`},
		{"17/options", "[dbo].[UQ_clustered]", `ALTER TABLE [dbo].[Unusual] ADD CONSTRAINT [UQ_clustered] UNIQUE CLUSTERED ([a]);`},
		{"17/schema", "[sales].[FK_Order_Customer]", `ALTER TABLE [sales].[Order] WITH CHECK ADD CONSTRAINT [FK_Order_Customer] FOREIGN KEY ([customer]) REFERENCES [sales].[Customer] ([id]) ON DELETE CASCADE;`},
		{"17/schema", "[dbo].[FK_AB]", `ALTER TABLE [dbo].[CycleA] WITH CHECK ADD CONSTRAINT [FK_AB] FOREIGN KEY ([b]) REFERENCES [dbo].[CycleB] ([id]) ON UPDATE CASCADE;`},
		{"17/schema", "[sales].[FK_Order_Parent]", `ALTER TABLE [sales].[Order] WITH NOCHECK ADD CONSTRAINT [FK_Order_Parent] FOREIGN KEY ([parent]) REFERENCES [sales].[Order] ([id]) NOT FOR REPLICATION;`},
		{"17/schema", "[dbo].[FK_disabled]", `ALTER TABLE [dbo].[Trust] WITH NOCHECK ADD CONSTRAINT [FK_disabled] FOREIGN KEY ([a]) REFERENCES [sales].[Customer] ([id]);
			ALTER TABLE [dbo].[Trust] NOCHECK CONSTRAINT [FK_disabled];`},
		{"17/schema", "[dbo].[CK_untrusted]", `ALTER TABLE [dbo].[Trust] WITH NOCHECK ADD CONSTRAINT [CK_untrusted] CHECK ([a]>(0));`},
		{"17/schema", "[sales].[CK_Order_state]", `ALTER TABLE [sales].[Order] WITH NOCHECK ADD CONSTRAINT [CK_Order_state] CHECK NOT FOR REPLICATION ([state]<(10));`},
		{"17/schema", "[sales].[DF_Customer_grade]", `ALTER TABLE [sales].[Customer] ADD CONSTRAINT [DF_Customer_grade] DEFAULT ('A') FOR [grade];`},
		{"17/schema", "[sales].[Order].[CX_Order]", `CREATE CLUSTERED INDEX [CX_Order] ON [sales].[Order] ([placed], [id] DESC)
			WITH (DATA_COMPRESSION = PAGE ON PARTITIONS (1), DATA_COMPRESSION = ROW ON PARTITIONS (2 TO 3)) ON [ps_year] ([placed]);`},
		{"17/schema", "[sales].[Order].[IX_Order_customer]", `CREATE NONCLUSTERED INDEX [IX_Order_customer] ON [sales].[Order] ([customer]) INCLUDE ([state]) WHERE ([state]>(1))
			WITH (FILLFACTOR = 70, STATISTICS_NORECOMPUTE = ON, ALLOW_ROW_LOCKS = OFF, ALLOW_PAGE_LOCKS = OFF) ON [ps_year] ([placed]);`},
		{"17/schema", "[sales].[Order].[UX_Order]", `CREATE UNIQUE NONCLUSTERED INDEX [UX_Order] ON [sales].[Order] ([id], [placed]) WITH (IGNORE_DUP_KEY = ON) ON [ps_year] ([placed]);`},
		{"17/schema", "[sales].[Order].[IX_Order_off]", `CREATE NONCLUSTERED INDEX [IX_Order_off] ON [sales].[Order] ([state]) ON [PRIMARY];
			after rows: ALTER INDEX [IX_Order_off] ON [sales].[Order] DISABLE;`},
		{"17/schema", "[dbo].[Resumable].[ix_seq]", `CREATE NONCLUSTERED INDEX [ix_seq] ON [dbo].[Resumable] ([id]) WITH (OPTIMIZE_FOR_SEQUENTIAL_KEY = ON);`},
		{"17/schema", "[sales].[Totals].[CX_Totals]", `CREATE UNIQUE CLUSTERED INDEX [CX_Totals] ON [sales].[Totals] ([customer]);`},
		{"17/schema", "[dbo].[Facts].[CCI]", `CREATE CLUSTERED COLUMNSTORE INDEX [CCI] ON [dbo].[Facts] WITH (COMPRESSION_DELAY = 10);`},
		{"17/schema", "[dbo].[FactsNc].[NCCI]", `CREATE NONCLUSTERED COLUMNSTORE INDEX [NCCI] ON [dbo].[FactsNc] ([d], [k]) WHERE ([k]>(5))
			WITH (DATA_COMPRESSION = COLUMNSTORE_ARCHIVE ON PARTITIONS (1 TO 3)) ON [ps_int] ([d]);`},
		{"17/schema", "[dbo].[Docs].[XP]", `CREATE PRIMARY XML INDEX [XP] ON [dbo].[Docs] ([x]);`},
		{"17/schema", "[dbo].[Docs].[XS_value]", `CREATE XML INDEX [XS_value] ON [dbo].[Docs] ([x]) USING XML INDEX [XP] FOR VALUE;`},
		{"17/schema", "[dbo].[Docs].[SP_g]", `CREATE SPATIAL INDEX [SP_g] ON [dbo].[Docs] ([g]) USING GEOGRAPHY_AUTO_GRID;`},
		{"17/schema", "[dbo].[Docs].[SP_p]", `CREATE SPATIAL INDEX [SP_p] ON [dbo].[Docs] ([p]) USING GEOMETRY_GRID WITH (BOUNDING_BOX = (0, 0, 500, 200), GRIDS = (LOW, LOW, MEDIUM, HIGH), CELLS_PER_OBJECT = 64);`},
		{"17/options", "[dbo].[Shapes].[SP_auto]", `CREATE SPATIAL INDEX [SP_auto] ON [dbo].[Shapes] ([p]) USING GEOMETRY_AUTO_GRID WITH (BOUNDING_BOX = (0, 0, 1, 1));`},
		{"17/schema", "[sales].[Order].[st_order]", `CREATE STATISTICS [st_order] ON [sales].[Order] ([state], [customer]) WHERE ([state]>(2)) WITH NORECOMPUTE;`},
		{"17/options", "[fg2]", `ALTER DATABASE CURRENT ADD FILEGROUP [fg2];
			DECLARE @folder nvarchar(max) = CONVERT(nvarchar(max), SERVERPROPERTY('InstanceDefaultDataPath')), @db nvarchar(max) = DB_NAME();
			DECLARE @sql nvarchar(max) = N'ALTER DATABASE CURRENT ADD FILE (NAME = N''' + REPLACE(@db, N'''', N'''''') + N'_fg_fg2'', FILENAME = N''' + REPLACE(@folder + @db, N'''', N'''''') + N'_fg_fg2.ndf'') TO FILEGROUP [fg2];';
			EXEC (@sql);`},
		{"17/schema", "[sales].[ByCustomer]", `CREATE FUNCTION sales.ByCustomer (@c int) RETURNS TABLE WITH SCHEMABINDING AS RETURN (SELECT id, placed FROM sales.[Order] WHERE customer = @c);`},
		{"17/schema", "[dbo].[Checked]", `-- Text kept as written: comments before the head, odd spacing, WITH CHECK OPTION.
			/* leading */ create VIEW dbo.Checked (a, [b c]) WITH VIEW_METADATA AS SELECT id, name FROM sales.Customer WHERE id > 0 WITH CHECK OPTION -- trailing`},
		{"17/schema", "[dbo].[OldSettings]", `QUOTED_IDENTIFIER OFF: ANSI_NULLS OFF: CREATE PROCEDURE dbo.OldSettings AS SELECT "text" AS a WHERE NULL = NULL;`},
		{"17/options", "[dbo].[NoAnsiNulls]", `ANSI_NULLS OFF: CREATE PROCEDURE dbo.NoAnsiNulls AS SELECT 1 AS one;`},
		{"17/options", "[dbo].[ViewQuoted]", `QUOTED_IDENTIFIER OFF: CREATE VIEW dbo.ViewQuoted AS SELECT "abc" AS c;`},
		{"17/options", "[dbo].[FnQuoted]", `QUOTED_IDENTIFIER OFF: CREATE FUNCTION dbo.FnQuoted () RETURNS int AS BEGIN RETURN LEN("abc") END`},
		{"17/schema", "[sales].[TR_Order2]", `after rows: CREATE TRIGGER sales.TR_Order2 ON sales.[Order] WITH EXECUTE AS CALLER FOR INSERT NOT FOR REPLICATION AS RETURN;
			after rows: EXEC sys.sp_settriggerorder N'[sales].[TR_Order2]', N'First', N'INSERT';`},
		{"17/schema", "[sales].[TR_Order3]", `after rows: CREATE TRIGGER sales.TR_Order3 ON sales.[Order] AFTER DELETE AS RETURN;
			after rows: DISABLE TRIGGER [sales].[TR_Order3] ON [sales].[Order];`},
		{"17/options", "[dbo].[TR_Order]", `after rows: CREATE TRIGGER dbo.TR_Order ON dbo.Keys WITH EXECUTE AS OWNER AFTER UPDATE, DELETE AS SELECT 1;
			after rows: EXEC sys.sp_settriggerorder N'[dbo].[TR_Order]', N'First', N'UPDATE';
			after rows: EXEC sys.sp_settriggerorder N'[dbo].[TR_Order]', N'Last', N'DELETE';`},
		{"17/options", "[TR_DatabaseOrder]", `after rows: CREATE TRIGGER TR_DatabaseOrder ON DATABASE FOR CREATE_XML_SCHEMA_COLLECTION, DROP_XML_SCHEMA_COLLECTION AS RETURN;
			after rows: DISABLE TRIGGER [TR_DatabaseOrder] ON DATABASE;
			after rows: DECLARE @event sysname = (SELECT type_name FROM sys.trigger_event_types WHERE type = 177);
			EXEC sys.sp_settriggerorder N'[TR_DatabaseOrder]', N'First', @event, N'DATABASE';
			after rows: DECLARE @event sysname = (SELECT type_name FROM sys.trigger_event_types WHERE type = 179);
			EXEC sys.sp_settriggerorder N'[TR_DatabaseOrder]', N'Last', @event, N'DATABASE';`},
		{"17/schema", "[sales].[OrderNo]", `CREATE SEQUENCE [sales].[OrderNo] AS bigint INCREMENT BY 5 MINVALUE 100 MAXVALUE 100000 CYCLE CACHE 20;`},
		{"17/schema", "[dbo].[Plain]", `CREATE SEQUENCE [dbo].[Plain] AS tinyint START WITH 1 INCREMENT BY 1 NO CACHE;`},
		{"17/options", "[dbo].[Up]", `CREATE SEQUENCE [dbo].[Up] AS int INCREMENT BY 1;`},
		{"17/schema", "[dbo].[Cust]", `CREATE SYNONYM [dbo].[Cust] FOR [sales].[Customer];`},
		{"17/schema", "[dbo].[Orders]", `CREATE XML SCHEMA COLLECTION [dbo].[Orders] AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema" xmlns:t="urn:o" targetNamespace="urn:o">
			<xsd:element name="o" type="xsd:int" /> </xsd:schema>';`},
		{"17/server", "[dbo].[Positive]", `CREATE RULE [dbo].[Positive] AS @x > 0;
			after rows: EXEC sys.sp_bindrule N'[dbo].[Positive]', N'[dbo].[Bound].[a]';
			after rows: EXEC sys.sp_bindrule N'[dbo].[Positive]', N'[dbo].[Amount]', N'futureonly';`},
		{"17/server", "[dbo].[Zero]", `CREATE DEFAULT [dbo].[Zero] AS 0;
			after rows: EXEC sys.sp_bindefault N'[dbo].[Zero]', N'[dbo].[Placed].[id]';`},
		{"17/schema", "[dbo].[Temporal]", `CREATE TABLE [dbo].[Temporal] ( [id] int NOT NULL, [v] nvarchar(20) NULL, [f] datetime2(7) NOT NULL, [t] datetime2(7) NOT NULL );
			after rows: ALTER TABLE [dbo].[Temporal] ADD PERIOD FOR SYSTEM_TIME ([f], [t]);
			after rows: ALTER TABLE [dbo].[Temporal] ALTER COLUMN [f] ADD HIDDEN;
			after rows: ALTER TABLE [dbo].[Temporal] ALTER COLUMN [t] ADD HIDDEN;
			after rows: ALTER TABLE [dbo].[Temporal] SET (SYSTEM_VERSIONING = ON (HISTORY_TABLE = [hist].[Temporal], DATA_CONSISTENCY_CHECK = OFF));`},
		{"14/schema", "[dbo].[Retained]", `CREATE TABLE [dbo].[Retained] ( [id] int NOT NULL, [f] datetime2(7) NOT NULL, [t] datetime2(7) NOT NULL );
			after rows: ALTER TABLE [dbo].[Retained] ADD PERIOD FOR SYSTEM_TIME ([f], [t]);
			after rows: ALTER TABLE [dbo].[Retained] SET (SYSTEM_VERSIONING = ON (HISTORY_TABLE = [hist].[Retained], DATA_CONSISTENCY_CHECK = OFF, HISTORY_RETENTION_PERIOD = 6 MONTHS));`},
		{"projects/temporal_tables", "[dbo].[EmployeeHistory].[ix_EmployeeHistory]", `CREATE CLUSTERED INDEX [ix_EmployeeHistory] ON [dbo].[EmployeeHistory] ([SysEndTime], [SysStartTime]) WITH (DATA_COMPRESSION = PAGE);`},
		{"17/schema", "[dbo].[Person]", `CREATE TABLE [dbo].[Person] ( [id] int NOT NULL, [name] nvarchar(50) NULL ) AS NODE;`},
		{"17/schema", "[dbo].[Likes]", `CREATE TABLE [dbo].[Likes] ( [since] date NULL ) AS EDGE;`},
		{"17/schema", "[dbo].[Knows]", `CREATE TABLE [dbo].[Knows] AS EDGE;`},
		{"17/schema", "[dbo].[Knows].[GRAPH_UNIQUE_INDEX_05360D5C68E246B6933E370BD00CE0E1]", `CREATE UNIQUE NONCLUSTERED INDEX [GRAPH_UNIQUE_INDEX_05360D5C68E246B6933E370BD00CE0E1] ON [dbo].[Knows] ($edge_id);
			DECLARE @sql nvarchar(max) = (SELECT N'DROP INDEX ' + QUOTENAME(name) + N' ON [dbo].[Knows];' FROM sys.indexes
			WHERE object_id = OBJECT_ID(N'[dbo].[Knows]') AND name LIKE N'GRAPH[_]UNIQUE[_]INDEX[_]%' AND name <> N'GRAPH_UNIQUE_INDEX_05360D5C68E246B6933E370BD00CE0E1');
			IF @sql IS NOT NULL EXEC (@sql);`},
		{"17/schema", "[dbo].[EC_Knows]", `ALTER TABLE [dbo].[Knows] WITH CHECK ADD CONSTRAINT [EC_Knows] CONNECTION ([dbo].[Person] TO [dbo].[Person]) ON DELETE CASCADE;`},
		{"17/options", "[dbo].[EC_E1]", `ALTER TABLE [dbo].[E1] WITH NOCHECK ADD CONSTRAINT [EC_E1] CONNECTION ([dbo].[N1] TO [dbo].[N1]);
			ALTER TABLE [dbo].[E1] NOCHECK CONSTRAINT [EC_E1];`},
		{"17/schema", "[dbo].[OrderPolicy]", `after rows: CREATE SECURITY POLICY [dbo].[OrderPolicy] ADD FILTER PREDICATE [dbo].[Allow]([id]) ON [dbo].[Trust],
			ADD BLOCK PREDICATE [dbo].[Allow]([id]) ON [dbo].[Trust] AFTER INSERT WITH (STATE = OFF, SCHEMABINDING = ON);`},
		{"13/options", "[dbo].[Loose]", `after rows: CREATE SECURITY POLICY [dbo].[Loose] ADD BLOCK PREDICATE [dbo].[Pred]([id]) ON [dbo].[Heap] BEFORE DELETE
			WITH (STATE = ON, SCHEMABINDING = OFF) NOT FOR REPLICATION;`},
		{"projects/shop", "[stock].[Part].[IX_kind]", `CREATE NONCLUSTERED INDEX [IX_kind] ON [stock].[Part] ([kind]) INCLUDE ([qty]) WHERE kind is not null and qty > 5;`},
	} {
		m := corpusModel(t, c.file)
		n := 0
		for _, e := range m.Index().Named(c.element) {
			if !slices.Contains(written, e.Type) {
				continue
			}
			n++
			out, err := New(m, model.Platform{Major: 17}).Create(e)
			if err != nil {
				t.Error(err)
			}
			got, want := strings.Join(strings.Fields(text(out)), " "), strings.Join(strings.Fields(c.want), " ")
			if got != want {
				t.Errorf("%s of %s:\n got %s\nwant %s", c.element, c.file, got, want)
			}
		}
		if n != 1 {
			t.Errorf("%d elements %s in %s", n, c.element, c.file)
		}
	}
}

// A constraint without a name has none in the statement, though the file has the
// one the server made up; one of a function's table has no statement.
func TestUnnamedConstraints(t *testing.T) {
	m := corpusModel(t, "projects/shop")
	var got []string
	for _, e := range m.Elements {
		if e.Name == "" && slices.Contains(written, e.Type) {
			out, err := New(m, model.Platform{}).Create(e)
			if err != nil {
				t.Error(err)
			}
			got = append(got, text(out))
		}
	}
	for _, want := range []string{
		"ALTER TABLE [stock].[Part] ADD PRIMARY KEY CLUSTERED ([id]);",
		"ALTER TABLE [stock].[Part] ADD UNIQUE NONCLUSTERED ([code]);",
		"ALTER TABLE [dbo].[PartUse] ADD PRIMARY KEY CLUSTERED ([part], [when] DESC);",
		"ALTER TABLE [dbo].[PartUse] WITH CHECK ADD FOREIGN KEY ([part]) REFERENCES [stock].[Part] ([id]);",
		"ALTER TABLE [stock].[Part] WITH CHECK ADD CHECK (qty between 1 and 500);",
		"ALTER TABLE [stock].[Part] ADD DEFAULT 1 FOR [qty];",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("no statement %s in\n%s", want, strings.Join(got, "\n"))
		}
	}

	m = corpusModel(t, "17/schema")
	n := 0
	for _, e := range m.Elements {
		if r := e.Relationship("DefiningTable"); len(r) == 1 && r[0].Reference.Name == "[dbo].[Split]" {
			n++
			if out, err := New(m, model.Platform{}).Create(e); out != nil || err != nil {
				t.Errorf("%s of a function's table: %v, %v", e.Type, out, err)
			}
		}
	}
	if n != 2 {
		t.Errorf("%d constraints of a function's table", n)
	}
}

// Everything in the corpus is written or refused with an [ErrUnsupported], and
// what is refused of the types that are written is known.
func TestCorpusRefusals(t *testing.T) {
	files, err := filepath.Glob("../testdata/packages/*/*.dacpac")
	if err != nil || len(files) < 20 {
		t.Fatal(len(files), err)
	}
	name := regexp.MustCompile(`\[.*`)
	got := map[string]bool{}
	for _, file := range files {
		m := readPackage(t, file)
		g := New(m, model.Platform{Major: 17})
		for _, e := range m.Elements {
			out, err := g.Create(e)
			switch {
			case err == nil:
				if !slices.Contains(written, e.Type) {
					t.Errorf("%s: %s is written", file, e.Type)
				}
			case !errors.Is(err, ErrUnsupported) || out != nil:
				t.Errorf("%s: %v, %v", file, out, err)
			case slices.Contains(written, e.Type):
				for _, l := range strings.Split(err.Error(), "\n") {
					_, what, _ := strings.Cut(l, ErrUnsupported.Error()+": ")
					got[strings.TrimSpace(name.ReplaceAllString(what, ""))] = true
				}
			}
		}
	}
	if len(got) > 0 {
		t.Errorf("refused:\n%s", strings.Join(slices.Sorted(maps.Keys(got)), "\n"))
	}
}

// Every property and relationship in the corpus counts: without it the statements
// are others, or it is refused. One that the generator overlooked would be lost
// without a word.
func TestNothingIsOverlooked(t *testing.T) {
	// What does not have to change a statement, by the name of the attribute.
	idle := map[string]func(e *model.Element, value string) bool{
		"Schema": func(*model.Element, string) bool { return true }, // the name says it
		// For the order of creation.
		"CheckExpressionDependencies": func(*model.Element, string) bool { return true },
		"ExpressionDependencies":      func(*model.Element, string) bool { return true },
		"BodyDependencies":            func(*model.Element, string) bool { return true },
		// Of the index, historyCompression.
		"IsAutoGeneratedHistoryTable": func(*model.Element, string) bool { return true },
		"RetentionUnit":               func(_ *model.Element, v string) bool { return v == "-1" },
		"DynamicObjectForChangeTable": func(*model.Element, string) bool { return true },
		"ForObject":                   func(*model.Element, string) bool { return true },
		"Increment":                   func(_ *model.Element, v string) bool { return v == "1" },
		"IsPersistedNullable": func(e *model.Element, value string) bool {
			return value == "True" || !isTrue(e, "IsPersisted")
		},
		"IsMax": func(e *model.Element, _ string) bool { return e.Relationship("Type")[0].Reference.Name == "[date]" },
		// The list of a clustered columnstore index is that of the table.
		"ColumnSpecifications": func(e *model.Element, _ string) bool {
			return e.Type == "SqlColumnStoreIndex" && isTrue(e, "IsClustered")
		},
		"IsActivationOn":  func(_ *model.Element, v string) bool { return v == "True" },                             // the server's default
		"IsDefault":       func(e *model.Element, _ string) bool { return e.Type == "SqlContractMessageSpecifier" }, // its name is [DEFAULT]
		"MaxQueueReaders": func(_ *model.Element, v string) bool { return v == "0" },
		// Automatic grids: the scheme says it.
		"GridDensityLevel1": func(_ *model.Element, v string) bool { return v == "0" },
		"GridDensityLevel2": func(_ *model.Element, v string) bool { return v == "0" },
		"GridDensityLevel3": func(_ *model.Element, v string) bool { return v == "0" },
		"GridDensityLevel4": func(_ *model.Element, v string) bool { return v == "0" },
		// The server makes the columns of CHANGETABLE.
		"Columns": func(e *model.Element, _ string) bool { return e.Type == "SqlDynamicColumnSource" },
		// Of the database: for CREATE DATABASE, without a meaning today, or said by PageVerifyMode.
		"Collation":              func(e *model.Element, _ string) bool { return e.Type == "SqlDatabaseOptions" },
		"IsFullTextEnabled":      func(*model.Element, string) bool { return true },
		"IsTornPageProtectionOn": func(*model.Element, string) bool { return true },
		"DefaultFilegroup": func(e *model.Element, _ string) bool {
			return true // PRIMARY in the corpus; another is in TestDatabaseOptions
		},
		"DefaultLanguage":         func(e *model.Element, v string) bool { return e.Type == "SqlDatabaseOptions" && v == "" },
		"DefaultFullTextLanguage": func(_ *model.Element, v string) bool { return v == "" },
		// The name of the element has it too, and Login the name of the login.
		"Grantor":               func(*model.Element, string) bool { return true },
		"LoginIdentifierScript": func(*model.Element, string) bool { return true },
		"IsCheckPolicyOn":       func(e *model.Element, _ string) bool { return isTrue(e, "IsMappedToWindowsLogin") },
		"IsAccentSensitive":     func(_ *model.Element, v string) bool { return v == "True" }, // written though it is the default
		"XMin":                  func(_ *model.Element, v string) bool { return v == "0" },
		"YMin":                  func(_ *model.Element, v string) bool { return v == "0" },
	}
	// Of a module, all else is in its text.
	ofModule := []string{
		"BodyScript", "QueryScript", "FunctionBody", "IsAnsiNullsOn", "IsQuotedIdentifierOn",
		"Parent", "IsDisabled", "InsertOrderRestriction", "UpdateOrderRestriction", "DeleteOrderRestriction", "EventType", "Order",
	}
	// The server has no locks for what is in memory, and Extract says so; its texts have no filegroup to choose.
	inlined := map[*model.Element]bool{}
	noLocks := func(e *model.Element, v string) bool { return inlined[e] && v == "False" }
	idle["DoAllowRowLocks"], idle["DoAllowPageLocks"] = noLocks, noLocks
	idle["FilegroupForTextImage"] = func(e *model.Element, _ string) bool { return inMemory(e) }
	seen := 0
	for _, file := range []string{"13/schema", "14/options", "17/schema", "17/options", "17/types", "17/names", "17/server", "17/broker", "projects/broker", "17/fulltext", "17/search", "17/memory", "projects/shop",
		"projects/e2e_comprehensive", "projects/index_options", "projects/constraint_nocheck", "projects/instead_of_triggers", "projects/view_options", "projects/temporal_tables", "projects/principals", "projects/security_objects"} {
		m := corpusModel(t, file)
		g := New(m, model.Platform{})
		for _, top := range m.Elements {
			if !slices.Contains(written, top.Type) {
				continue
			}
			if top.Type == "SqlQueue" { // every queue has the same columns
				top.Relationships = slices.DeleteFunc(top.Relationships, func(r model.Relationship) bool { return r.Name == "Columns" })
			}
			create := g.Create
			if table := g.inlineIn(top); table != nil {
				inlined[top] = true
				create = func(*model.Element) ([]Statement, error) {
					if out, err := g.Create(top); err != nil {
						return out, err
					}
					return g.Create(table)
				}
			}
			before, err := create(top)
			if err != nil || before == nil {
				continue
			}
			_, isModule := top.ModuleText()
			var walk func(e *model.Element)
			try := func(e *model.Element, name, value string) {
				if isModule && !slices.Contains(ofModule, name) {
					return
				}
				seen++
				after, err := create(top)
				if err == nil && text(after) == text(before) && (idle[name] == nil || !idle[name](e, value)) {
					t.Errorf("%s: %s: no statement tells %s %s = %q", file, label(top), e.Type, name, value)
				}
			}
			walk = func(e *model.Element) {
				for i, p := range e.Properties {
					e.Properties = slices.Delete(slices.Clone(e.Properties), i, i+1)
					saved := e.Properties
					try(e, p.Name, p.Value)
					e.Properties = slices.Insert(saved, i, p)
				}
				if e.Type == "SqlColumnStoreIndex" && isTrue(e, "IsClustered") {
					return
				}
				for i := range e.Relationships {
					r := e.Relationships[i]
					e.Relationships[i].Entries = nil
					try(e, r.Name, "")
					e.Relationships[i].Entries = r.Entries
					for _, n := range r.Entries {
						if n.Element != nil && (!isModule || slices.Contains(ofModule, r.Name)) {
							walk(n.Element)
						}
					}
				}
			}
			walk(top)
		}
	}
	if seen < 1000 {
		t.Errorf("only %d attributes tried", seen)
	}
}

func optionsOf(t *testing.T, m *model.Model) *model.Element {
	t.Helper()
	for _, e := range m.Elements {
		if e.Type == "SqlDatabaseOptions" {
			return e
		}
	}
	t.Fatal("no options")
	return nil
}

func setProperty(e *model.Element, name, value string) {
	if p := e.Property(name); p != nil {
		p.Value = value
		return
	}
	e.Properties = append(e.Properties, model.Property{Name: name, Value: value})
}

func created(t *testing.T, m *model.Model, target model.Platform, e *model.Element) string {
	t.Helper()
	out, err := New(m, target).Create(e)
	if err != nil {
		t.Fatal(err)
	}
	return text(out)
}

func TestDatabaseOptions(t *testing.T) {
	const alter = "ALTER DATABASE CURRENT "
	m := corpusModel(t, "14/options")
	e := optionsOf(t, m)
	e.Relationship("DefaultFilegroup")[0].Reference = &model.Reference{Name: "[fg2]"}
	want := []string{
		alter + "SET COMPATIBILITY_LEVEL = 120;",
		alter + "MODIFY FILEGROUP [fg2] DEFAULT;",
		alter + "SET READ_COMMITTED_SNAPSHOT OFF WITH ROLLBACK IMMEDIATE;",
		alter + "SET ALLOW_SNAPSHOT_ISOLATION OFF;",
		alter + "SET DATE_CORRELATION_OPTIMIZATION ON WITH ROLLBACK IMMEDIATE;",
		alter + "SET DISABLE_BROKER WITH ROLLBACK IMMEDIATE;",
		alter + "SET PAGE_VERIFY NONE;",
		`ALTER DATABASE SCOPED CONFIGURATION SET MAXDOP = 0;
ALTER DATABASE SCOPED CONFIGURATION FOR SECONDARY SET MAXDOP = 5;
ALTER DATABASE SCOPED CONFIGURATION SET LEGACY_CARDINALITY_ESTIMATION = OFF;
ALTER DATABASE SCOPED CONFIGURATION FOR SECONDARY SET LEGACY_CARDINALITY_ESTIMATION = ON;
ALTER DATABASE SCOPED CONFIGURATION SET PARAMETER_SNIFFING = ON;
ALTER DATABASE SCOPED CONFIGURATION FOR SECONDARY SET PARAMETER_SNIFFING = OFF;
ALTER DATABASE SCOPED CONFIGURATION SET QUERY_OPTIMIZER_HOTFIXES = ON;
ALTER DATABASE SCOPED CONFIGURATION FOR SECONDARY SET QUERY_OPTIMIZER_HOTFIXES = OFF;`,
		"last: " + alter + "SET ANSI_NULL_DEFAULT ON, ANSI_NULLS ON, ANSI_PADDING ON, ANSI_WARNINGS ON, ARITHABORT ON, CONCAT_NULL_YIELDS_NULL ON, " +
			"NUMERIC_ROUNDABORT ON, QUOTED_IDENTIFIER ON, RECURSIVE_TRIGGERS OFF, CURSOR_CLOSE_ON_COMMIT ON, CURSOR_DEFAULT LOCAL, PARAMETERIZATION FORCED, " +
			"AUTO_CREATE_STATISTICS OFF, AUTO_UPDATE_STATISTICS OFF, AUTO_UPDATE_STATISTICS_ASYNC ON, MEMORY_OPTIMIZED_ELEVATE_TO_SNAPSHOT = ON, DELAYED_DURABILITY = FORCED;",
		"last: " + alter + "SET TARGET_RECOVERY_TIME = 90 SECONDS;",
		"last: " + alter + "SET TEMPORAL_HISTORY_RETENTION OFF;",
		"last: " + alter + "SET QUERY_STORE = ON (OPERATION_MODE = READ_ONLY, QUERY_CAPTURE_MODE = NONE, MAX_STORAGE_SIZE_MB = 77, DATA_FLUSH_INTERVAL_SECONDS = 1200, " +
			"INTERVAL_LENGTH_MINUTES = 30, CLEANUP_POLICY = (STALE_QUERY_THRESHOLD_DAYS = 11), MAX_PLANS_PER_QUERY = 50);",
		"last: " + alter + "SET AUTO_SHRINK ON;",
		"last: " + alter + "SET RECOVERY BULK_LOGGED;",
		"last: " + alter + "SET TRUSTWORTHY ON;",
		"last: " + alter + "SET DB_CHAINING ON;",
		"last: " + alter + "SET HONOR_BROKER_PRIORITY ON;",
		"last: " + alter + "SET AUTO_CLOSE ON;",
	}
	if got := created(t, m, model.Platform{Major: 14}, e); got != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
	if _, err := New(m, model.Platform{Major: 13}).Create(e); !errors.Is(err, ErrUnsupported) {
		t.Errorf("TEMPORAL_HISTORY_RETENTION on 2016: %v", err)
	}
	setProperty(e, "DefaultLanguage", "Deutsch")
	if _, err := New(m, model.Platform{}).Create(e); !errors.Is(err, ErrUnsupported) {
		t.Errorf("a default language: %v", err)
	}
}

// What a package leaves out is the default of its own version, not the target's.
func TestOptionsAcrossVersions(t *testing.T) {
	const off = "SET QUERY_STORE = OFF;"
	for _, c := range []struct {
		file     string
		target   model.Platform
		has, not []string
	}{
		{"13/types", model.Platform{Major: 17}, []string{"COMPATIBILITY_LEVEL = 130;", off}, []string{"ACCELERATED"}},
		{"14/empty", model.Platform{Major: 17}, []string{"COMPATIBILITY_LEVEL = 140;", "QUERY_CAPTURE_MODE = ALL, MAX_STORAGE_SIZE_MB = 100,", off}, nil},
		{"17/empty", model.Platform{Major: 13}, []string{"COMPATIBILITY_LEVEL = 130;", "OPERATION_MODE = READ_WRITE, QUERY_CAPTURE_MODE = AUTO, MAX_STORAGE_SIZE_MB = 1000,"}, []string{off}},
		{"17/empty", model.Platform{}, []string{"COMPATIBILITY_LEVEL = 170;"}, nil},
		{"17/schema", model.Platform{Major: 17}, []string{"CHANGE_TRACKING = ON (AUTO_CLEANUP = OFF, CHANGE_RETENTION = 3 DAYS);"}, []string{"REVOKE", "TRUSTWORTHY"}},
		{"14/empty", model.Platform{Azure: true}, []string{"COMPATIBILITY_LEVEL = 140;"}, []string{off, "BROKER", "RECOVERY FULL", "AUTO_CLOSE", "PAGE_VERIFY"}},
		{"projects/principals", model.Platform{Major: 17}, []string{"SET CONTAINMENT = PARTIAL WITH ROLLBACK IMMEDIATE;"}, []string{"REVOKE"}},
	} {
		m := corpusModel(t, c.file)
		got := created(t, m, c.target, optionsOf(t, m))
		for _, s := range c.has {
			if !strings.Contains(got, s) {
				t.Errorf("%s on %+v: no %q in\n%s", c.file, c.target, s, got)
			}
		}
		for _, s := range c.not {
			if strings.Contains(got, s) {
				t.Errorf("%s on %+v: %q in\n%s", c.file, c.target, s, got)
			}
		}
	}

	m := corpusModel(t, "17/options")
	setProperty(optionsOf(t, m), "TemporalHistoryRetentionEnabled", "True")
	if _, err := New(m, model.Platform{Major: 14}).Create(optionsOf(t, m)); !errors.Is(err, ErrUnsupported) {
		t.Errorf("accelerated recovery on 2017: %v", err)
	}
	setProperty(optionsOf(t, m), "IsAcceleratedDatabaseRecoveryOn", "False")
	if s := created(t, m, model.Platform{Major: 14}, optionsOf(t, m)); strings.Contains(s, "ACCELERATED") {
		t.Errorf("accelerated recovery off on 2017: %s", s)
	}
}

// The server grants these by itself, so that a package without them has them revoked.
func TestDefaultPermissionsAreRevoked(t *testing.T) {
	m := corpusModel(t, "17/schema")
	m.Elements = slices.DeleteFunc(m.Elements, func(e *model.Element) bool {
		return strings.HasPrefix(e.Name, "[Grant.Connect.Database].[app_user]") || strings.HasPrefix(e.Name, "[Grant.ViewAnyColumnMasterKey")
	})
	if got := created(t, m, model.Platform{}, optionsOf(t, m)); !strings.Contains(got, "\nREVOKE VIEW ANY COLUMN MASTER KEY DEFINITION FROM public;\n") || strings.Contains(got, "ENCRYPTION KEY") {
		t.Error(got)
	}
	if got := created(t, m, model.Platform{}, m.Index().Named("[app_user]")[0]); got != "CREATE USER [app_user] WITHOUT LOGIN;\nREVOKE CONNECT FROM [app_user];" {
		t.Error(got)
	}
}

func TestSecretBatches(t *testing.T) {
	m := corpusModel(t, "projects/principals")
	n := 0
	for _, e := range append(m.Elements, corpusModel(t, "projects/broker").Index().Named("[app]")...) { // an application role
		out, err := New(m, model.Platform{}).Create(e)
		if err != nil {
			t.Error(err)
		}
		for _, x := range out {
			has := strings.Contains(x.SQL, "not-A-secret-1")
			if has {
				n++
			}
			if x.Secret != has {
				t.Errorf("%s: secret %v", label(e), x.Secret)
			}
		}
	}
	if n != 4 {
		t.Errorf("%d passwords", n)
	}
}

func TestPrincipalAndPermissionRefusals(t *testing.T) {
	schema := func() *model.Model { return corpusModel(t, "17/schema") }
	named := func(m *model.Model, typ, name string) *model.Element {
		for _, e := range m.Index().Named(name) {
			if e.Type == typ {
				return e
			}
		}
		t.Fatalf("no %s %s", typ, name)
		return nil
	}
	const grant = "[Grant.Select.Object].[app_role].[app_owner].[sales].[Customer]"
	for _, c := range []struct {
		what, typ, name string
		change          func(e *model.Element)
		target          model.Platform
		want            error
	}{
		{"permission of no name", "SqlPermissionStatement", grant, func(e *model.Element) { e.Name = "" }, model.Platform{}, model.ErrFormat},
		{"unknown permission", "SqlPermissionStatement", grant, func(e *model.Element) { setProperty(e, "Permission", "9999") }, model.Platform{}, ErrUnsupported},
		{"new permission", "SqlPermissionStatement", grant, func(e *model.Element) { setProperty(e, "Permission", "1123") }, model.Platform{Major: 14}, ErrUnsupported},
		{"UNMASK on a table", "SqlPermissionStatement", grant, func(e *model.Element) { setProperty(e, "Permission", "1105") }, model.Platform{Major: 14}, ErrUnsupported},
		{"unknown class", "SqlPermissionStatement", grant, func(e *model.Element) { e.Name = "[Grant.Select.Assembly].[a].[dbo].[b]" }, model.Platform{}, ErrUnsupported},
		{"Windows login in Azure", "SqlLogin", "[gosmo_dac_login]", func(e *model.Element) {
			e.Properties = []model.Property{{Name: "IsMappedToWindowsLogin", Value: "True"}}
		}, model.Platform{Azure: true}, ErrUnsupported},
		{"login without password", "SqlLogin", "[gosmo_dac_login]", func(e *model.Element) { e.Properties = nil }, model.Platform{}, ErrUnsupported},
		{"bad SID", "SqlLogin", "[gosmo_dac_login]", func(e *model.Element) { setProperty(e, "Sid", "0x01; DROP") }, model.Platform{}, model.ErrFormat},
		{"user of no kind", "SqlUser", "[app_user]", func(e *model.Element) { e.Properties = nil }, model.Platform{}, ErrUnsupported},
		{"contained user without password", "SqlUser", "[gosmo_dac_login]", func(e *model.Element) { setProperty(e, "AuthenticationType", "2") }, model.Platform{}, ErrUnsupported},
		{"property of an unnamed constraint", "SqlExtendedProperty", "[SqlConstraint].[sales].[PK_Customer].[n]", func(e *model.Element) {
			e.Relationship("Host")[0].Reference.Name = "[sales].[PK__made_up]"
		}, model.Platform{}, ErrUnsupported},
	} {
		m := schema()
		e := named(m, c.typ, c.name)
		c.change(e)
		if out, err := New(m, c.target).Create(e); out != nil || !errors.Is(err, c.want) {
			t.Errorf("%s: %v, %v", c.what, out, err)
		}
	}
}

// A trigger of the database that is on is switched on when all else is done.
func TestEnabledDatabaseTrigger(t *testing.T) {
	m := corpusModel(t, "17/schema")
	e := m.Index().Named("[TR_Ddl]")[0]
	e.Properties = slices.DeleteFunc(e.Properties, func(p model.Property) bool { return p.Name == "IsDisabled" })
	out, err := New(m, model.Platform{}).Create(e)
	want := `after rows: CREATE TRIGGER TR_Ddl ON DATABASE FOR CREATE_TABLE, DROP_TABLE AS RETURN;
after rows: DISABLE TRIGGER [TR_Ddl] ON DATABASE;
last: ENABLE TRIGGER [TR_Ddl] ON DATABASE;`
	if got := text(out); err != nil || got != want {
		t.Errorf("%v\n%s", err, got)
	}
}

// Without its whole text, or with settings that contradict each other, a module
// is refused.
func TestModuleRefusals(t *testing.T) {
	for _, c := range []struct {
		change func(e *model.Element)
		want   error
	}{
		{func(e *model.Element) { e.Annotations = nil }, ErrUnsupported},
		{func(e *model.Element) { e.Property("BodyScript").Value += "x" }, ErrUnsupported},
		{func(e *model.Element) { e.Property("BodyScript").Settings.QuotedIdentifiers = true }, model.ErrFormat},
	} {
		m := corpusModel(t, "17/schema")
		e := m.Index().Named("[dbo].[OldSettings]")[0]
		c.change(e)
		if out, err := New(m, model.Platform{}).Create(e); out != nil || !errors.Is(err, c.want) {
			t.Errorf("%v, %v, want %v", out, err, c.want)
		}
	}
}

// What reads a temporal table waits for its period, and what is on or reads that waits
// too; a procedure without FOR SYSTEM_TIME does not.
func TestLateModules(t *testing.T) {
	m := corpusModel(t, "17/schema")
	m.Elements = append(m.Elements,
		testModule("SqlView", "[dbo].[OnTop]", "x", "[dbo].[Direct]"),
		testModule("SqlView", "[dbo].[Direct]", "x", "[dbo].[Temporal].[id]"),
		testModule("SqlView", "[dbo].[Other]", "x", "[dbo].[Trust]"),
		testModule("SqlView", "[dbo].[History]", "x", "[hist].[Temporal]"),
		testModule("SqlInlineTableValuedFunction", "[dbo].[BySynonym]", "x", "[dbo].[Alias]"),
		testModule("SqlProcedure", "[dbo].[Now]", "x", "[dbo].[Temporal]"),
		testModule("SqlProcedure", "[dbo].[Then]", "for system_time all", "[dbo].[Temporal]"),
		testModule("SqlView", "[dbo].[Changes]", "changetable(changes sales.Customer, 0)", "[sales].[Customer]"),
		testModule("SqlProcedure", "[dbo].[NoChanges]", "x", "[sales].[Customer]"),
		testModule("SqlScalarFunction", "[dbo].[Loop1]", "x", "[dbo].[Loop2]", "[dbo].[Then]"),
		testModule("SqlScalarFunction", "[dbo].[Loop2]", "x", "[dbo].[Loop1]"),
		&model.Element{Type: "SqlSynonym", Name: "[dbo].[Alias]", Relationships: []model.Relationship{{Name: "ForObject", Entries: refs("[dbo].[Temporal]")}}},
		&model.Element{Type: "SqlStatistic", Name: "[dbo].[OnTop].[st]", Relationships: []model.Relationship{
			{Name: "Subject", Entries: refs("[dbo].[OnTop]")}, {Name: "Columns", Entries: refs("[dbo].[OnTop].[id]")}}},
	)
	g := New(m, model.Platform{})
	var got []string
	for e := range g.late {
		got = append(got, e.Name)
	}
	slices.Sort(got)
	want := []string{"[dbo].[BySynonym]", "[dbo].[Changes]", "[dbo].[Direct]", "[dbo].[Loop1]", "[dbo].[Loop2]", "[dbo].[OnTop]", "[dbo].[Then]"}
	if !slices.Equal(got, want) {
		t.Errorf("got %s, want %s", got, want)
	}
	out, err := g.Create(m.Index().Named("[dbo].[OnTop].[st]")[0])
	if want := "after rows: CREATE STATISTICS [st] ON [dbo].[OnTop] ([id]);"; err != nil || text(out) != want {
		t.Errorf("got %s, %v, want %s", text(out), err, want)
	}
}

// The server does not compress the index of a history table with sparse columns.
func TestSparseHistoryIsNotCompressed(t *testing.T) {
	m := corpusModel(t, "projects/temporal_tables")
	c := m.Index().Named("[dbo].[EmployeeHistory].[Department]")[0]
	c.Properties = append(c.Properties, model.Property{Name: "IsSparse", Value: "True"})
	out, err := New(m, model.Platform{}).Create(m.Index().Named("[dbo].[EmployeeHistory].[ix_EmployeeHistory]")[0])
	if want := "CREATE CLUSTERED INDEX [ix_EmployeeHistory] ON [dbo].[EmployeeHistory] ([SysEndTime], [SysStartTime]);"; err != nil || text(out) != want {
		t.Errorf("got %s, %v, want %s", text(out), err, want)
	}
}

// What contradicts itself is refused, not written as something else.
func TestTemporalAndGraphRefusals(t *testing.T) {
	column := func(e *model.Element, i int) *model.Element { return e.Relationship("Columns")[i].Element }
	remove := func(e *model.Element, name string) {
		e.Properties = slices.DeleteFunc(e.Properties, func(p model.Property) bool { return p.Name == name })
	}
	for _, c := range []struct {
		name, element string
		change        func(m *model.Model, e *model.Element)
		want          error
	}{
		{"no end of the period", "[dbo].[Temporal]", func(_ *model.Model, e *model.Element) {
			remove(column(e, 3), "GeneratedAlwaysType")
			remove(column(e, 3), "IsHidden")
		}, model.ErrFormat},
		{"hidden without a period", "[dbo].[Temporal]", func(_ *model.Model, e *model.Element) { remove(column(e, 3), "GeneratedAlwaysType") }, ErrUnsupported},
		{"ledger column", "[dbo].[Temporal]", func(_ *model.Model, e *model.Element) { column(e, 3).Property("GeneratedAlwaysType").Value = "7" }, ErrUnsupported},
		{"no history table", "[dbo].[Temporal]", func(m *model.Model, _ *model.Element) {
			m.Elements = slices.DeleteFunc(m.Elements, func(e *model.Element) bool { return e.Name == "[hist].[Temporal]" })
		}, model.ErrFormat},
		{"retention without a unit", "[dbo].[Retained]", func(_ *model.Model, e *model.Element) { remove(e, "RetentionUnit") }, model.ErrFormat},
		{"node and edge", "[dbo].[Likes]", func(_ *model.Model, e *model.Element) {
			e.Properties = append(e.Properties, model.Property{Name: "IsNode", Value: "True"})
		}, model.ErrFormat},
		{"neither", "[dbo].[Likes]", func(_ *model.Model, e *model.Element) { remove(e, "IsEdge") }, model.ErrFormat},
		{"another pseudocolumn", "[dbo].[Likes]", func(_ *model.Model, e *model.Element) { remove(column(e, 0), "IsNullable") }, model.ErrFormat},
		{"operation of a filter", "[dbo].[OrderPolicy]", func(_ *model.Model, e *model.Element) {
			remove(e.Relationship("Predicates")[1].Element, "PredicateType")
		}, model.ErrFormat},
	} {
		m := corpusModel(t, "17/schema")
		e := m.Index().Named(c.element)[0]
		c.change(m, e)
		if out, err := New(m, model.Platform{}).Create(e); out != nil || !errors.Is(err, c.want) {
			t.Errorf("%s: %v, %v, want %v", c.name, text(out), err, c.want)
		}
	}
}

func TestAdvance(t *testing.T) {
	for _, c := range []struct {
		file, name, value string
		always            bool // the package says that it was used
	}{
		{"17/options", "[dbo].[Used]", "13", true}, {"14/options", "[dbo].[Used]", "13", true}, {"13/options", "[dbo].[Used]", "13", false},
		{"17/options", "[dbo].[Middle]", "7", false}, {"17/options", "[dbo].[Wide]", "", false},
	} {
		m := corpusModel(t, c.file)
		out, err := New(m, model.Platform{}).Advance(m.Index().Named(c.name)[0])
		if err != nil {
			t.Fatal(err)
		}
		if c.value == "" {
			if out != nil {
				t.Errorf("%s: %s", c.name, text(out))
			}
			continue
		}
		if len(out) != 1 || !strings.HasPrefix(out[0].SQL, "DECLARE @value decimal(38, 0) = "+c.value+",") ||
			strings.Contains(out[0].SQL, "WHERE start <> @value;") == c.always {
			t.Errorf("%s of %s: %s", c.name, c.file, text(out))
		}
	}
	m := corpusModel(t, "17/schema")
	if _, err := New(m, model.Platform{}).Advance(m.Index().Named("[dbo].[Cust]")[0]); err == nil {
		t.Error("a synonym advanced")
	}
}

func TestTargetVersion(t *testing.T) {
	m, opt, types, attributes := corpusModel(t, "17/schema"), corpusModel(t, "17/options"), corpusModel(t, "17/types"), corpusModel(t, "17/attributes")
	for _, c := range []struct {
		m       *model.Model
		element string
		since   int
		azure   bool
	}{
		{m, "[dbo].[Resumable].[ix_seq]", 15, true}, {opt, "[dbo].[PK_Seq]", 15, true},
		{types, "[dbo].[Jsons]", 17, true}, {types, "[dbo].[Vectors]", 17, true}, {types, "[dbo].[Utf8]", 15, true},
		{m, "[dbo].[Retained]", 14, true}, {m, "[dbo].[Likes]", 14, true}, {m, "[dbo].[EC_Knows]", 15, true}, {m, "[dbo].[Temporal]", 13, true},
		{attributes, "[dbo].[XmlHeap]", 16, true}, {attributes, "[dbo].[OrderedClustered].[cci]", 16, true}, {attributes, "[dbo].[OrderedNonclustered].[ncci]", 17, true},
		{attributes, "[dbo].[Parted].[st_drop]", 16, true}, {attributes, "[dbo].[Parted].[st_both]", 13, true}, {attributes, "[IDENTITY_CACHE]", 14, true},
		{attributes, "[PREVIEW_FEATURES]", 17, true}, {opt, "[fg2]", 13, false}, {opt, "[dbo].[UQ_e]", 13, false}, {opt, "[ps]", 13, true},
	} {
		e := c.m.Index().Named(c.element)[0]
		for _, p := range []model.Platform{{}, {Major: 13}, {Major: 14}, {Major: 15}, {Major: 16}, {Major: 17}, {Azure: true}} {
			want := p.Major == 0 || p.Major >= c.since
			if p.Azure {
				want = c.azure
			}
			_, err := New(c.m, p).Create(e)
			if err == nil != want || err != nil && !errors.Is(err, ErrUnsupported) {
				t.Errorf("%s on %+v: %v", c.element, p, err)
			}
		}
	}
}

// The name and the value of a scoped configuration go into the text as they are.
func TestScopedConfiguration(t *testing.T) {
	m := corpusModel(t, "17/attributes")
	e := optionsOf(t, m)
	got := created(t, m, model.Platform{Major: 17}, e)
	for _, want := range []string{"AUTO_CREATE_STATISTICS ON (INCREMENTAL = ON),", "SET OPTIMIZED_LOCKING = ON WITH ROLLBACK IMMEDIATE;"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
	if _, err := New(m, model.Platform{Major: 16}).Create(e); !errors.Is(err, ErrUnsupported) {
		t.Errorf("optimized locking on 2022: %v", err)
	}
	for _, c := range []struct{ name, typ, value string }{
		{"[X; DROP TABLE t]", "2", "ON"}, {"[MAXDOP2]", "2", "ON; DROP TABLE t"}, {"[MAXDOP2]", "0", "ON"}, {"[MAXDOP2]", "1", "5"}, {"[MAXDOP2]", "2", "'text'"}, {"[MAXDOP2]", "2", ""},
	} {
		e := &model.Element{Type: "SqlGenericDatabaseScopedConfigurationOptions", Name: c.name,
			Properties: []model.Property{{Name: "GenericValueType", Value: c.typ}, {Name: "GenericValue", Value: c.value}}}
		if out, err := New(m, model.Platform{}).Create(e); err == nil {
			t.Errorf("%+v: %s", c, text(out))
		}
	}
}

// A filegroup is read-only, and an index made online, only when all is there; the preview
// features come before what needs them.
func TestOrderOfAttributes(t *testing.T) {
	m := corpusModel(t, "17/attributes")
	all, err := New(m, model.Platform{Major: 17}).CreateAll(slices.DeleteFunc(slices.Clone(m.Elements), func(e *model.Element) bool { return !slices.Contains(written, e.Type) }))
	if err != nil {
		t.Fatal(err)
	}
	at := func(part string) int {
		i := slices.IndexFunc(all, func(s Statement) bool { return strings.Contains(s.SQL, part) })
		if i < 0 {
			t.Fatalf("no %s", part)
		}
		return i
	}
	if preview := at("PREVIEW_FEATURES"); preview > at("CREATE TABLE [dbo].[Halves]") || preview > at("TakesHalf") {
		t.Error("PREVIEW_FEATURES is late")
	}
	for _, part := range []string{"READ_ONLY", "ELEVATE_ONLINE", "ELEVATE_RESUMABLE"} {
		if s := all[at(part)]; !s.Last || !s.AfterRows {
			t.Errorf("%s is not last", part)
		}
	}
}

func script(s string) model.Script { return model.Script{Text: s} }

func TestExpression(t *testing.T) {
	b := &builder{}
	for in, want := range map[string]string{
		"a > 1":              "a > 1",
		" a > 1 -- why\r\n":  "a > 1 -- why\n",
		"a > 1 /* -- why */": "a > 1 /* -- why */",
		"a <> '-- why'":      "a <> '-- why'",
	} {
		if got := b.expression(script(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if b.expression(script(" ")); len(b.problems) != 1 {
		t.Errorf("an empty expression: %v", b.problems)
	}
}

// Extract writes the function as in a literal, its quotes doubled.
func TestMaskingFunction(t *testing.T) {
	b := &builder{}
	got := b.column(model.Column{
		Element:       &model.Element{Name: "[dbo].[t].[c]"},
		TypeSpecifier: model.DataType{Type: model.Reference{Name: "[int]", External: "BuiltIns"}},
		IsNullable:    true, MaskingFunction: `partial(1, "a''b", 2)`,
	})
	if want := `[c] int MASKED WITH (FUNCTION = N'partial(1, "a''b", 2)') NULL`; got != want || len(b.problems) > 0 {
		t.Errorf("got %s, want %s; %v", got, want, b.problems)
	}
}

func TestBoundaryDate(t *testing.T) {
	for _, c := range []struct{ typ, in, want string }{
		{"datetime", "'02/03/2024 04:05:06'", "'2024-02-03T04:05:06'"},
		{"date", "'12/31/9999 00:00:00'", "'9999-12-31T00:00:00'"},
		{"datetimeoffset", "'02/03/2024 04:05:06 +05:30'", "'2024-02-03T04:05:06+05:30'"},
		{"datetimeoffset", "'02/03/2024 04:05:06 +00:00'", "'2024-02-03T04:05:06+00:00'"},
		{"datetime2", "'02/03/2024 04:05:06.5'", "'02/03/2024 04:05:06.5'"},
		{"datetime2", "'2024-02-03'", "'2024-02-03'"},
		{"datetime2", "NULL", "NULL"},
		{"varchar", "'02/03/2024 04:05:06'", "'02/03/2024 04:05:06'"},
	} {
		typ := model.DataType{Type: model.Reference{Name: "[" + c.typ + "]", External: "BuiltIns"}}
		if got := boundaryDate(typ, c.in); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.typ, c.in, got, c.want)
		}
	}
}

func TestRanges(t *testing.T) {
	for _, c := range []struct {
		in   []int
		want string
	}{{[]int{1}, "1"}, {[]int{3, 1, 2, 7}, "1 TO 3, 7"}, {[]int{1, 3, 4}, "1, 3 TO 4"}} {
		if got := ranges(c.in); got != c.want {
			t.Errorf("%v: %s, want %s", c.in, got, c.want)
		}
	}
}

func TestFileName(t *testing.T) {
	for in, want := range map[string]string{"fg 漢": "fg 漢", `a/b\c:d`: "a%2Fb%5Cc%3Ad", "a%2Fb": "a%252Fb", "t\tb": "t%09b"} {
		if got := fileName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Extract leaves out the dimensions of a vector in a table type.
func TestVectorWithoutDimensions(t *testing.T) {
	b := &builder{Generator: &Generator{}}
	vector := model.DataType{Type: model.Reference{Name: "[vector]", External: "BuiltIns"}}
	if got := b.dataType(vector); len(b.problems) != 1 || !errors.Is(b.problems[0], ErrUnsupported) {
		t.Errorf("%s, %v", got, b.problems)
	}
}
