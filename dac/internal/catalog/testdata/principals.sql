-- What the other sources lack of principals, permissions, extended properties, sequences,
-- synonyms, schemas and security policies.
CREATE ROLE keeper;
CREATE USER plain WITHOUT LOGIN;
CREATE USER other_name FOR LOGIN gosmo_dac_login WITH DEFAULT_SCHEMA = db_owner;
CREATE USER to_guest WITHOUT LOGIN WITH DEFAULT_SCHEMA = guest;
CREATE USER [a.b|c] WITHOUT LOGIN WITH DEFAULT_SCHEMA = [no.such];
CREATE APPLICATION ROLE app_kept WITH PASSWORD = 'Gosmo-dac-1!', DEFAULT_SCHEMA = kept;
CREATE APPLICATION ROLE app_lost WITH PASSWORD = 'Gosmo-dac-1!', DEFAULT_SCHEMA = nowhere;
CREATE ROLE of_fixed AUTHORIZATION db_owner;
CREATE ROLE of_app AUTHORIZATION app_kept;
CREATE ROLE of_plain AUTHORIZATION plain;
ALTER ROLE db_owner ADD MEMBER keeper;
ALTER ROLE db_denydatawriter ADD MEMBER other_name;
ALTER ROLE keeper ADD MEMBER other_name;
ALTER ROLE keeper ADD MEMBER plain;
ALTER ROLE of_fixed ADD MEMBER of_plain;
GO
-- A user whose login is gone.
IF SUSER_ID('gosmo_catalog_gone') IS NOT NULL DROP LOGIN gosmo_catalog_gone;
CREATE LOGIN gosmo_catalog_gone WITH PASSWORD = 'Gosmo-dac-1!';
CREATE USER orphan FOR LOGIN gosmo_catalog_gone;
DROP LOGIN gosmo_catalog_gone;
GO
CREATE SCHEMA kept AUTHORIZATION keeper;
GO
CREATE SCHEMA plain AUTHORIZATION plain;
GO
CREATE SCHEMA of_app AUTHORIZATION app_kept;
GO
CREATE SCHEMA of_fixed AUTHORIZATION db_ddladmin;
GO
CREATE SCHEMA of_guest AUTHORIZATION guest;
GO
ALTER AUTHORIZATION ON SCHEMA::db_datareader TO keeper;
GO
CREATE TABLE kept.t (id int NOT NULL CONSTRAINT PK_t PRIMARY KEY, a int NOT NULL DEFAULT (1) CHECK (a > 0) UNIQUE, b int NULL REFERENCES kept.t (id), c nvarchar(20) NULL);
CREATE TABLE dbo.t (id int NOT NULL, a int NULL);
CREATE TABLE dbo.owned (id int NOT NULL);
ALTER AUTHORIZATION ON OBJECT::dbo.owned TO plain;
CREATE STATISTICS st ON dbo.t (a);
CREATE TYPE kept.n FROM int NOT NULL;
CREATE TYPE kept.tt AS TABLE (a int NOT NULL PRIMARY KEY, b int NULL);
CREATE XML SCHEMA COLLECTION kept.x AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema"><xsd:element name="a"/></xsd:schema>';
GO
CREATE PROCEDURE kept.p @a int, @b int = 1 AS RETURN 0;
GO
CREATE PROCEDURE kept.replicated FOR REPLICATION AS RETURN 0;
GO
CREATE FUNCTION kept.fn (@a int) RETURNS int AS BEGIN RETURN @a END
GO
CREATE FUNCTION kept.tf (@a int, @b nvarchar(20)) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS ok WHERE @a > 0 OR @b = N'x';
GO
CREATE FUNCTION kept.none () RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS ok;
GO
CREATE VIEW kept.v AS SELECT id, a FROM kept.t;
GO
CREATE TRIGGER kept.tr ON kept.t FOR INSERT AS RETURN;
GO
-- Sequences of each type, at and beside the limits of the type.
CREATE SEQUENCE dbo.s_tiny AS tinyint;
CREATE SEQUENCE dbo.s_small AS smallint MINVALUE -32768 MAXVALUE 32767;
CREATE SEQUENCE dbo.s_int AS int START WITH 0 NO CACHE;
CREATE SEQUENCE dbo.s_big AS bigint START WITH -9223372036854775808 CACHE 1;
CREATE SEQUENCE dbo.s_none INCREMENT BY -9223372036854775807;
CREATE SEQUENCE dbo.s_dec5 AS decimal(5,0) INCREMENT BY -7 CYCLE CACHE 50;
CREATE SEQUENCE dbo.s_dec18 AS decimal START WITH 5;
CREATE SEQUENCE dbo.s_num AS numeric(38,0) MINVALUE -99999999999999999999999999999999999998 MAXVALUE 99999999999999999999999999999999999998;
CREATE SEQUENCE dbo.s_huge AS decimal(38,0) START WITH 80000000000000000000000000000 MINVALUE 5;
CREATE SEQUENCE dbo.s_num9 AS numeric(9,0) MINVALUE -999999999 START WITH -999999999;
CREATE SEQUENCE kept.s_alias AS kept.n START WITH 3 MAXVALUE 4;
CREATE SEQUENCE dbo.s_end AS int START WITH 1 MAXVALUE 2;
CREATE SEQUENCE dbo.s_again AS int START WITH 1;
CREATE SEQUENCE dbo.s_changed AS int START WITH 1 INCREMENT BY 1;
CREATE SEQUENCE dbo.s_down AS smallint START WITH 5 INCREMENT BY -1 MINVALUE 1;
CREATE SEQUENCE dbo.s_first AS tinyint START WITH 0 MINVALUE 0 MAXVALUE 255;
GO
DECLARE @i sql_variant = NEXT VALUE FOR dbo.s_end; SET @i = NEXT VALUE FOR dbo.s_end;
SET @i = NEXT VALUE FOR dbo.s_again; ALTER SEQUENCE dbo.s_again RESTART WITH 9;
SET @i = NEXT VALUE FOR dbo.s_changed; ALTER SEQUENCE dbo.s_changed INCREMENT BY 5 MINVALUE 1 MAXVALUE 100 CYCLE;
SET @i = NEXT VALUE FOR dbo.s_num9; SET @i = NEXT VALUE FOR dbo.s_dec5; SET @i = NEXT VALUE FOR dbo.s_first;
GO
CREATE SYNONYM kept.y_table FOR kept.t;
CREATE SYNONYM kept.y_nothing FOR kept.missing;
CREATE SYNONYM dbo.y_one FOR t;
CREATE SYNONYM kept.y_one FOR t;
CREATE SYNONYM dbo.y_one_missing FOR missing;
CREATE SYNONYM kept.y_one_missing FOR missing;
CREATE SYNONYM kept.y_only_dbo FOR owned;
CREATE SYNONYM dbo.y_proc FOR kept.p;
CREATE SYNONYM dbo.y_fn FOR [kept].fn;
CREATE SYNONYM dbo.y_view FOR kept.v;
CREATE SYNONYM dbo.y_type FOR kept.n;
CREATE SYNONYM dbo.y_seq FOR dbo.s_int;
CREATE SYNONYM dbo.y_synonym FOR kept.y_table;
CREATE SYNONYM dbo.y_sys FOR sys.objects;
CREATE SYNONYM dbo.y_sysproc FOR sys.sp_who;
CREATE SYNONYM dbo.y_case FOR KEPT.T;
CREATE SYNONYM dbo.y_dots FOR master..spt_values;
CREATE SYNONYM dbo.y_server FOR [srv.x].[d]]b].dbo.[t'x];
CREATE SYNONYM dbo.y_nodb FOR srv...t;
CREATE SYNONYM dbo.y_nodatabase FOR no_such_db.x.y;
DECLARE @s nvarchar(max) = REPLACE(N'CREATE SYNONYM dbo.y_here FOR @.dbo.t; CREATE SYNONYM kept.y_here FOR @..owned; CREATE SYNONYM kept.y_here_missing FOR @..missing;', N'@', QUOTENAME(DB_NAME()));
EXEC (@s);
GO
CREATE SECURITY POLICY kept.many
	ADD FILTER PREDICATE kept.tf(id, N'x''y') ON kept.t, ADD BLOCK PREDICATE kept.tf(a, c) ON kept.t AFTER UPDATE, ADD BLOCK PREDICATE kept.tf(id + 1, c) ON kept.t BEFORE UPDATE,
	ADD BLOCK PREDICATE kept.tf(id, USER_NAME()) ON dbo.t, ADD FILTER PREDICATE kept.none() ON dbo.t WITH (STATE = OFF);
CREATE SECURITY POLICY dbo.empty;
CREATE SECURITY POLICY dbo.unbound ADD FILTER PREDICATE kept.none() ON dbo.owned WITH (STATE = ON, SCHEMABINDING = OFF);
GO
-- Every permission of the database, and of each class in it.
DECLARE @s nvarchar(max) = N'';
SELECT @s += N'GRANT ' + permission_name + N' TO keeper; DENY ' + permission_name + N' TO of_fixed;' FROM sys.fn_builtin_permissions(N'DATABASE')
WHERE permission_name NOT IN (N'KILL DATABASE CONNECTION', N'ALTER ANY DATABASE EVENT SESSION', N'ADMINISTER DATABASE BULK OPERATIONS', N'BACKUP DATABASE', N'BACKUP LOG', N'CREATE DATABASE');
EXEC (@s);
GO
DECLARE @s nvarchar(max) = N'';
SELECT @s += N'GRANT ' + p.permission_name + N' ON ' + c.what + N' TO of_plain;'
FROM (VALUES (N'SCHEMA', N'SCHEMA::kept'), (N'ROLE', N'ROLE::keeper'), (N'APPLICATION ROLE', N'APPLICATION ROLE::app_kept'), (N'USER', N'USER::orphan'), (N'TYPE', N'TYPE::kept.n'),
	(N'XML SCHEMA COLLECTION', N'XML SCHEMA COLLECTION::kept.x')) c (class, what) CROSS APPLY sys.fn_builtin_permissions(c.class) p;
EXEC (@s);
GO
GRANT BACKUP DATABASE TO plain WITH GRANT OPTION;
GRANT BACKUP LOG TO plain;
GRANT SELECT, INSERT, UPDATE, DELETE, REFERENCES, CONTROL, ALTER, TAKE OWNERSHIP, VIEW DEFINITION, VIEW CHANGE TRACKING ON kept.t TO plain WITH GRANT OPTION;
GRANT SELECT, REFERENCES ON kept.t (a, c) TO of_plain;
DENY SELECT ON kept.t (b) TO of_plain;
GRANT UPDATE ON kept.t (a) TO other_name AS plain;
GRANT SELECT ON kept.v (a) TO of_plain;
GRANT SELECT ON kept.tf (ok) TO of_plain;
GRANT EXECUTE ON kept.p TO of_plain;
GRANT EXECUTE ON kept.replicated TO of_plain;
EXEC sys.sp_addextendedproperty N'e', 1, N'SCHEMA', N'kept', N'PROCEDURE', N'replicated';
GRANT EXECUTE ON kept.fn TO of_plain WITH GRANT OPTION;
GRANT UPDATE ON dbo.s_int TO of_plain;
GRANT SELECT ON kept.y_table TO of_plain;
GRANT EXECUTE ON TYPE::kept.tt TO of_plain;
GRANT SELECT ON sys.objects TO of_plain;
GRANT SELECT ON dbo.owned TO of_plain;
GRANT SELECT ON dbo.t TO guest;
GRANT SELECT ON dbo.t TO public;
GRANT SELECT ON dbo.t TO app_kept;
GRANT SELECT ON SCHEMA::guest TO of_plain;
GRANT VIEW DEFINITION ON SCHEMA::INFORMATION_SCHEMA TO of_plain;
GRANT IMPERSONATE ON USER::guest TO of_plain;
DENY CONNECT TO [a.b|c] CASCADE;
-- All columns but these.
GRANT SELECT, UPDATE ON kept.v TO other_name;
REVOKE SELECT ON kept.v (id, a) FROM other_name;
DENY UPDATE ON kept.v TO of_app;
REVOKE UPDATE ON kept.v (a) FROM of_app;
GO
-- One name for objects of several kinds: a user, a schema (above), a filegroup and a partition function; a role and a partition scheme; a table, a type and
-- an XML schema collection; a column and an index.
ALTER DATABASE CURRENT ADD FILEGROUP plain;
CREATE PARTITION FUNCTION plain (int) AS RANGE LEFT FOR VALUES (1);
CREATE PARTITION SCHEME keeper AS PARTITION plain ALL TO ([PRIMARY]);
CREATE TYPE dbo.x FROM int;
CREATE XML SCHEMA COLLECTION dbo.x AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema"><xsd:element name="a"/></xsd:schema>';
GO
CREATE TABLE dbo.x (x dbo.x NOT NULL CONSTRAINT PK_x PRIMARY KEY ON keeper (x), y dbo.x NULL REFERENCES dbo.x (x), z xml (dbo.x) NULL, INDEX y (y));
GO
CREATE FUNCTION dbo.of_x (@x dbo.x) RETURNS int AS BEGIN RETURN (SELECT COUNT(y) FROM dbo.x WHERE x = @x AND $PARTITION.plain(x) = 1) END
GO
GRANT SELECT ON dbo.x TO plain;
GRANT EXECUTE ON TYPE::dbo.x TO plain;
GRANT EXECUTE ON XML SCHEMA COLLECTION::dbo.x TO plain;
GRANT ALTER ON SCHEMA::plain TO keeper;
GRANT ALTER ON USER::plain TO keeper;
EXEC sys.sp_addextendedproperty N'e', 1, N'USER', N'plain';
EXEC sys.sp_addextendedproperty N'e', 1, N'SCHEMA', N'plain';
EXEC sys.sp_addextendedproperty N'e', 1, N'FILEGROUP', N'plain';
EXEC sys.sp_addextendedproperty N'e', 1, N'PARTITION FUNCTION', N'plain';
EXEC sys.sp_addextendedproperty N'e', 1, N'PARTITION SCHEME', N'keeper';
EXEC sys.sp_addextendedproperty N'e', 1, N'SCHEMA', N'dbo', N'TYPE', N'x';
EXEC sys.sp_addextendedproperty N'e', 1, N'SCHEMA', N'dbo', N'TABLE', N'x';
EXEC sys.sp_addextendedproperty N'e', 1, N'SCHEMA', N'dbo', N'TABLE', N'x', N'INDEX', N'y';
EXEC sys.sp_addextendedproperty N'e', 1, N'SCHEMA', N'dbo', N'TABLE', N'x', N'COLUMN', N'y';
GO
ALTER DATABASE CURRENT SET CHANGE_TRACKING = ON (CHANGE_RETENTION = 5 HOURS);
GO
-- Extended properties of what has no name of its own, and of what else can have one.
DECLARE @s nvarchar(max) = N'';
SELECT @s += N'EXEC sys.sp_addextendedproperty N''unnamed'', N''' + type_desc + N''', N''SCHEMA'', N''kept'', N''TABLE'', N''t'', N''CONSTRAINT'', N''' + name + N''';'
FROM sys.objects WHERE parent_object_id = OBJECT_ID(N'kept.t') AND type IN ('D', 'C', 'F', 'UQ');
SELECT @s += N'EXEC sys.sp_addextendedproperty N''ix'', 1, N''SCHEMA'', N''kept'', N''TABLE'', N''t'', N''INDEX'', N''' + name + N''';' FROM sys.indexes WHERE object_id = OBJECT_ID(N'kept.t');
EXEC (@s);
EXEC sys.sp_addextendedproperty N'e', 1, N'USER', N'keeper';
EXEC sys.sp_addextendedproperty N'e', 1, N'USER', N'app_kept';
EXEC sys.sp_addextendedproperty N'e', 1, N'SCHEMA', N'kept', N'TYPE', N'tt', N'COLUMN', N'b';
EXEC sys.sp_addextendedproperty N'e', 1, N'SCHEMA', N'kept', N'PROCEDURE', N'p', N'PARAMETER', N'@b';
EXEC sys.sp_addextendedproperty N'e.f]g', 1, N'SCHEMA', N'kept', N'TABLE', N't', N'TRIGGER', N'tr';
EXEC sys.sp_addextendedproperty N'e', 1, N'SCHEMA', N'dbo', N'SYNONYM', N'y_one';
EXEC sys.sp_addextendedproperty N'e', 1, N'SCHEMA', N'dbo', N'TABLE', N'owned';
GO
-- The value is a sql_variant.
DECLARE @p TABLE (n int IDENTITY, v sql_variant NULL);
INSERT @p SELECT CONVERT(date, '20240203'); INSERT @p SELECT CONVERT(time(0), '04:05:06'); INSERT @p SELECT CONVERT(time(7), '04:05:06.1234567');
INSERT @p SELECT CONVERT(time(3), '04:05:06.120'); INSERT @p SELECT CONVERT(smalldatetime, '20240203 04:05'); INSERT @p SELECT CONVERT(datetime, '20240203 04:05:06.007');
INSERT @p SELECT CONVERT(datetime2(3), '20240203 14:05:06.123'); INSERT @p SELECT CONVERT(datetime2(0), '00010101');
INSERT @p SELECT CONVERT(datetimeoffset(7), '2024-02-03 04:05:06.1234567 -03:30'); INSERT @p SELECT CONVERT(real, 0.1); INSERT @p SELECT CONVERT(real, 1E20);
INSERT @p SELECT CONVERT(real, 123456789); INSERT @p SELECT CONVERT(float, 0.1); INSERT @p SELECT CONVERT(float, 1E-7);
INSERT @p SELECT CONVERT(float, 123456789012345678); INSERT @p SELECT CONVERT(float, 1) / 3; INSERT @p SELECT CONVERT(float, 1E15);
INSERT @p SELECT CONVERT(float, -0.0001); INSERT @p SELECT CONVERT(smallmoney, -1.5); INSERT @p SELECT CONVERT(money, 922337203685477.5807);
INSERT @p SELECT CONVERT(money, 0); INSERT @p SELECT CONVERT(money, 100); INSERT @p SELECT CONVERT(decimal(28, 0), 9999999999999999999999999999);
INSERT @p SELECT CONVERT(decimal(28, 28), 0.0000000000000000000000000001); INSERT @p SELECT CONVERT(numeric(5, 2), -1); INSERT @p SELECT CONVERT(decimal(9, 4), 0);
INSERT @p SELECT CONVERT(char(5), 'ab'); INSERT @p SELECT CONVERT(nchar(5), N'ab'); INSERT @p SELECT CONVERT(varchar(20), 'a' + CHAR(233));
INSERT @p SELECT CONVERT(nvarchar(20), N'日本' + NCHAR(10) + NCHAR(9)); INSERT @p SELECT CONVERT(varchar(5), ''); INSERT @p SELECT CONVERT(binary(4), 0x01);
INSERT @p SELECT CONVERT(varbinary(8), 0x); INSERT @p SELECT CONVERT(varbinary(8), 0xABCD);
INSERT @p SELECT CONVERT(uniqueidentifier, 'ABCDEF00-0000-0000-0000-00000000000A'); INSERT @p SELECT CONVERT(tinyint, 255); INSERT @p SELECT CONVERT(smallint, -1);
INSERT @p SELECT CONVERT(bigint, -9223372036854775808); INSERT @p SELECT CONVERT(bit, 0); INSERT @p SELECT CONVERT(varchar(20), 'x') COLLATE Greek_CI_AS;
INSERT @p SELECT CONVERT(int, -2147483648);
DECLARE @n int = 1, @name sysname, @v sql_variant;
WHILE @n <= (SELECT MAX(n) FROM @p)
BEGIN
	SELECT @name = N'v' + CONVERT(nvarchar(9), n), @v = v FROM @p WHERE n = @n;
	EXEC sys.sp_addextendedproperty @name, @v;
	SET @n += 1;
END;
GO
