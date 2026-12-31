-- Objects that need each other, named so that the order of their names is the wrong one.
CREATE USER a_owner WITHOUT LOGIN WITH DEFAULT_SCHEMA = b_schema;
CREATE USER z_owner WITHOUT LOGIN WITH DEFAULT_SCHEMA = a_owner;
CREATE ROLE a_role AUTHORIZATION z_owner;
CREATE ROLE b_role AUTHORIZATION a_role;
ALTER ROLE a_role ADD MEMBER b_role;
GO
CREATE SCHEMA b_schema AUTHORIZATION a_owner;
GO
CREATE SCHEMA a_owner AUTHORIZATION z_owner;
GO
-- A computed column whose function reads the table: only the function can wait.
CREATE FUNCTION dbo.z_twice (@a int) RETURNS int AS BEGIN RETURN (SELECT COUNT(*) FROM dbo.a_table) + @a END
GO
CREATE TABLE dbo.a_table (id int NOT NULL, b AS (dbo.z_twice(1)));
GO
CREATE FUNCTION dbo.z_bound (@a int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN @a * 2 END
GO
CREATE TABLE dbo.b_table (id int NOT NULL, b AS (dbo.z_bound(id)) PERSISTED, c int NULL CONSTRAINT a_df DEFAULT (dbo.z_bound(3)), CONSTRAINT a_ck CHECK (dbo.z_bound(c) > 0));
CREATE INDEX a_ix ON dbo.b_table (b);
GO
-- A function that reads the view that calls it.
CREATE VIEW dbo.a_view AS SELECT 1 AS one;
GO
CREATE FUNCTION dbo.z_reads () RETURNS int AS BEGIN RETURN (SELECT COUNT(*) FROM dbo.a_view) END
GO
CREATE SYNONYM dbo.a_synonym FOR dbo.z_reads;
GO
ALTER VIEW dbo.a_view AS SELECT dbo.a_synonym() AS one;
GO
CREATE VIEW dbo.z_view AS SELECT id FROM dbo.b_table;
GO
CREATE VIEW dbo.b_view AS SELECT id FROM dbo.z_view;
GO
-- Procedures in a circle, and a type that one takes.
CREATE TYPE dbo.z_type AS TABLE (id int NOT NULL);
GO
CREATE PROCEDURE dbo.a_proc @t dbo.z_type READONLY AS EXEC dbo.b_proc;
GO
CREATE PROCEDURE dbo.b_proc AS DECLARE @t dbo.z_type; EXEC dbo.a_proc @t;
GO
-- Foreign keys in a circle, one to a unique index, one to the table itself.
CREATE TABLE dbo.z_parent (id int NOT NULL CONSTRAINT z_pk PRIMARY KEY, u int NOT NULL, child int NULL);
CREATE UNIQUE INDEX z_ux ON dbo.z_parent (u);
CREATE TABLE dbo.a_child (id int NOT NULL CONSTRAINT z_uq UNIQUE, u int NULL CONSTRAINT a_fk_index REFERENCES dbo.z_parent (u), up int NULL CONSTRAINT a_fk_self REFERENCES dbo.a_child (id),
	x xml NULL, k int NOT NULL CONSTRAINT z_pk_child PRIMARY KEY);
ALTER TABLE dbo.z_parent ADD CONSTRAINT a_fk_circle FOREIGN KEY (child) REFERENCES dbo.a_child (id);
CREATE PRIMARY XML INDEX b_xml ON dbo.a_child (x);
CREATE XML INDEX a_xml ON dbo.a_child (x) USING XML INDEX b_xml FOR PATH;
GO
-- The indexes of a view, and modules that name one.
CREATE VIEW dbo.b_indexed WITH SCHEMABINDING AS SELECT id, u FROM dbo.z_parent;
GO
CREATE UNIQUE CLUSTERED INDEX z_cx ON dbo.b_indexed (id);
CREATE INDEX a_nc ON dbo.b_indexed (u);
GO
CREATE VIEW dbo.a_expand AS SELECT u FROM dbo.b_indexed WITH (NOEXPAND);
GO
CREATE VIEW dbo.a_hint AS SELECT u FROM dbo.z_parent WITH (INDEX (z_ux));
GO
-- Disabled: the clustered index takes the others with it.
CREATE TABLE dbo.a_off (id int NOT NULL, a int NULL);
CREATE CLUSTERED INDEX b_cx ON dbo.a_off (id);
CREATE INDEX a_ix ON dbo.a_off (a);
CREATE INDEX c_ix ON dbo.a_off (a);
ALTER INDEX b_cx ON dbo.a_off DISABLE;
GO
-- What waits for the period of a temporal table, and what is on that.
CREATE TABLE dbo.z_temporal (id int NOT NULL CONSTRAINT z_pk_temporal PRIMARY KEY, f datetime2 GENERATED ALWAYS AS ROW START HIDDEN NOT NULL, t datetime2 GENERATED ALWAYS AS ROW END HIDDEN NOT NULL,
	PERIOD FOR SYSTEM_TIME (f, t)) WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = dbo.a_history));
GO
CREATE FUNCTION dbo.z_then (@id int) RETURNS int AS BEGIN RETURN (SELECT COUNT(*) FROM dbo.z_temporal FOR SYSTEM_TIME ALL WHERE id = @id) END
GO
CREATE TABLE dbo.a_calls (id int NOT NULL CONSTRAINT a_df_then DEFAULT (dbo.z_then(1)), CONSTRAINT a_ck_then CHECK (dbo.z_then(id) >= 0));
GO
CREATE VIEW dbo.y_star AS SELECT * FROM dbo.z_temporal;
GO
CREATE VIEW dbo.a_star AS SELECT id FROM dbo.y_star;
GO
CREATE TRIGGER dbo.a_trigger ON dbo.a_star INSTEAD OF INSERT AS EXEC dbo.b_proc;
GO
CREATE FUNCTION dbo.z_allow (@id int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS ok FROM dbo.z_temporal WHERE id = @id;
GO
CREATE SECURITY POLICY dbo.a_policy ADD FILTER PREDICATE dbo.z_allow(id) ON dbo.b_table WITH (STATE = ON);
GO
-- Grants that rest on others: b_user has its options from z_user, a_user from b_user.
CREATE USER a_user WITHOUT LOGIN;
CREATE USER b_user WITHOUT LOGIN;
CREATE USER z_user WITHOUT LOGIN;
GRANT SELECT ON dbo.z_parent TO z_user WITH GRANT OPTION;
GRANT SELECT ON dbo.z_parent TO b_user WITH GRANT OPTION AS z_user;
GRANT SELECT ON dbo.z_parent TO a_user AS b_user;
GRANT ALTER ON SCHEMA::b_schema TO z_user WITH GRANT OPTION;
GRANT ALTER ON SCHEMA::b_schema TO a_user AS z_user;
-- One on the table would take away those on the column.
GRANT SELECT ON dbo.a_child TO a_user;
DENY SELECT ON dbo.a_child (id) TO a_user;
GRANT UPDATE ON dbo.a_child (u) TO z_user WITH GRANT OPTION;
GRANT UPDATE ON dbo.a_child (u) TO a_user AS z_user;
GO
EXEC sys.sp_addextendedproperty N'p', 1, N'SCHEMA', N'dbo', N'VIEW', N'a_star', N'TRIGGER', N'a_trigger';
GO
