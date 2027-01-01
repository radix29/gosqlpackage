-- Full-text objects that Export takes too. What it refuses is in search.sql.
CREATE FULLTEXT CATALOG ftc WITH ACCENT_SENSITIVITY = OFF AS DEFAULT;
GO
CREATE FULLTEXT STOPLIST sl FROM SYSTEM STOPLIST;
ALTER FULLTEXT STOPLIST sl ADD N'gosmo' LANGUAGE 1033;
CREATE FULLTEXT STOPLIST sl_empty;
GO
CREATE TABLE dbo.Doc (id int NOT NULL CONSTRAINT PK_Doc PRIMARY KEY, title nvarchar(100) NULL, body varbinary(max) NULL, ext nvarchar(8) NULL);
INSERT dbo.Doc VALUES (1,N'one',0x74,N'.txt');
CREATE FULLTEXT INDEX ON dbo.Doc (title LANGUAGE 1033, body TYPE COLUMN ext LANGUAGE 0) KEY INDEX PK_Doc ON ftc WITH (CHANGE_TRACKING = MANUAL, STOPLIST = sl);
GO
-- Names of several kinds: a user, its catalog, a stoplist with the name of a catalog.
CREATE USER keeper WITHOUT LOGIN;
CREATE ROLE searchers;
CREATE FULLTEXT CATALOG keeper AUTHORIZATION keeper;
CREATE FULLTEXT CATALOG [odd ]].'x];
CREATE FULLTEXT STOPLIST ftc AUTHORIZATION keeper;
GRANT REFERENCES ON FULLTEXT CATALOG::ftc TO searchers;
GRANT CONTROL ON FULLTEXT CATALOG::keeper TO searchers WITH GRANT OPTION;
DENY VIEW DEFINITION ON FULLTEXT STOPLIST::ftc TO searchers;
GO
ALTER DATABASE CURRENT ADD FILEGROUP fg;
DECLARE @s nvarchar(max) = N'ALTER DATABASE CURRENT ADD FILE (NAME = N''ft_fg'', FILENAME = N''' + CONVERT(nvarchar(400), SERVERPROPERTY('InstanceDefaultDataPath')) + DB_NAME() + N'_ft_fg.ndf'', SIZE = 8MB) TO FILEGROUP fg';
EXEC (@s);
GO
-- The options of an index, and every kind of key.
CREATE TABLE dbo.Plain (id int NOT NULL CONSTRAINT UQ_Plain UNIQUE, a nvarchar(50) NULL, b nvarchar(50) NULL);
INSERT dbo.Plain VALUES (1, N'eins', N'one'), (2, N'zwei', N'two');
CREATE FULLTEXT INDEX ON dbo.Plain (b LANGUAGE 1033, a LANGUAGE 1031) KEY INDEX UQ_Plain;
CREATE TABLE dbo.Untracked (id int NOT NULL, k int NOT NULL, t nvarchar(100) NULL, x xml NULL);
INSERT dbo.Untracked VALUES (1, 1, N'the', N'<a>b</a>');
CREATE UNIQUE INDEX ux ON dbo.Untracked (k);
CREATE FULLTEXT INDEX ON dbo.Untracked (t LANGUAGE 1033, x LANGUAGE 1033) KEY INDEX ux ON (keeper, FILEGROUP fg) WITH (CHANGE_TRACKING = OFF, STOPLIST = OFF);
CREATE TABLE dbo.Disabled (id int NOT NULL CONSTRAINT PK_Disabled PRIMARY KEY, t nvarchar(100) NULL);
CREATE FULLTEXT INDEX ON dbo.Disabled (t LANGUAGE 1033) KEY INDEX PK_Disabled;
ALTER FULLTEXT INDEX ON dbo.Disabled DISABLE;
-- The index is in the default filegroup, its table is not.
CREATE TABLE dbo.Elsewhere (id int NOT NULL CONSTRAINT PK_Elsewhere PRIMARY KEY, t nvarchar(100) NULL) ON fg;
CREATE FULLTEXT INDEX ON dbo.Elsewhere (t LANGUAGE 1033) KEY INDEX PK_Elsewhere ON (ftc, FILEGROUP [PRIMARY]);
GO
CREATE VIEW dbo.Titles WITH SCHEMABINDING AS SELECT id, title FROM dbo.Doc;
GO
CREATE UNIQUE CLUSTERED INDEX vx ON dbo.Titles (id);
CREATE FULLTEXT INDEX ON dbo.Titles (title LANGUAGE 1033) KEY INDEX vx ON ftc;
GO
-- The server takes these only once the index is there.
CREATE SYNONYM dbo.Alias FOR dbo.Plain;
GO
CREATE VIEW dbo.AView AS SELECT id FROM dbo.Plain WHERE CONTAINS(b, N'one');
GO
CREATE FUNCTION dbo.AFunction () RETURNS TABLE AS RETURN SELECT [KEY] FROM FREETEXTTABLE(dbo.Titles, title, N'one') k;
GO
CREATE PROCEDURE dbo.AProcedure AS SELECT id FROM dbo.Alias WHERE FREETEXT(b, N'two');
GO
CREATE PROCEDURE dbo.ZReads AS SELECT id FROM dbo.AView;
GO
