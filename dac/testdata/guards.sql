-- Pairs of schemas as in alter.sql, from the first to the second only, for TestLiveGuards: what the rows can lose, and the values of GenerateSmartDefaults.
-- Every table that a case is about has rows. "-- @ours" says what the query of "-- @check" gives then, where Microsoft's Publish fails or gives another value.
-- @case memory, made anew
-- @anew
-- @check SELECT CONCAT(id, ' ', a, ' ', b, ' ', CONVERT(varchar, c, 23)) FROM $.t ORDER BY 1
-- @ours 1 0  1900-01-01;2 7 8 1900-01-01
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED, a int NULL, b varchar(10) NULL) WITH (MEMORY_OPTIMIZED = ON);
GO
INSERT $.t VALUES (1, NULL, NULL), (2, 7, '8');
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED, c date NOT NULL, b varchar(20) NOT NULL, a int NOT NULL) WITH (MEMORY_OPTIMIZED = ON);
-- @case each type, to no NULL
CREATE TYPE $.al FROM varchar(20) NULL;
GO
CREATE TABLE $.t (id int NOT NULL, c0 bigint NULL, c1 int NULL, c2 smallint NULL, c3 tinyint NULL, c4 bit NULL, c5 decimal(9,2) NULL, c6 numeric(5,0) NULL, c7 money NULL, c8 smallmoney NULL, c9 float NULL, c10 real NULL, c11 date NULL, c12 datetime NULL, c13 smalldatetime NULL, c14 datetime2(3) NULL, c15 datetimeoffset(7) NULL, c16 time(7) NULL, c17 char(5) NULL, c18 varchar(5) NULL, c19 varchar(max) NULL, c20 text NULL, c21 nchar(5) NULL, c22 nvarchar(5) NULL, c23 nvarchar(max) NULL, c24 ntext NULL, c25 varbinary(5) NULL, c26 varbinary(max) NULL, c27 image NULL, c28 uniqueidentifier NULL, c29 xml NULL, c30 sysname NULL, c31 $.al NULL);
INSERT $.t VALUES (1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, '20240102', '20240102', '20240102', '20240102', '20240102', '10:11', '1', '1', '1', '1', '1', '1', '1', '1', 0x01, 0x01, 0x01, '6F9619FF-8B86-D011-B42D-00C04FC964FF', N'<a/>', '1', '1'), (2, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL);
-- @to
CREATE TYPE $.al FROM varchar(20) NULL;
GO
CREATE TABLE $.t (id int NOT NULL, c0 bigint NOT NULL, c1 int NOT NULL, c2 smallint NOT NULL, c3 tinyint NOT NULL, c4 bit NOT NULL, c5 decimal(9,2) NOT NULL, c6 numeric(5,0) NOT NULL, c7 money NOT NULL, c8 smallmoney NOT NULL, c9 float NOT NULL, c10 real NOT NULL, c11 date NOT NULL, c12 datetime NOT NULL, c13 smalldatetime NOT NULL, c14 datetime2(3) NOT NULL, c15 datetimeoffset(7) NOT NULL, c16 time(7) NOT NULL, c17 char(5) NOT NULL, c18 varchar(5) NOT NULL, c19 varchar(max) NOT NULL, c20 text NOT NULL, c21 nchar(5) NOT NULL, c22 nvarchar(5) NOT NULL, c23 nvarchar(max) NOT NULL, c24 ntext NOT NULL, c25 varbinary(5) NOT NULL, c26 varbinary(max) NOT NULL, c27 image NOT NULL, c28 uniqueidentifier NOT NULL, c29 xml NOT NULL, c30 sysname NOT NULL, c31 $.al NOT NULL);
-- @case each type, to no NULL, made anew
-- @anew
CREATE TYPE $.al FROM varchar(20) NULL;
GO
CREATE TABLE $.t (id int NOT NULL, c0 bigint NULL, c1 int NULL, c2 smallint NULL, c3 tinyint NULL, c4 bit NULL, c5 decimal(9,2) NULL, c6 numeric(5,0) NULL, c7 money NULL, c8 smallmoney NULL, c9 float NULL, c10 real NULL, c11 date NULL, c12 datetime NULL, c13 smalldatetime NULL, c14 datetime2(3) NULL, c15 datetimeoffset(7) NULL, c16 time(7) NULL, c17 char(5) NULL, c18 varchar(5) NULL, c19 varchar(max) NULL, c20 text NULL, c21 nchar(5) NULL, c22 nvarchar(5) NULL, c23 nvarchar(max) NULL, c24 ntext NULL, c25 varbinary(5) NULL, c26 varbinary(max) NULL, c27 image NULL, c28 uniqueidentifier NULL, c29 xml NULL, c30 sysname NULL, c31 $.al NULL);
INSERT $.t VALUES (1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, '20240102', '20240102', '20240102', '20240102', '20240102', '10:11', '1', '1', '1', '1', '1', '1', '1', '1', 0x01, 0x01, 0x01, '6F9619FF-8B86-D011-B42D-00C04FC964FF', N'<a/>', '1', '1'), (2, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL);
-- @to
CREATE TYPE $.al FROM varchar(20) NULL;
GO
CREATE TABLE $.t (c0 bigint NOT NULL, c1 int NOT NULL, c2 smallint NOT NULL, c3 tinyint NOT NULL, c4 bit NOT NULL, c5 decimal(9,2) NOT NULL, c6 numeric(5,0) NOT NULL, c7 money NOT NULL, c8 smallmoney NOT NULL, c9 float NOT NULL, c10 real NOT NULL, c11 date NOT NULL, c12 datetime NOT NULL, c13 smalldatetime NOT NULL, c14 datetime2(3) NOT NULL, c15 datetimeoffset(7) NOT NULL, c16 time(7) NOT NULL, c17 char(5) NOT NULL, c18 varchar(5) NOT NULL, c19 varchar(max) NOT NULL, c20 text NOT NULL, c21 nchar(5) NOT NULL, c22 nvarchar(5) NOT NULL, c23 nvarchar(max) NOT NULL, c24 ntext NOT NULL, c25 varbinary(5) NOT NULL, c26 varbinary(max) NOT NULL, c27 image NOT NULL, c28 uniqueidentifier NOT NULL, c29 xml NOT NULL, c30 sysname NOT NULL, c31 $.al NOT NULL, id int NOT NULL);
-- @case each type, added
CREATE TYPE $.al FROM varchar(20) NULL;
GO
CREATE TABLE $.t (id int NOT NULL);
INSERT $.t VALUES (1), (2);
-- @to
CREATE TYPE $.al FROM varchar(20) NULL;
GO
CREATE TABLE $.t (id int NOT NULL, c0 bigint NOT NULL, c1 int NOT NULL, c2 smallint NOT NULL, c3 tinyint NOT NULL, c4 bit NOT NULL, c5 decimal(9,2) NOT NULL, c6 numeric(5,0) NOT NULL, c7 money NOT NULL, c8 smallmoney NOT NULL, c9 float NOT NULL, c10 real NOT NULL, c11 date NOT NULL, c12 datetime NOT NULL, c13 smalldatetime NOT NULL, c14 datetime2(3) NOT NULL, c15 datetimeoffset(7) NOT NULL, c16 time(7) NOT NULL, c17 char(5) NOT NULL, c18 varchar(5) NOT NULL, c19 varchar(max) NOT NULL, c20 text NOT NULL, c21 nchar(5) NOT NULL, c22 nvarchar(5) NOT NULL, c23 nvarchar(max) NOT NULL, c24 ntext NOT NULL, c25 varbinary(5) NOT NULL, c26 varbinary(max) NOT NULL, c27 image NOT NULL, c28 uniqueidentifier NOT NULL, c29 xml NOT NULL, c30 sysname NOT NULL, c31 $.al NOT NULL);
-- @case each type, added, made anew
-- @anew
CREATE TYPE $.al FROM varchar(20) NULL;
GO
CREATE TABLE $.t (id int NOT NULL);
INSERT $.t VALUES (1), (2);
-- @to
CREATE TYPE $.al FROM varchar(20) NULL;
GO
CREATE TABLE $.t (c0 bigint NOT NULL, c1 int NOT NULL, c2 smallint NOT NULL, c3 tinyint NOT NULL, c4 bit NOT NULL, c5 decimal(9,2) NOT NULL, c6 numeric(5,0) NOT NULL, c7 money NOT NULL, c8 smallmoney NOT NULL, c9 float NOT NULL, c10 real NOT NULL, c11 date NOT NULL, c12 datetime NOT NULL, c13 smalldatetime NOT NULL, c14 datetime2(3) NOT NULL, c15 datetimeoffset(7) NOT NULL, c16 time(7) NOT NULL, c17 char(5) NOT NULL, c18 varchar(5) NOT NULL, c19 varchar(max) NOT NULL, c20 text NOT NULL, c21 nchar(5) NOT NULL, c22 nvarchar(5) NOT NULL, c23 nvarchar(max) NOT NULL, c24 ntext NOT NULL, c25 varbinary(5) NOT NULL, c26 varbinary(max) NOT NULL, c27 image NOT NULL, c28 uniqueidentifier NOT NULL, c29 xml NOT NULL, c30 sysname NOT NULL, c31 $.al NOT NULL, id int NOT NULL);
-- @case binary, which Microsoft's fills with more bytes than a short one has
CREATE TABLE $.t (id int NOT NULL, a binary(40) NULL);
INSERT $.t VALUES (1, NULL), (2, 0x01);
-- @to
CREATE TABLE $.t (id int NOT NULL, a binary(40) NOT NULL, b binary(40) NOT NULL);
-- @case another type too
CREATE TABLE $.t (id int NOT NULL, a varchar(20) NULL, b int NULL, c varchar(20) COLLATE Cyrillic_General_CI_AS NULL);
INSERT $.t VALUES (1, NULL, NULL, NULL), (2, '5', 5, N'ж');
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NOT NULL, b bigint NOT NULL, c varchar(30) COLLATE Cyrillic_General_CI_AS NOT NULL);
-- @case another type too, made anew
-- @anew
CREATE TABLE $.t (id int NOT NULL, a varchar(20) NULL, b int NULL, c varchar(20) COLLATE Cyrillic_General_CI_AS NULL);
INSERT $.t VALUES (1, NULL, NULL, NULL), (2, '5', 5, N'ж');
-- @to
CREATE TABLE $.t (a int NOT NULL, b bigint NOT NULL, c varchar(30) COLLATE Cyrillic_General_CI_AS NOT NULL, id int NOT NULL);
-- @case a number becomes a text, where Microsoft's puts an empty text into the number first, which makes it 0
-- @check SELECT CONCAT(id, ' ', a) FROM $.t ORDER BY 1
-- @ours 1 ;2 5
CREATE TABLE $.t (id int NOT NULL, a int NULL);
INSERT $.t VALUES (1, NULL), (2, 5);
-- @to
CREATE TABLE $.t (id int NOT NULL, a varchar(20) NOT NULL);
-- @case a default, an index and a check are on it
CREATE TABLE $.t (id int NOT NULL, a int NULL CONSTRAINT df DEFAULT 5 CONSTRAINT ck CHECK (a >= 0)); CREATE INDEX ix ON $.t (a);
INSERT $.t VALUES (1, NULL), (2, 7);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NOT NULL CONSTRAINT df DEFAULT 5 CONSTRAINT ck CHECK (a >= 0)); CREATE INDEX ix ON $.t (a);
-- @case versions
CREATE TABLE $.h (id int NOT NULL, a int NULL, s datetime2 NOT NULL, e datetime2 NOT NULL);
INSERT $.h VALUES (1, NULL, '2020-01-01', '2020-01-02');
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a int NULL, s datetime2 GENERATED ALWAYS AS ROW START NOT NULL, e datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (s, e)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
INSERT $.t (id, a) VALUES (1, NULL), (2, 7);
-- @to
CREATE TABLE $.h (id int NOT NULL, a int NOT NULL, s datetime2 NOT NULL, e datetime2 NOT NULL, b int NOT NULL);
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a int NOT NULL, s datetime2 GENERATED ALWAYS AS ROW START NOT NULL, e datetime2 GENERATED ALWAYS AS ROW END NOT NULL, b int NOT NULL, PERIOD FOR SYSTEM_TIME (s, e)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
-- @case computed becomes stored and takes no NULL
-- @anew
CREATE TABLE $.t (id int NULL, a AS id + 1);
INSERT $.t VALUES (1), (2);
-- @to
CREATE TABLE $.t (id int NULL, a int NOT NULL);
-- @case computed with a NULL becomes stored and takes none
-- @anew
-- @check SELECT CONCAT(id, ' ', a) FROM $.t ORDER BY 1
-- @ours  0;1 2
CREATE TABLE $.t (id int NULL, a AS id + 1);
INSERT $.t VALUES (1), (NULL);
-- @to
CREATE TABLE $.t (id int NULL, a int NOT NULL);
-- @case columns and a table dropped
CREATE TABLE $.t (id int NOT NULL, a int NULL, r rowversion, c AS id + 1);
CREATE TABLE $.gone (id int NOT NULL);
INSERT $.t (id, a) VALUES (1, 1); INSERT $.gone VALUES (1);
-- @to
CREATE TABLE $.t (id int NOT NULL);
-- @case stored becomes computed
CREATE TABLE $.t (id int NOT NULL, a int NULL);
INSERT $.t VALUES (1, 1);
-- @to
CREATE TABLE $.t (id int NOT NULL, a AS id + 1);
-- @case nothing to lose
CREATE TABLE $.t (id int NOT NULL, a int NULL, b varchar(10) NULL, c decimal(9, 2) NULL, d int NOT NULL);
INSERT $.t VALUES (1, 1, 'x', 1.5, 1);
-- @to
CREATE TABLE $.t (id int NOT NULL, a bigint NULL, b nvarchar(20) NULL, c decimal(12, 3) NULL, d int NULL, e int NULL, f int NOT NULL CONSTRAINT df DEFAULT 3, g rowversion);
-- @case rows that a policy hides
CREATE TABLE $.t (id int NOT NULL, a int NULL);
INSERT $.t VALUES (1, 1);
GO
CREATE FUNCTION $.f (@id int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS ok WHERE @id < 0;
GO
CREATE SECURITY POLICY $.p ADD FILTER PREDICATE $.f(id) ON $.t WITH (STATE = ON);
-- @to
CREATE TABLE $.t (id int NOT NULL);
GO
CREATE FUNCTION $.f (@id int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS ok WHERE @id < 0;
GO
CREATE SECURITY POLICY $.p ADD FILTER PREDICATE $.f(id) ON $.t WITH (STATE = ON);
-- @case memory
-- @check SELECT CONCAT(id, ' ', a, ' ', b, ' ', CONVERT(varchar, c, 23)) FROM $.t ORDER BY 1
-- @ours 1 0  1900-01-01;2 7 8 1900-01-01
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED, a int NULL, b varchar(10) NULL) WITH (MEMORY_OPTIMIZED = ON);
GO
INSERT $.t VALUES (1, NULL, NULL), (2, 7, '8');
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED, a int NOT NULL, b varchar(20) NOT NULL, c date NOT NULL) WITH (MEMORY_OPTIMIZED = ON);
-- @case memory, rows that a policy hides
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED, a int NULL) WITH (MEMORY_OPTIMIZED = ON);
GO
INSERT $.t VALUES (1, 1);
GO
CREATE FUNCTION $.f (@id int) RETURNS TABLE WITH SCHEMABINDING, NATIVE_COMPILATION AS RETURN SELECT 1 AS ok WHERE @id < 0;
GO
CREATE SECURITY POLICY $.p ADD FILTER PREDICATE $.f(id) ON $.t WITH (STATE = ON);
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED) WITH (MEMORY_OPTIMIZED = ON);
GO
CREATE FUNCTION $.f (@id int) RETURNS TABLE WITH SCHEMABINDING, NATIVE_COMPILATION AS RETURN SELECT 1 AS ok WHERE @id < 0;
GO
CREATE SECURITY POLICY $.p ADD FILTER PREDICATE $.f(id) ON $.t WITH (STATE = ON);
