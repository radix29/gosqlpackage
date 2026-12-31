//go:build livedb

// The rows that the loader puts into the tables of the generator are those of the
// package: Microsoft's sqlpackage exports them again.
//
//	go test -tags livedb ./dac -run TestLive -livedb '<dsn>'
//
// Creates and drops its own databases, and the logins of the packages; touches nothing else.
package dac

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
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

// session is a connection of its own, in a new database that is dropped when t ends.
func (s *liveServer) session(t *testing.T, name, options string) *sql.Conn {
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

// dropLogins drops at the end of t the logins of m that the server does not have yet.
func (s *liveServer) dropLogins(t *testing.T, m *model.Model) {
	t.Helper()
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
		if !is {
			t.Cleanup(func() {
				if _, err := s.db.ExecContext(context.Background(), "DROP LOGIN "+e.Name); err != nil {
					t.Errorf("drop login: %v", err)
				}
			})
		}
	}
}

// TestLiveLoad loads the tables of the corpus, several files at a time, and compares
// what Microsoft's Export then gives with the package. Those that need staging are
// the ones known here, and stay empty.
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
			var skipped []string
			var wg sync.WaitGroup
			for _, e := range m.Elements {
				if e.Type != "SqlTable" {
					continue
				}
				_, data := loadTable(t, p, m, e.Name)
				if data == nil {
					continue
				}
				l, err := newTableLoader(t.Context(), db, x, e, data)
				if errors.Is(err, errStaging) {
					skipped = append(skipped, e.Name)
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				for _, part := range data.Rows {
					wg.Go(func() {
						if n, err := l.load(t.Context(), part); err != nil || n == 0 {
							t.Errorf("%d rows: %v", n, err)
						}
					})
				}
			}
			wg.Wait()
			slices.Sort(skipped)
			if !slices.Equal(skipped, staged[name]) {
				t.Errorf("not loaded: %s", skipped)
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
			missing := map[string]bool{}
			for _, d := range diff {
				table := ""
				for _, n := range skipped {
					parts, err := model.SplitName(n)
					if err != nil {
						t.Fatal(err)
					}
					if strings.HasPrefix(d, "- "+strconv.Quote(strings.Join(parts, "."))+" ") {
						table = n
					}
				}
				if table == "" {
					t.Errorf("%.1000s", d)
				}
				missing[table] = true
			}
			if len(missing) < len(skipped) {
				t.Errorf("only the rows of %v are missing", missing)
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
