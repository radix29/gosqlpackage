//go:build livedb

// The objects that the generator creates are those of the package: Microsoft's
// sqlpackage extracts them again, and the two models are compared.
//
//	go test -tags livedb ./dac/ddl -run TestLive -livedb '<dsn>'
//
// Creates and drops its own databases, and the logins of the packages; touches nothing else.
package ddl

import (
	"bytes"
	"context"
	"database/sql"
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

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

var liveDSN = flag.String("livedb", "", "SQL Server DSN for the live tests")

type liveServer struct {
	oracle.Server
	db    *sql.DB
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
	s := &liveServer{db: db, tool: tool}
	var port int
	if err := db.QueryRowContext(t.Context(), `
SELECT CONVERT(int, SERVERPROPERTY('ProductMajorVersion')), local_tcp_port FROM sys.dm_exec_connections WHERE session_id = @@SPID`).Scan(&s.major, &port); err != nil {
		t.Fatalf("read the server: %v", err)
	}
	pass, _ := u.User.Password()
	s.Server = oracle.Server{Host: u.Hostname(), Port: strconv.Itoa(port), User: u.User.Username(), Password: pass}
	return s
}

func (s *liveServer) drop(t *testing.T, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := s.db.ExecContext(ctx, "IF DB_ID('"+name+"') IS NOT NULL BEGIN ALTER DATABASE "+name+" SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE "+name+"; END"); err != nil {
		t.Errorf("drop %s: %v", name, err)
	}
}

// session is a connection of its own, in a new database that is dropped when t
// ends.
func (s *liveServer) session(t *testing.T, name, options string) *sql.Conn {
	t.Helper()
	s.drop(t, name)
	if _, err := s.db.ExecContext(t.Context(), "CREATE DATABASE "+name+options); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.drop(t, name) })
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

func (s *liveServer) extract(t *testing.T, database string, properties ...string) *model.Model {
	t.Helper()
	file := filepath.Join(t.TempDir(), "x.dacpac")
	if err := s.tool.Extract(t.Context(), s.Server, database, file, properties...); err != nil {
		t.Fatal(err)
	}
	return readPackage(t, file)
}

func TestLiveCreate(t *testing.T) {
	s := live(t)
	t.Run("all", func(t *testing.T) {
		for _, name := range []string{"schema", "options", "types", "names", "heads", "attributes", "fulltext", "search", "memory", "extra", "database", "order", "broker", "server", "shop", "blind_order", "blind_schema",
			"e2e_comprehensive", "body_dependencies_aliases", "index_options", "constraint_nocheck", "instead_of_triggers", "view_options", "security_objects", "temporal_tables", "broker_project"} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				switch name {
				case "extra", "database", "order":
					source := "gosmo_ddl_" + name + "_source"
					s.create(t, name, source)
					s.roundTrip(t, name, s.extract(t, source))
				case "blind_order":
					s.create(t, "order", "gosmo_ddl_blind_source")
					file := filepath.Join(t.TempDir(), "order.dacpac")
					if err := s.tool.Extract(t.Context(), s.Server, "gosmo_ddl_blind_source", file); err != nil {
						t.Fatal(err)
					}
					s.blind(t, file)
				case "blind_schema":
					s.blind(t, fmt.Sprintf("../testdata/packages/%d/schema.dacpac", s.major))
				case "shop":
					s.shop(t)
				case "broker_project":
					s.project(t, "broker")
				case "e2e_comprehensive", "body_dependencies_aliases", "index_options", "constraint_nocheck", "instead_of_triggers", "view_options", "security_objects", "temporal_tables":
					if name == "body_dependencies_aliases" && s.major < 14 {
						t.Skip("STRING_AGG is new in 2017")
					}
					s.project(t, name)
				default:
					if (name == "fulltext" || name == "search") && s.major < 14 {
						t.Skip("the test server of 2016 has no full-text search")
					}
					s.roundTrip(t, name, corpusModel(t, fmt.Sprintf("%d/%s", s.major, name)))
				}
			})
		}
	})
}

// create makes database from a source in testdata.
func (s *liveServer) create(t *testing.T, name, database string) {
	t.Helper()
	batches, err := oracle.CorpusBatches("testdata/"+name+".sql", s.major)
	if err != nil {
		t.Fatal(err)
	}
	c := s.session(t, database, "")
	for _, b := range batches {
		if _, err := c.ExecContext(t.Context(), b); err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
	}
}

// blind creates the objects of a package without dependencies, so that the names in the
// texts give the order and what fails is tried again. They are the same objects.
func (s *liveServer) blind(t *testing.T, file string) {
	t.Helper()
	m, blind := readPackage(t, file), readPackage(t, file)
	keepWritten(t, m)
	keepWritten(t, blind)
	dropDependencies(blind.Elements)
	s.compare(t, "blind_"+strings.TrimSuffix(filepath.Base(file), ".dacpac"), blind, m)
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
		if err := s.db.QueryRowContext(t.Context(), "SELECT CONVERT(bit, IIF(SUSER_ID("+tsql.QuoteLiteral(name[0])+") IS NULL, 0, 1))").Scan(&is); err != nil {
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

// build creates in c the objects of m that the generator writes, and runs rows before
// the batches that are for after them. guessed tells that the order rests on the names in
// the texts, when a statement may fail at first.
func (s *liveServer) build(t *testing.T, c *sql.Conn, m *model.Model, guessed bool, rows ...string) {
	t.Helper()
	g := New(m, model.Platform{Major: s.major})
	s.dropLogins(t, m)
	var elements []*model.Element
	for _, e := range m.Elements {
		if slices.Contains(written, e.Type) {
			elements = append(elements, e)
		}
	}
	all, err := g.CreateAll(elements)
	if err != nil {
		t.Fatal(err)
	}
	again := 0
	exec := func(ctx context.Context, x Statement) error {
		onOff := map[bool]string{true: "ON", false: "OFF"}
		if _, err := c.ExecContext(ctx, "SET QUOTED_IDENTIFIER "+onOff[x.Settings.QuotedIdentifiers]+"; SET ANSI_NULLS "+onOff[x.Settings.AnsiNulls]); err != nil {
			return err
		}
		_, err := c.ExecContext(ctx, x.SQL)
		if err != nil {
			again++
			if !guessed {
				t.Errorf("not in its place: %v\n%s", err, x.SQL)
			}
		}
		return err
	}
	after := slices.IndexFunc(all, func(x Statement) bool { return x.AfterRows })
	if after < 0 {
		after = len(all)
	}
	if err := Run(t.Context(), all[:after], exec); err != nil {
		t.Fatal(err)
	}
	for _, e := range elements {
		if e.Type != "SqlSequence" {
			continue
		}
		out, err := g.Advance(e)
		if err != nil {
			t.Fatal(err)
		}
		if err := Run(t.Context(), out, exec); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range rows {
		if _, err := c.ExecContext(t.Context(), r); err != nil {
			t.Fatalf("%v\n%s", err, r)
		}
	}
	if err := Run(t.Context(), all[after:], exec); err != nil {
		t.Fatal(err)
	}
	if again > 0 {
		t.Logf("%d of %d statements failed at first", again, len(all))
	}
}

// The rows of period columns go in before the period is there, and a view with
// SELECT * is made after HIDDEN: made before, it would show the hidden columns, which
// Microsoft's Extract does not tell.
func TestLiveRowsOfTemporal(t *testing.T) {
	s := live(t)
	m := corpusModel(t, fmt.Sprintf("%d/schema", s.major))
	keepWritten(t, m)
	view := &model.Element{}
	for _, e := range corpusModel(t, fmt.Sprintf("%d/schema", s.major)).Elements {
		if e.Name == "[dbo].[Checked]" {
			view = e
		}
	}
	const text, body = "CREATE VIEW dbo.Star AS SELECT * FROM dbo.Temporal", "SELECT * FROM dbo.Temporal"
	view.Name = "[dbo].[Star]"
	view.Property("QueryScript").Value = body
	view.Properties = slices.DeleteFunc(view.Properties, func(p model.Property) bool { return p.Name == "IsViewMetadata" || p.Name == "IsWithCheckOption" })
	view.Relationships = []model.Relationship{{Name: "QueryDependencies", Entries: []model.Entry{{Reference: &model.Reference{Name: "[dbo].[Temporal]"}}}}}
	a := view.Annotation("SysCommentsObjectAnnotation")
	a.Properties = []model.Property{{Name: "Length", Value: strconv.Itoa(len(text))}, {Name: "StartLine", Value: "1"}, {Name: "StartColumn", Value: "1"},
		{Name: "HeaderContents", Value: strings.TrimSuffix(text, body)}}
	if got, ok := view.ModuleText(); !ok || got != text {
		t.Fatalf("the view is %q", got)
	}
	view.Attached = nil
	view.Relationships = append(view.Relationships, model.Relationship{Name: "Schema", Entries: []model.Entry{{Reference: &model.Reference{Name: "[dbo]", External: "BuiltIns"}}}})
	m.Elements = append([]*model.Element{view}, m.Elements...)

	c := s.session(t, "gosmo_ddl_rows", databaseOptions(m))
	s.build(t, c, m, false, `INSERT dbo.Temporal (id, v, f, t) VALUES (1, N'uno', '2024-02-01', '9999-12-31T23:59:59.9999999');
INSERT hist.Temporal (id, v, f, t) VALUES (1, N'one', '2024-01-01', '2024-02-01');`)
	var then, columns string
	if err := c.QueryRowContext(t.Context(), `SELECT (SELECT v FROM dbo.Temporal FOR SYSTEM_TIME AS OF '2024-01-15'),
	STUFF((SELECT ',' + name FROM sys.columns WHERE object_id = OBJECT_ID('dbo.Star') ORDER BY column_id FOR XML PATH('')), 1, 1, '')`).Scan(&then, &columns); err != nil {
		t.Fatal(err)
	}
	if then != "one" || columns != "id,v" {
		t.Errorf("the row was %q, the view has %s", then, columns)
	}
}

// databaseOptions are those that the comparison depends on.
func databaseOptions(m *model.Model) string {
	for _, e := range m.Elements {
		if e.Type == "SqlDatabaseOptions" {
			return " COLLATE " + e.Property("Collation").Value
		}
	}
	return ""
}

func (s *liveServer) roundTrip(t *testing.T, name string, m *model.Model) {
	t.Helper()
	keepWritten(t, m)
	s.compare(t, name, m, m)
}

// compare creates the objects of from and expects those of m.
func (s *liveServer) compare(t *testing.T, name string, from, m *model.Model) {
	t.Helper()
	database := "gosmo_ddl_" + name
	// German: a date that is not in ISO form would change its month and day.
	c := s.session(t, database, databaseOptions(m))
	if _, err := c.ExecContext(t.Context(), "SET LANGUAGE Deutsch"); err != nil {
		t.Fatal(err)
	}
	s.build(t, c, from, from != m)
	got := s.extract(t, database)
	keepWritten(t, got)
	diff, err := oracle.ModelDiff(comparable(t, m), comparable(t, got))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range diff {
		t.Error(d)
	}
}

// keepWritten takes out of m the tables that the generator refuses, and what is on
// them.
func keepWritten(t *testing.T, m *model.Model) {
	t.Helper()
	g := New(m, model.Platform{})
	refused := map[string]bool{} // tables
	for _, e := range m.Elements {
		if e.Type != "SqlTable" {
			continue
		}
		if _, err := g.Create(e); err != nil {
			refused[e.Name] = true
		}
	}
	m.Elements = slices.DeleteFunc(m.Elements, func(e *model.Element) bool {
		if refused[e.Name] {
			return true
		}
		if slices.Contains(written, e.Type) && g.inlineIn(e) == nil {
			if out, err := g.Create(e); out == nil && err == nil {
				return true // in the text of a function
			}
		}
		for _, r := range []string{"DefiningTable", "IndexedObject", "Subject", "Parent"} {
			if n := e.Relationship(r); len(n) == 1 && refused[n[0].Reference.Name] {
				return true
			}
		}
		return false
	})
}

// comparable is m without the objects that the generator does not write, and
// without two things that it does not carry over: the last value of an identity
// column, which comes with the rows, and that the name of a disabled constraint
// was made up by the server. The clauses of an edge constraint are sorted: Extract
// gives them in an order of the database's own.
func comparable(t *testing.T, m *model.Model) []byte {
	t.Helper()
	var b bytes.Buffer
	c := *m
	c.Elements = nil
	gone := map[int]bool{}
	for _, e := range m.Elements {
		for _, n := range e.Relationship("Columns") {
			if n.Element != nil {
				n.Element.Annotations = slices.DeleteFunc(n.Element.Annotations, func(a *model.Annotation) bool { return a.Type == "OnlinePropertyAnnotation" })
			}
		}
		if e.Name != "" && isTrue(e, "IsDisabled") {
			e.Annotations = slices.DeleteFunc(e.Annotations, func(a *model.Annotation) bool {
				inline := a.Type == "SqlInlineConstraintAnnotation"
				gone[a.ID] = gone[a.ID] || inline
				return inline
			})
		}
	}
	for _, e := range m.Elements {
		if e.Type == "SqlLogin" { // each package has another
			e.Properties = slices.DeleteFunc(e.Properties, func(p model.Property) bool { return p.Name == "Password" })
		}
		if e.Type == "SqlEdgeConstraint" {
			slices.SortFunc(e.Relationship("Clauses"), func(a, b model.Entry) int {
				key := func(n model.Entry) string {
					return n.Element.Relationship("FromTable")[0].Reference.Name + n.Element.Relationship("ToTable")[0].Reference.Name
				}
				return strings.Compare(key(a), key(b))
			})
		}
		e.Attached = slices.DeleteFunc(e.Attached, func(id int) bool { return gone[id] })
		if slices.Contains(written, e.Type) {
			c.Elements = append(c.Elements, e)
		}
	}
	if err := c.Write(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// shop is a package built from a project, whose expressions are not as the server
// writes them: the names of what is there are compared, not the models.
func (s *liveServer) shop(t *testing.T) {
	m := corpusModel(t, "projects/shop")
	c := s.session(t, "gosmo_ddl_shop", "")
	s.build(t, c, m, false)
	var columns, constraints, indexes int
	if err := c.QueryRowContext(t.Context(), `SELECT
	(SELECT COUNT(*) FROM sys.columns WHERE object_id IN (SELECT object_id FROM sys.tables)),
	(SELECT COUNT(*) FROM sys.objects WHERE parent_object_id IN (SELECT object_id FROM sys.tables) AND type IN ('PK', 'UQ', 'F', 'C', 'D')),
	(SELECT COUNT(*) FROM sys.indexes WHERE name = `+tsql.QuoteLiteral("IX_kind")+` AND has_filter = 1)`).Scan(&columns, &constraints, &indexes); err != nil {
		t.Fatal(err)
	}
	if columns != 10 || constraints != 9 || indexes != 1 {
		t.Errorf("%d columns, %d constraints, %d indexes", columns, constraints, indexes)
	}
}

// project creates a package built from a project. As in shop the expressions differ,
// so what Microsoft extracts is compared by type and name.
func (s *liveServer) project(t *testing.T, name string) {
	m := corpusModel(t, "projects/"+name)
	m.Elements = slices.DeleteFunc(m.Elements, func(e *model.Element) bool {
		p := e.Property("AuthenticationType")
		return p != nil && p.Value == "4" // the test servers have no Microsoft Entra ID
	})
	database := "gosmo_ddl_project_" + name // broker is the name of two
	s.build(t, s.session(t, database, ""), m, false)
	names := func(m *model.Model) []string {
		var out []string
		for _, e := range m.Elements {
			// A project does not tell what the server grants to public.
			if slices.Contains(written, e.Type) && !strings.HasPrefix(e.Name, "[Grant.ViewAnyColumn") && e.Name != "[AutoCreatedLocal]" {
				out = append(out, e.Type+" "+e.Name)
			}
		}
		slices.Sort(out)
		return out
	}
	var properties []string
	if slices.ContainsFunc(m.Elements, func(e *model.Element) bool { return e.Type == "SqlRoute" }) {
		properties = []string{"ExtractApplicationScopedObjectsOnly=False", "IgnorePermissions=False", "IgnoreExtendedProperties=False", "IgnoreUserLoginMappings=False"} // else it has no routes
	}
	if got, want := names(s.extract(t, database, properties...)), names(m); !slices.Equal(got, want) {
		only := func(a, b []string) string {
			return strings.Join(slices.DeleteFunc(slices.Clone(a), func(n string) bool { return slices.Contains(b, n) }), "\n")
		}
		t.Errorf("%d and %d objects; only got\n%s\nonly wanted\n%s", len(got), len(want), only(got, want), only(want, got))
	}
}
