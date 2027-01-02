-- What neither the corpus nor dac/ddl/testdata/extra.sql has, of tables, types,
-- constraints, indexes and partitioning. The default filegroup is not PRIMARY here.
ALTER DATABASE CURRENT ADD FILEGROUP fg2;
DECLARE @s nvarchar(max) = N'ALTER DATABASE CURRENT ADD FILE (NAME = N''f2'', FILENAME = N''' + CONVERT(nvarchar(400), SERVERPROPERTY('InstanceDefaultDataPath')) + DB_NAME() + N'_f2.ndf'', SIZE = 8MB) TO FILEGROUP fg2';
EXEC (@s);
ALTER DATABASE CURRENT MODIFY FILEGROUP fg2 DEFAULT;
GO
CREATE TABLE dbo.InDefault (id int NOT NULL, big nvarchar(max) NULL);
CREATE INDEX IX_primary ON dbo.InDefault (id) ON [PRIMARY];
CREATE TABLE dbo.InPrimary (id int NOT NULL, big nvarchar(max) NULL) ON [PRIMARY] TEXTIMAGE_ON [PRIMARY];
CREATE INDEX IX_default ON dbo.InPrimary (id) ON fg2;
CREATE INDEX IX_same ON dbo.InPrimary (id);
GO
-- Boundary values: how the text of each type looks.
CREATE PARTITION FUNCTION v_float (float) AS RANGE LEFT FOR VALUES (-1E300, -123456789012345678, -0.5, 0, 1E-7, 0.00001, 0.0001, 0.1, 1E14, 123456789012345, 1E15, 1E16);
CREATE PARTITION FUNCTION v_real (real) AS RANGE LEFT FOR VALUES (-3.4E38, 0.00001, 0.0001, 0.1, 16777216, 123456789, 1E14, 1E16);
CREATE PARTITION FUNCTION v_decimal (decimal(20,5)) AS RANGE LEFT FOR VALUES (-1.5, 0, 1, 123456789012345.12345);
CREATE PARTITION FUNCTION v_bigint (bigint) AS RANGE LEFT FOR VALUES (-9223372036854775808, 0, 9223372036854775807);
CREATE PARTITION FUNCTION v_smallmoney (smallmoney) AS RANGE LEFT FOR VALUES (-1, 0, 214748.3647);
CREATE PARTITION FUNCTION v_money (money) AS RANGE LEFT FOR VALUES (-922337203685477.5808, 1000);
CREATE PARTITION FUNCTION v_char (char(4)) AS RANGE LEFT FOR VALUES ('', 'a', 'a''b');
CREATE PARTITION FUNCTION v_varchar (varchar(10)) AS RANGE LEFT FOR VALUES ('', 'a ', 'b');
CREATE PARTITION FUNCTION v_nchar (nchar(3)) AS RANGE LEFT FOR VALUES (N'x');
CREATE PARTITION FUNCTION v_binary (binary(4)) AS RANGE LEFT FOR VALUES (0x, 0xABCDEF);
CREATE PARTITION FUNCTION v_varbinary (varbinary(4)) AS RANGE LEFT FOR VALUES (0x, 0xAB);
CREATE PARTITION FUNCTION v_datetime (datetime) AS RANGE LEFT FOR VALUES ('17530101', '20240203 23:59:59');
CREATE PARTITION FUNCTION v_smalldatetime (smalldatetime) AS RANGE LEFT FOR VALUES ('20240203 13:01');
CREATE PARTITION FUNCTION v_date (date) AS RANGE LEFT FOR VALUES ('0001-01-01', '9999-12-31');
CREATE PARTITION FUNCTION v_datetime2 (datetime2(3)) AS RANGE LEFT FOR VALUES ('0001-01-01', '2024-02-03T13:14:15');
CREATE PARTITION FUNCTION v_offset (datetimeoffset(0)) AS RANGE LEFT FOR VALUES ('2024-02-03T00:00:00Z', '2024-02-03T13:14:15-03:30');
CREATE PARTITION FUNCTION v_time (time(0)) AS RANGE LEFT FOR VALUES ('00:00:00', '13:14:15');
CREATE PARTITION FUNCTION v_collated (nvarchar(10)) AS RANGE LEFT FOR VALUES (N'k');
GO
CREATE PARTITION SCHEME one AS PARTITION v_varchar ALL TO (fg2);
CREATE TABLE dbo.Views (k varchar(10) NOT NULL, a int NOT NULL, b int NOT NULL) ON one (k);
CREATE UNIQUE CLUSTERED INDEX cx ON dbo.Views (a DESC, k, b) WITH (DROP_EXISTING = OFF);
GO
CREATE TABLE dbo.Grids (id int NOT NULL PRIMARY KEY, p geometry NULL, g geography NULL);
CREATE SPATIAL INDEX a1 ON dbo.Grids (p) USING GEOMETRY_AUTO_GRID WITH (BOUNDING_BOX = (-1E-7, 0.1, 123456789012345680, 1E15), CELLS_PER_OBJECT = 5);
CREATE SPATIAL INDEX a2 ON dbo.Grids (p) USING GEOMETRY_GRID WITH (BOUNDING_BOX = (0, 0, 1, 1), GRIDS = (LEVEL_2 = HIGH));
CREATE SPATIAL INDEX a3 ON dbo.Grids (g) USING GEOGRAPHY_GRID WITH (GRIDS = (LOW, LOW, HIGH, MEDIUM), CELLS_PER_OBJECT = 16);
CREATE SPATIAL INDEX a4 ON dbo.Grids (g) USING GEOGRAPHY_GRID WITH (CELLS_PER_OBJECT = 17, FILLFACTOR = 70) ON [PRIMARY];
CREATE SPATIAL INDEX a5 ON dbo.Grids (g) USING GEOGRAPHY_AUTO_GRID WITH (CELLS_PER_OBJECT = 12);
CREATE SPATIAL INDEX a6 ON dbo.Grids (g) USING GEOGRAPHY_AUTO_GRID WITH (CELLS_PER_OBJECT = 13);
CREATE SPATIAL INDEX a7 ON dbo.Grids (p) USING GEOMETRY_AUTO_GRID WITH (BOUNDING_BOX = (0, 0, 1, 1), CELLS_PER_OBJECT = 8);
GO
CREATE TYPE dbo.Collated FROM varchar(20);
CREATE TYPE dbo.Raw FROM binary(8) NOT NULL;
CREATE TYPE dbo.Num FROM numeric(18,0);
CREATE TYPE dbo.Real4 FROM real;
CREATE TYPE dbo.Float8 FROM float;
CREATE TYPE dbo.T0 FROM time(0);
CREATE TYPE dbo.Variant FROM sql_variant;
CREATE TYPE dbo.Texty FROM ntext;
GO
CREATE TABLE dbo.UsesAliases (
	a dbo.Collated, b dbo.Collated, c dbo.Raw, t text COLLATE Greek_CI_AS, x int NOT NULL DEFAULT (1),
	n numeric(18,0) NULL, m decimal NULL, q real NULL, v varbinary NULL, o char NULL
);
GO
-- The order of the constraints and indexes of a table type.
CREATE TYPE dbo.Ordered AS TABLE (
	z int NOT NULL DEFAULT (2) CHECK (z > 0), y int NOT NULL UNIQUE, x int NOT NULL CHECK (x > 1) DEFAULT (1), a dbo.Raw, w int NOT NULL PRIMARY KEY, v AS (ISNULL(z, 1)),
	u AS (ISNULL(z, 1)) PERSISTED, col xml NULL, s dbo.Collated, INDEX b (y, z DESC), INDEX a UNIQUE (x), UNIQUE (x, y), CHECK (x > z), UNIQUE (z)
);
CREATE TYPE dbo.Bare AS TABLE (a int);
GO
ALTER DATABASE CURRENT SET CHANGE_TRACKING = ON;
GO
CREATE TABLE dbo.Tracked (a int NOT NULL, b int NOT NULL, c int NOT NULL, CONSTRAINT PK_Tracked PRIMARY KEY (c, a));
ALTER TABLE dbo.Tracked ENABLE CHANGE_TRACKING;
GO
-- Without names, and disabled.
CREATE TABLE dbo.Disabled (a int NOT NULL UNIQUE, b int NOT NULL PRIMARY KEY NONCLUSTERED, c int NULL CHECK (c > 1) REFERENCES dbo.Disabled (b));
DECLARE @s nvarchar(max) = (SELECT N'ALTER INDEX ' + QUOTENAME(name) + N' ON dbo.Disabled DISABLE;' FROM sys.indexes WHERE object_id = OBJECT_ID('dbo.Disabled') AND is_unique_constraint = 1 FOR XML PATH(''));
EXEC (@s);
GO
-- Two foreign keys over the same columns, in the order of the key and in another.
CREATE TABLE dbo.Wide (a int NOT NULL, b int NOT NULL, c int NULL, d int NULL, CONSTRAINT PK_Wide PRIMARY KEY (b DESC, a), CONSTRAINT UQ_Wide UNIQUE (a, b));
ALTER TABLE dbo.Wide ADD CONSTRAINT FK_1 FOREIGN KEY (c, d) REFERENCES dbo.Wide (a, b), CONSTRAINT FK_2 FOREIGN KEY (c, d) REFERENCES dbo.Wide (b, a);
CREATE STATISTICS s ON dbo.Wide (d, c, a);
CREATE INDEX inc ON dbo.Wide (c) INCLUDE (d, a);
GO
SELECT * FROM dbo.Wide WHERE d = 1 AND c = 5;
GO
-- Identities that gave no value, or whose last value is the seed.
CREATE TABLE dbo.Id0 (i decimal(38,0) IDENTITY(0,1) NOT NULL);
CREATE TABLE dbo.Id1 (i decimal(38,0) IDENTITY(99999999999999999999999999999999999998,1) NOT NULL);
CREATE TABLE dbo.Id2 (i tinyint IDENTITY(1,1) NOT NULL);
CREATE TABLE dbo.Id3 (i bigint IDENTITY(5,1) NOT NULL);
CREATE TABLE dbo.Id4 (i int IDENTITY(-3,3) NOT NULL);
INSERT dbo.Id2 DEFAULT VALUES;
INSERT dbo.Id4 DEFAULT VALUES;
INSERT dbo.Id4 DEFAULT VALUES;
INSERT dbo.Id1 DEFAULT VALUES;
INSERT dbo.Id1 DEFAULT VALUES;
GO
CREATE TABLE guest.OfGuest (id int NULL);
CREATE TABLE db_owner.OfRole (id int NULL);
GO
CREATE TABLE dbo.sysdiagrams (name sysname NOT NULL, principal_id int NOT NULL, diagram_id int IDENTITY(1,1) NOT NULL PRIMARY KEY, version int NULL, definition varbinary(max) NULL);
EXEC sys.sp_addextendedproperty N'microsoft_database_tools_support', 1, N'SCHEMA', N'dbo', N'TABLE', N'sysdiagrams';
GO
CREATE XML SCHEMA COLLECTION dbo.Rich AS N'<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns="urn:r" targetNamespace="urn:r" elementFormDefault="qualified">
<xs:annotation><xs:documentation>text &amp; more</xs:documentation></xs:annotation>
<xs:simpleType name="s"><xs:restriction base="xs:string"><xs:pattern value="[&lt;&amp;&gt;&quot;'']+&#x9;&#xA;é"/><xs:enumeration value="a''b"/><xs:enumeration value=""/></xs:restriction></xs:simpleType>
<xs:complexType name="c" mixed="true"><xs:sequence minOccurs="0" maxOccurs="unbounded"><xs:element name="e" type="s"/><xs:any processContents="lax"/></xs:sequence><xs:attribute name="at" type="xs:int" use="required"/></xs:complexType>
<xs:element name="root" type="c"/></xs:schema>';
CREATE XML SCHEMA COLLECTION dbo.NoNamespace AS N'<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="o"><xs:complexType/></xs:element></xs:schema>';
GO
CREATE TABLE dbo.Xmls (id int NOT NULL CONSTRAINT PK_Xmls PRIMARY KEY, c xml (CONTENT dbo.Rich) NULL, d xml (DOCUMENT dbo.NoNamespace) NULL, e xml NULL);
CREATE PRIMARY XML INDEX x1 ON dbo.Xmls (c);
CREATE XML INDEX x2 ON dbo.Xmls (c) USING XML INDEX x1 FOR PROPERTY;
CREATE PRIMARY XML INDEX x3 ON dbo.Xmls (e) WITH (FILLFACTOR = 60, ALLOW_PAGE_LOCKS = OFF);
GO
-- The options of indexes on XML and spatial columns.
CREATE TABLE dbo.Opts (id int NOT NULL CONSTRAINT PK_Opts PRIMARY KEY, x xml NULL, g geography NULL);
CREATE PRIMARY XML INDEX x1 ON dbo.Opts (x) WITH (PAD_INDEX = ON, FILLFACTOR = 50, ALLOW_ROW_LOCKS = OFF);
CREATE XML INDEX x2 ON dbo.Opts (x) USING XML INDEX x1 FOR PATH WITH (PAD_INDEX = ON, FILLFACTOR = 40, ALLOW_ROW_LOCKS = OFF, ALLOW_PAGE_LOCKS = OFF);
CREATE XML INDEX x3 ON dbo.Opts (x) USING XML INDEX x1 FOR VALUE;
ALTER INDEX x3 ON dbo.Opts DISABLE;
CREATE SPATIAL INDEX g1 ON dbo.Opts (g) WITH (PAD_INDEX = ON, FILLFACTOR = 50, STATISTICS_NORECOMPUTE = ON, ALLOW_ROW_LOCKS = OFF, ALLOW_PAGE_LOCKS = OFF, DATA_COMPRESSION = PAGE);
CREATE SPATIAL INDEX g2 ON dbo.Opts (g);
ALTER INDEX g2 ON dbo.Opts DISABLE;
CREATE TABLE dbo.OptsPrimary (id int NOT NULL CONSTRAINT PK_OptsPrimary PRIMARY KEY, x xml NULL, g geography NULL) ON [PRIMARY];
CREATE PRIMARY XML INDEX x1 ON dbo.OptsPrimary (x);
CREATE SPATIAL INDEX g1 ON dbo.OptsPrimary (g);
GO
CREATE INDEX hyp ON dbo.Wide (d) WITH STATISTICS_ONLY = -1;
GO
SET ANSI_PADDING OFF;
GO
CREATE TABLE dbo.NoPadding (c char(5) NULL, v varchar(5) NULL, b varbinary(5) NULL);
GO
SET ANSI_PADDING ON;
GO
-- @since 14
CREATE TABLE dbo.Stated (id int NULL) AS NODE;
CREATE STATISTICS sg ON dbo.Stated (id);
CREATE TABLE dbo.Linked (a int NOT NULL) AS EDGE;
CREATE INDEX ix ON dbo.Linked (a, $from_id, $to_id);
GO
-- @since 17
CREATE INDEX inc ON dbo.Linked (a) INCLUDE ($to_id, $edge_id);
CREATE TABLE dbo.Closed (CONNECTION (dbo.Stated TO dbo.Stated)) AS EDGE;
DECLARE @s nvarchar(max) = (SELECT N'ALTER TABLE dbo.Closed NOCHECK CONSTRAINT ' + QUOTENAME(name) FROM sys.edge_constraints WHERE parent_object_id = OBJECT_ID('dbo.Closed'));
EXEC (@s);
GO
-- @since 17
ALTER DATABASE SCOPED CONFIGURATION SET PREVIEW_FEATURES = ON;
GO
-- @since 17
CREATE TYPE dbo.VectorType AS TABLE (v vector(5) NOT NULL, h vector(3, float16) NULL);
GO
-- @since 17
CREATE FUNCTION dbo.VectorTable () RETURNS @r TABLE (v vector(5), h vector(3, float16)) AS BEGIN RETURN END
GO
-- Queues: in a filegroup that is not the default one, and with a procedure that is gone. A text that names a service,
-- a contract and a message type of one name, and what it takes from queues and reads in them.
CREATE QUEUE dbo.QueueInDefault;
CREATE QUEUE dbo.QueueInPrimary ON [PRIMARY];
CREATE MESSAGE TYPE same VALIDATION = NONE;
CREATE CONTRACT same (same SENT BY ANY);
CREATE SERVICE same ON QUEUE dbo.QueueInDefault (same);
GO
CREATE PROCEDURE dbo.ActivatedOnce AS RETURN 0;
GO
CREATE QUEUE dbo.QueueOfNothing WITH ACTIVATION (STATUS = OFF, PROCEDURE_NAME = dbo.ActivatedOnce, MAX_QUEUE_READERS = 1, EXECUTE AS OWNER);
GO
DROP PROCEDURE dbo.ActivatedOnce;
GO
CREATE PROCEDURE dbo.Converses AS
DECLARE @h uniqueidentifier, @g uniqueidentifier;
BEGIN DIALOG @h FROM SERVICE same TO SERVICE N'//x/away', N'CURRENT DATABASE' ON CONTRACT same WITH ENCRYPTION = OFF;
SEND ON CONVERSATION @h MESSAGE TYPE same (N'x');
WAITFOR (RECEIVE TOP (1) @h = conversation_handle FROM dbo.QueueInPrimary), TIMEOUT 10;
GET CONVERSATION GROUP @g FROM dbo.QueueInPrimary;
SELECT status, q.priority FROM dbo.QueueInDefault AS q;
GO
