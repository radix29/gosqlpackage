-- Pairs of schemas as in alter.sql, with the rename log that leads from the first to the second in "-- @log type|old name|new name", or
-- "-- @log move|type|old name|new schema". "-- @renames" is how many of it are done; without it, all. "-- @check" is asked afterwards, with the
-- names of the second, and has to give as many rows as "-- @rows" says.
-- @case column with all that names it
-- @log SqlSimpleColumn|[$].[t].[a]|a2
-- @check SELECT a2 FROM $.t WHERE a2 > 0
-- @rows 2
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a int NULL CONSTRAINT df DEFAULT 1 CONSTRAINT ck CHECK (a < 100), d int NULL, c AS a * 2 PERSISTED, CHECK (a > d)); CREATE INDEX ixf ON $.t (d) WHERE a IS NOT NULL; CREATE INDEX ixa ON $.t (a); CREATE INDEX ixc ON $.t (c);
GO
CREATE STATISTICS st ON $.t (a, d);
GO
INSERT $.t (id, a) VALUES (1, 1), (2, 2);
GO
CREATE VIEW $.vb WITH SCHEMABINDING AS SELECT id, a FROM $.t;
GO
CREATE UNIQUE CLUSTERED INDEX ixv ON $.vb (id);
GO
CREATE VIEW $.vplain AS SELECT a FROM $.t;
GO
CREATE TRIGGER $.tr ON $.t AFTER INSERT AS RETURN;
GO
GRANT SELECT (a) ON $.t TO public; GRANT SELECT ON $.vb TO public;
GO
EXEC sys.sp_addextendedproperty N'p', N'v', N'SCHEMA', N'$', N'TABLE', N't', N'COLUMN', N'a';
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a2 int NULL CONSTRAINT df DEFAULT 1 CONSTRAINT ck CHECK (a2 < 100), d int NULL, c AS a2 * 2 PERSISTED, CHECK (a2 > d)); CREATE INDEX ixf ON $.t (d) WHERE a2 IS NOT NULL; CREATE INDEX ixa ON $.t (a2); CREATE INDEX ixc ON $.t (c);
GO
CREATE STATISTICS st ON $.t (a2, d);
GO
CREATE VIEW $.vb WITH SCHEMABINDING AS SELECT id, a2 FROM $.t;
GO
CREATE UNIQUE CLUSTERED INDEX ixv ON $.vb (id);
GO
CREATE VIEW $.vplain AS SELECT a2 FROM $.t;
GO
CREATE TRIGGER $.tr ON $.t AFTER INSERT AS RETURN;
GO
GRANT SELECT (a2) ON $.t TO public; GRANT SELECT ON $.vb TO public;
GO
EXEC sys.sp_addextendedproperty N'p', N'v', N'SCHEMA', N'$', N'TABLE', N't', N'COLUMN', N'a2';
-- @case column that also has another type
-- @log SqlSimpleColumn|[$].[t].[a]|b
-- @check SELECT b FROM $.t WHERE b = 7
-- @rows 1
CREATE TABLE $.t (id int NOT NULL, a int NULL); INSERT $.t VALUES (1, 7);
-- @to
CREATE TABLE $.t (id int NOT NULL, b bigint NOT NULL);
-- @case table and its parts
-- @log SqlTable|[$].[t]|t2
-- @log SqlPrimaryKeyConstraint|[$].[pk]|pk2
-- @log SqlIndex|[$].[t2].[ix]|ix2
-- @log SqlStatistic|[$].[t2].[st]|st2
-- @log SqlSimpleColumn|[$].[t2].[a]|a2
-- @log SqlForeignKeyConstraint|[$].[fk]|fk2
-- @log SqlDefaultConstraint|[$].[df]|df2
-- @check SELECT a2 FROM $.t2
-- @rows 1
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a int NULL CONSTRAINT df DEFAULT 1, c AS a + 1, CHECK (a > 0)); CREATE INDEX ix ON $.t (a); CREATE STATISTICS st ON $.t (a, id);
CREATE TABLE $.o (id int CONSTRAINT fk REFERENCES $.t (id)); INSERT $.t (id) VALUES (1); INSERT $.o VALUES (1);
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT id FROM $.t;
GO
EXEC sys.sp_addextendedproperty N'p', N'v', N'SCHEMA', N'$', N'TABLE', N't', N'INDEX', N'ix';
-- @to
CREATE TABLE $.t2 (id int NOT NULL CONSTRAINT pk2 PRIMARY KEY, a2 int NULL CONSTRAINT df2 DEFAULT 1, c AS a2 + 1, CHECK (a2 > 0)); CREATE INDEX ix2 ON $.t2 (a2); CREATE STATISTICS st2 ON $.t2 (a2, id);
CREATE TABLE $.o (id int CONSTRAINT fk2 REFERENCES $.t2 (id));
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT id FROM $.t2;
GO
EXEC sys.sp_addextendedproperty N'p', N'v', N'SCHEMA', N'$', N'TABLE', N't2', N'INDEX', N'ix2';
-- @case table to another schema, with its permissions
-- @log move|SqlTable|[$].[t]|new_@
-- @log move|SqlSequence|[$].[sq]|new_@
-- @check SELECT id FROM new_@.t
-- @rows 1
CREATE SCHEMA new_@;
GO
CREATE SEQUENCE $.sq AS int;
GO
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY CONSTRAINT df DEFAULT NEXT VALUE FOR $.sq, a int NULL CONSTRAINT ck CHECK (a > 0)); CREATE TABLE $.o (id int CONSTRAINT fk REFERENCES $.t (id));
INSERT $.t (a) VALUES (1);
GO
CREATE TRIGGER $.tr ON $.t AFTER INSERT AS RETURN;
GO
DISABLE TRIGGER $.tr ON $.t;
GRANT SELECT ON $.t TO public; GRANT UPDATE (a) ON $.t TO public;
-- @to
CREATE SCHEMA new_@;
GO
CREATE SEQUENCE new_@.sq AS int;
GO
CREATE TABLE new_@.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY CONSTRAINT df DEFAULT NEXT VALUE FOR new_@.sq, a int NULL CONSTRAINT ck CHECK (a > 0)); CREATE TABLE $.o (id int CONSTRAINT fk REFERENCES new_@.t (id));
GO
CREATE TRIGGER new_@.tr ON new_@.t AFTER INSERT AS RETURN;
GO
DISABLE TRIGGER new_@.tr ON new_@.t;
GRANT SELECT ON new_@.t TO public; GRANT UPDATE (a) ON new_@.t TO public;
-- @case type, and function of a check
-- @log SqlUserDefinedDataType|[$].[ty]|ty2
-- @log SqlScalarFunction|[$].[f]|f2
-- @check SELECT a FROM $.t
-- @rows 1
CREATE TYPE $.ty FROM int NOT NULL;
GO
CREATE FUNCTION $.f (@a int) RETURNS int AS BEGIN RETURN @a END
GO
CREATE TABLE $.t (a $.ty, CONSTRAINT ck CHECK ($.f(a) > 0)); INSERT $.t VALUES (1);
-- @to
CREATE TYPE $.ty2 FROM int NOT NULL;
GO
CREATE FUNCTION $.f2 (@a int) RETURNS int AS BEGIN RETURN @a END
GO
CREATE TABLE $.t (a $.ty2, CONSTRAINT ck CHECK ($.f2(a) > 0));
-- @case one after the other, and some that are not done
-- @log SqlSimpleColumn|[$].[t].[a]|b
-- @log SqlSimpleColumn|[$].[t].[b]|c
-- @log SqlSimpleColumn|[$].[t].[nope]|no
-- @log SqlSimpleColumn|[$].[t].[d]|id
-- @log SqlSimpleColumn|[$].[t].[d]|lost
-- @renames 2
-- @check SELECT c FROM $.t WHERE c = 5
-- @rows 1
CREATE TABLE $.t (id int NOT NULL, a int NULL, d int NULL); INSERT $.t VALUES (1, 5, 6);
-- @to
CREATE TABLE $.t (id int NOT NULL, c int NULL, d int NULL);
-- @case column of a versioned table
-- @log SqlSimpleColumn|[$].[t].[a]|b
-- @check SELECT b FROM $.t FOR SYSTEM_TIME ALL
-- @rows 2
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a int NULL, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
GO
INSERT $.t (id, a) VALUES (1, 1);
GO
WAITFOR DELAY '00:00:00.100';
GO
UPDATE $.t SET a = 2;
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, b int NULL, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
-- @case column that is renamed, and a new one of the old name
-- @log SqlSimpleColumn|[$].[t].[a]|b
-- @check SELECT b FROM $.t WHERE b = 3 AND a IS NULL
-- @rows 1
CREATE TABLE $.t (id int NOT NULL, a int NULL); INSERT $.t VALUES (1, 3);
-- @to
CREATE TABLE $.t (id int NOT NULL, b int NULL, a varchar(10) NULL);
