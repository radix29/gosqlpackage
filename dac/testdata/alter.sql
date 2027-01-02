-- Pairs of schemas with one change each: a batch after "-- @case name" makes the first, one after "-- @to" the second. $. is the schema
-- of the case, [$] its name alone. "-- @anew" says that a table has to be made anew to get there, "-- @anew back" on the way back, "-- @anew both" both.
-- "-- @refused" says that it cannot be done either way, "-- @check" has a query whose rows stay the same, and "-- @fulltext" needs that on the server.
-- There are filegroups one and two. Other tests than that of the alterations can use them too.
-- @case column widened, and its index
CREATE TABLE $.t (id int NOT NULL, a varchar(10) NULL); CREATE INDEX ix ON $.t (a);
INSERT $.t VALUES (1, 'x'), (2, NULL);
-- @to
CREATE TABLE $.t (id int NOT NULL, a varchar(20) NULL); CREATE INDEX ix ON $.t (a);
-- @case column narrowed
CREATE TABLE $.t (id int NOT NULL, a varchar(20) NULL);
INSERT $.t VALUES (1, 'x');
-- @to
CREATE TABLE $.t (id int NOT NULL, a varchar(10) NULL);
-- @case column type, with key, check, default, index, statistic
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a int NOT NULL CONSTRAINT df DEFAULT 1 CONSTRAINT ck CHECK (a > 0)); CREATE INDEX ix ON $.t (a); CREATE STATISTICS st ON $.t (a, id);
INSERT $.t VALUES (1, 1), (2, 2);
-- @to
CREATE TABLE $.t (id bigint NOT NULL CONSTRAINT pk PRIMARY KEY, a bigint NOT NULL CONSTRAINT df DEFAULT 1 CONSTRAINT ck CHECK (a > 0)); CREATE INDEX ix ON $.t (a); CREATE STATISTICS st ON $.t (a, id);
-- @case column not null, with a default
CREATE TABLE $.t (id int NOT NULL, a int NULL CONSTRAINT df DEFAULT 1); CREATE INDEX ix ON $.t (a);
INSERT $.t VALUES (1, 1);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NOT NULL CONSTRAINT df DEFAULT 1); CREATE INDEX ix ON $.t (a);
-- @case column null
CREATE TABLE $.t (id int NOT NULL, a int NOT NULL); CREATE INDEX ix ON $.t (a);
INSERT $.t VALUES (1, 1);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE INDEX ix ON $.t (a);
-- @case column collation
CREATE TABLE $.t (id int NOT NULL, a varchar(10) NULL);
INSERT $.t VALUES (1, 'x');
-- @to
CREATE TABLE $.t (id int NOT NULL, a varchar(10) COLLATE Latin1_General_BIN2 NULL);
-- @case column added at the end
CREATE TABLE $.t (id int NOT NULL);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL, b int NOT NULL CONSTRAINT df DEFAULT 1, c int NULL DEFAULT 2, d AS id + 1, e int NOT NULL CHECK (e > 0), f int NOT NULL CONSTRAINT uq UNIQUE);
-- @case column added in the middle
-- @anew
CREATE TABLE $.t (id int NOT NULL, z int NULL);
INSERT $.t VALUES (1, 2), (3, NULL);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL, z int NULL);
-- @case column order
-- @anew both
CREATE TABLE $.t (id int NOT NULL, a int NULL, z int NULL);
INSERT $.t VALUES (1, 2, 3);
-- @to
CREATE TABLE $.t (id int NOT NULL, z int NULL, a int NULL);
-- @case column dropped, with index and default
CREATE TABLE $.t (id int NOT NULL, a int NULL CONSTRAINT df DEFAULT 1); CREATE INDEX ix ON $.t (a);
INSERT $.t VALUES (1, 1);
-- @to
CREATE TABLE $.t (id int NOT NULL);
-- @case all columns replaced
CREATE TABLE $.t (a int NULL);
INSERT $.t VALUES (1);
-- @to
CREATE TABLE $.t (b int NULL);
-- @case computed expression, last
CREATE TABLE $.t (id int NOT NULL, a AS id + 1);
INSERT $.t VALUES (1);
-- @to
CREATE TABLE $.t (id int NOT NULL, a AS id + 2);
-- @case computed expression, in the middle
-- @anew both
CREATE TABLE $.t (id int NOT NULL, a AS id + 1, z int NULL);
-- @to
CREATE TABLE $.t (id int NOT NULL, a AS id + 2, z int NULL);
-- @case computed persisted
CREATE TABLE $.t (id int NOT NULL, a AS id + 1);
INSERT $.t VALUES (1);
-- @to
CREATE TABLE $.t (id int NOT NULL, a AS id + 1 PERSISTED);
-- @case computed no longer persisted, in the middle, with an index
CREATE TABLE $.t (id int NOT NULL, a AS id + 1 PERSISTED, z int NULL); CREATE INDEX ix ON $.t (a);
-- @to
CREATE TABLE $.t (id int NOT NULL, a AS id + 1, z int NULL); CREATE INDEX ix ON $.t (a);
-- @case computed on a changed column, in the middle
-- @anew both
CREATE TABLE $.t (id int NOT NULL, a AS id + 1, z int NULL); CREATE INDEX ix ON $.t (a);
-- @to
CREATE TABLE $.t (id bigint NOT NULL, a AS id + 1, z int NULL); CREATE INDEX ix ON $.t (a);
-- @case stored column becomes computed
-- @anew back
CREATE TABLE $.t (id int NOT NULL, a int NULL);
-- @to
CREATE TABLE $.t (id int NOT NULL, a AS id + 1);
-- @case computed becomes stored, and keeps its values
-- @anew
-- @check SELECT CONCAT(id, ' ', a) FROM $.t ORDER BY 1
CREATE TABLE $.t (id int NOT NULL, a AS id + 1);
INSERT $.t VALUES (1), (2);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL);
-- @case identity added
-- @anew both
CREATE TABLE $.t (id int NOT NULL, a int NULL);
-- @to
CREATE TABLE $.t (id int IDENTITY NOT NULL, a int NULL);
-- @case identity seed
-- @anew both
CREATE TABLE $.t (id int IDENTITY(1, 1) NOT NULL, a int NULL);
-- @to
CREATE TABLE $.t (id int IDENTITY(10, 1) NOT NULL, a int NULL);
-- @case identity type
CREATE TABLE $.t (id int IDENTITY(1, 1) NOT NULL, a int NULL);
INSERT $.t VALUES (1), (2);
-- @to
CREATE TABLE $.t (id bigint IDENTITY(1, 1) NOT NULL, a int NULL);
-- @case identity not for replication
CREATE TABLE $.t (id int IDENTITY(1, 1) NOT NULL, a int NULL);
INSERT $.t VALUES (1), (2);
-- @to
CREATE TABLE $.t (id int IDENTITY(1, 1) NOT FOR REPLICATION NOT NULL, a int NULL);
-- @case rowguidcol
CREATE TABLE $.t (id uniqueidentifier NOT NULL, a uniqueidentifier ROWGUIDCOL NOT NULL);
-- @to
CREATE TABLE $.t (id uniqueidentifier ROWGUIDCOL NOT NULL, a uniqueidentifier NOT NULL);
-- @case sparse
CREATE TABLE $.t (id int NOT NULL, a int NULL, b int SPARSE NULL, c int SPARSE NULL);
INSERT $.t VALUES (1, 2, 3, 4);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int SPARSE NULL, b int NULL, c bigint SPARSE NULL);
-- @case masked
CREATE TABLE $.t (id int NOT NULL, a int NULL, b int MASKED WITH (FUNCTION = 'default()') NULL, c varchar(10) MASKED WITH (FUNCTION = 'default()') NULL, d varchar(10) MASKED WITH (FUNCTION = 'default()') NULL);
INSERT $.t VALUES (1, 2, 3, 'x', 'y');
-- @to
CREATE TABLE $.t (id int NOT NULL, a int MASKED WITH (FUNCTION = 'random(1, 5)') NULL, b int NULL, c varchar(10) MASKED WITH (FUNCTION = 'email()') NULL, d varchar(20) MASKED WITH (FUNCTION = 'default()') NULL);
-- @case rowversion
-- @anew both
CREATE TABLE $.t (id int NOT NULL, a int NULL);
-- @to
CREATE TABLE $.t (id int NOT NULL, a rowversion NOT NULL);
-- @case column set
-- @anew
CREATE TABLE $.t (id int NOT NULL, a int SPARSE NULL);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int SPARSE NULL, s xml COLUMN_SET FOR ALL_SPARSE_COLUMNS);
-- @case table options
CREATE TABLE $.t (id int NOT NULL, a varchar(max) NULL, b text NULL);
INSERT $.t VALUES (1, 'x', 'y');
-- @to
CREATE TABLE $.t (id int NOT NULL, a varchar(max) NULL, b text NULL); ALTER TABLE $.t SET (LOCK_ESCALATION = AUTO);
EXEC sys.sp_tableoption N'$.t', N'text in row', N'500'; EXEC sys.sp_tableoption N'$.t', N'large value types out of row', 1; EXEC sys.sp_tableoption N'$.t', N'table lock on bulk load', 1;
-- @case compression of a heap
CREATE TABLE $.t (id int NOT NULL);
INSERT $.t VALUES (1);
-- @to
CREATE TABLE $.t (id int NOT NULL) WITH (DATA_COMPRESSION = PAGE);
-- @case compression of a key
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY);
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY WITH (DATA_COMPRESSION = PAGE));
-- @case compression of an index
CREATE TABLE $.t (id int NOT NULL); CREATE INDEX ix ON $.t (id) WITH (DATA_COMPRESSION = PAGE);
-- @to
CREATE TABLE $.t (id int NOT NULL); CREATE INDEX ix ON $.t (id);
-- @case change tracking on
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY);
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY); ALTER TABLE $.t ENABLE CHANGE_TRACKING;
-- @case change tracking of columns
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY); ALTER TABLE $.t ENABLE CHANGE_TRACKING;
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY); ALTER TABLE $.t ENABLE CHANGE_TRACKING WITH (TRACK_COLUMNS_UPDATED = ON);
-- @case key of a table with change tracking
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY); ALTER TABLE $.t ENABLE CHANGE_TRACKING;
INSERT $.t VALUES (1);
-- @to
CREATE TABLE $.t (id bigint NOT NULL CONSTRAINT pk PRIMARY KEY); ALTER TABLE $.t ENABLE CHANGE_TRACKING;
-- @case versioning on
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY);
INSERT $.t VALUES (1), (2);
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, f datetime2 GENERATED ALWAYS AS ROW START HIDDEN NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END HIDDEN NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
-- @case versioning off
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, f datetime2 GENERATED ALWAYS AS ROW START HIDDEN NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END HIDDEN NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
INSERT $.t (id) VALUES (1), (2);
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY);
-- @case versioned column
-- @anew back
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a int NULL, d int NULL, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
INSERT $.t (id, a, d) VALUES (1, 1, 1), (2, 2, 2); UPDATE $.t SET a = 3;
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a bigint NULL, f datetime2 GENERATED ALWAYS AS ROW START HIDDEN NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, n int NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
-- @case key of a versioned table
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a int NOT NULL, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
INSERT $.t (id, a) VALUES (1, 1), (2, 2); UPDATE $.t SET a = 3;
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NOT NULL, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u), CONSTRAINT pk PRIMARY KEY (id, a)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
-- @case retention
-- @since 14
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h, HISTORY_RETENTION_PERIOD = 6 MONTHS));
-- @case key columns, and a foreign key on it
CREATE TABLE $.t (id int NOT NULL, a int NOT NULL CONSTRAINT uq UNIQUE, CONSTRAINT pk PRIMARY KEY (id)); CREATE INDEX ix ON $.t (a); CREATE TABLE $.c (id int NOT NULL CONSTRAINT fk REFERENCES $.t (a));
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NOT NULL CONSTRAINT uq UNIQUE, CONSTRAINT pk PRIMARY KEY (id DESC)); CREATE INDEX ix ON $.t (a); CREATE TABLE $.c (id int NOT NULL CONSTRAINT fk REFERENCES $.t (a) ON DELETE CASCADE);
-- @case key options
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a int NOT NULL CONSTRAINT uq UNIQUE);
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY WITH (ALLOW_PAGE_LOCKS = OFF, FILLFACTOR = 80, STATISTICS_NORECOMPUTE = ON), a int NOT NULL CONSTRAINT uq UNIQUE WITH (IGNORE_DUP_KEY = ON));
-- @case key no longer clustered
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a int NULL); CREATE INDEX ix ON $.t (a);
INSERT $.t VALUES (1, 1);
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED, a int NULL); CREATE INDEX ix ON $.t (a);
-- @case index columns
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE INDEX ix ON $.t (a); CREATE CLUSTERED INDEX cx ON $.t (id);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE INDEX ix ON $.t (a) INCLUDE (id); CREATE CLUSTERED INDEX cx ON $.t (id DESC);
-- @case index options
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE INDEX ix ON $.t (a);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE INDEX ix ON $.t (a) WITH (ALLOW_ROW_LOCKS = OFF, FILLFACTOR = 70, PAD_INDEX = ON, STATISTICS_NORECOMPUTE = ON);
-- @case index disabled
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE INDEX ix ON $.t (a);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE INDEX ix ON $.t (a); ALTER INDEX ix ON $.t DISABLE;
-- @case index enabled
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE INDEX ix ON $.t (a); ALTER INDEX ix ON $.t DISABLE;
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE INDEX ix ON $.t (a);
-- @case statistic
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE STATISTICS st ON $.t (a);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE STATISTICS st ON $.t (a, id) WITH NORECOMPUTE;
-- @case columnstore
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE CLUSTERED COLUMNSTORE INDEX cs ON $.t;
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE CLUSTERED COLUMNSTORE INDEX cs ON $.t WITH (COMPRESSION_DELAY = 10, DATA_COMPRESSION = COLUMNSTORE_ARCHIVE);
-- @case check disabled, enabled, expression
CREATE TABLE $.t (id int NOT NULL, CONSTRAINT a CHECK (id > 0), CONSTRAINT b CHECK (id > 1), CONSTRAINT c CHECK (id > 2)); ALTER TABLE $.t NOCHECK CONSTRAINT b;
-- @to
CREATE TABLE $.t (id int NOT NULL, CONSTRAINT a CHECK (id > 0), CONSTRAINT b CHECK (id > 1), CONSTRAINT c CHECK (id > 3)); ALTER TABLE $.t NOCHECK CONSTRAINT a;
-- @case foreign key disabled, enabled, not trusted
CREATE TABLE $.p (id int NOT NULL PRIMARY KEY); CREATE TABLE $.t (id int NOT NULL, CONSTRAINT a FOREIGN KEY (id) REFERENCES $.p, CONSTRAINT b FOREIGN KEY (id) REFERENCES $.p, CONSTRAINT c FOREIGN KEY (id) REFERENCES $.p); ALTER TABLE $.t NOCHECK CONSTRAINT b;
-- @to
CREATE TABLE $.p (id int NOT NULL PRIMARY KEY); CREATE TABLE $.t (id int NOT NULL, CONSTRAINT a FOREIGN KEY (id) REFERENCES $.p, CONSTRAINT b FOREIGN KEY (id) REFERENCES $.p, CONSTRAINT c FOREIGN KEY (id) REFERENCES $.p); ALTER TABLE $.t NOCHECK CONSTRAINT a; ALTER TABLE $.t NOCHECK CONSTRAINT c; ALTER TABLE $.t CHECK CONSTRAINT c;
-- @case default
CREATE TABLE $.t (id int NOT NULL CONSTRAINT a DEFAULT 1, b int NULL DEFAULT 2);
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT a DEFAULT 3, b int NULL DEFAULT 4);
-- @case computed calls a function that is replaced
CREATE FUNCTION $.f (@x int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN @x + 1 END
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT 1 AS one
GO
CREATE TABLE $.t (id int NOT NULL, z int NULL, a AS $.f(id)); CREATE STATISTICS st ON $.t (z); CREATE USER u_@ WITHOUT LOGIN;
INSERT $.t VALUES (1, 2);
GRANT SELECT ON $.t (a) TO u_@; EXEC sys.sp_addextendedproperty N'p', N'on a', N'SCHEMA', '$', N'TABLE', N't', N'COLUMN', N'a';
-- @to
CREATE FUNCTION $.f (@x int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN @x + 1 END
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT 1 AS one
GO
CREATE TABLE $.t (id bigint NOT NULL, z int NULL, a AS $.f(id)); CREATE STATISTICS st ON $.t (z); CREATE USER u_@ WITHOUT LOGIN;
GRANT SELECT ON $.t (a) TO u_@; EXEC sys.sp_addextendedproperty N'p', N'on a', N'SCHEMA', '$', N'TABLE', N't', N'COLUMN', N'a';
-- @case computed reads a new column, and a new function
CREATE TABLE $.t (id int NOT NULL, a AS id + 1);
INSERT $.t VALUES (1);
-- @to
CREATE FUNCTION $.f (@x int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN @x + 1 END
GO
CREATE TABLE $.t (id int NOT NULL, n int NULL, a AS id + n, b AS $.f(id), c int NULL CONSTRAINT df DEFAULT $.f(1));
-- @case a new column with a default that calls a function
-- @since 14
CREATE TABLE $.t (id int NOT NULL);
INSERT $.t VALUES (1);
-- @to
CREATE FUNCTION $.f (@x int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN @x + 1 END
GO
CREATE TABLE $.t (id int NOT NULL, c int NOT NULL CONSTRAINT df DEFAULT $.f(1));
-- @case a default that is bound to a column
CREATE TABLE $.t (id int NOT NULL, a varchar(10) NULL)
GO
CREATE DEFAULT $.d AS 'x'
GO
CREATE RULE $.r AS @v <> 'y'
GO
EXEC sys.sp_bindefault N'$.d', N'$.t.a'; EXEC sys.sp_bindrule N'$.r', N'$.t.a';
INSERT $.t (id) VALUES (1);
-- @to
CREATE TABLE $.t (id int NOT NULL, a nvarchar(20) NULL)
GO
CREATE DEFAULT $.d AS 'x'
GO
CREATE RULE $.r AS @v <> 'y'
GO
EXEC sys.sp_bindefault N'$.d', N'$.t.a'; EXEC sys.sp_bindrule N'$.r', N'$.t.a';
-- @case what is bound to a changed column
CREATE TABLE $.p (id int NOT NULL CONSTRAINT p_pk PRIMARY KEY, a varchar(10) NOT NULL CONSTRAINT p_uq UNIQUE); CREATE TABLE $.t (a varchar(10) NULL CONSTRAINT fk REFERENCES $.p (a), b int NULL);
CREATE INDEX ix ON $.t (b) WHERE a IS NOT NULL;
INSERT $.p VALUES (1, 'x'); INSERT $.t VALUES ('x', 1);
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT id, a FROM $.p
GO
CREATE UNIQUE CLUSTERED INDEX cx ON $.v (id); CREATE INDEX nx ON $.v (a);
-- @to
CREATE TABLE $.p (id int NOT NULL CONSTRAINT p_pk PRIMARY KEY, a varchar(20) NOT NULL CONSTRAINT p_uq UNIQUE); CREATE TABLE $.t (a varchar(20) NULL CONSTRAINT fk REFERENCES $.p (a), b int NULL);
CREATE INDEX ix ON $.t (b) WHERE a IS NOT NULL;
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT id, a FROM $.p
GO
CREATE UNIQUE CLUSTERED INDEX cx ON $.v (id); CREATE INDEX nx ON $.v (a);
-- @case the clustered index goes, and its compression
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY WITH (DATA_COMPRESSION = PAGE), a int NULL); CREATE INDEX ix ON $.t (a); ALTER INDEX ix ON $.t DISABLE;
INSERT $.t VALUES (1, 1);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE INDEX ix ON $.t (a); ALTER INDEX ix ON $.t DISABLE;
-- @case a compressed heap gets a clustered index
CREATE TABLE $.t (id int NOT NULL, a int NULL) WITH (DATA_COMPRESSION = ROW);
INSERT $.t VALUES (1, 1);
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a int NULL);
-- @case a compressed key is replaced
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY WITH (DATA_COMPRESSION = PAGE), a int NOT NULL);
INSERT $.t VALUES (1, 1);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NOT NULL, CONSTRAINT pk PRIMARY KEY (id, a));
-- @case a compressed index gets other columns
CREATE TABLE $.t (id int NOT NULL, a int NOT NULL); CREATE INDEX ix ON $.t (a) WITH (DATA_COMPRESSION = PAGE, FILLFACTOR = 70, PAD_INDEX = ON); CREATE INDEX idle ON $.t (a); ALTER INDEX idle ON $.t DISABLE;
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NOT NULL); CREATE INDEX ix ON $.t (a DESC); CREATE INDEX idle ON $.t (a) WITH (ALLOW_ROW_LOCKS = OFF); ALTER INDEX idle ON $.t DISABLE;
-- @case an index with a foreign key on it
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE UNIQUE INDEX ux ON $.t (id); CREATE TABLE $.c (id int NULL CONSTRAINT fk REFERENCES $.t (id));
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE UNIQUE INDEX ux ON $.t (id) INCLUDE (a); CREATE TABLE $.c (id int NULL CONSTRAINT fk REFERENCES $.t (id));
-- @case partitions and their compression
CREATE PARTITION FUNCTION pf_@ (int) AS RANGE LEFT FOR VALUES (1, 2); CREATE PARTITION SCHEME ps_@ AS PARTITION pf_@ ALL TO ([PRIMARY]);
CREATE TABLE $.t (id int NOT NULL, a int NULL) ON ps_@ (id) WITH (DATA_COMPRESSION = PAGE ON PARTITIONS (1)); CREATE INDEX ix ON $.t (a) WITH (DATA_COMPRESSION = ROW ON PARTITIONS (1 TO 2)) ON ps_@ (id);
INSERT $.t VALUES (1, 1), (2, 2), (3, 3);
-- @to
CREATE PARTITION FUNCTION pf_@ (int) AS RANGE LEFT FOR VALUES (1, 2); CREATE PARTITION SCHEME ps_@ AS PARTITION pf_@ ALL TO ([PRIMARY]);
CREATE TABLE $.t (id int NOT NULL, a bigint NULL) ON ps_@ (id) WITH (DATA_COMPRESSION = PAGE ON PARTITIONS (2)); CREATE INDEX ix ON $.t (a) WITH (DATA_COMPRESSION = ROW ON PARTITIONS (3)) ON ps_@ (id);
-- @case partitions of an index
CREATE PARTITION FUNCTION pf_@ (int) AS RANGE LEFT FOR VALUES (1, 2); CREATE PARTITION SCHEME ps_@ AS PARTITION pf_@ ALL TO ([PRIMARY]);
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE CLUSTERED INDEX cx ON $.t (id) WITH (DATA_COMPRESSION = PAGE ON PARTITIONS (1)) ON ps_@ (id); CREATE INDEX ix ON $.t (a) WITH (DATA_COMPRESSION = ROW ON PARTITIONS (1 TO 2)) ON ps_@ (id);
-- @to
CREATE PARTITION FUNCTION pf_@ (int) AS RANGE LEFT FOR VALUES (1, 2); CREATE PARTITION SCHEME ps_@ AS PARTITION pf_@ ALL TO ([PRIMARY]);
CREATE TABLE $.t (id int NOT NULL, a int NULL); CREATE CLUSTERED INDEX cx ON $.t (id, a) WITH (DATA_COMPRESSION = PAGE ON PARTITIONS (3)) ON ps_@ (id); CREATE INDEX ix ON $.t (a) WITH (DATA_COMPRESSION = ROW ON PARTITIONS (3)) ON ps_@ (id);
-- @case type of the column that it is partitioned by
-- @anew both
CREATE PARTITION FUNCTION pf_@ (int) AS RANGE LEFT FOR VALUES (1, 2); CREATE PARTITION SCHEME ps_@ AS PARTITION pf_@ ALL TO ([PRIMARY]); CREATE TABLE $.t (id int NOT NULL) ON ps_@ (id);
-- @to
CREATE PARTITION FUNCTION pf_@ (int) AS RANGE LEFT FOR VALUES (1, 2); CREATE PARTITION SCHEME ps_@ AS PARTITION pf_@ ALL TO ([PRIMARY]); CREATE TABLE $.t (id int NULL) ON ps_@ (id);
-- @case the history of a versioned table alone
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
INSERT $.t (id) VALUES (1); DELETE $.t;
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
ALTER INDEX ix_h ON $.h REBUILD WITH (DATA_COMPRESSION = NONE); CREATE INDEX hid ON $.h (id); ALTER TABLE $.h SET (LOCK_ESCALATION = DISABLE);
-- @case another history
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h2));
-- @case retention and the index that it needs
-- @since 14
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h, HISTORY_RETENTION_PERIOD = 6 MONTHS));
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h, HISTORY_RETENTION_PERIOD = 6 MONTHS));
ALTER TABLE $.t SET (SYSTEM_VERSIONING = OFF); DROP INDEX ix_h ON $.h; CREATE CLUSTERED INDEX other ON $.h (u); ALTER TABLE $.t SET (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h, HISTORY_RETENTION_PERIOD = 6 MONTHS));
-- @case the type of a period
-- @anew both
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, f datetime2(3) GENERATED ALWAYS AS ROW START NOT NULL, u datetime2(3) GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u));
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, f datetime2(7) GENERATED ALWAYS AS ROW START NOT NULL, u datetime2(7) GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u));
-- @case an alias type goes
CREATE TYPE $.ty FROM varchar(10) NOT NULL
GO
CREATE TABLE $.t (id int NOT NULL, a $.ty NOT NULL, b $.ty NULL);
INSERT $.t VALUES (1, 'x', 'y');
-- @to
CREATE TABLE $.t (id int NOT NULL, a varchar(10) NOT NULL);
-- @case graph columns
-- @since 14
CREATE TABLE $.n (id int NULL, a int NULL) AS NODE;
-- @to
CREATE TABLE $.n (id bigint NULL, b int NULL) AS NODE;
-- @case XML, spatial and edge
-- @since 17
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, x xml NULL, g geometry NULL); CREATE PRIMARY XML INDEX px ON $.t (x); CREATE XML INDEX sx ON $.t (x) USING XML INDEX px FOR PATH;
CREATE SPATIAL INDEX sp ON $.t (g) WITH (BOUNDING_BOX = (0, 0, 1, 1)); CREATE TABLE $.n (id int NULL) AS NODE; CREATE TABLE $.m (id int NULL) AS NODE; CREATE TABLE $.e (id int NULL, CONSTRAINT ec CONNECTION ($.n TO $.m)) AS EDGE;
-- @to
CREATE TABLE $.t (id bigint NOT NULL CONSTRAINT pk PRIMARY KEY, x xml NULL, g geometry NULL); CREATE PRIMARY XML INDEX px ON $.t (x); CREATE XML INDEX sx ON $.t (x) USING XML INDEX px FOR VALUE;
CREATE SPATIAL INDEX sp ON $.t (g) WITH (BOUNDING_BOX = (0, 0, 2, 2)); CREATE TABLE $.n (id int NULL) AS NODE; CREATE TABLE $.m (id int NULL) AS NODE; CREATE TABLE $.e (id int NULL, CONSTRAINT ec CONNECTION ($.n TO $.m, $.m TO $.n)) AS EDGE;
-- @case row guid that changes its type
CREATE TABLE $.t (id int NOT NULL, g uniqueidentifier ROWGUIDCOL NULL);
-- @to
CREATE TABLE $.t (id int NOT NULL, g uniqueidentifier ROWGUIDCOL NOT NULL);
-- @case durable or not
-- @anew both
-- @memory
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED) WITH (MEMORY_OPTIMIZED = ON);
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED) WITH (MEMORY_OPTIMIZED = ON, DURABILITY = SCHEMA_ONLY);
-- @case in memory
-- @memory
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED HASH WITH (BUCKET_COUNT = 1024), a int NULL, v varchar(10) NOT NULL, d int NULL, INDEX ix (a), INDEX hx HASH (v) WITH (BUCKET_COUNT = 1024)) WITH (MEMORY_OPTIMIZED = ON);
INSERT $.t VALUES (1, 1, 'x', 1);
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED HASH WITH (BUCKET_COUNT = 4096), a bigint NULL, v varchar(20) NOT NULL, n int NOT NULL CONSTRAINT df DEFAULT 1, INDEX ix (a DESC), INDEX hx HASH (v) WITH (BUCKET_COUNT = 1024)) WITH (MEMORY_OPTIMIZED = ON);
-- @case what is bound to a versioned table
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a int NULL, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
INSERT $.t (id, a) VALUES (1, 1);
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT id FROM $.t
GO
CREATE FUNCTION $.p (@a int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS one
GO
CREATE SECURITY POLICY $.s ADD FILTER PREDICATE $.p(id) ON $.t;
GO
CREATE VIEW $.old AS SELECT id FROM $.t FOR SYSTEM_TIME ALL
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED, a bigint NULL, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT id FROM $.t
GO
CREATE FUNCTION $.p (@a int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS one
GO
CREATE SECURITY POLICY $.s ADD FILTER PREDICATE $.p(id) ON $.t;
GO
CREATE VIEW $.old AS SELECT id FROM $.t FOR SYSTEM_TIME ALL
-- @case text of modules, with what is on them
CREATE USER u_@ WITHOUT LOGIN;
CREATE TABLE $.t (a int NULL, b int NULL);
GO
CREATE VIEW $.v AS SELECT a, b FROM $.t
GO
CREATE PROCEDURE $.p @a int, @b int = 1 AS SELECT @a AS a
GO
/* before */ CREATE   function $.f (@a int) RETURNS int AS BEGIN RETURN 1 END
GO
CREATE FUNCTION $.i (@a int) RETURNS TABLE AS RETURN SELECT a, b FROM $.t
GO
CREATE FUNCTION $.m (@a int) RETURNS @r TABLE (a int NULL) AS BEGIN RETURN END
GO
CREATE PROCEDURE $.reads AS SELECT * FROM $.v
GO
GRANT SELECT (b) ON $.v TO u_@; GRANT SELECT ON $.v TO u_@; GRANT EXECUTE ON $.p TO u_@; GRANT SELECT (b) ON $.i TO u_@; DENY SELECT (a) ON $.i TO u_@;
EXEC sys.sp_addextendedproperty N'p', N'b', N'SCHEMA', N'$', N'VIEW', N'v', N'COLUMN', N'b';
EXEC sys.sp_addextendedproperty N'p', N'a', N'SCHEMA', N'$', N'PROCEDURE', N'p', N'PARAMETER', N'@a';
-- @to
CREATE USER u_@ WITHOUT LOGIN;
CREATE TABLE $.t (a int NULL, b int NULL);
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT b, 1 AS c FROM $.t
GO
CREATE PROCEDURE $.p @b int = 2, @c int, @a int WITH RECOMPILE AS SELECT @a AS b
GO
CREATE FUNCTION $.f (@a int, @b int) RETURNS bigint WITH SCHEMABINDING AS BEGIN RETURN 2 END
GO
CREATE FUNCTION $.i (@a int) RETURNS TABLE AS RETURN SELECT b, a, 1 AS c FROM $.t
GO
CREATE FUNCTION $.m (@a int) RETURNS @r TABLE (a int NULL, b int NOT NULL PRIMARY KEY) AS BEGIN RETURN END
GO
CREATE PROCEDURE $.reads AS SELECT * FROM $.v
GO
GRANT SELECT (b) ON $.v TO u_@; GRANT SELECT ON $.v TO u_@; GRANT EXECUTE ON $.p TO u_@; GRANT SELECT (b) ON $.i TO u_@; DENY SELECT (a) ON $.i TO u_@;
EXEC sys.sp_addextendedproperty N'p', N'other', N'SCHEMA', N'$', N'VIEW', N'v', N'COLUMN', N'b';
EXEC sys.sp_addextendedproperty N'p', N'a', N'SCHEMA', N'$', N'PROCEDURE', N'p', N'PARAMETER', N'@a';
-- @case a view with indexes, and a column less
CREATE USER u_@ WITHOUT LOGIN;
CREATE TABLE $.t (a int NOT NULL, b int NOT NULL);
INSERT $.t VALUES (1, 1);
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT a, b, COUNT_BIG(*) AS n FROM $.t GROUP BY a, b
GO
CREATE UNIQUE CLUSTERED INDEX cx ON $.v (a, b); CREATE INDEX ix ON $.v (b); GRANT SELECT ON $.v TO u_@; GRANT SELECT (b) ON $.v TO u_@;
EXEC sys.sp_addextendedproperty N'p', N'b', N'SCHEMA', N'$', N'VIEW', N'v', N'COLUMN', N'b';
GO
CREATE TRIGGER $.tr ON $.v INSTEAD OF INSERT AS RETURN
-- @to
CREATE USER u_@ WITHOUT LOGIN;
CREATE TABLE $.t (a int NOT NULL, b int NOT NULL);
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT a, COUNT_BIG(*) AS n FROM $.t GROUP BY a
GO
CREATE UNIQUE CLUSTERED INDEX cx ON $.v (a); GRANT SELECT ON $.v TO u_@;
GO
CREATE TRIGGER $.tr ON $.v INSTEAD OF INSERT AS RETURN
-- @case a function that is in use
CREATE USER u_@ WITHOUT LOGIN;
GO
CREATE FUNCTION $.f (@a int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN 1 END
GO
CREATE FUNCTION $.g (@a int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN $.f(@a) END
GO
CREATE FUNCTION $.p (@a int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS one
GO
CREATE TABLE $.t (id int NOT NULL CONSTRAINT ck CHECK ($.f(id) > 0), a int NULL CONSTRAINT df DEFAULT $.g(1), c AS $.g(id));
INSERT $.t (id, a) VALUES (1, 1);
GRANT EXECUTE ON $.f TO u_@;
GO
CREATE SECURITY POLICY $.s ADD FILTER PREDICATE $.p(id) ON $.t;
-- @to
CREATE USER u_@ WITHOUT LOGIN;
GO
CREATE FUNCTION $.f (@a int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN 2 END
GO
CREATE FUNCTION $.g (@a int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN $.f(@a) END
GO
CREATE FUNCTION $.p (@a int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS one WHERE @a > 0
GO
CREATE TABLE $.t (id int NOT NULL CONSTRAINT ck CHECK ($.f(id) > 0), a int NULL CONSTRAINT df DEFAULT $.g(1), c AS $.g(id));
GRANT EXECUTE ON $.f TO u_@;
GO
CREATE SECURITY POLICY $.s ADD FILTER PREDICATE $.p(id) ON $.t;
-- @case triggers: text, order, state, table
CREATE TABLE $.t (id int NOT NULL); CREATE TABLE $.o (id int NOT NULL);
INSERT $.t VALUES (1);
GO
CREATE TRIGGER $.a ON $.t AFTER INSERT, UPDATE AS PRINT 1
GO
CREATE TRIGGER $.b ON $.t AFTER INSERT AS PRINT 2
GO
CREATE TRIGGER $.c ON $.t AFTER DELETE AS PRINT 3
GO
CREATE TRIGGER $.d ON $.t AFTER DELETE AS PRINT 4
GO
CREATE TRIGGER $.e ON $.t AFTER DELETE AS PRINT 5
GO
EXEC sys.sp_settriggerorder N'$.a', N'First', N'INSERT'; EXEC sys.sp_settriggerorder N'$.a', N'Last', N'UPDATE'; EXEC sys.sp_settriggerorder N'$.b', N'Last', N'INSERT';
EXEC sys.sp_settriggerorder N'$.c', N'First', N'DELETE';
DISABLE TRIGGER $.c ON $.t; DISABLE TRIGGER $.e ON $.t;
-- @to
CREATE TABLE $.t (id int NOT NULL); CREATE TABLE $.o (id int NOT NULL);
GO
CREATE TRIGGER $.a ON $.t AFTER INSERT, UPDATE AS PRINT 1
GO
CREATE TRIGGER $.b ON $.t AFTER INSERT AS PRINT 22
GO
CREATE TRIGGER $.c ON $.t AFTER DELETE AS PRINT 33
GO
CREATE TRIGGER $.d ON $.o AFTER DELETE AS PRINT 4
GO
CREATE TRIGGER $.e ON $.t AFTER DELETE AS PRINT 55
GO
EXEC sys.sp_settriggerorder N'$.b', N'First', N'INSERT'; EXEC sys.sp_settriggerorder N'$.a', N'Last', N'INSERT'; EXEC sys.sp_settriggerorder N'$.a', N'Last', N'UPDATE';
EXEC sys.sp_settriggerorder N'$.c', N'First', N'DELETE';
DISABLE TRIGGER $.c ON $.t; DISABLE TRIGGER $.a ON $.t;
-- @case triggers of the database
CREATE TRIGGER a_@ ON DATABASE FOR CREATE_RULE, DROP_RULE AS PRINT 1
GO
CREATE TRIGGER b_@ ON DATABASE FOR CREATE_RULE AS PRINT 2
GO
CREATE TRIGGER c_@ ON DATABASE FOR DROP_RULE AS PRINT 3
GO
EXEC sys.sp_settriggerorder N'a_@', N'First', N'CREATE_RULE', N'DATABASE'; EXEC sys.sp_settriggerorder N'c_@', N'Last', N'DROP_RULE', N'DATABASE';
DISABLE TRIGGER c_@ ON DATABASE;
-- @to
CREATE TRIGGER a_@ ON DATABASE FOR CREATE_RULE, DROP_RULE AS PRINT 1
GO
CREATE TRIGGER b_@ ON DATABASE FOR CREATE_RULE, DROP_DEFAULT AS PRINT 22
GO
CREATE TRIGGER c_@ ON DATABASE FOR DROP_RULE AS PRINT 33
GO
EXEC sys.sp_settriggerorder N'b_@', N'First', N'CREATE_RULE', N'DATABASE'; EXEC sys.sp_settriggerorder N'c_@', N'Last', N'DROP_RULE', N'DATABASE';
DISABLE TRIGGER b_@ ON DATABASE;
-- @case sequences
-- @check SELECT CONCAT(name, ' ', CONVERT(varchar(40), current_value)) FROM sys.sequences WHERE SCHEMA_NAME(schema_id) = '$' AND name NOT LIKE 'new%' ORDER BY name
CREATE SEQUENCE $.options AS int START WITH 10 INCREMENT BY 2 MINVALUE 1 MAXVALUE 100 CACHE 5; CREATE SEQUENCE $.start AS int START WITH 5; CREATE SEQUENCE $.down AS int START WITH 50 INCREMENT BY -1;
CREATE SEQUENCE $.newstart AS int START WITH 1; CREATE SEQUENCE $.type AS int START WITH 3; CREATE SEQUENCE $.cycles AS tinyint START WITH 200 CYCLE;
CREATE TABLE $.t (id int NOT NULL, a bigint NOT NULL CONSTRAINT df DEFAULT NEXT VALUE FOR $.type);
INSERT $.t (id) VALUES (1), (2); DECLARE @i bigint = NEXT VALUE FOR $.options; SET @i = NEXT VALUE FOR $.options;
SET @i = NEXT VALUE FOR $.start; SET @i = NEXT VALUE FOR $.start; SET @i = NEXT VALUE FOR $.start; SET @i = NEXT VALUE FOR $.down; SET @i = NEXT VALUE FOR $.down; SET @i = NEXT VALUE FOR $.cycles;
-- @to
CREATE SEQUENCE $.options AS int START WITH 10 INCREMENT BY 1 MAXVALUE 1000 CYCLE NO CACHE; CREATE SEQUENCE $.start AS int START WITH 2; CREATE SEQUENCE $.down AS int START WITH 60 INCREMENT BY -1;
CREATE SEQUENCE $.newstart AS int START WITH 100; CREATE SEQUENCE $.type AS bigint START WITH 3; CREATE SEQUENCE $.cycles AS tinyint START WITH 200;
CREATE TABLE $.t (id int NOT NULL, a bigint NOT NULL CONSTRAINT df DEFAULT NEXT VALUE FOR $.type);
-- @case synonyms, types and XML schemas
CREATE USER u_@ WITHOUT LOGIN;
CREATE TABLE $.t (a int NULL); CREATE TABLE $.o (a int NULL); CREATE SYNONYM $.s FOR $.t; GRANT SELECT ON $.s TO u_@;
CREATE TYPE $.alias FROM varchar(10) NOT NULL; CREATE TYPE $.tt AS TABLE (a int NULL);
CREATE XML SCHEMA COLLECTION $.x AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema" targetNamespace="a"><xsd:element name="e"/></xsd:schema>';
GRANT EXECUTE ON TYPE::$.tt TO u_@;
EXEC sys.sp_addextendedproperty N'p', N'b', N'SCHEMA', N'$', N'TYPE', N'alias';
GO
CREATE RULE $.r AS @x <> ''
GO
EXEC sys.sp_bindrule N'$.r', N'$.alias', N'futureonly';
GO
CREATE PROCEDURE $.p @a $.alias, @t $.tt READONLY, @x xml($.x) AS SELECT a FROM $.s
GO
GRANT EXECUTE ON $.p TO u_@;
-- @to
CREATE USER u_@ WITHOUT LOGIN;
CREATE TABLE $.t (a int NULL); CREATE TABLE $.o (a int NULL); CREATE SYNONYM $.s FOR $.o; GRANT SELECT ON $.s TO u_@;
CREATE TYPE $.alias FROM varchar(20) NULL; CREATE TYPE $.tt AS TABLE (a int NULL, b int NOT NULL PRIMARY KEY);
CREATE XML SCHEMA COLLECTION $.x AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema" targetNamespace="a"><xsd:element name="other"/></xsd:schema>';
GRANT EXECUTE ON TYPE::$.tt TO u_@;
EXEC sys.sp_addextendedproperty N'p', N'b', N'SCHEMA', N'$', N'TYPE', N'alias';
GO
CREATE RULE $.r AS @x <> ''
GO
EXEC sys.sp_bindrule N'$.r', N'$.alias', N'futureonly';
GO
CREATE PROCEDURE $.p @a $.alias, @t $.tt READONLY, @x xml($.x) AS SELECT a FROM $.s
GO
GRANT EXECUTE ON $.p TO u_@;
-- @case a type of a column
CREATE TYPE $.alias FROM varchar(10) NOT NULL;
GO
CREATE TABLE $.t (a $.alias NOT NULL);
INSERT $.t VALUES ('x');
-- @to
CREATE TYPE $.alias FROM varchar(20) NOT NULL;
GO
CREATE TABLE $.t (a $.alias NOT NULL);
-- @case rules and defaults, and what has them
CREATE TYPE $.alias FROM int NULL; CREATE TABLE $.t (id int NOT NULL, a int NULL, b int NULL, c int NULL, e int NULL); CREATE TABLE $.gone (a int NULL);
INSERT $.t VALUES (1, 1, 1, 1, 1);
GO
CREATE RULE $.r AS @x > 0
GO
CREATE RULE $.same AS @x > 0
GO
CREATE DEFAULT $.d AS 1
GO
CREATE DEFAULT $.other AS 2
GO
EXEC sys.sp_bindrule N'$.r', N'$.t.a'; EXEC sys.sp_bindrule N'$.r', N'$.gone.a'; EXEC sys.sp_bindrule N'$.same', N'$.t.b'; EXEC sys.sp_bindrule N'$.same', N'$.alias', N'futureonly';
EXEC sys.sp_bindefault N'$.d', N'$.t.a'; EXEC sys.sp_bindefault N'$.d', N'$.t.b'; EXEC sys.sp_bindefault N'$.other', N'$.t.c'; EXEC sys.sp_bindefault N'$.d', N'$.t.e'; EXEC sys.sp_bindefault N'$.d', N'$.gone.a';
-- @to
CREATE TYPE $.alias FROM int NULL; CREATE TABLE $.t (id int NOT NULL, a int NULL, b int NULL, c int NULL, n int NULL); CREATE TABLE $.added (a int NULL);
GO
CREATE RULE $.r AS @x > 1
GO
CREATE RULE $.same AS @x > 0
GO
CREATE DEFAULT $.d AS 1
GO
CREATE DEFAULT $.other AS 2
GO
EXEC sys.sp_bindrule N'$.r', N'$.t.a'; EXEC sys.sp_bindrule N'$.r', N'$.added.a'; EXEC sys.sp_bindrule N'$.same', N'$.t.c'; EXEC sys.sp_bindrule N'$.same', N'$.added.a';
EXEC sys.sp_bindefault N'$.d', N'$.t.c'; EXEC sys.sp_bindefault N'$.other', N'$.t.b'; EXEC sys.sp_bindefault N'$.d', N'$.t.n'; EXEC sys.sp_bindefault N'$.d', N'$.alias', N'futureonly';
-- @case security policies
CREATE TABLE $.t (a int NULL, b int NULL); CREATE TABLE $.o (a int NULL); CREATE TABLE $.gone (a int NULL);
GO
CREATE FUNCTION $.p (@a int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS one
GO
CREATE FUNCTION $.q (@a int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS one
GO
CREATE SECURITY POLICY $.s ADD FILTER PREDICATE $.p(a) ON $.t, ADD BLOCK PREDICATE $.p(a) ON $.t AFTER INSERT, ADD FILTER PREDICATE $.q(a) ON $.gone WITH (STATE = ON);
GO
CREATE SECURITY POLICY $.kind ADD FILTER PREDICATE $.p(a) ON $.o WITH (STATE = OFF, SCHEMABINDING = ON);
-- @to
CREATE TABLE $.t (a int NULL, b int NULL); CREATE TABLE $.o (a int NULL);
GO
CREATE FUNCTION $.p (@a int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS one
GO
CREATE SECURITY POLICY $.s ADD FILTER PREDICATE $.p(b) ON $.t, ADD BLOCK PREDICATE $.p(a) ON $.t BEFORE DELETE, ADD BLOCK PREDICATE $.p(a) ON $.o WITH (STATE = OFF);
GO
CREATE SECURITY POLICY $.kind ADD FILTER PREDICATE $.p(a) ON $.o WITH (STATE = OFF, SCHEMABINDING = OFF) NOT FOR REPLICATION;
-- @case owners, with the permissions that go with them
CREATE USER u_@ WITHOUT LOGIN WITH DEFAULT_SCHEMA = k_@; CREATE USER v_@ WITHOUT LOGIN; CREATE USER w_@ WITHOUT LOGIN WITH DEFAULT_SCHEMA = k_@;
CREATE ROLE r_@ AUTHORIZATION u_@;
CREATE TABLE $.t (a int NULL, b int NULL); CREATE TYPE $.alias FROM int;
GO
CREATE SCHEMA s_@ AUTHORIZATION u_@
GO
CREATE SCHEMA k_@
GO
CREATE TABLE s_@.t (a int NULL, b int NULL); CREATE TYPE s_@.alias FROM int; CREATE TABLE k_@.t (a int NULL, b int NULL);
GRANT SELECT ON SCHEMA::k_@ TO v_@; GRANT SELECT ON k_@.t TO v_@ WITH GRANT OPTION; DENY UPDATE (b) ON k_@.t TO v_@; GRANT INSERT ON k_@.t TO v_@;
GRANT SELECT ON k_@.t TO w_@ AS v_@;
GRANT SELECT ON SCHEMA::s_@ TO v_@; GRANT SELECT ON s_@.t TO v_@; DENY UPDATE (b) ON s_@.t TO v_@; GRANT REFERENCES ON TYPE::s_@.alias TO v_@; GRANT ALTER ON ROLE::r_@ TO v_@;
-- @to
CREATE USER u_@ WITHOUT LOGIN; CREATE USER v_@ WITHOUT LOGIN; CREATE USER w_@ WITHOUT LOGIN WITH DEFAULT_SCHEMA = s_@;
CREATE ROLE r_@ AUTHORIZATION w_@;
CREATE TABLE $.t (a int NULL, b int NULL); CREATE TYPE $.alias FROM int;
GO
CREATE SCHEMA s_@ AUTHORIZATION w_@
GO
CREATE SCHEMA k_@ AUTHORIZATION u_@
GO
CREATE TABLE s_@.t (a int NULL, b int NULL); CREATE TYPE s_@.alias FROM int; CREATE TABLE k_@.t (a int NULL, b int NULL);
GRANT SELECT ON SCHEMA::k_@ TO v_@; GRANT SELECT ON k_@.t TO v_@ WITH GRANT OPTION; DENY UPDATE (b) ON k_@.t TO v_@; GRANT INSERT ON k_@.t TO v_@;
GRANT SELECT ON k_@.t TO w_@ AS v_@;
GRANT SELECT ON SCHEMA::s_@ TO v_@; GRANT SELECT ON s_@.t TO v_@; DENY UPDATE (b) ON s_@.t TO v_@; GRANT REFERENCES ON TYPE::s_@.alias TO v_@; GRANT ALTER ON ROLE::r_@ TO v_@;
-- @case grant options, and grants that become denials
CREATE USER u_@ WITHOUT LOGIN; CREATE USER v_@ WITHOUT LOGIN;
CREATE TABLE $.t (a int NULL, b int NULL);
GRANT SELECT ON $.t TO u_@ WITH GRANT OPTION; GRANT SELECT ON $.t TO v_@ AS u_@; GRANT INSERT ON $.t TO u_@; GRANT UPDATE ON $.t TO u_@; GRANT UPDATE (a) ON $.t TO v_@ WITH GRANT OPTION;
GRANT DELETE ON $.t TO v_@ WITH GRANT OPTION; GRANT SELECT (a) ON $.t TO u_@;
-- @to
CREATE USER u_@ WITHOUT LOGIN; CREATE USER v_@ WITHOUT LOGIN;
CREATE TABLE $.t (a int NULL, b int NULL);
GRANT SELECT ON $.t TO u_@; GRANT INSERT ON $.t TO u_@ WITH GRANT OPTION; DENY UPDATE ON $.t TO u_@; GRANT UPDATE (a) ON $.t TO v_@;
GRANT DELETE ON $.t TO v_@; GRANT INSERT ON $.t TO v_@ AS u_@; GRANT SELECT (a) ON $.t TO u_@;
-- @case boundaries of partitions
CREATE PARTITION FUNCTION l_@ (int) AS RANGE LEFT FOR VALUES (10, 20, 30); CREATE PARTITION SCHEME ls_@ AS PARTITION l_@ TO (one, two, [PRIMARY], one);
CREATE PARTITION FUNCTION r_@ (datetime2(3)) AS RANGE RIGHT FOR VALUES ('2024-01-01', '2024-02-01', '2024-03-01'); CREATE PARTITION SCHEME rs_@ AS PARTITION r_@ TO (one, two, [PRIMARY], one, two);
CREATE PARTITION SCHEME again_@ AS PARTITION r_@ ALL TO (two);
CREATE TABLE $.l (id int NOT NULL CONSTRAINT pkl PRIMARY KEY) ON ls_@ (id); CREATE TABLE $.r (id datetime2(3) NOT NULL) ON rs_@ (id);
INSERT $.l VALUES (5), (10), (15), (20), (25), (30), (35); INSERT $.r VALUES ('2023-06-01'), ('2024-01-01'), ('2024-02-15'), ('2024-06-01');
-- @to
CREATE PARTITION FUNCTION l_@ (int) AS RANGE LEFT FOR VALUES (5, 10, 25, 30, 40); CREATE PARTITION SCHEME ls_@ AS PARTITION l_@ TO (two, one, [PRIMARY], [PRIMARY], two, one);
CREATE PARTITION FUNCTION r_@ (datetime2(3)) AS RANGE RIGHT FOR VALUES ('2024-02-01', '2024-04-01'); CREATE PARTITION SCHEME rs_@ AS PARTITION r_@ TO (one, [PRIMARY], two);
CREATE PARTITION SCHEME again_@ AS PARTITION r_@ ALL TO (two);
CREATE TABLE $.l (id int NOT NULL CONSTRAINT pkl PRIMARY KEY) ON ls_@ (id); CREATE TABLE $.r (id datetime2(3) NOT NULL) ON rs_@ (id);
-- @case partitions that nothing is in
CREATE PARTITION FUNCTION f_@ (int) AS RANGE LEFT FOR VALUES (10, 20); CREATE PARTITION SCHEME s_@ AS PARTITION f_@ TO (one, two, [PRIMARY]); CREATE PARTITION SCHEME n_@ AS PARTITION f_@ TO (one, two, [PRIMARY]);
CREATE PARTITION FUNCTION g_@ (int) AS RANGE LEFT FOR VALUES (10); CREATE PARTITION SCHEME gs_@ AS PARTITION g_@ ALL TO ([PRIMARY]); CREATE PARTITION SCHEME gn_@ AS PARTITION g_@ TO (one, one);
-- @to
CREATE PARTITION FUNCTION f_@ (int) AS RANGE RIGHT FOR VALUES (10, 20); CREATE PARTITION SCHEME s_@ AS PARTITION f_@ TO (one, two, [PRIMARY]); CREATE PARTITION SCHEME n_@ AS PARTITION f_@ TO (two, two, [PRIMARY]);
CREATE PARTITION FUNCTION g_@ (int) AS RANGE LEFT FOR VALUES (10); CREATE PARTITION SCHEME gs_@ AS PARTITION g_@ TO ([PRIMARY], [PRIMARY]); CREATE PARTITION SCHEME gn_@ AS PARTITION g_@ TO (one, one, two);
-- @case partitions in another filegroup
-- @anew both
CREATE PARTITION FUNCTION f_@ (int) AS RANGE LEFT FOR VALUES (10); CREATE PARTITION SCHEME s_@ AS PARTITION f_@ TO (one, two); CREATE TABLE $.t (id int NOT NULL) ON s_@ (id); INSERT $.t VALUES (1), (10), (11);
-- @to
CREATE PARTITION FUNCTION f_@ (int) AS RANGE LEFT FOR VALUES (10); CREATE PARTITION SCHEME s_@ AS PARTITION f_@ TO (two, one); CREATE TABLE $.t (id int NOT NULL) ON s_@ (id);
-- @case a native procedure
-- @memory
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED) WITH (MEMORY_OPTIMIZED = ON);
GO
CREATE PROCEDURE $.p WITH NATIVE_COMPILATION, SCHEMABINDING AS BEGIN ATOMIC WITH (TRANSACTION ISOLATION LEVEL = SNAPSHOT, LANGUAGE = N'us_english') SELECT id FROM $.t END
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED) WITH (MEMORY_OPTIMIZED = ON);
GO
CREATE PROCEDURE $.p @a int WITH NATIVE_COMPILATION, SCHEMABINDING AS BEGIN ATOMIC WITH (TRANSACTION ISOLATION LEVEL = SNAPSHOT, LANGUAGE = N'us_english') SELECT id FROM $.t WHERE id = @a END
-- @case full-text catalogs
-- @fulltext
CREATE USER u_@ WITHOUT LOGIN; CREATE USER v_@ WITHOUT LOGIN;
CREATE FULLTEXT CATALOG a_@ WITH ACCENT_SENSITIVITY = ON AS DEFAULT; CREATE FULLTEXT CATALOG b_@ AUTHORIZATION u_@; CREATE FULLTEXT STOPLIST s_@; CREATE SEARCH PROPERTY LIST p_@ AUTHORIZATION u_@;
ALTER SEARCH PROPERTY LIST p_@ ADD N'Title' WITH (PROPERTY_SET_GUID = N'F29F85E0-4FF9-1068-AB91-08002B27B3D9', PROPERTY_INT_ID = 2);
GRANT CONTROL ON FULLTEXT CATALOG::b_@ TO v_@;
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pkf_@ PRIMARY KEY, a varchar(100) NULL);
INSERT $.t VALUES (1, 'x');
GO
CREATE FULLTEXT INDEX ON $.t (a LANGUAGE 1033) KEY INDEX pkf_@ ON a_@;
-- @to
CREATE USER u_@ WITHOUT LOGIN; CREATE USER v_@ WITHOUT LOGIN;
CREATE FULLTEXT CATALOG a_@ WITH ACCENT_SENSITIVITY = OFF; CREATE FULLTEXT CATALOG b_@; CREATE FULLTEXT STOPLIST s_@ AUTHORIZATION u_@; CREATE SEARCH PROPERTY LIST p_@;
ALTER SEARCH PROPERTY LIST p_@ ADD N'Title' WITH (PROPERTY_SET_GUID = N'F29F85E0-4FF9-1068-AB91-08002B27B3D9', PROPERTY_INT_ID = 2, PROPERTY_DESCRIPTION = N'of a document');
GRANT CONTROL ON FULLTEXT CATALOG::b_@ TO v_@;
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pkf_@ PRIMARY KEY, a varchar(100) NULL);
GO
CREATE FULLTEXT INDEX ON $.t (a LANGUAGE 1033) KEY INDEX pkf_@ ON a_@;
-- @case all that is on a table made anew
-- @anew both
-- @check SELECT CONCAT(name, ' ', CONVERT(bigint, last_value)) FROM sys.identity_columns WHERE object_id = OBJECT_ID('$.t') UNION ALL SELECT CONCAT('filtered ', SUM(rows)) FROM sys.partitions WHERE object_id = OBJECT_ID('$.filtered')
CREATE USER u_@ WITHOUT LOGIN; CREATE USER v_@ WITHOUT LOGIN;
CREATE TABLE $.o (id int NOT NULL CONSTRAINT pko PRIMARY KEY); INSERT $.o VALUES (1), (2); CREATE TABLE $.filtered (id int NOT NULL, z int NULL, m varchar(20) MASKED WITH (FUNCTION = 'default()') NULL); INSERT $.filtered VALUES (1, 1, 'masked'), (2, 2, 'too');
CREATE TABLE $.t (id int IDENTITY (1, 1) NOT FOR REPLICATION NOT NULL CONSTRAINT pk PRIMARY KEY WITH (FILLFACTOR = 70), a int NULL CONSTRAINT fk REFERENCES $.o (id), z varchar(20) COLLATE Latin1_General_BIN2 NOT NULL CONSTRAINT df DEFAULT 'z' CONSTRAINT uq UNIQUE,
	m varchar(20) NULL, s int SPARSE NULL, parent int NULL CONSTRAINT self REFERENCES $.t (id), g uniqueidentifier ROWGUIDCOL NULL, c AS id + a, r rowversion, l int NULL, CONSTRAINT ck CHECK (a > 0), CONSTRAINT ckd CHECK (a > 1));
ALTER TABLE $.t NOCHECK CONSTRAINT ckd; CREATE TABLE $.child (id int NULL CONSTRAINT fkc REFERENCES $.t (id) ON DELETE CASCADE);
CREATE INDEX ix ON $.t (a) INCLUDE (z) WHERE a > 0; CREATE INDEX idle ON $.t (s); CREATE INDEX ic ON $.t (c); ALTER INDEX idle ON $.t DISABLE; CREATE STATISTICS st ON $.t (l, s);
INSERT $.t (a, z, m, s, l) VALUES (1, 'a', 'masked', 5, 1), (2, 'b', NULL, NULL, 2), (1, 'c', NULL, NULL, 3); DELETE $.t WHERE id = 3; INSERT $.child VALUES (1); UPDATE $.t SET parent = 1;
ALTER TABLE $.t SET (LOCK_ESCALATION = DISABLE); ALTER TABLE $.t ENABLE CHANGE_TRACKING WITH (TRACK_COLUMNS_UPDATED = ON);
EXEC sys.sp_tableoption N'$.t', N'table lock on bulk load', 1;
GRANT SELECT ON $.t TO u_@ WITH GRANT OPTION; GRANT SELECT ON $.t TO v_@ AS u_@; DENY UPDATE (l) ON $.t TO u_@; GRANT UPDATE (a) ON $.t TO v_@;
EXEC sys.sp_addextendedproperty N'p', 1, N'SCHEMA', N'$', N'TABLE', N't'; EXEC sys.sp_addextendedproperty N'p', 1, N'SCHEMA', N'$', N'TABLE', N't', N'COLUMN', N'a'; EXEC sys.sp_addextendedproperty N'p', 1, N'SCHEMA', N'$', N'TABLE', N't', N'INDEX', N'ix';
GO
CREATE RULE $.r AS @x > 0
GO
CREATE DEFAULT $.d AS 1
GO
EXEC sys.sp_bindrule N'$.r', N'$.t.a'; EXEC sys.sp_bindefault N'$.d', N'$.t.a';
GO
CREATE TRIGGER $.tr ON $.t AFTER INSERT, UPDATE AS RETURN
GO
CREATE TRIGGER $.tr2 ON $.t AFTER INSERT AS RETURN
GO
EXEC sys.sp_settriggerorder N'$.tr2', N'First', N'INSERT'; DISABLE TRIGGER $.tr ON $.t;
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT id, a FROM $.t
GO
CREATE UNIQUE CLUSTERED INDEX cx ON $.v (id); CREATE INDEX nx ON $.v (a); GRANT SELECT ON $.v TO u_@;
GO
CREATE VIEW $.stars AS SELECT * FROM $.t
GO
CREATE FUNCTION $.p (@a int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS one WHERE @a = 1
GO
CREATE SECURITY POLICY $.s ADD FILTER PREDICATE $.p(id) ON $.filtered;
-- @to
CREATE USER u_@ WITHOUT LOGIN; CREATE USER v_@ WITHOUT LOGIN;
CREATE TABLE $.o (id int NOT NULL CONSTRAINT pko PRIMARY KEY); CREATE TABLE $.filtered (z int NULL, id int NOT NULL, m varchar(20) MASKED WITH (FUNCTION = 'email()') NULL);
CREATE TABLE $.t (n int NOT NULL CONSTRAINT dfn DEFAULT 7, id bigint IDENTITY (1, 1) NOT NULL, a int NULL CONSTRAINT fk REFERENCES $.o (id), z varchar(20) COLLATE Latin1_General_BIN2 NOT NULL CONSTRAINT df DEFAULT 'y' CONSTRAINT uq UNIQUE,
	m varchar(20) NULL, s int SPARSE NULL, parent bigint NULL, g uniqueidentifier ROWGUIDCOL NULL, c AS a + n, r rowversion, CONSTRAINT pk PRIMARY KEY (id), CONSTRAINT self FOREIGN KEY (parent) REFERENCES $.t (id), CONSTRAINT ck CHECK (a > 0), CONSTRAINT ckd CHECK (a > 1));
ALTER TABLE $.t NOCHECK CONSTRAINT ckd; CREATE TABLE $.child (id bigint NULL CONSTRAINT fkc REFERENCES $.t (id) ON DELETE CASCADE);
CREATE INDEX ix ON $.t (a) INCLUDE (z) WHERE a > 0; CREATE INDEX idle ON $.t (s); CREATE INDEX ic ON $.t (c); ALTER INDEX idle ON $.t DISABLE; CREATE STATISTICS st ON $.t (n, s);
ALTER TABLE $.t SET (LOCK_ESCALATION = AUTO); ALTER TABLE $.t ENABLE CHANGE_TRACKING WITH (TRACK_COLUMNS_UPDATED = ON);
GRANT SELECT ON $.t TO u_@ WITH GRANT OPTION; GRANT SELECT ON $.t TO v_@ AS u_@; GRANT UPDATE (a) ON $.t TO v_@;
EXEC sys.sp_addextendedproperty N'p', 1, N'SCHEMA', N'$', N'TABLE', N't'; EXEC sys.sp_addextendedproperty N'p', 1, N'SCHEMA', N'$', N'TABLE', N't', N'COLUMN', N'a'; EXEC sys.sp_addextendedproperty N'p', 1, N'SCHEMA', N'$', N'TABLE', N't', N'INDEX', N'ix';
GO
CREATE RULE $.r AS @x > 0
GO
CREATE DEFAULT $.d AS 1
GO
EXEC sys.sp_bindrule N'$.r', N'$.t.a'; EXEC sys.sp_bindefault N'$.d', N'$.t.a';
GO
CREATE TRIGGER $.tr ON $.t AFTER INSERT, UPDATE AS RETURN
GO
CREATE TRIGGER $.tr2 ON $.t AFTER INSERT AS RETURN
GO
EXEC sys.sp_settriggerorder N'$.tr2', N'First', N'INSERT'; DISABLE TRIGGER $.tr ON $.t;
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT id, a FROM $.t
GO
CREATE UNIQUE CLUSTERED INDEX cx ON $.v (id); CREATE INDEX nx ON $.v (a); GRANT SELECT ON $.v TO u_@;
GO
CREATE VIEW $.stars AS SELECT * FROM $.t
GO
CREATE FUNCTION $.p (@a int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS one WHERE @a = 1
GO
CREATE SECURITY POLICY $.s ADD FILTER PREDICATE $.p(id) ON $.filtered;
-- @case a versioned table made anew, and its history
-- @anew
-- @check SELECT CONCAT(id, ' ', z, ' ', f, ' ', u) FROM $.t FOR SYSTEM_TIME ALL ORDER BY f, u
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, z int NULL, f datetime2 GENERATED ALWAYS AS ROW START HIDDEN NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
INSERT $.t (id, z) VALUES (1, 1), (2, 2);
GO
UPDATE $.t SET z = 3 WHERE id = 1; DELETE $.t WHERE id = 2;
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT id FROM $.t
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a int NULL, z int NULL, f datetime2 GENERATED ALWAYS AS ROW START HIDDEN NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT id FROM $.t
-- @case a versioned table with a type that is replaced
CREATE TYPE $.alias FROM varchar(10) NULL;
GO
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a $.alias NULL, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
INSERT $.t (id, a) VALUES (1, 'x'); UPDATE $.t SET a = 'y';
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT a FROM $.t
-- @to
CREATE TYPE $.alias FROM varchar(20) NULL;
GO
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a $.alias NULL, f datetime2 GENERATED ALWAYS AS ROW START NOT NULL, u datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, u)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = $.h));
GO
CREATE VIEW $.v WITH SCHEMABINDING AS SELECT a FROM $.t
-- @case types and XML schemas of columns, with what is on them
CREATE TYPE $.alias FROM varchar(10) NOT NULL; CREATE TYPE $.guid FROM uniqueidentifier NOT NULL; CREATE TYPE $.num FROM decimal(5, 0) NOT NULL;
CREATE XML SCHEMA COLLECTION $.x AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema" targetNamespace="a"><xsd:element name="e"/></xsd:schema>';
GO
CREATE TABLE $.t (id $.num IDENTITY NOT NULL CONSTRAINT pk PRIMARY KEY, a $.alias NOT NULL CONSTRAINT df DEFAULT 'a' CONSTRAINT ck CHECK (a <> ''), g $.guid ROWGUIDCOL NOT NULL, x xml(DOCUMENT $.x) NULL, b $.alias NOT NULL, l AS LEN(a));
CREATE INDEX ix ON $.t (a, l); CREATE PRIMARY XML INDEX px ON $.t (x); CREATE TABLE $.c (id $.num NOT NULL CONSTRAINT fk REFERENCES $.t (id));
INSERT $.t (a, g, x, b) VALUES ('x', 'B2D3F2F4-0D1B-4A51-8D2C-6F1D2C3B4A59', '<e xmlns="a"/>', ''); INSERT $.c VALUES (1);
GO
CREATE RULE $.r AS @x <> ''
GO
CREATE DEFAULT $.d AS 'd'
GO
EXEC sys.sp_bindrule N'$.r', N'$.alias', N'futureonly'; EXEC sys.sp_bindefault N'$.d', N'$.t.b'; EXEC sys.sp_bindrule N'$.r', N'$.t.b';
GO
CREATE VIEW $.v AS SELECT a, x FROM $.t
GO
CREATE VIEW $.w AS SELECT * FROM $.v
GO
CREATE FUNCTION $.i (@a int) RETURNS TABLE AS RETURN SELECT a FROM $.w
-- @to
CREATE TYPE $.alias FROM varchar(30) NULL; CREATE TYPE $.guid FROM uniqueidentifier NULL; CREATE TYPE $.num FROM decimal(9, 0) NULL;
CREATE XML SCHEMA COLLECTION $.x AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema" targetNamespace="a"><xsd:element name="e"/><xsd:element name="other"/></xsd:schema>';
GO
CREATE TABLE $.t (id $.num IDENTITY NOT NULL CONSTRAINT pk PRIMARY KEY, a $.alias NOT NULL CONSTRAINT df DEFAULT 'a' CONSTRAINT ck CHECK (a <> ''), g $.guid ROWGUIDCOL NOT NULL, x xml(DOCUMENT $.x) NULL, b $.alias NOT NULL, l AS LEN(a));
CREATE INDEX ix ON $.t (a, l); CREATE PRIMARY XML INDEX px ON $.t (x); CREATE TABLE $.c (id $.num NOT NULL CONSTRAINT fk REFERENCES $.t (id));
GO
CREATE RULE $.r AS @x <> ''
GO
CREATE DEFAULT $.d AS 'd'
GO
EXEC sys.sp_bindrule N'$.r', N'$.alias', N'futureonly'; EXEC sys.sp_bindefault N'$.d', N'$.t.b'; EXEC sys.sp_bindrule N'$.r', N'$.t.b';
GO
CREATE VIEW $.v AS SELECT a, x FROM $.t
GO
CREATE VIEW $.w AS SELECT * FROM $.v
GO
CREATE FUNCTION $.i (@a int) RETURNS TABLE AS RETURN SELECT a FROM $.w
-- @case a type that is replaced, of a table made anew
-- @anew both
CREATE TYPE $.alias FROM varchar(10) NOT NULL; CREATE TYPE $.other FROM int NULL;
CREATE XML SCHEMA COLLECTION $.x AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema" targetNamespace="a"><xsd:element name="e"/></xsd:schema>';
GO
CREATE FUNCTION $.f (@a int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN @a END
GO
CREATE RULE $.r AS @x <> ''
GO
EXEC sys.sp_bindrule N'$.r', N'$.other', N'futureonly';
GO
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, a $.alias NOT NULL, c AS $.f(id), l AS LEN(a), x xml($.x) NULL, o $.other NULL); CREATE INDEX ix ON $.t (a);
INSERT $.t (id, a, x, o) VALUES (1, 'x', '<e xmlns="a"/>', 1);
-- @to
CREATE TYPE $.alias FROM varchar(30) NOT NULL; CREATE TYPE $.other FROM int NULL;
CREATE XML SCHEMA COLLECTION $.x AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema" targetNamespace="a"><xsd:element name="e"/><xsd:element name="other"/></xsd:schema>';
GO
CREATE FUNCTION $.f (@a int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN @a + 1 END
GO
CREATE RULE $.r AS @x <> ''
GO
EXEC sys.sp_bindrule N'$.r', N'$.other', N'futureonly';
GO
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, n int NULL, a $.alias NOT NULL, c AS $.f(id), l AS LEN(a), x xml($.x) NULL, o $.other NULL); CREATE INDEX ix ON $.t (a);
-- @case a partition function of tables and indexes, and the type of their column
-- @anew both
-- @check SELECT CONCAT(OBJECT_NAME(object_id), ' ', SUM(rows)) FROM sys.partitions WHERE OBJECT_SCHEMA_NAME(object_id) = '$' AND index_id < 2 GROUP BY object_id ORDER BY 1
CREATE TYPE $.alias FROM int NOT NULL;
GO
CREATE PARTITION FUNCTION f_@ (int) AS RANGE LEFT FOR VALUES (10, 20); CREATE PARTITION SCHEME s_@ AS PARTITION f_@ TO (one, two, one);
CREATE TABLE $.heap (id int NOT NULL, x varchar(max) NULL) ON s_@ (id) WITH (DATA_COMPRESSION = PAGE ON PARTITIONS (1)); INSERT $.heap VALUES (1, 'x'), (11, 'y');
CREATE TABLE $.pk (id int IDENTITY NOT NULL CONSTRAINT pkk PRIMARY KEY ON s_@ (id), a AS id * 2, b int NULL); INSERT $.pk (b) VALUES (1), (2); DELETE $.pk WHERE id = 2;
CREATE TABLE $.al (id $.alias NOT NULL, b int NULL) ON s_@ (id); INSERT $.al VALUES (1, 1);
CREATE TABLE $.ix (id int NOT NULL CONSTRAINT pki PRIMARY KEY, b int NULL); CREATE INDEX ix ON $.ix (b) ON s_@ (b); INSERT $.ix VALUES (1, 1);
CREATE TABLE $.both (id int NOT NULL, z int NULL) ON s_@ (id); CREATE INDEX nx ON $.both (z); INSERT $.both VALUES (1, 1);
CREATE TABLE $.mid (id int NOT NULL CONSTRAINT pkm PRIMARY KEY ON [PRIMARY], z int NULL); CREATE INDEX nx ON $.mid (z) ON s_@ (z); INSERT $.mid VALUES (1, 1);
-- @to
CREATE TYPE $.alias FROM int NULL;
GO
CREATE PARTITION FUNCTION f_@ (int) AS RANGE RIGHT FOR VALUES (10, 20, 30); CREATE PARTITION SCHEME s_@ AS PARTITION f_@ TO (two, two, one, one);
CREATE TABLE $.heap (id int NOT NULL, x varchar(max) NULL) ON s_@ (id) WITH (DATA_COMPRESSION = PAGE ON PARTITIONS (2));
CREATE TABLE $.pk (id int IDENTITY NOT NULL CONSTRAINT pkk PRIMARY KEY ON s_@ (id), a AS id * 2, b int NULL);
CREATE TABLE $.al (id $.alias NOT NULL, b int NULL) ON s_@ (id);
CREATE TABLE $.ix (id int NOT NULL CONSTRAINT pki PRIMARY KEY, b int NULL); CREATE INDEX ix ON $.ix (b) ON s_@ (b);
CREATE TABLE $.both (id int NOT NULL, n int NULL, z int NULL) ON s_@ (id); CREATE INDEX nx ON $.both (z);
CREATE TABLE $.mid (id int NOT NULL CONSTRAINT pkm PRIMARY KEY ON [PRIMARY], n int NULL, z int NULL); CREATE INDEX nx ON $.mid (z) ON s_@ (z);
-- @case a table in memory made anew
-- @anew both
-- @memory
CREATE TABLE $.t (id int IDENTITY NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED, z varchar(10) NOT NULL CONSTRAINT df DEFAULT 'x', INDEX iz (z)) WITH (MEMORY_OPTIMIZED = ON);
CREATE TABLE $.c (id int NOT NULL CONSTRAINT pkc PRIMARY KEY NONCLUSTERED, t int NULL CONSTRAINT fk REFERENCES $.t (id)) WITH (MEMORY_OPTIMIZED = ON); CREATE TABLE $.disk (id int NOT NULL CONSTRAINT pkd PRIMARY KEY, a int NULL);
INSERT $.t (z) VALUES ('a'), ('b'); INSERT $.c VALUES (1, 1); INSERT $.disk VALUES (1, 1);
GO
CREATE PROCEDURE $.p WITH NATIVE_COMPILATION, SCHEMABINDING AS BEGIN ATOMIC WITH (TRANSACTION ISOLATION LEVEL = SNAPSHOT, LANGUAGE = N'us_english') SELECT id FROM $.t END
-- @to
CREATE TABLE $.t (id int IDENTITY NOT NULL CONSTRAINT pk PRIMARY KEY NONCLUSTERED, n int NOT NULL CONSTRAINT dn DEFAULT 1, z varchar(10) NOT NULL CONSTRAINT df DEFAULT 'x', INDEX iz (z)) WITH (MEMORY_OPTIMIZED = ON);
CREATE TABLE $.c (id int NOT NULL CONSTRAINT pkc PRIMARY KEY NONCLUSTERED, t int NULL CONSTRAINT fk REFERENCES $.t (id)) WITH (MEMORY_OPTIMIZED = ON); CREATE TABLE $.disk (id int NOT NULL CONSTRAINT pkd PRIMARY KEY NONCLUSTERED, a int NULL) WITH (MEMORY_OPTIMIZED = ON);
GO
CREATE PROCEDURE $.p WITH NATIVE_COMPILATION, SCHEMABINDING AS BEGIN ATOMIC WITH (TRANSACTION ISOLATION LEVEL = SNAPSHOT, LANGUAGE = N'us_english') SELECT id FROM $.t END
-- @case without ANSI_NULLS
-- @anew both
SET ANSI_NULLS OFF
GO
CREATE TABLE $.t (id int NOT NULL, z int NULL)
GO
SET ANSI_NULLS ON; INSERT $.t VALUES (1, NULL)
-- @to
SET ANSI_NULLS OFF
GO
CREATE TABLE $.t (z int NULL, id int NOT NULL)
GO
SET ANSI_NULLS ON
-- @case message type: validation, owner, with what is on it
CREATE USER u_@ WITHOUT LOGIN; CREATE USER v_@ WITHOUT LOGIN;
CREATE XML SCHEMA COLLECTION $.x AS N'<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="a" type="xs:int"/></xs:schema>';
CREATE MESSAGE TYPE m_@ VALIDATION = NONE; CREATE MESSAGE TYPE n_@ AUTHORIZATION u_@ VALIDATION = WELL_FORMED_XML; CREATE CONTRACT k_@ (m_@ SENT BY ANY, n_@ SENT BY TARGET);
GRANT ALTER ON MESSAGE TYPE::n_@ TO v_@;
EXEC sp_addextendedproperty 'p', 'v', 'MESSAGE TYPE', 'n_@';
-- @to
CREATE USER u_@ WITHOUT LOGIN; CREATE USER v_@ WITHOUT LOGIN;
CREATE XML SCHEMA COLLECTION $.x AS N'<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="a" type="xs:int"/></xs:schema>';
CREATE MESSAGE TYPE m_@ VALIDATION = VALID_XML WITH SCHEMA COLLECTION $.x; CREATE MESSAGE TYPE n_@ AUTHORIZATION v_@ VALIDATION = EMPTY; CREATE CONTRACT k_@ (m_@ SENT BY ANY, n_@ SENT BY TARGET);
GRANT ALTER ON MESSAGE TYPE::n_@ TO u_@;
EXEC sp_addextendedproperty 'p', 'w', 'MESSAGE TYPE', 'n_@';
-- @case message types whose schema collection is made anew: one stays, one is altered, one goes
CREATE XML SCHEMA COLLECTION $.x AS N'<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="a" type="xs:int"/></xs:schema>';
GO
CREATE MESSAGE TYPE m_@ VALIDATION = VALID_XML WITH SCHEMA COLLECTION $.x; CREATE MESSAGE TYPE n_@ VALIDATION = VALID_XML WITH SCHEMA COLLECTION $.x; CREATE MESSAGE TYPE o_@ VALIDATION = VALID_XML WITH SCHEMA COLLECTION $.x;
CREATE CONTRACT k_@ (m_@ SENT BY ANY);
CREATE TABLE $.t (id int NOT NULL, d xml ($.x) NULL);
-- @to
CREATE XML SCHEMA COLLECTION $.x AS N'<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="b" type="xs:int"/></xs:schema>';
GO
CREATE MESSAGE TYPE m_@ VALIDATION = VALID_XML WITH SCHEMA COLLECTION $.x; CREATE MESSAGE TYPE n_@ VALIDATION = WELL_FORMED_XML;
CREATE CONTRACT k_@ (m_@ SENT BY ANY);
CREATE TABLE $.t (id int NOT NULL, d xml ($.x) NULL);
-- @case contract: other messages, with a service, a priority and a permission that stay; the conversation stays too
-- @check SELECT CONVERT(varchar(40), e.conversation_handle) FROM sys.conversation_endpoints e JOIN sys.services s ON s.service_id = e.service_id WHERE s.name = 's_@'
CREATE USER u_@ WITHOUT LOGIN;
CREATE QUEUE $.q;
CREATE MESSAGE TYPE m_@ VALIDATION = NONE; CREATE CONTRACT k_@ (m_@ SENT BY INITIATOR); CREATE CONTRACT other_@ (m_@ SENT BY ANY);
CREATE SERVICE s_@ ON QUEUE $.q (k_@, other_@);
CREATE BROKER PRIORITY p_@ FOR CONVERSATION SET (CONTRACT_NAME = k_@, LOCAL_SERVICE_NAME = s_@, PRIORITY_LEVEL = 7);
GRANT ALTER ON CONTRACT::k_@ TO u_@; GRANT SEND ON SERVICE::s_@ TO u_@;
EXEC sp_addextendedproperty 'p', 'v', 'CONTRACT', 'k_@';
DECLARE @h uniqueidentifier; BEGIN DIALOG @h FROM SERVICE s_@ TO SERVICE 'away' ON CONTRACT other_@ WITH ENCRYPTION = OFF;
-- @to
CREATE USER u_@ WITHOUT LOGIN;
CREATE QUEUE $.q;
CREATE MESSAGE TYPE m_@ VALIDATION = NONE; CREATE MESSAGE TYPE new_@; CREATE CONTRACT k_@ (m_@ SENT BY ANY, new_@ SENT BY TARGET, [DEFAULT] SENT BY ANY); CREATE CONTRACT other_@ (m_@ SENT BY ANY);
CREATE SERVICE s_@ ON QUEUE $.q (k_@, other_@);
CREATE BROKER PRIORITY p_@ FOR CONVERSATION SET (CONTRACT_NAME = k_@, LOCAL_SERVICE_NAME = s_@, PRIORITY_LEVEL = 7);
GRANT ALTER ON CONTRACT::k_@ TO u_@; GRANT SEND ON SERVICE::s_@ TO u_@;
EXEC sp_addextendedproperty 'p', 'v', 'CONTRACT', 'k_@';
DECLARE @h uniqueidentifier; BEGIN DIALOG @h FROM SERVICE s_@ TO SERVICE 'away' ON CONTRACT other_@ WITH ENCRYPTION = OFF;
-- @case contract: other messages and owner, and all on it others
CREATE USER u_@ WITHOUT LOGIN; CREATE USER v_@ WITHOUT LOGIN;
CREATE QUEUE $.q;
CREATE MESSAGE TYPE m_@; CREATE CONTRACT k_@ AUTHORIZATION u_@ (m_@ SENT BY INITIATOR); CREATE CONTRACT other_@ (m_@ SENT BY ANY);
CREATE SERVICE s_@ ON QUEUE $.q (k_@); CREATE SERVICE gone_@ ON QUEUE $.q (k_@);
CREATE BROKER PRIORITY p_@ FOR CONVERSATION SET (CONTRACT_NAME = k_@, LOCAL_SERVICE_NAME = s_@, PRIORITY_LEVEL = 7);
GRANT ALTER ON CONTRACT::k_@ TO v_@;
EXEC sp_addextendedproperty 'p', 'v', 'CONTRACT', 'k_@';
-- @to
CREATE USER u_@ WITHOUT LOGIN; CREATE USER v_@ WITHOUT LOGIN;
CREATE QUEUE $.q;
CREATE MESSAGE TYPE m_@; CREATE CONTRACT k_@ AUTHORIZATION v_@ (m_@ SENT BY ANY); CREATE CONTRACT other_@ (m_@ SENT BY ANY);
CREATE SERVICE s_@ ON QUEUE $.q (other_@);
CREATE BROKER PRIORITY p_@ FOR CONVERSATION SET (CONTRACT_NAME = other_@, LOCAL_SERVICE_NAME = s_@, PRIORITY_LEVEL = 7);
GRANT CONTROL ON CONTRACT::k_@ TO u_@;
EXEC sp_addextendedproperty 'p', 'w', 'CONTRACT', 'k_@';
-- @case contract, service and queue go, or come
CREATE QUEUE $.q; CREATE MESSAGE TYPE m_@; CREATE CONTRACT k_@ (m_@ SENT BY ANY); CREATE SERVICE s_@ ON QUEUE $.q (k_@);
CREATE BROKER PRIORITY p_@ FOR CONVERSATION SET (CONTRACT_NAME = k_@, LOCAL_SERVICE_NAME = s_@);
CREATE USER u_@ WITHOUT LOGIN; CREATE REMOTE SERVICE BINDING b_@ TO SERVICE 'x_@' WITH USER = u_@; CREATE APPLICATION ROLE a_@ WITH PASSWORD = 'not-A-secret-1', DEFAULT_SCHEMA = [$];
GO
CREATE PROCEDURE $.p AS RECEIVE * FROM $.q;
GO
CREATE VIEW $.v AS SELECT status FROM $.q;
-- @to
SELECT 1 AS one;
-- @case service: another queue, contracts, owner
CREATE USER u_@ WITHOUT LOGIN;
CREATE QUEUE $.q; CREATE QUEUE $.r; CREATE CONTRACT k_@ ([DEFAULT] SENT BY ANY); CREATE CONTRACT l_@ ([DEFAULT] SENT BY ANY);
CREATE SERVICE s_@ ON QUEUE $.q (k_@, [DEFAULT]); CREATE SERVICE t_@ ON QUEUE $.q;
GRANT SEND ON SERVICE::s_@ TO public;
-- @to
CREATE USER u_@ WITHOUT LOGIN;
CREATE QUEUE $.q; CREATE QUEUE $.r; CREATE CONTRACT k_@ ([DEFAULT] SENT BY ANY); CREATE CONTRACT l_@ ([DEFAULT] SENT BY ANY);
CREATE SERVICE s_@ AUTHORIZATION u_@ ON QUEUE $.r (l_@); CREATE SERVICE t_@ ON QUEUE $.q ([DEFAULT], l_@);
GRANT SEND ON SERVICE::s_@ TO public;
-- @case queue: options, procedure, filegroup
CREATE USER u_@ WITHOUT LOGIN; GRANT CONTROL ON SCHEMA::[$] TO u_@;
GO
CREATE PROCEDURE $.p AS RETURN 0;
GO
CREATE PROCEDURE $.r AS RETURN 1;
GO
CREATE QUEUE $.q; CREATE QUEUE $.a WITH ACTIVATION (PROCEDURE_NAME = $.p, MAX_QUEUE_READERS = 1, EXECUTE AS OWNER);
CREATE QUEUE $.b WITH RETENTION = ON, POISON_MESSAGE_HANDLING (STATUS = OFF) ON one; CREATE QUEUE $.d ON one;
CREATE QUEUE $.w WITH ACTIVATION (STATUS = OFF, PROCEDURE_NAME = $.p, MAX_QUEUE_READERS = 3, EXECUTE AS 'u_@');
GRANT RECEIVE ON $.q TO u_@;
-- @to
CREATE USER u_@ WITHOUT LOGIN; GRANT CONTROL ON SCHEMA::[$] TO u_@;
GO
CREATE PROCEDURE $.r AS RETURN 1;
GO
CREATE QUEUE $.q WITH STATUS = OFF, RETENTION = ON, ACTIVATION (STATUS = ON, PROCEDURE_NAME = $.r, MAX_QUEUE_READERS = 2, EXECUTE AS OWNER) ON two; CREATE QUEUE $.a;
CREATE QUEUE $.b; CREATE QUEUE $.d ON two;
CREATE QUEUE $.w WITH ACTIVATION (STATUS = ON, PROCEDURE_NAME = $.r, MAX_QUEUE_READERS = 4, EXECUTE AS OWNER);
GRANT ALTER ON $.q TO u_@;
-- @case remote service binding, and the user that it had goes; and two change places
CREATE USER u_@ WITHOUT LOGIN; CREATE USER w_@ WITHOUT LOGIN;
CREATE REMOTE SERVICE BINDING b_@ TO SERVICE 'x_@' WITH USER = u_@; CREATE REMOTE SERVICE BINDING d_@ AUTHORIZATION w_@ TO SERVICE 'y_@' WITH USER = w_@, ANONYMOUS = ON;
GRANT ALTER ON REMOTE SERVICE BINDING::d_@ TO public;
EXEC sp_addextendedproperty 'p', 'v', 'REMOTE SERVICE BINDING', 'b_@'; EXEC sp_addextendedproperty 'p', 'v', 'REMOTE SERVICE BINDING', 'd_@';
CREATE REMOTE SERVICE BINDING e_@ TO SERVICE 'e_@' WITH USER = w_@; CREATE REMOTE SERVICE BINDING f_@ TO SERVICE 'f_@' WITH USER = w_@;
-- @to
CREATE USER v_@ WITHOUT LOGIN; CREATE USER w_@ WITHOUT LOGIN;
CREATE REMOTE SERVICE BINDING b_@ TO SERVICE 'x_@' WITH USER = v_@, ANONYMOUS = ON; CREATE REMOTE SERVICE BINDING d_@ TO SERVICE 'y''_@' WITH USER = w_@, ANONYMOUS = ON;
GRANT ALTER ON REMOTE SERVICE BINDING::d_@ TO public;
EXEC sp_addextendedproperty 'p', 'v', 'REMOTE SERVICE BINDING', 'b_@'; EXEC sp_addextendedproperty 'p', 'v', 'REMOTE SERVICE BINDING', 'd_@';
CREATE REMOTE SERVICE BINDING e_@ TO SERVICE 'f_@' WITH USER = w_@; CREATE REMOTE SERVICE BINDING f_@ TO SERVICE 'e_@' WITH USER = w_@;
-- @case priorities swapped, and one renamed
CREATE QUEUE $.q; CREATE SERVICE s_@ ON QUEUE $.q; CREATE SERVICE t_@ ON QUEUE $.q;
CREATE BROKER PRIORITY p_@ FOR CONVERSATION SET (LOCAL_SERVICE_NAME = s_@, PRIORITY_LEVEL = 1); CREATE BROKER PRIORITY q_@ FOR CONVERSATION SET (LOCAL_SERVICE_NAME = t_@, PRIORITY_LEVEL = 1);
CREATE BROKER PRIORITY old_@ FOR CONVERSATION SET (LOCAL_SERVICE_NAME = t_@, REMOTE_SERVICE_NAME = 'x');
-- @to
CREATE QUEUE $.q; CREATE SERVICE s_@ ON QUEUE $.q; CREATE SERVICE t_@ ON QUEUE $.q;
CREATE BROKER PRIORITY p_@ FOR CONVERSATION SET (LOCAL_SERVICE_NAME = t_@, PRIORITY_LEVEL = 1); CREATE BROKER PRIORITY q_@ FOR CONVERSATION SET (LOCAL_SERVICE_NAME = s_@, PRIORITY_LEVEL = 9);
CREATE BROKER PRIORITY new_@ FOR CONVERSATION SET (LOCAL_SERVICE_NAME = t_@, REMOTE_SERVICE_NAME = 'x');
-- @case application role, its schema and what is on it
CREATE APPLICATION ROLE a_@ WITH PASSWORD = 'not-A-secret-1'; CREATE APPLICATION ROLE b_@ WITH PASSWORD = 'not-A-secret-1', DEFAULT_SCHEMA = [$];
CREATE TABLE $.t (id int NULL); GRANT SELECT ON $.t TO a_@;
-- @to
CREATE APPLICATION ROLE a_@ WITH PASSWORD = 'not-A-secret-2', DEFAULT_SCHEMA = [$]; CREATE APPLICATION ROLE b_@ WITH PASSWORD = 'not-A-secret-2';
CREATE TABLE $.t (id int NULL); GRANT INSERT ON $.t TO a_@; GRANT ALTER ON APPLICATION ROLE::b_@ TO a_@;
-- @case selective XML index: paths, and its secondary ones
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, x xml NULL, y xml NULL);
CREATE SELECTIVE XML INDEX sxi ON $.t (x) FOR (one = '/a/b' AS SQL int, two = '/a/c' AS XQUERY 'xs:string' MAXLENGTH(10) SINGLETON);
CREATE XML INDEX sec ON $.t (x) USING XML INDEX sxi FOR (one); CREATE SELECTIVE XML INDEX other ON $.t (y) FOR (one = '/a');
INSERT $.t VALUES (1, '<a><b>1</b><c>x</c></a>', NULL);
-- @to
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, x xml NULL, y xml NULL);
CREATE SELECTIVE XML INDEX sxi ON $.t (x) WITH XMLNAMESPACES ('urn:a' AS n) FOR (one = '/a/b' AS SQL bigint, three = '/a/n:d') WITH (PAD_INDEX = ON, FILLFACTOR = 70);
CREATE XML INDEX sec ON $.t (x) USING XML INDEX sxi FOR (one); CREATE SELECTIVE XML INDEX renamed ON $.t (y) FOR (one = '/a');
-- @case selective XML index around other changes of its table, and disabled
CREATE TABLE $.t (id int NOT NULL CONSTRAINT pk PRIMARY KEY, x xml NULL);
CREATE SELECTIVE XML INDEX sxi ON $.t (x) FOR (one = '/a/b' AS SQL int); CREATE XML INDEX sec ON $.t (x) USING XML INDEX sxi FOR (one);
INSERT $.t VALUES (1, '<a><b>1</b></a>');
-- @to
CREATE TABLE $.t (id bigint NOT NULL CONSTRAINT pk PRIMARY KEY, x xml NULL);
CREATE SELECTIVE XML INDEX sxi ON $.t (x) FOR (one = '/a/b' AS SQL int); CREATE XML INDEX sec ON $.t (x) USING XML INDEX sxi FOR (one); ALTER INDEX sec ON $.t DISABLE;
-- @case sensitivity classifications
-- @since 15
CREATE TABLE $.t (id int NOT NULL, a int NULL, b varchar(10) NULL, c int NULL, d int NULL);
ADD SENSITIVITY CLASSIFICATION TO $.t.a WITH (LABEL = 'one', LABEL_ID = 'i', INFORMATION_TYPE = 'n', INFORMATION_TYPE_ID = 'j', RANK = LOW); ADD SENSITIVITY CLASSIFICATION TO $.t.b WITH (LABEL = 'it''s');
ADD SENSITIVITY CLASSIFICATION TO $.t.c WITH (LABEL = 'gone');
INSERT $.t VALUES (1, 2, 'x', 3, 4);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL, b varchar(20) NULL, c int NULL, d int NULL, e int NULL);
ADD SENSITIVITY CLASSIFICATION TO $.t.a WITH (INFORMATION_TYPE = 'n', RANK = NONE); ADD SENSITIVITY CLASSIFICATION TO $.t.b WITH (LABEL = 'it''s');
ADD SENSITIVITY CLASSIFICATION TO $.t.d WITH (LABEL = 'new', RANK = CRITICAL); ADD SENSITIVITY CLASSIFICATION TO $.t.e WITH (LABEL = 'added');
-- @case sensitivity classifications of a table that is made anew
-- @since 15
-- @anew
CREATE TABLE $.t (id int NOT NULL, a int NULL, b int NULL);
ADD SENSITIVITY CLASSIFICATION TO $.t.a WITH (LABEL = 'stays'); ADD SENSITIVITY CLASSIFICATION TO $.t.b WITH (LABEL = 'one', RANK = HIGH);
INSERT $.t VALUES (1, 2, 3);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL, m int NULL, b int NULL);
ADD SENSITIVITY CLASSIFICATION TO $.t.a WITH (LABEL = 'stays'); ADD SENSITIVITY CLASSIFICATION TO $.t.b WITH (LABEL = 'two'); ADD SENSITIVITY CLASSIFICATION TO $.t.m WITH (LABEL = 'm');
