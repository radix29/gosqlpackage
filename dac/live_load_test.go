//go:build livedb

// The rows that the loader puts into the tables of the generator are those of the
// package: Microsoft's sqlpackage exports them again.
//
//	go test -tags livedb ./dac -run TestLive -livedb '<dsn>'
//
// Creates and drops its own databases, and the logins of the packages; touches nothing else.
package dac

import (
	"bytes"
	"context"
	"database/sql"
	"flag"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/microsoft/go-mssqldb"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/bcp"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

var liveDSN = flag.String("livedb", "", "SQL Server DSN for the live tests")

type liveServer struct {
	oracle.Server
	db    *sql.DB
	smo   *gosmo.Server
	major int
	tool  *oracle.Tool
}

func live(t *testing.T) *liveServer {
	t.Helper()
	if *liveDSN == "" {
		t.Skip("no -livedb DSN given")
	}
	tool, err := oracle.FindTool()
	if err != nil {
		t.Skip(err)
	}
	u, err := url.Parse(*liveDSN)
	if err != nil {
		t.Fatalf("parse -livedb DSN: %v", err)
	}
	db, err := sql.Open("sqlserver", *liveDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	smo, err := gosmo.NewServer(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	s := &liveServer{db: db, smo: smo, tool: tool}
	var port int
	if err := db.QueryRowContext(t.Context(), `
SELECT CONVERT(int, SERVERPROPERTY('ProductMajorVersion')), local_tcp_port FROM sys.dm_exec_connections WHERE session_id = @@SPID`).Scan(&s.major, &port); err != nil {
		t.Fatalf("read the server: %v", err)
	}
	pass, _ := u.User.Password()
	s.Server = oracle.Server{Host: u.Hostname(), Port: strconv.Itoa(port), User: u.User.Username(), Password: pass}
	return s
}

// create makes a new database that is dropped when t ends, and leaves no connection in it.
// A closed [liveServer.session] goes back to the pool and stays in its database until it is
// used again, so that Microsoft's Publish cannot change the collation there (5030).
func (s *liveServer) create(t *testing.T, name, options string) {
	t.Helper()
	drop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, err := s.db.ExecContext(ctx, "IF DB_ID('"+name+"') IS NOT NULL BEGIN ALTER DATABASE "+name+" SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE "+name+"; END"); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	}
	drop()
	if _, err := s.db.ExecContext(t.Context(), "CREATE DATABASE "+name+options); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(drop)
}

// session is a connection of its own, in a new database that is dropped when t ends.
func (s *liveServer) session(t *testing.T, name, options string) *sql.Conn {
	t.Helper()
	s.create(t, name, options)
	c, err := s.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if _, err := c.ExecContext(t.Context(), "USE "+name); err != nil {
		t.Fatal(err)
	}
	return c
}

// logins is the logins that tests at work use, by name, and how many do: several packages
// have the same one, and the first test to end must not drop it. One that the server had
// before is not here.
var logins = struct {
	sync.Mutex
	users map[string]int
}{users: map[string]int{}}

// dropLogins drops at the end of t the logins of m that the server does not have yet, once
// no other test uses them.
func (s *liveServer) dropLogins(t *testing.T, m *model.Model) {
	t.Helper()
	logins.Lock()
	defer logins.Unlock()
	for _, e := range m.Elements {
		if e.Type != "SqlLogin" {
			continue
		}
		name, err := model.SplitName(e.Name)
		if err != nil {
			t.Fatal(err)
		}
		var is bool
		if err := s.db.QueryRowContext(t.Context(), "SELECT CONVERT(bit, IIF(SUSER_ID("+gosmo.QuoteLiteral(name[0])+") IS NULL, 0, 1))").Scan(&is); err != nil {
			t.Fatal(err)
		}
		if is && logins.users[e.Name] == 0 {
			continue
		}
		logins.users[e.Name]++
		t.Cleanup(func() {
			logins.Lock()
			defer logins.Unlock()
			if logins.users[e.Name]--; logins.users[e.Name] > 0 {
				return
			}
			if _, err := s.db.ExecContext(context.Background(), "DROP LOGIN "+e.Name); err != nil {
				t.Errorf("drop login: %v", err)
			}
		})
	}
}

// TestLiveLoad loads the tables of the corpus, several files at a time, and compares
// what Microsoft's Export then gives with the package. Those that go through a staging
// table are the ones known here.
func TestLiveLoad(t *testing.T) {
	t.Parallel()
	s := live(t)
	staged := map[string][]string{"types": {"[dbo].[CodePages]", "[dbo].[Variants]"}}
	for _, name := range []string{"names", "schema", "types", "unimportable"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			file := fmt.Sprintf("testdata/packages/%d/%s.bacpac", s.major, name)
			p, m := openPackage(t, file)
			collate := ""
			for _, e := range m.Elements {
				if e.Type == "SqlDatabaseOptions" {
					collate = " COLLATE " + e.Property("Collation").Value
				}
			}
			s.dropLogins(t, m)
			database := "gosmo_load_" + name
			c := s.session(t, database, collate)
			all, err := ddl.New(m, model.Platform{Major: s.major}).CreateAll(m.Elements)
			if err != nil {
				t.Fatal(err)
			}
			exec := func(ctx context.Context, x ddl.Statement) error {
				onOff := map[bool]string{true: "ON", false: "OFF"}
				if _, err := c.ExecContext(ctx, "SET QUOTED_IDENTIFIER "+onOff[x.Settings.QuotedIdentifiers]+"; SET ANSI_NULLS "+onOff[x.Settings.AnsiNulls]); err != nil {
					return err
				}
				_, err := c.ExecContext(ctx, x.SQL)
				return err
			}
			after := slices.IndexFunc(all, func(x ddl.Statement) bool { return x.AfterRows })
			if after < 0 {
				after = len(all)
			}
			if err := ddl.Run(t.Context(), all[:after], exec); err != nil {
				t.Fatal(err)
			}

			x, db := m.Index(), s.smo.DatabaseRef(database)
			var through []string
			var loaders []*tableLoader
			for _, e := range m.Elements {
				if e.Type != "SqlTable" {
					continue
				}
				_, data := loadTable(t, p, m, e.Name)
				if data == nil {
					continue
				}
				l, err := newTableLoader(t.Context(), db, x, e, data)
				if err != nil {
					t.Fatal(err)
				}
				if l.stage != nil {
					through = append(through, e.Name)
				}
				loaders = append(loaders, l)
			}
			var wg sync.WaitGroup
			for _, l := range loaders {
				for _, part := range l.data.Rows {
					wg.Go(func() {
						if n, err := l.load(t.Context(), part); err != nil || n == 0 {
							t.Errorf("%d rows: %v", n, err)
						}
					})
				}
			}
			wg.Wait()
			for _, l := range loaders {
				if err := l.finish(t.Context()); err != nil {
					t.Error(err)
				}
			}
			slices.Sort(through)
			if !slices.Equal(through, staged[name]) {
				t.Errorf("through a staging table: %s", through)
			}
			if err := ddl.Run(t.Context(), all[after:], exec); err != nil {
				t.Fatal(err)
			}

			again := filepath.Join(t.TempDir(), "again.bacpac")
			if err := s.tool.Export(t.Context(), s.Server, database, again); err != nil {
				t.Fatal(err)
			}
			diff, err := oracle.RowsDiff(file, again, oracle.RowsOptions{})
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range diff {
				t.Errorf("%.1000s", d)
			}
		})
	}
}

// Every 1/300 s of a datetime comes back as it was: Decode rounds to the millisecond
// and the driver counts thirds again. And an identity goes on after the loaded values.
// Loads at the same time do not disturb each other, and an index with IGNORE_DUP_KEY that
// drops rows is an error.
func TestLiveLoadDetails(t *testing.T) {
	t.Parallel()
	s := live(t)
	const name = "gosmo_load_details"
	c := s.session(t, name, "")
	exec := func(q string) {
		t.Helper()
		if _, err := c.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	exec(`CREATE TABLE dbo.Source (n int NOT NULL PRIMARY KEY, d datetime NOT NULL);
INSERT dbo.Source SELECT TOP 900 ROW_NUMBER() OVER (ORDER BY a.object_id, a.column_id), '19991231 23:59:57' FROM sys.all_columns a;
UPDATE dbo.Source SET d = CONVERT(datetime, CONVERT(binary(4), CONVERT(int, CONVERT(datetime, '19991231'))) + CONVERT(binary(4), 25920000 - n));`)
	dir := t.TempDir()
	file := filepath.Join(dir, "details.bacpac")
	if err := s.tool.Export(t.Context(), s.Server, name, file); err != nil {
		t.Fatal(err)
	}
	p, m := openPackage(t, file)
	e, data := loadTable(t, p, m, "[dbo].[Source]")
	exec("SELECT * INTO dbo.Kept FROM dbo.Source; DROP TABLE dbo.Source; CREATE TABLE dbo.Source (n int IDENTITY NOT NULL PRIMARY KEY, d datetime NOT NULL)")
	l, err := newTableLoader(t.Context(), s.smo.DatabaseRef(name), m.Index(), e, data)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range data.Rows {
		if _, err := l.load(t.Context(), part); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT dbo.Source (d) VALUES (0)")
	var same, next int
	if err := c.QueryRowContext(t.Context(), `SELECT (SELECT COUNT(*) FROM dbo.Source a JOIN dbo.Kept b ON a.n = b.n AND CONVERT(binary(8), a.d) = CONVERT(binary(8), b.d)), MAX(n) FROM dbo.Source`).Scan(&same, &next); err != nil {
		t.Fatal(err)
	}
	if same != 900 || next != 901 {
		t.Errorf("%d of 900 are the same, the next identity is %d", same, next)
	}

	// Loads into a table whose constraints are still trusted, all at once.
	for range 25 {
		exec("DROP TABLE dbo.Source; CREATE TABLE dbo.Source (n int NOT NULL CHECK (n > 0), d datetime NOT NULL CHECK (d > 0))")
		if l, err = newTableLoader(t.Context(), s.smo.DatabaseRef(name), m.Index(), e, data); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				if _, err := l.load(t.Context(), data.Rows[0]); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
	}

	exec("DROP TABLE dbo.Source; CREATE TABLE dbo.Source (n int NOT NULL, d datetime NOT NULL); CREATE UNIQUE INDEX i ON dbo.Source (d) WITH (IGNORE_DUP_KEY = ON)")
	exec("INSERT dbo.Source SELECT TOP 1 * FROM dbo.Kept")
	if _, err := l.load(t.Context(), data.Rows[0]); err == nil || !strings.Contains(err.Error(), "899 of 900 rows") {
		t.Errorf("a row that the index dropped: %v", err)
	}
}

// What the corpus does not have of staging: Microsoft's Export of the loaded tables gives
// the bytes of the first one. The rows come before those that a foreign key needs, two
// loads run at a time, and the values of a sql_variant are of more kinds than one INSERT
// takes.
func TestLiveLoadStaged(t *testing.T) {
	t.Parallel()
	s := live(t)
	const name = "gosmo_load_staged"
	c := s.session(t, name, " COLLATE Latin1_General_100_CI_AS")
	exec := func(q string) {
		t.Helper()
		if _, err := c.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	exec(`CREATE TABLE dbo.Parent (id int NOT NULL PRIMARY KEY);
INSERT dbo.Parent VALUES (1);
CREATE TABLE dbo.Child (
	n int IDENTITY(5,5) NOT NULL PRIMARY KEY,
	p int NOT NULL CONSTRAINT FK_Child REFERENCES dbo.Parent (id),
	v sql_variant NULL CONSTRAINT DF_Child DEFAULT (1), w sql_variant NULL,
	tx text COLLATE Cyrillic_General_CI_AS NULL, big varchar(8000) COLLATE Japanese_CI_AS NULL,
	im image NULL, bi binary(5) NULL, de decimal(20,3) NULL, tm time(2) NULL, x xml NULL, h hierarchyid NULL, g geography NULL,
	u uniqueidentifier NULL, m money NULL, dt datetime NULL, nt ntext COLLATE Latin1_General_CI_AS NULL, r real NULL, rv rowversion,
	CONSTRAINT CK_Child CHECK (p > 0), CONSTRAINT CK_Off CHECK (p > 5));
ALTER TABLE dbo.Child NOCHECK CONSTRAINT CK_Off;
CREATE TABLE dbo.Versions (rv rowversion, c AS (1));
INSERT dbo.Versions DEFAULT VALUES; INSERT dbo.Versions DEFAULT VALUES; INSERT dbo.Versions DEFAULT VALUES;`)
	exec(`INSERT dbo.Child (p, v, tx, big, im, bi, de, tm, x, h, g, u, m, dt, nt, r) VALUES
 (1, NULL, N'Мир', REPLICATE(CONVERT(nvarchar(max), N'日'), 4000), 0x0102, 0x01, -1.125, '12:34:56.78', N'<a> <b/>é漢</a>', '/1/2/',
  geography::STGeomFromText('POINT(-122.3 47.6)', 4326), '00112233-4455-6677-8899-AABBCCDDEEFF', -1.5, '20240229 12:34:56.003', N'漢'+NCHAR(0xD800), 1.5E-40)`)
	exec(`INSERT dbo.Child (p, v, w) SELECT 1, v, w FROM (VALUES
 (CONVERT(sql_variant, 5E-324), CONVERT(sql_variant, CONVERT(real, 1.4E-45))),
 (-6.329296032592686E+16, CONVERT(real, -3.4E38)), (CONVERT(float, 0) * -1, CONVERT(float, 1.7976931348623157E308)),
 (N'漢' COLLATE Latin1_General_BIN2, N'' COLLATE Japanese_XJIS_100_CI_AS),
 ('é' COLLATE SQL_Latin1_General_CP1_CI_AS, 'é' COLLATE SQL_Latin1_General_CP850_BIN2),
 (CONVERT(char(10), N'日本' COLLATE Japanese_CI_AS), CONVERT(varchar(3), N'한' COLLATE Korean_Wansung_CI_AS)),
 (CHAR(129)+CHAR(141), CONVERT(varbinary(9), 0x)), (CONVERT(time(0), '23:59:59'), CONVERT(time(7), '23:59:59.9999999')),
 (CONVERT(datetime, '99991231 23:59:59.997'), CONVERT(datetime, '17530101 00:00:00.007')),
 (CONVERT(datetimeoffset(0), '9999-12-31T09:59:59-14:00'), CONVERT(datetimeoffset(3), '0001-01-02T00:00:00.001+14:00')),
 (CONVERT(datetime2(7), '9999-12-31T23:59:59.9999999'), CONVERT(date, '0001-01-01')),
 (CONVERT(money, -922337203685477.5808), CONVERT(smallmoney, 214748.3647)),
 (CONVERT(decimal(38, 38), -0.99999999999999999999999999999999999999), CONVERT(numeric(38, 0), 99999999999999999999999999999999999999)),
 (CONVERT(bigint, -9223372036854775808), CONVERT(tinyint, 255)), (CONVERT(varbinary(8000), REPLICATE('x', 8000)), REPLICATE('y', 8000)),
 (CONVERT(bit, 0), CONVERT(smalldatetime, '20790606 23:59')),
 -- Microsoft's Export writes these in another code page than that of the collation.
 (CONVERT(varchar(9), N'é' COLLATE SQL_Latin1_General_CP437_CI_AS), CONVERT(char(4), N'ñ' COLLATE SQL_Scandinavian_CP850_CI_AS)),
 (CONVERT(varchar(9), N'中文' COLLATE Chinese_Taiwan_Stroke_CI_AS), CONVERT(varchar(9), N'中' COLLATE Chinese_Hong_Kong_Stroke_90_CI_AS)),
 (CONVERT(varchar(9), N'Мир' COLLATE Kazakh_90_CI_AS), CONVERT(varchar(9), N'é' COLLATE Georgian_Modern_Sort_CI_AS)),
 (CONVERT(varchar(9), N'€' COLLATE Serbian_Cyrillic_100_CI_AS), CONVERT(varchar(9), N'€' COLLATE Azeri_Cyrillic_100_CI_AS))) x (v, w)`)
	exec(`INSERT dbo.Child (p, v, w) SELECT TOP (1300) 1, CONVERT(sql_variant, 0), NULL FROM sys.all_columns;
UPDATE dbo.Child SET v = REPLICATE('é', n / 5 - 22), w = CONVERT(varbinary(8000), REPLICATE('x', (n / 5) % 700)) WHERE n > 110;`)
	tables := []string{"[dbo].[Child]", "[dbo].[Versions]", "[dbo].[Parent]"}
	if s.major >= 14 {
		exec("CREATE TABLE dbo.Node (id int, v sql_variant) AS NODE; CREATE TABLE dbo.Edge (v sql_variant) AS EDGE")
		exec("INSERT dbo.Node VALUES (1, 1); INSERT dbo.Node VALUES (2, N'x'); DELETE dbo.Node WHERE id = 1; INSERT dbo.Node VALUES (3, 1.5)")
		exec("INSERT dbo.Edge ($from_id, $to_id, v) SELECT a.$node_id, b.$node_id, a.v FROM dbo.Node a, dbo.Node b")
		tables = append(tables, "[dbo].[Edge]", "[dbo].[Node]")
	}
	dir := t.TempDir()
	file, again := filepath.Join(dir, "staged.bacpac"), filepath.Join(dir, "again.bacpac")
	if err := s.tool.Export(t.Context(), s.Server, name, file); err != nil {
		t.Fatal(err)
	}
	p, m := openPackage(t, file)
	exec(`SELECT * INTO dbo.Kept FROM dbo.Child; DELETE dbo.Child; DELETE dbo.Parent; DROP TABLE dbo.Versions; CREATE TABLE dbo.Versions (rv rowversion, c AS (1));
DBCC CHECKIDENT ('dbo.Child', RESEED, 5) WITH NO_INFOMSGS`)
	if s.major >= 14 {
		exec("DELETE dbo.Edge; DELETE dbo.Node")
	}
	var loaders []*tableLoader
	for _, table := range tables {
		e, data := loadTable(t, p, m, table)
		l, err := newTableLoader(t.Context(), s.smo.DatabaseRef(name), m.Index(), e, data)
		if err != nil {
			t.Fatal(err)
		}
		if (l.stage == nil) != (table == "[dbo].[Parent]") {
			t.Errorf("%s: staged %v", table, l.stage != nil)
		}
		loaders = append(loaders, l)
		for _, part := range data.Rows {
			if _, err := l.load(t.Context(), part); err != nil {
				t.Fatal(err)
			}
		}
	}
	state := func() string {
		t.Helper()
		var out string
		if err := c.QueryRowContext(t.Context(), `SELECT (SELECT name + IIF(is_disabled = 1, ' off', ' on') + IIF(is_not_trusted = 1, '', ' trusted') + '; ' FROM (
SELECT name, is_disabled, is_not_trusted FROM sys.foreign_keys UNION ALL SELECT name, is_disabled, is_not_trusted FROM sys.check_constraints) x ORDER BY name FOR XML PATH(''))`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := state(); got != "CK_Child off; CK_Off off; FK_Child off; " {
		t.Errorf("before finish: %s", got)
	}
	for _, l := range loaders {
		if err := l.finish(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := state(); got != "CK_Child on; CK_Off off; FK_Child on; " {
		t.Errorf("after finish: %s", got)
	}
	// Export does not tell all: it has the bytes of a collation, not the name, and text only
	// as far as its own code page goes. The declared length is not in the package.
	var other sql.NullString
	var next int
	differs := func(column string) string {
		q := "CONVERT(varbinary(8000), a.x) <> CONVERT(varbinary(8000), b.x)"
		for _, p := range []string{"BaseType", "Precision", "Scale", "Collation"} {
			q += " OR SQL_VARIANT_PROPERTY(a.x, '" + p + "') <> SQL_VARIANT_PROPERTY(b.x, '" + p + "')"
		}
		return strings.ReplaceAll(q, ".x", "."+column)
	}
	text := "CONVERT(varchar(60), CONVERT(varbinary(20), %s), 1)"
	if err := c.QueryRowContext(t.Context(), "SELECT (SELECT TOP (5) CONVERT(varchar(9), a.n) + ' ' + "+
		"CONCAT("+fmt.Sprintf(text, "a.v")+", ' ', "+fmt.Sprintf(text, "b.v")+", ' ', "+fmt.Sprintf(text, "a.w")+", ' ', "+fmt.Sprintf(text, "b.w")+", '; ')"+
		" FROM dbo.Child a JOIN dbo.Kept b ON a.n = b.n WHERE "+differs("v")+" OR "+differs("w")+" ORDER BY a.n FOR XML PATH(''))").Scan(&other); err != nil || other.Valid {
		t.Errorf("other values than before: %s, %v", other.String, err)
	}
	exec("DROP TABLE dbo.Kept; ALTER TABLE dbo.Child WITH CHECK CHECK CONSTRAINT FK_Child")
	if err := s.tool.Export(t.Context(), s.Server, name, again); err != nil {
		t.Fatal(err)
	}
	diff, err := oracle.RowsDiff(file, again, oracle.RowsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range diff[:min(len(diff), 10)] {
		t.Errorf("%.600s", d)
	}
	if err := c.QueryRowContext(t.Context(), "DECLARE @n int = (SELECT MAX(n) FROM dbo.Child); INSERT dbo.Child (p) VALUES (1); SELECT CONVERT(int, SCOPE_IDENTITY()) - @n").Scan(&next); err != nil || next != 5 {
		t.Errorf("the next identity is %d on, %v", next, err)
	}

	// Several loads of the table at a time, and rows that an index drops.
	exec("DELETE dbo.Child; DROP TABLE dbo.Child; CREATE TABLE dbo.Child (n int NOT NULL, p int, v sql_variant, w sql_variant, tx text COLLATE Latin1_General_CI_AS, big varchar(8000), im image, bi binary(5), de decimal(20,3), tm time(2), x xml, h hierarchyid, g geography, u uniqueidentifier, m money, dt datetime, nt ntext COLLATE Latin1_General_CI_AS, r real, rv rowversion)")
	e, data := loadTable(t, p, m, "[dbo].[Child]")
	child := loaders[0]
	child.stage.identity = false
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if n, err := child.load(t.Context(), data.Rows[0]); err != nil || n < 400 {
				t.Errorf("%d rows of %s: %v", n, e.Name, err)
			}
		})
	}
	wg.Wait()
	exec("TRUNCATE TABLE dbo.Child; CREATE UNIQUE INDEX i ON dbo.Child (n) WITH (IGNORE_DUP_KEY = ON); INSERT dbo.Child (n) VALUES (5)")
	if _, err := child.load(t.Context(), data.Rows[0]); err == nil || !strings.Contains(err.Error(), "the server took") {
		t.Errorf("a row that the index dropped: %v", err)
	}
	// Nothing stays of a load that fails after its first INSERT.
	exec("TRUNCATE TABLE dbo.Child; DROP INDEX i ON dbo.Child; ALTER TABLE dbo.Child ADD CONSTRAINT CK_Late CHECK (n < 2000)")
	if _, err := child.load(t.Context(), data.Rows[0]); err == nil || !strings.Contains(err.Error(), "CK_Late") {
		t.Errorf("a row that a constraint refuses: %v", err)
	}
	var left int
	if err := c.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM dbo.Child").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d rows after a failed load, %v", left, err)
	}
}

// Microsoft's Export fails on a sql_variant with one of the collations here ("the given key
// was not present in the dictionary"), so the values are made here and compared with those
// that the server makes.
func TestLiveLoadStagedCollations(t *testing.T) {
	t.Parallel()
	s := live(t)
	const name = "gosmo_load_collations"
	c := s.session(t, name, " COLLATE Japanese_XJIS_100_CI_AS_SC")
	// Of two with the same bytes that of the database is taken, else the one without _SC.
	collations := map[string]string{"Japanese_XJIS_100_CI_AS_SC": "", "Latin1_General_100_CI_AS_SC": "Latin1_General_100_CI_AS"}
	if s.major >= 14 {
		collations["Japanese_XJIS_140_CI_AS_VSS"] = "Japanese_XJIS_140_CI_AS"
	}
	if s.major >= 15 {
		collations["Latin1_General_100_CI_AS_SC_UTF8"] = ""
	}
	if _, err := c.ExecContext(t.Context(), "CREATE TABLE dbo.t (v sql_variant)"); err != nil {
		t.Fatal(err)
	}
	st := newStaging("[dbo].[t]", []bcp.Column{{Name: "v", Type: "sql_variant"}}, []gosmo.BulkColumn{{Name: "v", Type: "sql_variant"}}, false)
	for made, want := range collations {
		if want == "" {
			want = made
		}
		v := bcp.Variant{Type: "varchar", MaxLength: 12}
		var tds, data []byte
		if err := c.QueryRowContext(t.Context(), "CREATE TABLE #c (c varchar(12) COLLATE "+made+"); INSERT #c VALUES (N'é日'); SELECT tdscollation, CONVERT(varbinary(12), c) FROM tempdb.sys.syscolumns, #c WHERE id = OBJECT_ID('tempdb..#c'); DROP TABLE #c").Scan(&tds, &data); err != nil {
			t.Fatal(err)
		}
		v.Collation, v.Value = [5]byte(tds), data
		left := []any{v}
		if err := s.smo.DatabaseRef(name).InSession(t.Context(), func(ctx context.Context, conn *sql.Conn) error {
			_, _, err := st.load(ctx, conn, func() ([]any, error) {
				if left == nil {
					return nil, io.EOF
				}
				row := left
				left = nil
				return row, nil
			})
			return err
		}); err != nil {
			t.Errorf("%s: %v", made, err)
			continue
		}
		var got string
		var length int
		var stored []byte
		if err := c.QueryRowContext(t.Context(), "SELECT CONVERT(nvarchar(128), SQL_VARIANT_PROPERTY(v, 'Collation')), CONVERT(int, SQL_VARIANT_PROPERTY(v, 'MaxLength')), CONVERT(varbinary(12), v) FROM dbo.t; TRUNCATE TABLE dbo.t").Scan(&got, &length, &stored); err != nil {
			t.Fatal(err)
		}
		if got != want || length != 12 || !bytes.Equal(stored, data) {
			t.Errorf("%s: got %s, length %d, % x, want % x", made, got, length, stored, data)
		}
	}
	if err := s.smo.DatabaseRef(name).InSession(t.Context(), func(ctx context.Context, conn *sql.Conn) error {
		_, err := st.collation(ctx, conn, [5]byte{0x09, 0x04, 0xFF, 0xFF, 0xFF})
		return err
	}); err == nil || !strings.Contains(err.Error(), "does not have the collation 09 04 FF FF FF") {
		t.Errorf("an unknown collation: %v", err)
	}
}
