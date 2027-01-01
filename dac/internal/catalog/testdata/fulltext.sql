-- Keys that the server named, and filegroups: what the corpus cannot have, as the names change with each run.
-- @since 14
CREATE FULLTEXT CATALOG c;
ALTER DATABASE CURRENT ADD FILEGROUP fg;
ALTER DATABASE CURRENT ADD FILEGROUP fg2;
DECLARE @s nvarchar(max) = N'ALTER DATABASE CURRENT ADD FILE (NAME = N''f1'', FILENAME = N''' + CONVERT(nvarchar(400), SERVERPROPERTY('InstanceDefaultDataPath')) + DB_NAME() + N'_f1.ndf'', SIZE = 8MB) TO FILEGROUP fg;
ALTER DATABASE CURRENT ADD FILE (NAME = N''f2'', FILENAME = N''' + CONVERT(nvarchar(400), SERVERPROPERTY('InstanceDefaultDataPath')) + DB_NAME() + N'_f2.ndf'', SIZE = 8MB) TO FILEGROUP fg2';
EXEC (@s);
ALTER DATABASE CURRENT MODIFY FILEGROUP fg DEFAULT;
GO
-- @since 14
CREATE PARTITION FUNCTION pf (int) AS RANGE LEFT FOR VALUES (10);
CREATE PARTITION SCHEME ps AS PARTITION pf TO (fg2, [PRIMARY]);
CREATE TABLE dbo.Unnamed (id int NOT NULL PRIMARY KEY, t nvarchar(100) NULL);
CREATE TABLE dbo.UnnamedUnique (id int NOT NULL UNIQUE, t nvarchar(100) NULL);
EXEC sys.sp_addextendedproperty N'p', 1, N'SCHEMA', N'dbo', N'TABLE', N'UnnamedUnique';
DECLARE @s nvarchar(max) = N'';
SELECT @s += N'CREATE FULLTEXT INDEX ON dbo.' + OBJECT_NAME(parent_object_id) + N' (t) KEY INDEX ' + name + N' ON c;' FROM sys.key_constraints;
EXEC (@s);
CREATE TABLE dbo.OnFg2 (id int NOT NULL CONSTRAINT PK_OnFg2 PRIMARY KEY, t nvarchar(100) NULL) ON fg2;
CREATE FULLTEXT INDEX ON dbo.OnFg2 (t) KEY INDEX PK_OnFg2 ON c;
CREATE TABLE dbo.FromFg2 (id int NOT NULL CONSTRAINT PK_FromFg2 PRIMARY KEY, t nvarchar(100) NULL) ON fg2;
CREATE FULLTEXT INDEX ON dbo.FromFg2 (t) KEY INDEX PK_FromFg2 ON (c, FILEGROUP fg);
CREATE TABLE dbo.Parted (id int NOT NULL CONSTRAINT PK_Parted PRIMARY KEY, t nvarchar(100) NULL) ON ps (id);
CREATE FULLTEXT INDEX ON dbo.Parted (t) KEY INDEX PK_Parted ON c;
CREATE TABLE dbo.Computed (id int NOT NULL CONSTRAINT PK_Computed PRIMARY KEY, c AS CONVERT(nvarchar(50), N'x' + t), t nvarchar(20) NULL);
CREATE FULLTEXT INDEX ON dbo.Computed (c, t) KEY INDEX PK_Computed ON (c, FILEGROUP [PRIMARY]) WITH (CHANGE_TRACKING OFF, NO POPULATION);
GO
