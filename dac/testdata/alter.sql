-- Pairs of schemas with one change each: a batch after "-- @case name" makes the first, one after "-- @to" the second. $. is the schema
-- of the case. "-- @anew" says that the table would have to be made anew to get there, "-- @anew back" on the way back, "-- @anew both" both.
-- Other tests than that of the alterations can use them too.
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
-- @anew both
CREATE TABLE $.t (id int NOT NULL, z int NULL);
-- @to
CREATE TABLE $.t (id int NOT NULL, a int NULL, z int NULL);
-- @case column order
-- @anew both
CREATE TABLE $.t (id int NOT NULL, a int NULL, z int NULL);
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
CREATE TABLE $.t (id int NOT NULL, a int NULL);
-- @to
CREATE TABLE $.t (id int NOT NULL, a AS id + 1);
-- @case computed becomes stored
CREATE TABLE $.t (id int NOT NULL, a AS id + 1);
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
