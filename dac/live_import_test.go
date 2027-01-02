//go:build livedb

package dac

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

// importInto imports file into a new database, dropped when t ends.
func (s *liveServer) importInto(t *testing.T, file, database string, o ImportOptions) (*ImportResult, error) {
	t.Helper()
	p, err := dacpac.Open(file, dacpac.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	s.session(t, database, "").Close() // which sees to the drop
	if _, err := s.db.ExecContext(t.Context(), "DROP DATABASE "+database); err != nil {
		t.Fatal(err)
	}
	return Import(t.Context(), s.smo, p, database, o)
}

// use is a connection of its own in a database that is there.
func (s *liveServer) use(t *testing.T, database string) *sql.Conn {
	t.Helper()
	c, err := s.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if _, err := c.ExecContext(t.Context(), "USE "+database); err != nil {
		t.Fatal(err)
	}
	return c
}

// same fails t for each difference between database and the packages of its source, but for the lines of the
// strict script in known.
func (s *liveServer) same(t *testing.T, dac, bac, database string, known ...string) {
	t.Helper()
	dir := t.TempDir()
	report := func(what string, diff []string, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: %v", what, err)
		}
		for _, d := range diff[:min(len(diff), 10)] {
			t.Errorf("%s: %.1000s", what, d)
		}
	}
	again := filepath.Join(dir, "again.dacpac")
	if err := s.tool.Extract(t.Context(), s.Server, database, again); err != nil {
		t.Fatal(err)
	}
	diff, err := s.tool.SchemaDiff(t.Context(), s.Server, dac, database)
	diff = slices.DeleteFunc(diff, func(d string) bool { return slices.Contains(known, d) })
	report("strict script", diff, err)
	a, err := oracle.ReadPart(dac, "model.xml")
	if err != nil {
		t.Fatal(err)
	}
	b, err := oracle.ReadPart(again, "model.xml")
	if err != nil {
		t.Fatal(err)
	}
	diff, err = oracle.ModelDiff(a, b)
	// Extract tells the last value of an identity only as far as there was a row.
	diff = slices.DeleteFunc(diff, func(d string) bool { return strings.Contains(d, "[dbo].[Ident_") })
	report("models", diff, err)
	rows := filepath.Join(dir, "again.bacpac")
	if err := s.tool.Export(t.Context(), s.Server, database, rows); err != nil {
		t.Fatal(err)
	}
	diff, err = oracle.RowsDiff(bac, rows, oracle.RowsOptions{})
	report("rows", diff, err)
}

// skipWithout skips what the test server of 2016 cannot have.
func (s *liveServer) skipWithout(t *testing.T, name string) {
	t.Helper()
	if (name == "fulltext" || name == "search") && s.major < 14 {
		t.Skip("it has no full-text search")
	}
}

// TestLiveImport imports the corpus: schema and rows are those of the source, also what
// Microsoft's own Import loses or fails on.
func TestLiveImport(t *testing.T) {
	t.Parallel()
	s := live(t)
	for _, name := range []string{"empty", "names", "schema", "types", "unimportable", "attributes", "fulltext", "memory"} {
		t.Run(name, func(t *testing.T) {
			s.skipWithout(t, name)
			t.Parallel()
			file := fmt.Sprintf("testdata/packages/%d/%s", s.major, name)
			_, m := openPackage(t, file+".bacpac")
			s.dropLogins(t, m)
			database := "gosmo_import_" + name
			got, err := s.importInto(t, file+".bacpac", database, ImportOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if !got.Created || got.Phase != ImportDone || len(got.Notes)+len(got.LeftOut) > 0 {
				t.Errorf("%+v", got)
			}
			s.same(t, file+".dacpac", file+".bacpac", database)
		})
	}
	if s.major > 13 {
		t.Run("from 2016", func(t *testing.T) {
			t.Parallel()
			const file, database = "testdata/packages/13/types.bacpac", "gosmo_import_old"
			if _, err := s.importInto(t, file, database, ImportOptions{MaxParallelism: 1}); err != nil {
				t.Fatal(err)
			}
			again := filepath.Join(t.TempDir(), "again.bacpac")
			if err := s.tool.Export(t.Context(), s.Server, database, again); err != nil {
				t.Fatal(err)
			}
			if diff, err := oracle.RowsDiff(file, again, oracle.RowsOptions{}); err != nil || len(diff) > 0 {
				t.Errorf("%v, %.1000s", err, diff)
			}
		})
	}
}

// What the corpus does not have: compression of the indexes that are disabled for the
// load, on partitions too; a foreign key to one of them; many files of one table, and of
// two under one indexed view; identities whose last rows are gone.
func TestLiveImportDetails(t *testing.T) {
	t.Parallel()
	s := live(t)
	const source, database = "gosmo_import_source", "gosmo_import_details"
	c := s.session(t, source, "")
	for _, q := range []string{
		`CREATE PARTITION FUNCTION pf (int) AS RANGE LEFT FOR VALUES (3000, 6000);
CREATE PARTITION SCHEME ps AS PARTITION pf ALL TO ([PRIMARY]);`,
		`CREATE TABLE dbo.Big (
	i int NOT NULL CONSTRAINT PK_Big PRIMARY KEY NONCLUSTERED WITH (DATA_COMPRESSION = PAGE), g int NOT NULL, x char(500) NOT NULL,
	CONSTRAINT CK_a CHECK (i > 0), CONSTRAINT CK_b CHECK (g < 1000), CONSTRAINT CK_c CHECK (x <> 'z'));
CREATE CLUSTERED INDEX CX ON dbo.Big (i) ON ps (i);
CREATE INDEX IX_part ON dbo.Big (g, i) INCLUDE (x) WITH (DATA_COMPRESSION = ROW ON PARTITIONS (1), DATA_COMPRESSION = PAGE ON PARTITIONS (3), FILLFACTOR = 60, STATISTICS_NORECOMPUTE = ON) ON ps (i);
CREATE NONCLUSTERED COLUMNSTORE INDEX CS ON dbo.Big (i, g) WITH (DATA_COMPRESSION = COLUMNSTORE_ARCHIVE, COMPRESSION_DELAY = 5) ON ps (i);
CREATE TABLE dbo.Side (i int NOT NULL CONSTRAINT FK_Side REFERENCES dbo.Big (i), g int NOT NULL, x char(500) NOT NULL);
CREATE TABLE dbo.NoRows (i int NULL CONSTRAINT FK_NoRows REFERENCES dbo.Big (i), j int NULL CONSTRAINT FK_not_trusted FOREIGN KEY REFERENCES dbo.Big (i));
ALTER TABLE dbo.NoRows WITH NOCHECK CHECK CONSTRAINT FK_not_trusted;`,
		`CREATE VIEW dbo.Totals WITH SCHEMABINDING AS SELECT b.g, COUNT_BIG(*) n FROM dbo.Big b JOIN dbo.Side s ON s.i = b.i GROUP BY b.g`,
		`CREATE UNIQUE CLUSTERED INDEX CX_Totals ON dbo.Totals (g)`,
		`INSERT dbo.Big WITH (TABLOCK) SELECT TOP (9000) ROW_NUMBER() OVER (ORDER BY (SELECT 1)), 0, 'x' FROM sys.all_columns a, sys.all_columns b;
UPDATE dbo.Big SET g = i % 7;
INSERT dbo.Side WITH (TABLOCK) SELECT i, g, x FROM dbo.Big;`,
		`CREATE TABLE dbo.Ident_Gone (i int IDENTITY(5,5) NOT NULL, v int NULL); INSERT dbo.Ident_Gone (v) VALUES (1), (2), (3); DELETE dbo.Ident_Gone WHERE i > 5;
CREATE TABLE dbo.Ident_Emptied (i int IDENTITY(1,3) NOT NULL, v int NULL); INSERT dbo.Ident_Emptied (v) VALUES (1), (2); DELETE dbo.Ident_Emptied;
CREATE TABLE dbo.Ident_Once (i int IDENTITY(1,3) NOT NULL, v int NULL); INSERT dbo.Ident_Once (v) VALUES (1); DELETE dbo.Ident_Once;
CREATE TABLE dbo.Ident_Down (i smallint IDENTITY(-1,-1) NOT NULL, v int NULL); INSERT dbo.Ident_Down (v) VALUES (1), (2), (2); DELETE dbo.Ident_Down WHERE i = -3;
CREATE TABLE dbo.Ident_NeverUsed (i int IDENTITY(3,1) NOT NULL, v int NULL);
CREATE TABLE dbo.Ident_Full (i tinyint IDENTITY(254,1) NOT NULL, v int NULL); INSERT dbo.Ident_Full (v) VALUES (1), (2); DELETE dbo.Ident_Full;`,
	} {
		if _, err := c.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	dir := t.TempDir()
	dac, bac := filepath.Join(dir, "s.dacpac"), filepath.Join(dir, "s.bacpac")
	if err := s.tool.Extract(t.Context(), s.Server, source, dac); err != nil {
		t.Fatal(err)
	}
	if err := s.tool.Export(t.Context(), s.Server, source, bac); err != nil {
		t.Fatal(err)
	}

	t.Run("equal", func(t *testing.T) {
		t.Parallel()
		database := database + "_equal"
		var last ImportProgress
		got, err := s.importInto(t, bac, database, ImportOptions{PreserveIdentityLastValues: true, SerialIndexes: true, Progress: func(p ImportProgress) { last = p }})
		if err != nil {
			t.Fatal(err)
		}
		if last.Phase != ImportDone || last.Rows != 18003 || last.Rows != got.Rows || last.Bytes != last.TotalBytes || last.Bytes == 0 {
			t.Errorf("%+v", last)
		}
		var compressed, next string
		if err := s.db.QueryRowContext(t.Context(), `SELECT (SELECT i.name + ' ' + p.data_compression_desc COLLATE DATABASE_DEFAULT + '; ' FROM `+database+`.sys.indexes i JOIN `+database+`.sys.partitions p
ON p.object_id = i.object_id AND p.index_id = i.index_id WHERE i.name IN ('PK_Big', 'IX_part', 'CS') ORDER BY i.name, p.partition_number FOR XML PATH(''))`).Scan(&compressed); err != nil {
			t.Fatal(err)
		}
		if want := strings.Repeat("CS COLUMNSTORE_ARCHIVE; ", 3) + "IX_part ROW; IX_part NONE; IX_part PAGE; PK_Big PAGE; "; compressed != want {
			t.Errorf("compression: %s", compressed)
		}
		s.same(t, dac, bac, database)
		c := s.use(t, database)
		if err := c.QueryRowContext(t.Context(), `DECLARE @t TABLE (n int IDENTITY, i int);
INSERT dbo.Ident_Gone (v) OUTPUT inserted.i INTO @t VALUES (0); INSERT dbo.Ident_Emptied (v) OUTPUT inserted.i INTO @t VALUES (0); INSERT dbo.Ident_Once (v) OUTPUT inserted.i INTO @t VALUES (0);
INSERT dbo.Ident_Down (v) OUTPUT inserted.i INTO @t VALUES (0); INSERT dbo.Ident_NeverUsed (v) OUTPUT inserted.i INTO @t VALUES (0);
SELECT (SELECT CONVERT(varchar(9), i) + ' ' FROM @t ORDER BY n FOR XML PATH(''))`).Scan(&next); err != nil {
			t.Fatal(err)
		}
		if next != "20 7 4 -4 3 " {
			t.Errorf("the next identities are %s", next)
		}
	})
	t.Run("indexes on", func(t *testing.T) {
		t.Parallel()
		database := database + "_on"
		if _, err := s.importInto(t, bac, database, ImportOptions{KeepIndexes: true}); err != nil {
			t.Fatal(err)
		}
		s.same(t, dac, bac, database)
	})
	t.Run("broken constraints", func(t *testing.T) {
		t.Parallel()
		database := database + "_broken"
		_, m := openPackage(t, bac)
		for _, e := range m.Elements {
			switch e.Name {
			case "[dbo].[CK_a]":
				e.Property("CheckExpressionScript").Value = "([i]>(5))"
			case "[dbo].[CK_b]":
				e.Property("CheckExpressionScript").Value = "([g]<(6))"
			}
		}
		got, err := s.importInto(t, bac, database, ImportOptions{Model: m})
		if err == nil || !strings.Contains(err.Error(), "[CK_a] of [dbo].[Big]") || !strings.Contains(err.Error(), "[CK_b] of [dbo].[Big]") || strings.Contains(err.Error(), "[CK_c] of") {
			t.Errorf("%v", err)
		}
		if got == nil || got.Phase != ImportConstraints || got.Rows != 18003 || !got.Created {
			t.Errorf("%+v", got)
		}
		var trusted int
		if err := s.use(t, database).QueryRowContext(t.Context(), "SELECT COUNT(*) FROM sys.check_constraints WHERE name = 'CK_c' AND is_not_trusted = 0 AND is_disabled = 0").Scan(&trusted); err != nil || trusted != 1 {
			t.Errorf("the one that holds is trusted: %d, %v", trusted, err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		t.Parallel()
		database := database + "_cancelled"
		p, _ := openPackage(t, bac)
		s.session(t, database, "").Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		got, err := Import(ctx, s.smo, p, database, ImportOptions{MaxParallelism: 2, Progress: func(p ImportProgress) {
			if p.Table == "Big" {
				cancel()
			}
		}})
		if !errors.Is(err, context.Canceled) || got == nil || got.Phase != ImportRows || got.Created {
			t.Fatalf("%+v, %v", got, err)
		}
		time.Sleep(300 * time.Millisecond)
		var n int64
		if err := s.use(t, database).QueryRowContext(t.Context(), "SELECT (SELECT COUNT(*) FROM dbo.Big) + (SELECT COUNT(*) FROM dbo.Side) + (SELECT COUNT(*) FROM dbo.Ident_Gone) + (SELECT COUNT(*) FROM dbo.Ident_Down)").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if got.Rows == 0 || got.Rows >= 18003 || n < got.Rows || n > got.Rows+2*9000 {
			t.Errorf("%d rows told, %d there", got.Rows, n)
		}
	})
}

// inTheWay is what a database without objects can have, under names of the corpus too: others own it, and it is of another kind.
var inTheWay = []string{
	`ALTER DATABASE CURRENT SET ALLOW_SNAPSHOT_ISOLATION ON; ALTER DATABASE CURRENT SET COMPATIBILITY_LEVEL = 120; ALTER DATABASE CURRENT SET ANSI_NULLS ON, RECOVERY SIMPLE;
ALTER DATABASE SCOPED CONFIGURATION SET MAXDOP = 7;
CREATE USER other WITHOUT LOGIN; CREATE USER app_user WITHOUT LOGIN WITH DEFAULT_SCHEMA = guest; CREATE USER gosmo_dac_login WITHOUT LOGIN;
CREATE ROLE app_role AUTHORIZATION other; CREATE ROLE app_owner AUTHORIZATION app_user; CREATE ROLE onlyhere;
CREATE APPLICATION ROLE door WITH PASSWORD = 'Gosmo-dac-1!';
ALTER ROLE app_role ADD MEMBER other; ALTER ROLE db_owner ADD MEMBER other; ALTER ROLE onlyhere ADD MEMBER app_user;
GRANT SELECT, EXECUTE TO app_role; DENY DELETE TO app_user; GRANT INSERT TO other WITH GRANT OPTION; REVOKE CONNECT FROM app_user;`,
	`EXECUTE AS USER = 'other'; GRANT INSERT TO onlyhere; REVERT;`,
	`CREATE SCHEMA sales AUTHORIZATION other`, `CREATE SCHEMA spare AUTHORIZATION app_user`,
	`GRANT SELECT ON SCHEMA::sales TO onlyhere; GRANT CONTROL ON SCHEMA::sales TO app_user; EXEC sp_addextendedproperty 'note', 'here', 'SCHEMA', 'sales'; EXEC sp_addextendedproperty 'note', 'here';
CREATE TYPE dbo.Code FROM int NULL; CREATE TYPE spare.T FROM int NULL;
CREATE XML SCHEMA COLLECTION dbo.Orders AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema"><xsd:element name="p" type="xsd:int"/></xsd:schema>';
CREATE PARTITION FUNCTION pf_year (int) AS RANGE RIGHT FOR VALUES (1); CREATE PARTITION FUNCTION pf_int (int) AS RANGE LEFT FOR VALUES (5, 10); CREATE PARTITION FUNCTION pf_spare (int) AS RANGE LEFT FOR VALUES (5);
CREATE PARTITION SCHEME ps_year AS PARTITION pf_int ALL TO ([PRIMARY]); CREATE PARTITION SCHEME ps_spare AS PARTITION pf_year ALL TO ([PRIMARY]);
CREATE MESSAGE TYPE mt VALIDATION = VALID_XML WITH SCHEMA COLLECTION dbo.Orders; CREATE CONTRACT ct (mt SENT BY ANY);`,
	`CREATE TRIGGER stops ON DATABASE WITH EXECUTE AS 'other' FOR DDL_DATABASE_LEVEL_EVENTS AS ROLLBACK`,
}

// Over a database that has something of the package, or has none of it: what comes of it is the package, and nothing else.
func TestLiveImportOver(t *testing.T) {
	t.Parallel()
	s := live(t)
	for _, name := range []string{"empty", "names", "schema", "types", "attributes", "fulltext", "memory"} {
		file := fmt.Sprintf("testdata/packages/%d/%s", s.major, name)
		over := func(t *testing.T, database string, prepare func(t *testing.T, c *sql.Conn)) *ImportResult {
			s.skipWithout(t, name)
			p, m := openPackage(t, file+".bacpac")
			s.dropLogins(t, m)
			collation, err := databaseCollation(m)
			if err != nil {
				t.Fatal(err)
			}
			c := s.session(t, database, " COLLATE "+collation)
			prepare(t, c)
			c.Close()
			got, err := Import(t.Context(), s.smo, p, database, ImportOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got.Created || got.Phase != ImportDone || len(got.Notes)+len(got.LeftOut) > 0 {
				t.Errorf("%+v", got)
			}
			s.same(t, file+".dacpac", file+".bacpac", database)
			return got
		}
		t.Run(name+"/others", func(t *testing.T) {
			t.Parallel()
			got := over(t, "gosmo_import_over_"+name, func(t *testing.T, c *sql.Conn) {
				for _, q := range inTheWay {
					if _, err := c.ExecContext(t.Context(), q); err != nil {
						t.Fatalf("%v\n%s", err, q)
					}
				}
			})
			for _, want := range []string{"SqlDatabaseDdlTrigger [stops]", "SqlUser [other]", "SqlSchema [spare]", "SqlApplicationRole [door]", "SqlPartitionFunction [pf_spare]"} {
				if !slices.ContainsFunc(got.Dropped, func(e *model.Element) bool { return e.Type+" "+e.Name == want }) {
					t.Errorf("%s is not among what was dropped", want)
				}
			}
		})
		t.Run(name+"/its own", func(t *testing.T) { // all that is no object, already as it is to be
			t.Parallel()
			got := over(t, "gosmo_import_own_"+name, func(t *testing.T, c *sql.Conn) {
				_, m := openPackage(t, file+".bacpac")
				m = some(m, true, func(e *model.Element) bool {
					return slices.Contains([]string{"SqlTable", "SqlView", "SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction",
						"SqlSequence", "SqlSynonym", "SqlRule", "SqlDefault", "SqlSecurityPolicy", "SqlQueue"}, e.Type)
				})
				p, _ := openPackage(t, fmt.Sprintf("testdata/packages/%d/empty.bacpac", s.major))
				var database string
				if err := c.QueryRowContext(t.Context(), "SELECT DB_NAME()").Scan(&database); err != nil {
					t.Fatal(err)
				}
				if _, err := c.ExecContext(t.Context(), "USE master"); err != nil { // before 2019 a filegroup is made read-only with nobody else there
					t.Fatal(err)
				}
				if _, err := Import(t.Context(), s.smo, p, database, ImportOptions{Model: m}); err != nil {
					t.Fatal(err)
				}
			})
			if len(got.Dropped) > 0 {
				t.Errorf("dropped %s", elementNames(got.Dropped))
			}
		})
	}
}

// What is not known stays, with a note; and a login of the server is as it was.
func TestLiveImportOverUnknown(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database, login = "gosmo_import_unknown", "gosmo_import_login"
	c := s.session(t, database, "")
	dropLogin := func() {
		if _, err := s.db.ExecContext(context.WithoutCancel(t.Context()), "IF SUSER_ID('"+login+"') IS NOT NULL DROP LOGIN "+login); err != nil {
			t.Error(err)
		}
	}
	dropLogin()
	t.Cleanup(dropLogin)
	for _, q := range []string{
		"CREATE LOGIN " + login + " WITH PASSWORD = 'Gosmo-dac-1!'; ALTER LOGIN " + login + " DISABLE; CREATE USER u FOR LOGIN " + login + ";",
		"CREATE CERTIFICATE cer ENCRYPTION BY PASSWORD = 'Gosmo-dac-1!' WITH SUBJECT = 'x';",
	} {
		if _, err := c.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	c.Close()
	p, m := openPackage(t, fmt.Sprintf("testdata/packages/%d/empty.bacpac", s.major))
	m.Elements = append(m.Elements,
		&model.Element{Type: "SqlLogin", Name: "[" + login + "]", Properties: []model.Property{{Name: "Password", Value: "Gosmo-dac-2!"}}},
		&model.Element{Type: "SqlUser", Name: "[u]", Properties: []model.Property{{Name: "AuthenticationType", Value: "1"}}, Relationships: []model.Relationship{{Name: "Login", Entries: []model.Entry{{Reference: &model.Reference{Name: "[" + login + "]"}}}}}})
	got, err := Import(t.Context(), s.smo, p, database, ImportOptions{Model: m})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Notes) != 1 || !strings.Contains(got.Notes[0], "1 things of it are not supported and stay: SqlCertificate [cer]") {
		t.Errorf("%q", got.Notes)
	}
	var disabled bool
	var certificates int
	if err := s.use(t, database).QueryRowContext(t.Context(), "SELECT is_disabled, (SELECT COUNT(*) FROM sys.certificates) FROM sys.sql_logins WHERE name = '"+login+"'").Scan(&disabled, &certificates); err != nil || !disabled || certificates != 1 {
		t.Errorf("disabled %v, %d certificates, %v", disabled, certificates, err)
	}
}

// A database that is there is taken when it has no objects, and keeps its collation.
func TestLiveImportExisting(t *testing.T) {
	t.Parallel()
	s := live(t)
	p, m := openPackage(t, fmt.Sprintf("testdata/packages/%d/schema.bacpac", s.major))
	s.dropLogins(t, m)
	for _, c := range []struct {
		name, collation, sql string
		want                 error
		says                 string
	}{
		{"object", "", "CREATE TABLE dbo.t (a int)", ErrNotEmpty, "1 objects, among them [dbo].[t]"},
		{"user", "", "CREATE USER other WITHOUT LOGIN; CREATE ROLE r; CREATE TYPE dbo.mine FROM int", nil, ""},
		{"schema", "", "EXEC ('CREATE SCHEMA SALES')", nil, ""},
		{"collation", " COLLATE Latin1_General_100_CI_AS", "SELECT 1", nil, "keeps its collation, Latin1_General_100_CI_AS"},
	} {
		t.Run(c.name, func(t *testing.T) {
			database := "gosmo_import_there_" + c.name
			conn := s.session(t, database, c.collation)
			if _, err := conn.ExecContext(t.Context(), c.sql); err != nil {
				t.Fatal(err)
			}
			conn.Close()
			got, err := Import(t.Context(), s.smo, p, strings.ToUpper(database), ImportOptions{})
			if !errors.Is(err, c.want) || (got == nil) != (c.want != nil) {
				t.Fatalf("%+v, %v", got, err)
			}
			text := fmt.Sprint(err)
			if got != nil {
				if text = strings.Join(got.Notes, " "); got.Created || got.Rows == 0 {
					t.Errorf("%+v", got)
				}
			}
			if !strings.Contains(text, c.says) || c.says == "" && text != "" {
				t.Errorf("says %q", text)
			}
		})
	}
	t.Run("names", func(t *testing.T) {
		s.session(t, "gosmo_import_there_names", "").Close()
		p, _ := openPackage(t, fmt.Sprintf("testdata/packages/%d/names.bacpac", s.major))
		if got, err := Import(t.Context(), s.smo, p, "gosmo_import_there_names", ImportOptions{}); got != nil || err == nil || !strings.Contains(err.Error(), "and the package has both") {
			t.Error(err)
		}
	})
	t.Run("case", func(t *testing.T) {
		s.session(t, "gosmo_import_there_case", " COLLATE Latin1_General_CS_AS").Close()
		file := fmt.Sprintf("testdata/packages/%d/empty.bacpac", s.major)
		p, _ := openPackage(t, file)
		if _, err := Import(t.Context(), s.smo, p, "gosmo_import_there_case", ImportOptions{}); err == nil || !strings.Contains(err.Error(), "is case-sensitive") {
			t.Error(err)
		}
	})
}
