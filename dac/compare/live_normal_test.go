//go:build livedb

// What the server makes of an expression on a #temp table is what it makes of it in a database.
//
//	go test -tags livedb ./dac/compare -run TestLiveNormal -livedb '<dsn>'
//
// Creates and drops its own databases, and the logins of the projects; touches nothing else.
package compare

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	_ "github.com/microsoft/go-mssqldb"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/internal/catalog"
	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/model"
)

var liveDSN = flag.String("livedb", "", "SQL Server DSN for the live tests")

type liveServer struct {
	db    *sql.DB
	smo   *gosmo.Server
	major int
}

func live(t *testing.T) *liveServer {
	t.Helper()
	if *liveDSN == "" {
		t.Skip("no -livedb DSN given")
	}
	db, err := sql.Open("sqlserver", *liveDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := &liveServer{db: db}
	if s.smo, err = gosmo.NewServer(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(t.Context(), "SELECT CONVERT(int, SERVERPROPERTY('ProductMajorVersion'))").Scan(&s.major); err != nil {
		t.Fatal(err)
	}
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

func (s *liveServer) read(t *testing.T, database string) *model.Model {
	t.Helper()
	m, _, err := catalog.Read(t.Context(), s.smo.DatabaseRef(database), catalog.Options{AllowUnsupportedObjects: true})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func normalizing(n Normalizer) Options {
	o := DefaultOptions()
	o.Normalize = n
	return o
}

// Texts as an author writes them, by the place that they are for. The columns are in TestLiveNormal.
var (
	authorChecks = []string{"a between 1 and 5", "a not in (1, 2, 3)", "a <> 1 and not (a = 2 or b = 3)", "s like 'x%' and len(s) >= -1 -- the end",
		"cast(a as decimal(5)) > 1.5", "isnull(a, 0) + b * 2 > coalesce(b, 1)", "iif(a > 1, 1, 0) = 1", "case when a = 1 then 1 else null end is not null",
		"dateadd(day, 1, d) > current_timestamp", "upper(s) collate Latin1_General_BIN = s", "a % 2 = 0 and a & 1 = 0", "1e3 > a and $1.5 > a and 0x1F > a",
		"try_convert(int, s) > 1", "s = al", "al in ('a', 'b')", "total between 1 and 5", "[day] > 0 and dateadd(day, 1, d) > d", "x.exist('/a') = 1 or a = 1",
		"dbo.Fn(a, s) between 1 and 5", "dbo . [fn] ( a + 1 , 'x, )' /* c */ ) > 1", "dbo.F0() = 1 or dbo.fn(dbo.fn(a - 1, s + 'x'), default) in (1, 2)",
		"dbo.Fn(case when a in (1, 2) then 1 else 2 end, null) = -1", "dbo.Name(a) like 'x%' and dbo.Name(a) <> al", "h.GetLevel() = 1", "x1 = 1 and dbo.F0() = 1"}
	authorColumns  = []string{"a + 1", "-a", "1", "(a)", "convert(varchar(10), a) + 'b'", "dbo.Fn(-1, cast(a as varchar(10))) * 2", "dbo.F0()", "a * (b + 1)", "concat(s, ':', al)"}
	authorDefaults = []string{"1", "-1", "1 + 2", "null", "dbo.F0()", "dbo.f0() + 1", "next value for dbo.Sq", "cast(next value for dbo.Sq as int) + 1", "convert(int, '5')", "N'5'"}
	authorFilters  = []string{"a in (1, 2) and b is not null", "s <> 'x'", "d > '20200101'", "a > 0 and a <= 10"}
)

func TestLiveNormal(t *testing.T) {
	t.Parallel()
	s := live(t)
	for _, sensitive := range []bool{false, true} {
		options, database := " COLLATE French_CI_AS", "gosmo_normal"
		if sensitive {
			options, database = " COLLATE Latin1_General_CS_AS", "gosmo_normal_cs"
		}
		c := s.session(t, database, options)
		exec := func(text string) {
			t.Helper()
			if _, err := c.ExecContext(t.Context(), text); err != nil {
				t.Fatalf("%v\n%s", err, text)
			}
		}
		exec("CREATE FUNCTION dbo.Fn(@a int, @b varchar(10) = 'z') RETURNS int WITH SCHEMABINDING AS BEGIN RETURN @a END")
		exec("CREATE FUNCTION dbo.F0() RETURNS int AS BEGIN RETURN 1 END")
		exec("CREATE SEQUENCE dbo.Sq AS int; CREATE TYPE dbo.Al FROM varchar(10)")
		exec("CREATE FUNCTION dbo.Name(@a int) RETURNS dbo.Al AS BEGIN RETURN 'x' END")
		exec("CREATE FUNCTION dbo.Pred(@a int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS x WHERE @a = 1")

		// own is what the author wrote, by the name of the object.
		own := map[string]string{}
		written := func(text string) string {
			if sensitive { // the names as they are
				text = strings.NewReplacer("dbo.fn", "dbo.Fn", "[fn]", "[Fn]", "dbo.f0", "dbo.F0").Replace(text)
			}
			return text
		}
		sql := `CREATE TABLE dbo.T (a int NULL, b int, s varchar(20), d datetime, al dbo.Al, x xml, x1 int, [day] int, h hierarchyid, g uniqueidentifier CONSTRAINT DF_g DEFAULT (newsequentialid()), total AS (a + 1) PERSISTED`
		for i, x := range authorChecks {
			if strings.Contains(x, "x.exist") { // the server wants a function for it
				continue
			}
			x = written(x)
			sql += fmt.Sprintf(",\nCONSTRAINT CK_%d CHECK (%s\n)", i, x)
			own[fmt.Sprintf("[dbo].[CK_%d]", i)] = x
		}
		for i, x := range authorColumns {
			x = written(x)
			sql += fmt.Sprintf(",\nc_%d AS (%s)", i, x)
			own[fmt.Sprintf("[dbo].[T].[c_%d]", i)] = x
		}
		exec(sql + ")")
		sql = "CREATE TABLE dbo.D (a int" // the server takes no NEXT VALUE FOR beside the others
		for i, x := range authorDefaults {
			x = written(x)
			sql += fmt.Sprintf(",\nd_%d int CONSTRAINT DF_%d DEFAULT (%s)", i, i, x)
			own[fmt.Sprintf("[dbo].[DF_%d]", i)] = x
		}
		exec(sql + ")")
		own["[dbo].[DF_g]"] = "NewSequentialId()"
		for i, x := range authorFilters {
			exec(fmt.Sprintf("CREATE INDEX IX_%d ON dbo.T (b) WHERE %s", i, x))
			exec(fmt.Sprintf("CREATE STATISTICS ST_%d ON dbo.T (b) WHERE %s", i, x))
			own[fmt.Sprintf("[dbo].[T].[IX_%d]", i)], own[fmt.Sprintf("[dbo].[T].[ST_%d]", i)] = x, x
		}
		exec("CREATE TYPE dbo.TT AS TABLE (a int DEFAULT 1, b AS a*2, s dbo.Al, CHECK (a between 1 and 5), CHECK (s in ('a', 'b')))")
		exec("CREATE SECURITY POLICY dbo.Pol ADD FILTER PREDICATE dbo.Pred(a + 1) ON dbo.T")

		target, source := s.read(t, database), s.read(t, database)
		n := 0
		var edit func(e *model.Element)
		edit = func(e *model.Element) {
			for i := range e.Properties {
				p := &e.Properties[i]
				if normalized[what{e.Type, p.Name}] == 0 {
					continue
				}
				x, ok := own[e.Name]
				switch {
				case ok:
				case strings.Contains(p.Value, "'a'"):
					x = "s in ('a', 'b')"
				case e.Type == "SqlTableTypeCheckConstraint":
					x = "a between 1 and 5"
				case e.Type == "SqlTableTypeDefaultConstraint":
					x = "1"
				case e.Type == "SqlTableTypeComputedColumn":
					x = "a*2"
				case e.Type == "SqlSecurityPredicate":
					x = "dbo.Pred(a + 1)"
				default:
					if e.Name != "[dbo].[T].[total]" {
						t.Errorf("%s %s is not in the test", e.Type, e.Name)
					}
					continue
				}
				p.Value = x
				n++
			}
			for _, r := range e.Relationships {
				for _, n := range r.Entries {
					if n.Element != nil {
						edit(n.Element)
					}
				}
			}
		}
		for _, e := range source.Elements {
			edit(e)
		}
		if want := len(own) + 5; n != want {
			t.Errorf("%d expressions, want %d", n, want)
		}
		if d := diff(t, source, target, normalizing(c)); len(d.Changes) > 0 {
			t.Errorf("%s:\n%s", database, d)
			for _, x := range d.Changes {
				t.Logf("%s %q", x.Source.Name, x.Uncertain)
			}
		}
		// Without a server each of them that the tokens do not tell to be the same is uncertain.
		d := diff(t, source, target, DefaultOptions())
		if len(d.Changes) < 20 {
			t.Errorf("only %d changes without a server", len(d.Changes))
		}
		for _, x := range d.Changes {
			if x.Uncertain == "" {
				t.Errorf("%s is not uncertain", x.Source.Name)
			}
		}
		// Changes that count are found, and are certain.
		changed := 0
		for _, e := range source.Elements {
			for i, p := range e.Properties {
				if normalized[what{e.Type, p.Name}] == asCheck {
					e.Properties[i].Value = "not (" + strings.ReplaceAll(p.Value, "-- the end", "") + ")"
					changed++
				}
			}
		}
		d = diff(t, source, target, normalizing(c))
		if len(d.Changes) != changed {
			t.Errorf("%d changes of %d:\n%s", len(d.Changes), changed, d)
		}
		for _, x := range d.Changes {
			if x.Uncertain != "" {
				t.Errorf("%s: %s", x.Source.Name, x.Uncertain)
			}
		}
	}
}

// A package built from a project and the database made of it are equal but for what the server adds.
func TestLiveNormalProjects(t *testing.T) {
	t.Parallel()
	s := live(t)
	for _, name := range []string{"shop", "e2e_comprehensive", "instead_of_triggers", "index_options", "constraint_nocheck", "temporal_tables"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := packageModel(t, "../testdata/packages/projects/"+name+".dacpac")
			m.Elements = slices.DeleteFunc(m.Elements, func(e *model.Element) bool { return e.Type == "SqlLogin" || e.Type == "SqlUser" })
			c := s.session(t, "gosmo_normal_"+name, "")
			all, err := ddl.New(m, model.Platform{Major: s.major}).CreateAll(m.Elements)
			if err != nil {
				t.Fatal(err)
			}
			if err := ddl.Run(t.Context(), all, func(ctx context.Context, x ddl.Statement) error {
				_, err := c.ExecContext(ctx, x.SQL)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			target := s.read(t, "gosmo_normal_"+name)
			expressions := func(d *Diff) (n int) {
				for _, x := range d.Changes {
					for _, p := range x.Properties {
						if p.Uncertain != "" || p.Source != nil && p.Target != nil && normalized[what{p.Source.Type, p.Path[strings.LastIndex(p.Path, ".")+1:]}] != 0 {
							n++
						}
					}
				}
				return n
			}
			without, with := diff(t, m, target, DefaultOptions()), diff(t, m, target, normalizing(c))
			if n := expressions(with); n > 0 {
				t.Errorf("%d expressions differ:\n%s", n, with)
			}
			t.Logf("%d expressions differ without a server; with it there are left\n%s", expressions(without), with)
		})
	}
}

// What a server wrote it writes again, whatever its version.
func TestLiveNormalAgain(t *testing.T) {
	t.Parallel()
	s := live(t)
	asked := map[string]int{}
	for _, file := range packages(t, "1*/*.dacpac") {
		m := packageModel(t, file)
		c := newComparer(m, m, Options{})
		library := c.library(c.source)
		for _, es := range c.expressions(c.source) {
			for _, e := range es {
				p, err := c.trial(c.source, library, e)
				if err == nil {
					err = run(t.Context(), s.db, []*trial{p})
				}
				if err != nil {
					t.Errorf("%s: %v: %s", file, err, e.text)
					continue
				}
				asked[e.Type]++
				n := p.normal()
				if got, want := module.Canonical(n.text, c.fold), module.Canonical(e.text, c.fold); n.refused != "" || got != want {
					t.Errorf("%s: %s %s: got %s, want %s (%s)\n%s", file, e.Type, e.Name, got, want, n.refused, p.sql)
				}
			}
		}
	}
	for w := range normalized {
		if asked[w.typ] == 0 {
			t.Errorf("no %s was asked about", w.typ)
		}
	}
	t.Log(asked)
}

// A user with no rights gets the same, and nothing stays behind.
func TestLiveNormalRights(t *testing.T) {
	t.Parallel()
	s := live(t)
	c := s.session(t, "gosmo_normal_rights", "")
	if _, err := c.ExecContext(t.Context(), "CREATE USER nobody WITHOUT LOGIN; EXECUTE AS USER = 'nobody'"); err != nil {
		t.Fatal(err)
	}
	made := func(text string) *model.Model {
		m := &model.Model{}
		table(m, "[dbo].[t]", "a")
		check(m, "[dbo].[c]", "[dbo].[t]", text)
		return m
	}
	if d := diff(t, made("a in (1, 2)"), made("([a]=(2) OR [a]=(1))"), normalizing(c)); len(d.Changes) > 0 {
		t.Errorf("%s", d)
	}
	var left sql.NullInt64
	if err := c.QueryRowContext(t.Context(), "SELECT OBJECT_ID('tempdb.."+trialTable+"')").Scan(&left); err != nil || left.Valid {
		t.Errorf("the table is there: %v, %v", left, err)
	}
	if _, err := c.ExecContext(t.Context(), "REVERT"); err != nil {
		t.Fatal(err)
	}
}

// An expression that the server does not take leaves its change uncertain, says why, and is no matter to the others.
func TestLiveNormalRefused(t *testing.T) {
	t.Parallel()
	s := live(t)
	made := func(format string) *model.Model {
		m := &model.Model{}
		for i := range 2*trialsAtOnce + 50 {
			name := fmt.Sprintf("[dbo].[t%d]", i)
			table(m, name, "a")
			text := fmt.Sprintf(format, i, i+1)
			if i%90 == 7 {
				text = "dbo.Gone(a) in (" + fmt.Sprintf(format, i, i+1) + ")"
			}
			check(m, fmt.Sprintf("[dbo].[c%d]", i), name, text)
		}
		return m
	}
	start := time.Now()
	d := diff(t, made("a in (%d, %d)"), made("a = %[2]d or a = %[1]d"), normalizing(s.db))
	t.Logf("%d expressions in %v", 4*trialsAtOnce+100, time.Since(start))
	if len(d.Changes) != 3 {
		t.Errorf("%d changes:\n%s", len(d.Changes), d)
	}
	for _, x := range d.Changes {
		if !strings.Contains(x.Uncertain, "#temp table: ") {
			t.Errorf("%s: %q", x.Source.Name, x.Uncertain)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Compare(ctx, made("a in (%d, %d)"), made("a = %[2]d or a = %[1]d"), normalizing(s.db)); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
}
