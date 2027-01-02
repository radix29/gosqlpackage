-- What the corpus does not have: placement in filegroups, boundary values of each
-- type, and constraints without a name that are not trusted or disabled.
ALTER DATABASE CURRENT ADD FILEGROUP fg2;
DECLARE @s nvarchar(max) = N'ALTER DATABASE CURRENT ADD FILE (NAME = N''f2'', FILENAME = N''' + CONVERT(nvarchar(400), SERVERPROPERTY('InstanceDefaultDataPath')) + DB_NAME() + N'_f2.ndf'', SIZE = 8MB) TO FILEGROUP fg2';
EXEC (@s);
GO
CREATE PARTITION FUNCTION pf (int) AS RANGE LEFT FOR VALUES (10, 20, 30);
CREATE PARTITION SCHEME ps AS PARTITION pf TO (fg2, [PRIMARY], fg2, [PRIMARY]);
CREATE PARTITION FUNCTION pf_s (nvarchar(20)) AS RANGE RIGHT FOR VALUES (N'a''b', N'漢');
CREATE PARTITION FUNCTION pf_dt (datetime) AS RANGE RIGHT FOR VALUES ('20240203 04:05:06.007');
CREATE PARTITION FUNCTION pf_o (datetimeoffset(7)) AS RANGE RIGHT FOR VALUES ('2024-02-03T04:05:06.1234567+05:30');
CREATE PARTITION FUNCTION pf_m (money) AS RANGE RIGHT FOR VALUES (1.2345, 1000000.5);
CREATE PARTITION FUNCTION pf_b (varbinary(8)) AS RANGE RIGHT FOR VALUES (0x0102);
CREATE PARTITION FUNCTION pf_g (uniqueidentifier) AS RANGE RIGHT FOR VALUES ('00112233-4455-6677-8899-AABBCCDDEEFF');
CREATE PARTITION FUNCTION pf_f (float) AS RANGE RIGHT FOR VALUES (1.5E10, 1E300);
CREATE PARTITION FUNCTION pf_t (time(3)) AS RANGE RIGHT FOR VALUES ('04:05:06.123');
CREATE PARTITION FUNCTION pf_d (date) AS RANGE RIGHT FOR VALUES ('2024-02-03');
CREATE PARTITION FUNCTION pf_bit (bit) AS RANGE RIGHT FOR VALUES (1);
CREATE PARTITION FUNCTION pf_none (int) AS RANGE RIGHT FOR VALUES ();
CREATE PARTITION FUNCTION pf_null (int) AS RANGE RIGHT FOR VALUES (NULL, 1);
GO
CREATE TABLE dbo.OnFg2 (id int NOT NULL CONSTRAINT PK_OnFg2 PRIMARY KEY, a int NOT NULL, b int NOT NULL, big nvarchar(max) NULL) ON fg2 TEXTIMAGE_ON [PRIMARY];
CREATE INDEX IX_same ON dbo.OnFg2 (a);
CREATE INDEX IX_primary ON dbo.OnFg2 (b) ON [PRIMARY];
CREATE TABLE dbo.HeapFg2 (id int NOT NULL CONSTRAINT PK_HeapFg2 PRIMARY KEY NONCLUSTERED ON [PRIMARY], a int NULL) ON fg2;
CREATE TABLE dbo.TextFg2 (id int NOT NULL, big nvarchar(max) NULL) TEXTIMAGE_ON fg2;
CREATE TABLE dbo.PartHeap (p int NOT NULL, a int NULL, big varchar(max) NULL) ON ps (p) WITH (DATA_COMPRESSION = PAGE ON PARTITIONS (1, 3 TO 4));
CREATE TABLE dbo.PartPlain (p int NOT NULL, a int NOT NULL, INDEX ix_part (a) ON ps (p));
CREATE INDEX ix_incl ON dbo.PartHeap (a) INCLUDE (p) ON ps (p);
CREATE UNIQUE INDEX ix_uni ON dbo.PartPlain (a, p) ON [PRIMARY];
GO
CREATE TABLE dbo.Unnamed (
	id int NOT NULL PRIMARY KEY NONCLUSTERED, a int NULL UNIQUE CLUSTERED, b int NULL,
	m nvarchar(30) MASKED WITH (FUNCTION = 'partial(1, "漢''x", 2)') NULL,
	c AS (a + 1) PERSISTED, d AS (ISNULL(b, 0)) PERSISTED NOT NULL, dt AS (CONVERT(date, '2024-01-01', 126))
);
ALTER TABLE dbo.Unnamed WITH NOCHECK ADD CHECK (a > 1);
ALTER TABLE dbo.Unnamed WITH NOCHECK ADD CHECK (b > 2);
ALTER TABLE dbo.Unnamed WITH NOCHECK ADD FOREIGN KEY (b) REFERENCES dbo.Unnamed (id);
DECLARE @s nvarchar(max) = (SELECT N'ALTER TABLE dbo.Unnamed NOCHECK CONSTRAINT ' + QUOTENAME(name) + N';' FROM sys.objects WHERE parent_object_id = OBJECT_ID('dbo.Unnamed') AND (type = 'F' OR type = 'C' AND OBJECT_DEFINITION(object_id) LIKE '%b%') FOR XML PATH(''));
EXEC (@s);
GO
CREATE TABLE dbo.Cci (p int NOT NULL, a int NULL CONSTRAINT UQ_cci UNIQUE NONCLUSTERED (a, p) ON ps (p)) ON ps (p);
CREATE CLUSTERED COLUMNSTORE INDEX CCI ON dbo.Cci WITH (DATA_COMPRESSION = COLUMNSTORE_ARCHIVE ON PARTITIONS (2)) ON ps (p);
CREATE TABLE dbo.Offs (id int NOT NULL, a int NULL);
CREATE CLUSTERED INDEX CX ON dbo.Offs (id);
CREATE UNIQUE INDEX UX ON dbo.Offs (a) WITH (DATA_COMPRESSION = PAGE);
ALTER INDEX UX ON dbo.Offs DISABLE;
ALTER INDEX CX ON dbo.Offs DISABLE;
CREATE TABLE dbo.Typed (id int NOT NULL PRIMARY KEY, x xml NULL, g geometry NULL);
CREATE PRIMARY XML INDEX XP ON dbo.Typed (x);
CREATE XML INDEX XQ ON dbo.Typed (x) USING XML INDEX XP FOR PROPERTY;
CREATE SPATIAL INDEX SG ON dbo.Typed (g) USING GEOMETRY_GRID WITH (BOUNDING_BOX = (-1.5, -2E10, 1E3, 2.25), CELLS_PER_OBJECT = 8);
CREATE STATISTICS st ON dbo.Typed (id);
GO
CREATE TYPE dbo.Deci FROM decimal(9) NULL;
CREATE TYPE dbo.Max FROM varbinary(max) NOT NULL;
CREATE TYPE dbo.Dt FROM datetime2(3) NOT NULL;
GO
CREATE TABLE dbo.UsesTypes (a dbo.Deci, b dbo.Max, c dbo.Dt NULL, s sysname NULL, d date NULL, f float(20) NULL);
GO
CREATE TABLE dbo.TextSame (id int NULL, big nvarchar(max) NULL) ON fg2;
CREATE TABLE dbo.TextDefault (id int NULL, big xml NULL) ON fg2 TEXTIMAGE_ON [PRIMARY];
CREATE TABLE dbo.TextGeo (id int NULL, big geography NULL) ON fg2 TEXTIMAGE_ON [PRIMARY];
CREATE TABLE dbo.TextAlias (id int NULL, big dbo.Max NULL) ON fg2 TEXTIMAGE_ON [PRIMARY];
CREATE TABLE dbo.TextOld (id int NULL, big text NULL) ON fg2 TEXTIMAGE_ON [PRIMARY];
CREATE TABLE dbo.NoText (id int NULL, h hierarchyid NULL, v sql_variant NULL, l nvarchar(4000) NULL) ON fg2;
CREATE TABLE dbo.Combined (d datetime2(0) SPARSE MASKED WITH (FUNCTION = 'default()') NULL, i int IDENTITY(-5,-2) NOT FOR REPLICATION NOT NULL, g uniqueidentifier ROWGUIDCOL NULL);
GO
-- @since 17
CREATE TABLE dbo.TextJson (id int NULL, big json NULL) ON fg2 TEXTIMAGE_ON [PRIMARY];
CREATE TABLE dbo.NoTextVector (id int NULL, v vector(3) NULL) ON fg2;
GO
CREATE SCHEMA other;
GO
-- Modules that were renamed, moved, or made without a schema.
CREATE PROCEDURE dbo.OldProc @a int = 1 AS SELECT 1 AS x;
GO
EXEC sys.sp_rename N'dbo.OldProc', N'New ]Proc';
GO
CREATE VIEW dbo.OldView AS SELECT id, a FROM dbo.Offs;
GO
EXEC sys.sp_rename N'dbo.OldView', N'NewView';
GO
CREATE FUNCTION dbo.OldFn () RETURNS int AS BEGIN RETURN 1 END
GO
EXEC sys.sp_rename N'dbo.OldFn', N'NewFn';
GO
CREATE PROCEDURE dbo.Moved AS SELECT 1 AS x;
GO
ALTER SCHEMA other TRANSFER dbo.Moved;
GO
-- A comment that says CREATE PROCEDURE x
CREATE PROCEDURE Bare AS SELECT 1 AS x;
GO
CREATE USER other_user WITHOUT LOGIN WITH DEFAULT_SCHEMA = other;
ALTER ROLE db_owner ADD MEMBER other_user;
GO
EXECUTE AS USER = N'other_user';
GO
CREATE PROCEDURE BareOther AS SELECT 1 AS x;
GO
REVERT;
GO
CREATE TABLE dbo.OldName (id int NULL);
CREATE TABLE other.Fired (id int NULL);
GO
CREATE TRIGGER dbo.OldTr ON dbo.OldName AFTER INSERT AS RETURN;
GO
EXEC sys.sp_rename N'dbo.OldTr', N'NewTr';
EXEC sys.sp_rename N'dbo.OldName', N'NewName';
GO
CREATE TRIGGER BareTr ON other.Fired AFTER INSERT, UPDATE, DELETE AS RETURN;
GO
EXEC sys.sp_settriggerorder N'other.BareTr', N'First', N'INSERT';
EXEC sys.sp_settriggerorder N'other.BareTr', N'Last', N'UPDATE';
DISABLE TRIGGER other.BareTr ON other.Fired;
GO
CREATE TRIGGER dbo.TrView ON dbo.NewView INSTEAD OF INSERT, DELETE NOT FOR REPLICATION AS RETURN;
GO
DISABLE TRIGGER dbo.TrView ON dbo.NewView;
GO
-- Bindings: of columns that do not have their type's, and the reverse.
CREATE TYPE dbo.Ruled FROM int NULL;
CREATE TYPE dbo.Later FROM int NULL;
GO
CREATE TABLE dbo.Binds (a dbo.Ruled, b dbo.Ruled, c int NULL, d dbo.Later, e dbo.Later);
INSERT dbo.Binds (a, c, d) VALUES (-1, -1, -1);
GO
CREATE RULE dbo.[R ']]1] AS @x > 0 -- comment
GO
CREATE DEFAULT dbo.D1 AS 5
GO
CREATE DEFAULT dbo.Unbound AS 'x'
GO
EXEC sys.sp_bindrule N'dbo.[R '']]1]', N'dbo.Ruled';
EXEC sys.sp_unbindrule N'dbo.Binds.b';
EXEC sys.sp_bindrule N'dbo.[R '']]1]', N'dbo.Later', N'futureonly';
EXEC sys.sp_bindefault N'dbo.D1', N'dbo.Ruled';
EXEC sys.sp_unbindefault N'dbo.Binds.a';
EXEC sys.sp_bindefault N'dbo.D1', N'dbo.Binds.c';
GO
CREATE SYNONYM dbo.Far FOR [srv].[db].[sc].[ob'j];
CREATE SYNONYM dbo.Near FOR db..ob;
CREATE SYNONYM other.Gone FOR nowhere;
GO
CREATE XML SCHEMA COLLECTION other.Two AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:a"><xsd:element name="é漢" type="xsd:int"/></xsd:schema><xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:b''q"><xsd:element name="o" type="xsd:string"/></xsd:schema>';
GO
CREATE SEQUENCE dbo.Fresh AS int START WITH 3;
CREATE SEQUENCE dbo.Round AS tinyint START WITH 250 INCREMENT BY 3 CYCLE CACHE 5;
CREATE SEQUENCE dbo.Down AS smallint START WITH 1 INCREMENT BY -1 MINVALUE -3 MAXVALUE 5 CYCLE NO CACHE;
CREATE SEQUENCE dbo.Empty AS tinyint START WITH 254;
CREATE SEQUENCE dbo.OfType AS dbo.Later START WITH 1;
CREATE SEQUENCE dbo.Low AS bigint;
GO
DECLARE @first sql_variant;
EXEC sys.sp_sequence_get_range N'dbo.Round', 4, @first OUTPUT;
EXEC sys.sp_sequence_get_range N'dbo.Down', 7, @first OUTPUT;
EXEC sys.sp_sequence_get_range N'dbo.Empty', 2, @first OUTPUT;
EXEC sys.sp_sequence_get_range N'dbo.OfType', 5, @first OUTPUT;
EXEC sys.sp_sequence_get_range N'dbo.Low', 3, @first OUTPUT;
GO
-- Triggers of the database that are on, with an order, and that would refuse what
-- is made after them.
CREATE TRIGGER TR_Refuse ON DATABASE FOR DDL_TRIGGER_EVENTS, CREATE_SYNONYM AS ROLLBACK;
GO
DISABLE TRIGGER TR_Refuse ON DATABASE;
GO
CREATE TRIGGER TR_Second ON DATABASE FOR DDL_SYNONYM_EVENTS AS RETURN;
GO
CREATE TRIGGER TR_Off ON DATABASE FOR CREATE_SYNONYM AS RETURN;
GO
EXEC sys.sp_settriggerorder N'TR_Refuse', N'First', N'CREATE_SYNONYM', N'DATABASE';
EXEC sys.sp_settriggerorder N'TR_Second', N'Last', N'DROP_SYNONYM', N'DATABASE';
DISABLE TRIGGER TR_Off ON DATABASE;
ENABLE TRIGGER TR_Refuse ON DATABASE;
GO
SET QUOTED_IDENTIFIER OFF;
GO
CREATE RULE dbo.Quoted AS @x <> "a'b";
GO
SET QUOTED_IDENTIFIER ON;
GO
-- Temporal tables, and modules that can only be made after their period.
CREATE TABLE dbo.PeriodOnly (id int NOT NULL, f datetime2(0) GENERATED ALWAYS AS ROW START HIDDEN NOT NULL, t datetime2(0) GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, t));
CREATE TABLE dbo.Versioned (
	id int NOT NULL CONSTRAINT PK_Versioned PRIMARY KEY, a int SPARSE NULL,
	f datetime2(3) GENERATED ALWAYS AS ROW START HIDDEN CONSTRAINT DF_f DEFAULT (SYSUTCDATETIME()) NOT NULL,
	t datetime2(3) GENERATED ALWAYS AS ROW END HIDDEN CONSTRAINT DF_t DEFAULT (CONVERT(datetime2(3), '9999-12-31T23:59:59.999')) NOT NULL, PERIOD FOR SYSTEM_TIME (f, t)
) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = other.Versions));
GO
CREATE VIEW dbo.Star AS SELECT * FROM dbo.Versioned;
GO
CREATE VIEW dbo.AOverStar AS SELECT * FROM dbo.Star;
GO
CREATE FUNCTION dbo.StarOf () RETURNS TABLE AS RETURN SELECT * FROM dbo.Versioned;
GO
CREATE FUNCTION dbo.AsOf (@at datetime2(3)) RETURNS int AS BEGIN RETURN (SELECT COUNT(*) FROM dbo.Versioned FOR SYSTEM_TIME AS OF @at) END
GO
CREATE PROCEDURE dbo.Ever AS SELECT id FROM dbo.Versioned FOR SYSTEM_TIME ALL;
GO
CREATE VIEW dbo.Indexed WITH SCHEMABINDING AS SELECT id, a FROM dbo.Versioned;
GO
CREATE UNIQUE CLUSTERED INDEX CX ON dbo.Indexed (id);
CREATE STATISTICS st ON dbo.Indexed (a);
GO
CREATE FUNCTION dbo.Sees (@f datetime2(3)) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS ok WHERE @f > '2000-01-01';
GO
CREATE SECURITY POLICY other.Many
	ADD FILTER PREDICATE dbo.Sees(f) ON dbo.PeriodOnly, ADD BLOCK PREDICATE dbo.Sees(DATEADD(day, 1, f)) ON dbo.PeriodOnly AFTER INSERT,
	ADD BLOCK PREDICATE dbo.Sees(f) ON dbo.PeriodOnly AFTER UPDATE, ADD BLOCK PREDICATE dbo.Sees(f) ON dbo.PeriodOnly BEFORE UPDATE;
CREATE SECURITY POLICY dbo.AllOperations ADD BLOCK PREDICATE dbo.Sees('2024-01-01') ON dbo.NewName;
CREATE SECURITY POLICY dbo.Hollow WITH (STATE = OFF);
GO
-- @since 14
CREATE TABLE dbo.Node (id int NOT NULL CONSTRAINT PK_Node PRIMARY KEY, [$node] int NULL, [node_id] int NULL) AS NODE;
CREATE TABLE dbo.PartNode (p int NOT NULL, big nvarchar(max) NULL) AS NODE ON ps (p);
CREATE TABLE dbo.TextNode (id int NULL, big nvarchar(max) NULL) AS NODE ON fg2 TEXTIMAGE_ON [PRIMARY] WITH (DATA_COMPRESSION = PAGE);
CREATE TABLE dbo.OwnIndex (id int NULL, INDEX ux UNIQUE ($node_id)) AS NODE;
CREATE TABLE dbo.Edge AS EDGE;
CREATE UNIQUE CLUSTERED INDEX CX ON dbo.Edge ($from_id, $to_id DESC);
CREATE INDEX IX ON dbo.Edge ($to_id);
CREATE UNIQUE INDEX UX ON dbo.Node ($node_id) INCLUDE (id);
CREATE NONCLUSTERED COLUMNSTORE INDEX NCCI ON dbo.OwnIndex ($node_id, id);
DECLARE @s nvarchar(max) = (SELECT N'ALTER INDEX ' + name + N' ON dbo.TextNode REBUILD WITH (DATA_COMPRESSION = PAGE, FILLFACTOR = 70)' FROM sys.indexes WHERE object_id = OBJECT_ID('dbo.TextNode') AND index_id > 0);
EXEC (@s);
GO
-- @since 14
CREATE TABLE dbo.Kept (
	id int NOT NULL PRIMARY KEY, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, t datetime2 GENERATED ALWAYS AS ROW END HIDDEN NOT NULL, PERIOD FOR SYSTEM_TIME (f, t)
) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = other.Kept, HISTORY_RETENTION_PERIOD = 1 DAY));
GO
-- @since 17
CREATE INDEX IXI ON dbo.Edge ($from_id) INCLUDE ($edge_id, $to_id);
CREATE TABLE dbo.Joined (w int NULL,
	CONSTRAINT EC_two CONNECTION (dbo.Node TO dbo.PartNode, dbo.PartNode TO dbo.Node, dbo.Node TO dbo.Node) ON DELETE CASCADE,
	CONNECTION (dbo.Node TO dbo.PartNode, dbo.PartNode TO dbo.Node, dbo.Node TO dbo.Node)) AS EDGE;
ALTER TABLE dbo.Joined WITH NOCHECK ADD CONSTRAINT EC_untrusted CONNECTION (dbo.Node TO dbo.PartNode, dbo.PartNode TO dbo.Node, dbo.Node TO dbo.Node);
GO
-- A path whose name has to be quoted, which Microsoft's Publish does not do.
CREATE TABLE dbo.QuotedPath (id int NOT NULL PRIMARY KEY, x xml NULL);
CREATE SELECTIVE XML INDEX sxi ON dbo.QuotedPath (x) FOR ([a b] = '/a/b' AS XQUERY 'xs:date', [c] = '/a/c');
CREATE XML INDEX quoted ON dbo.QuotedPath (x) USING XML INDEX sxi FOR ([a b]);
GO
