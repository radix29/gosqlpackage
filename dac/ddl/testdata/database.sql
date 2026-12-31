-- The database and its principals: options, change tracking, permissions and extended
-- properties that the corpus does not have.
ALTER DATABASE CURRENT ADD FILEGROUP fgd;
DECLARE @s nvarchar(max) = N'ALTER DATABASE CURRENT ADD FILE (NAME = N''fd'', FILENAME = N''' + CONVERT(nvarchar(400), SERVERPROPERTY('InstanceDefaultDataPath')) + DB_NAME() + N'_fd.ndf'', SIZE = 8MB) TO FILEGROUP fgd';
EXEC (@s);
ALTER DATABASE CURRENT MODIFY FILEGROUP fgd DEFAULT;
ALTER DATABASE CURRENT SET CHANGE_TRACKING = ON (CHANGE_RETENTION = 5 DAYS, AUTO_CLEANUP = ON);
ALTER DATABASE CURRENT SET QUERY_STORE (QUERY_CAPTURE_MODE = ALL, MAX_STORAGE_SIZE_MB = 55, INTERVAL_LENGTH_MINUTES = 15);
ALTER DATABASE CURRENT SET QUERY_STORE = OFF;
ALTER DATABASE CURRENT SET DELAYED_DURABILITY = ALLOWED, PAGE_VERIFY TORN_PAGE_DETECTION;
ALTER DATABASE SCOPED CONFIGURATION FOR SECONDARY SET LEGACY_CARDINALITY_ESTIMATION = OFF;
GO
CREATE USER giver WITHOUT LOGIN WITH DEFAULT_SCHEMA = same;
CREATE USER closed WITHOUT LOGIN;
CREATE USER denied WITHOUT LOGIN;
REVOKE CONNECT FROM closed;
DENY CONNECT TO denied;
GRANT CONNECT TO guest;
REVOKE VIEW ANY COLUMN MASTER KEY DEFINITION FROM public;
CREATE ROLE [ow'n]]er];
CREATE ROLE taker;
CREATE ROLE same AUTHORIZATION giver;
CREATE ROLE inner_role AUTHORIZATION same;
ALTER ROLE inner_role ADD MEMBER taker;
ALTER ROLE db_ddladmin ADD MEMBER giver;
GO
CREATE SCHEMA same AUTHORIZATION [ow'n]]er];
GO
CREATE TABLE same.t (
	a int NULL CONSTRAINT DF_a DEFAULT (1), b int NULL CONSTRAINT CK_b CHECK (b > 0), c int NOT NULL CONSTRAINT PK_t PRIMARY KEY, e AS (a + 1), big nvarchar(max) NULL
);
CREATE INDEX ix ON same.t (b);
CREATE TABLE dbo.Elsewhere (id int NOT NULL CONSTRAINT FK_c REFERENCES same.t (c), big nvarchar(max) NULL) ON [PRIMARY];
CREATE TABLE dbo.Tracked (id int NOT NULL CONSTRAINT PK_Tracked PRIMARY KEY, a int NULL);
ALTER TABLE dbo.Tracked ENABLE CHANGE_TRACKING;
CREATE TABLE dbo.Both (id int NOT NULL CONSTRAINT PK_Both PRIMARY KEY, f datetime2 GENERATED ALWAYS AS ROW START HIDDEN NOT NULL, t datetime2 GENERATED ALWAYS AS ROW END HIDDEN NOT NULL, PERIOD FOR SYSTEM_TIME (f, t))
	WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = dbo.BothHistory));
ALTER TABLE dbo.Both ENABLE CHANGE_TRACKING WITH (TRACK_COLUMNS_UPDATED = ON);
CREATE TYPE same.ty FROM int NULL;
CREATE TYPE same.tt AS TABLE (a int NULL);
CREATE XML SCHEMA COLLECTION same.x AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema"><xsd:element name="a"/></xsd:schema>';
CREATE SEQUENCE same.seq AS int;
CREATE SYNONYM same.syn FOR same.t;
CREATE PARTITION FUNCTION pf (int) AS RANGE LEFT FOR VALUES (1);
CREATE PARTITION SCHEME ps AS PARTITION pf ALL TO ([PRIMARY]);
GO
CREATE VIEW dbo.Changes AS SELECT c.id, c.SYS_CHANGE_OPERATION AS op FROM CHANGETABLE(CHANGES dbo.Tracked, 0) AS c;
GO
CREATE VIEW dbo.AOfChanges AS SELECT id FROM dbo.Changes;
GO
CREATE PROCEDURE dbo.ChangesOf AS SELECT c.id FROM CHANGETABLE(CHANGES dbo.Tracked, 0) AS c;
GO
CREATE FUNCTION dbo.VersionOf () RETURNS TABLE AS RETURN SELECT v.id FROM dbo.Tracked AS t CROSS APPLY CHANGETABLE(VERSION dbo.Tracked, (id), (t.id)) AS v;
GO
CREATE FUNCTION same.f (@p int) RETURNS int AS BEGIN RETURN 1 END
GO
CREATE FUNCTION same.tf (@p int) RETURNS TABLE AS RETURN SELECT 1 AS a;
GO
CREATE FUNCTION same.mf (@p int) RETURNS @r TABLE (a int NULL) AS BEGIN RETURN END
GO
CREATE PROCEDURE same.p @p int AS RETURN 0;
GO
CREATE VIEW same.v WITH SCHEMABINDING AS SELECT c, b FROM same.t;
GO
CREATE UNIQUE CLUSTERED INDEX cx ON same.v (c);
GO
CREATE TRIGGER same.tr ON same.t FOR INSERT AS RETURN;
GO
CREATE TRIGGER same.trv ON same.v INSTEAD OF INSERT AS RETURN;
GO
-- It would refuse what comes after it.
CREATE TRIGGER ddl ON DATABASE FOR DDL_EXTENDED_PROPERTY_EVENTS, DDL_GDR_DATABASE_EVENTS AS ROLLBACK;
GO
DISABLE TRIGGER ddl ON DATABASE;
GO
CREATE RULE same.ru AS @x > 0;
GO
CREATE DEFAULT same.de AS 1;
GO
CREATE FUNCTION dbo.pred (@a int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS ok WHERE @a > 0;
GO
CREATE SECURITY POLICY same.pol ADD FILTER PREDICATE dbo.pred(id) ON dbo.Elsewhere;
GO
DECLARE @on TABLE (n int IDENTITY, l0 sysname, n0 sysname, l1 sysname NULL, n1 sysname NULL, l2 sysname NULL, n2 sysname NULL);
INSERT @on VALUES
	(N'SCHEMA', N'same', NULL, NULL, NULL, NULL), (N'USER', N'same', NULL, NULL, NULL, NULL), (N'USER', N'giver', NULL, NULL, NULL, NULL),
	(N'PARTITION FUNCTION', N'pf', NULL, NULL, NULL, NULL), (N'PARTITION SCHEME', N'ps', NULL, NULL, NULL, NULL), (N'TRIGGER', N'ddl', NULL, NULL, NULL, NULL),
	(N'FILEGROUP', N'PRIMARY', NULL, NULL, NULL, NULL), (N'FILEGROUP', N'fgd', NULL, NULL, NULL, NULL),
	(N'SCHEMA', N'same', N'TYPE', N'ty', NULL, NULL), (N'SCHEMA', N'same', N'TYPE', N'tt', NULL, NULL), (N'SCHEMA', N'same', N'XML SCHEMA COLLECTION', N'x', NULL, NULL),
	(N'SCHEMA', N'same', N'SEQUENCE', N'seq', NULL, NULL), (N'SCHEMA', N'same', N'SYNONYM', N'syn', NULL, NULL), (N'SCHEMA', N'same', N'RULE', N'ru', NULL, NULL),
	(N'SCHEMA', N'same', N'DEFAULT', N'de', NULL, NULL), (N'SCHEMA', N'same', N'SECURITY POLICY', N'pol', NULL, NULL), (N'SCHEMA', N'same', N'PROCEDURE', N'p', NULL, NULL),
	(N'SCHEMA', N'same', N'PROCEDURE', N'p', N'PARAMETER', N'@p'), (N'SCHEMA', N'same', N'FUNCTION', N'f', NULL, NULL), (N'SCHEMA', N'same', N'FUNCTION', N'f', N'PARAMETER', N'@p'),
	(N'SCHEMA', N'same', N'FUNCTION', N'tf', NULL, NULL), (N'SCHEMA', N'same', N'FUNCTION', N'tf', N'COLUMN', N'a'), (N'SCHEMA', N'same', N'FUNCTION', N'mf', N'COLUMN', N'a'),
	(N'SCHEMA', N'same', N'VIEW', N'v', NULL, NULL), (N'SCHEMA', N'same', N'VIEW', N'v', N'COLUMN', N'c'), (N'SCHEMA', N'same', N'VIEW', N'v', N'INDEX', N'cx'),
	(N'SCHEMA', N'same', N'VIEW', N'v', N'TRIGGER', N'trv'), (N'SCHEMA', N'dbo', N'VIEW', N'AOfChanges', NULL, NULL),
	(N'SCHEMA', N'same', N'TABLE', N't', N'COLUMN', N'e'), (N'SCHEMA', N'same', N'TABLE', N't', N'TRIGGER', N'tr'), (N'SCHEMA', N'same', N'TABLE', N't', N'INDEX', N'ix'),
	(N'SCHEMA', N'same', N'TABLE', N't', N'CONSTRAINT', N'DF_a'), (N'SCHEMA', N'same', N'TABLE', N't', N'CONSTRAINT', N'CK_b'), (N'SCHEMA', N'dbo', N'TABLE', N'Elsewhere', N'CONSTRAINT', N'FK_c');
DECLARE @n int = 1, @name sysname, @l0 sysname, @n0 sysname, @l1 sysname, @n1 sysname, @l2 sysname, @n2 sysname;
WHILE @n <= (SELECT MAX(n) FROM @on)
BEGIN
	SELECT @name = N'p''' + CONVERT(nvarchar(9), n), @l0 = l0, @n0 = n0, @l1 = l1, @n1 = n1, @l2 = l2, @n2 = n2 FROM @on WHERE n = @n;
	EXEC sys.sp_addextendedproperty @name, N'it''s', @l0, @n0, @l1, @n1, @l2, @n2;
	SET @n += 1;
END;
GO
-- Extract keeps the text of a date, not its type.
DECLARE @dt datetime = '2024-02-03T04:05:06', @o datetimeoffset = '2024-02-03T04:05:06+05:30', @g uniqueidentifier = '00112233-4455-6677-8899-AABBCCDDEEFF', @b varbinary(9) = 0x0102,
	@f float = 1.5e300, @m money = 12.3456, @d decimal(9, 3) = 1.250, @v varchar(20) = 'ab''c', @i bigint = 5000000000, @bit bit = 1, @neg int = -5;
EXEC sys.sp_addextendedproperty N'v_dt', @dt; EXEC sys.sp_addextendedproperty N'v_o', @o; EXEC sys.sp_addextendedproperty N'v_g', @g; EXEC sys.sp_addextendedproperty N'v_b', @b;
EXEC sys.sp_addextendedproperty N'v_f', @f; EXEC sys.sp_addextendedproperty N'v_m', @m; EXEC sys.sp_addextendedproperty N'v_d', @d; EXEC sys.sp_addextendedproperty N'v_v', @v;
EXEC sys.sp_addextendedproperty N'v_i', @i; EXEC sys.sp_addextendedproperty N'v_bit', @bit; EXEC sys.sp_addextendedproperty N'v_neg', @neg; EXEC sys.sp_addextendedproperty N'v_null', NULL;
GO
-- Granted by another than the owner, which takes its grant option.
GRANT SELECT ON SCHEMA::same TO giver WITH GRANT OPTION;
GRANT VIEW DEFINITION TO giver WITH GRANT OPTION;
GRANT SELECT ON same.t TO giver WITH GRANT OPTION;
GRANT EXECUTE ON TYPE::same.ty TO giver WITH GRANT OPTION;
GRANT SELECT ON SCHEMA::same TO taker AS giver;
GRANT VIEW DEFINITION TO taker AS giver;
GRANT SELECT ON same.t TO taker AS giver;
GRANT EXECUTE ON TYPE::same.ty TO taker AS giver;
GRANT SELECT ON same.t TO taker;
-- On a user, a role and a schema of one name, and on built-in ones.
GRANT ALTER ON ROLE::same TO taker;
GRANT ALTER ON SCHEMA::same TO giver;
GRANT IMPERSONATE ON USER::giver TO taker;
GRANT IMPERSONATE ON USER::dbo TO taker;
GRANT SELECT ON SCHEMA::dbo TO taker;
GRANT SELECT ON SCHEMA::sys TO taker;
GRANT SELECT TO public;
-- On columns too: a permission on the table takes them away when it comes later.
DENY SELECT ON same.v TO inner_role;
GRANT SELECT ON same.v (b) TO inner_role;
GRANT REFERENCES ON same.v (b) TO inner_role;
GRANT UPDATE ON same.t (a) TO inner_role;
DENY UPDATE ON same.t (b) TO inner_role;
GRANT VIEW CHANGE TRACKING ON dbo.Tracked TO taker;
GRANT EXECUTE ON dbo.ChangesOf TO taker;
GRANT EXECUTE ON XML SCHEMA COLLECTION::same.x TO taker;
GO
-- @since 17
GRANT UNMASK ON SCHEMA::same TO taker;
GRANT VIEW DATABASE PERFORMANCE STATE TO taker;
GO
ENABLE TRIGGER ddl ON DATABASE;
GO
