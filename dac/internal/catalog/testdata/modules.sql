-- What the corpus and dac/ddl/testdata do not have of modules and of what depends on what.
CREATE SCHEMA o;
GO
CREATE TYPE dbo.Alias FROM int;
CREATE SEQUENCE dbo.Seq AS int START WITH 1;
CREATE XML SCHEMA COLLECTION dbo.Xs AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema"><xsd:element name="n" type="xsd:string"/></xsd:schema>';
CREATE TABLE dbo.T (Id int NOT NULL PRIMARY KEY, Name varchar(20) NULL, x xml NULL, unused int NULL, h hierarchyid NULL);
CREATE TABLE dbo.U (Id int NOT NULL, T_Id int NULL, [order] int NULL, INDEX ix (T_Id));
CREATE TABLE o.V (Id int NOT NULL, z int NULL);
CREATE SYNONYM dbo.Syn FOR dbo.U;
CREATE PARTITION FUNCTION pf (int) AS RANGE LEFT FOR VALUES (1);
GO
CREATE TYPE dbo.Tt AS TABLE (id int NOT NULL CHECK (id > 0), [Name] varchar(5) NULL, c AS (id + 1), k int DEFAULT (1), CHECK (k > id));
GO
CREATE FUNCTION dbo.F (@a int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN @a END
GO
CREATE FUNCTION dbo.Tvf (@a int) RETURNS TABLE AS RETURN SELECT Id, Name FROM dbo.T WHERE Id = @a;
GO
CREATE FUNCTION dbo.Mtvf (@a int) RETURNS @r TABLE (k int, n int) AS BEGIN INSERT @r SELECT Id, T_Id FROM dbo.U; UPDATE @r SET n = 2 WHERE k = 1; RETURN END
GO
CREATE TABLE dbo.C (a int NOT NULL, b int NOT NULL DEFAULT (dbo.F(1)), c AS (a + b), d AS (dbo.F(a)), e AS (CONVERT(varchar(10), a)), x xml, s int DEFAULT (NEXT VALUE FOR dbo.Seq),
	early AS (later), later int, CHECK (dbo.F(b) > a AND a > b), CHECK (a > CONVERT(int, '1')));
CREATE INDEX ixf ON dbo.C (a) WHERE b > 1 AND a > 2 AND b < 9;
CREATE STATISTICS stf ON dbo.C (a) WHERE b > 5;
GO
-- The table that a function returns.
CREATE FUNCTION dbo.R1 () RETURNS @r TABLE (a int UNIQUE CLUSTERED, b int, c datetime DEFAULT getdate(), UNIQUE NONCLUSTERED (b, a), CHECK (b > 1), h varbinary(max) default 0x, check(1=1),
	i int check (i between 1 and 2 or not i in (3)), j int default -1, k int default null unique nonclustered check( /* p */ k<>2 /* q */ )) AS BEGIN RETURN END
GO
CREATE FUNCTION dbo.R2 () RETURNS @r TABLE (a int UNIQUE WITH (FILLFACTOR=50, IGNORE_DUP_KEY=ON), b int PRIMARY KEY WITH (IGNORE_DUP_KEY=ON), c float DEFAULT 1.5e3, INDEX q UNIQUE (a, b), e int default (( 2 )) ,
	s varchar(9) DEFAULT 'x' COLLATE Latin1_General_BIN NOT NULL, m int DEFAULT 1 + 1 NOT NULL, g int DEFAULT CASE WHEN 1 = 2 THEN 3 END, UNIQUE(b,c)) AS BEGIN RETURN END
GO
CREATE FUNCTION dbo.R3 () RETURNS @r TABLE (a int NOT NULL, b AS (a*2) PERSISTED, c AS a*3 PERSISTED NOT NULL) WITH SCHEMABINDING AS BEGIN RETURN END
GO
CREATE VIEW dbo.VStar AS SELECT * FROM dbo.T;
GO
CREATE VIEW dbo.VAliasStar AS SELECT t.*, u.[order] AS o FROM dbo.T t JOIN U u ON u.T_Id = t.Id;
GO
CREATE VIEW dbo.VOver AS SELECT id AS NAME, upper(name) AS q, COUNT(*) OVER (PARTITION BY unused) c FROM dbo.VStar;
GO
CREATE VIEW dbo.VAmb AS SELECT t.Id AS T_Id FROM dbo.T t, dbo.U AS u;
GO
CREATE VIEW dbo.VSyn AS SELECT s.Id, T_Id FROM dbo.Syn s;
GO
CREATE VIEW dbo.VUnion AS SELECT Id FROM dbo.T UNION ALL SELECT Id FROM dbo.U UNION SELECT dbo.F(z) FROM o.V;
GO
CREATE VIEW dbo.VCte AS WITH T AS (SELECT Id AS unused FROM dbo.U) SELECT unused FROM T;
GO
CREATE VIEW dbo.VMethod AS SELECT x.value('(/n)[1]', 'int') AS v, h.ToString() AS s, geography::Point(1,2,4326) AS g FROM dbo.T CROSS APPLY dbo.Tvf(Id) tv;
GO
CREATE VIEW dbo.VSub AS SELECT (SELECT MAX(z) FROM o.V WHERE V.Id = T.Id) AS m, CASE WHEN EXISTS (SELECT 1 FROM dbo.U WHERE T_Id = T.Id) THEN 1 END AS e, CAST(Name AS nvarchar(20)) AS c, CONVERT(date, Name) AS d FROM dbo.T;
GO
CREATE VIEW dbo.VBound WITH SCHEMABINDING AS SELECT Id, dbo.F(Id) AS f, Name AS n2 FROM dbo.T WHERE Name IS NULL;
GO
CREATE VIEW dbo.VBoundOver WITH SCHEMABINDING AS SELECT Id, n2 FROM dbo.VBound;
GO
CREATE PROCEDURE dbo.PParam @A int, @t dbo.Tt READONLY, @x xml(dbo.Xs) = NULL, @al dbo.Alias = 1 AS SELECT @a, name FROM @T;
GO
CREATE PROCEDURE dbo.PDeclares AS DECLARE @x xml(dbo.Xs), @d dbo.Alias, @u dbo.Tt; SELECT id FROM @u;
GO
CREATE PROCEDURE dbo.PDml AS
INSERT INTO dbo.T (Id, Name) VALUES (NEXT VALUE FOR dbo.Seq, 'Name');
UPDATE t SET Name = u.[order] FROM dbo.T t JOIN dbo.U u ON u.Id = t.Id;
DELETE FROM o.V WHERE z IS NULL;
MERGE dbo.U AS tgt USING dbo.T AS src ON tgt.Id = src.Id WHEN MATCHED THEN UPDATE SET T_Id = src.Id WHEN NOT MATCHED THEN INSERT (Id) VALUES (src.Id) OUTPUT inserted.Id, deleted.T_Id;
TRUNCATE TABLE dbo.U;
GO
CREATE PROCEDURE dbo.PMissing AS SELECT missing_col, Id FROM dbo.Nowhere; EXEC dbo.NoProc; EXEC NoSchema 1; SELECT * FROM otherdb.dbo.Far; SELECT dbo.NoFunc(1); INSERT INTO NoTab (q) VALUES (1);
SELECT NEXT VALUE FOR dbo.NoSeq; SELECT 1 FROM dbo.T JOIN dbo.NoTvf(1) ON 1 = 1; DECLARE @i int; EXEC @i = db..NoProc;
GO
CREATE PROCEDURE dbo.PNoSchema AS SELECT Id FROM T; EXEC PDml; EXEC sp_who; EXEC sys.sp_executesql N'SELECT Name FROM dbo.T'; EXEC msdb.dbo.sp_help_job;
GO
CREATE PROCEDURE dbo.PExec @p int = 1 AS DECLARE @i int, @n sysname = N'x'; EXEC @i = dbo.PParam @p; EXEC @n; EXEC (N'SELECT 1'); SELECT dbo.F(@p); EXEC dbo.PExec;
GO
CREATE PROCEDURE dbo.PTemp AS CREATE TABLE #t (Id int, k int PRIMARY KEY); INSERT #t (Id) SELECT Id FROM dbo.T; SELECT k FROM #t; DECLARE @v TABLE (w int); INSERT @v (w) SELECT Id FROM #t; SELECT w FROM @v; DROP TABLE #t;
GO
CREATE PROCEDURE dbo.PAliases AS SELECT T.Id, a.z, dbo.T.Name FROM dbo.T, o.V a WHERE a.Id = 1; UPDATE dbo.T SET Id = a.Id FROM o.V AS a; SELECT [name] = z FROM o.V;
GO
CREATE PROCEDURE dbo.PPartition AS SELECT $PARTITION.pf(Id) FROM dbo.T;
GO
CREATE TRIGGER dbo.Tr ON dbo.T AFTER INSERT, UPDATE AS IF UPDATE(Name) INSERT o.V (Id) SELECT i.Id FROM inserted i JOIN deleted d ON d.unused = i.unused; UPDATE dbo.T SET Name = 'a' FROM dbo.T JOIN inserted ON inserted.Id = T.Id;
GO
CREATE TRIGGER dbo.TrV ON dbo.VOver INSTEAD OF UPDATE AS SELECT q FROM inserted;
GO
CREATE TRIGGER TrNo ON o.V FOR INSERT AS SELECT i.z FROM inserted i;
GO
-- Another schema than dbo: a name without one is looked for there first.
CREATE PROCEDURE o.PMissing AS SELECT q FROM NoTab; EXEC NoProc; SELECT z FROM V; EXEC PDml; EXEC PMissing;
GO
-- Text around the statement, and names that are not written as the objects are.


	/* é😀 */ CREATE PROCEDURE dbo.PSpace AS SELECT 1 AS one
GO
CREATE PROCEDURE dbo.PAlter AS SELECT 1 AS one
GO
ALTER PROCEDURE dbo.palter AS SELECT 2 AS two
GO
CREATE TRIGGER dbo.TrCase ON DBO.t FOR DELETE AS RETURN
GO
/* lead */ create   default dbo.De as 5 -- c
GO
CREATE DEFAULT Df2 AS getdate() ;
GO
CREATE RULE dbo.RuF AS @range>= $1000 /* x */ AND @range < 2 /* y */ ;
GO
EXEC sys.sp_rename N'dbo.De', N'De2';
EXEC sys.sp_bindefault N'dbo.De2', N'dbo.Alias';
EXEC sys.sp_bindrule N'dbo.RuF', N'dbo.C.later';
GO
-- Of Management Studio.
CREATE PROCEDURE dbo.sp_helpdiagrams AS SELECT 1 AS a
GO
EXEC sys.sp_addextendedproperty N'microsoft_database_tools_support', 1, N'SCHEMA', N'dbo', N'PROCEDURE', N'sp_helpdiagrams';
GO
CREATE PROCEDURE dbo.PNum AS SELECT 1 AS a;
GO
CREATE PROCEDURE dbo.PNum;2 @z int = 3 AS SELECT @z AS z;
GO
SET QUOTED_IDENTIFIER OFF;
GO
CREATE PROCEDURE dbo.PQuoted AS SELECT "unused" AS a, Id FROM dbo.T;
GO
SET QUOTED_IDENTIFIER ON;
GO
-- Objects of the server with a database, which sys.sql_expression_dependencies does not have.
CREATE PROCEDURE dbo.PServer AS EXEC master..xp_cmdshell 'x'; EXEC msdb.sys.sp_executesql N'x'; SELECT d.name FROM dbo.T AS z, master.sys.databases d; SELECT master.dbo.fn_varbintohexstr(0x01) AS h;
SELECT 1 FROM master.INFORMATION_SCHEMA.TABLES; SELECT 1 FROM master..sysdatabases; SELECT 1 FROM tempdb.sys.objects; SELECT 1 FROM tempdb..sysobjects; INSERT tempdb..#x SELECT 1; SELECT 1 FROM master.sys.dm_exec_sql_text(0x);
SELECT y.Name, n.c.value('.', 'int') AS v FROM dbo.T AS y CROSS APPLY y.x.nodes('/a') n (c);
GO
CREATE VIEW dbo.VServer AS SELECT d.name FROM master..sysdatabases d JOIN msdb..sysjobs j ON j.name = d.name;
GO
