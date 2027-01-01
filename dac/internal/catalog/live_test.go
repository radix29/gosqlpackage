//go:build livedb

// The elements read from a database are those of the package that Microsoft's sqlpackage
// makes of it:
//
//	go test -tags livedb ./dac/internal/catalog -run TestLive -livedb '<dsn>'
//
// Creates and drops its own databases and logins; touches nothing else.
package catalog

import (
	"bytes"
	"context"
	"database/sql"
	"flag"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/microsoft/go-mssqldb"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

var liveDSN = flag.String("livedb", "", "SQL Server DSN for the live tests")

// typesRead are the element types of the package that Read makes.
var typesRead = []string{
	"SqlTable", "SqlTableType", "SqlUserDefinedDataType", "SqlXmlSchemaCollection", "SqlPrimaryKeyConstraint", "SqlUniqueConstraint",
	"SqlForeignKeyConstraint", "SqlCheckConstraint", "SqlDefaultConstraint", "SqlEdgeConstraint", "SqlIndex", "SqlColumnStoreIndex",
	"SqlXmlIndex", "SqlSpatialIndex", "SqlStatistic", "SqlPartitionFunction", "SqlPartitionScheme", "SqlFilegroup",
	"SqlView", "SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction",
	"SqlDmlTrigger", "SqlDatabaseDdlTrigger", "SqlRule", "SqlDefault",
	"SqlDatabaseOptions", "SqlGenericDatabaseScopedConfigurationOptions", "SqlLogin", "SqlUser", "SqlRole", "SqlApplicationRole", "SqlRoleMembership", "SqlSchema", "SqlPermissionStatement", "SqlExtendedProperty",
	"SqlSequence", "SqlSynonym", "SqlSecurityPolicy",
	"SqlFullTextCatalog", "SqlFullTextStopList", "SqlFullTextIndex", "SqlSearchPropertyList", "SqlSearchProperty",
}

// otherwise are the texts that are not those of Extract, on purpose, by source.
var otherwise = map[string]map[string]string{
	"../../ddl/testdata/extra.sql": { // Extract drops the fraction of a second
		"'2024-02-03T04:05:06.007'":           "'02/03/2024 04:05:06'",
		"'2024-02-03T04:05:06.1234567+05:30'": "'02/03/2024 04:05:06 +05:30'",
	},
	"testdata/principals.sql": {
		"'2024-02-03T04:05:06.007'":           "'02/03/2024 04:05:06'",
		"'2024-02-03T14:05:06.123'":           "'02/03/2024 14:05:06'",
		"'2024-02-03T04:05:06.1234567-03:30'": "'02/03/2024 04:05:06 -03:30'",
	},
}

// notWritten matches what Extract says that a body depends on and Read does not: temporary
// tables, table variables and the columns of both, CHANGETABLE, columns of what is not there, and what the
// server does not count as a dependency.
var notWritten = regexp.MustCompile(`\.\[#|\.\[@\w+\]\.\[| SqlColumn[,}]|^$|\.\[CT\]\.\[CT\]|^\{\[dbo\]\.\[sp_who\] |^\{\[sys\]\.\[sp_executesql\] |^\[dbo\]\.\[z_parent\]\.\[z_ux\]$`)

// guessed are the columns that Read takes for ones that a body names: those of the one table
// that has a column of another's name. The last two are right, and not in Extract's package.
var guessed = map[string]string{
	"[dbo].[PDml]": "[o].[V].[Id]", "[dbo].[VUnion]": "[o].[V].[Id]", "[dbo].[PMissing]": "[dbo].[T].[Id]", "[dbo].[VMethod]": "[dbo].[Tvf].[Id]",
	"[dbo].[PPartition]": "[pf]", "[dbo].[of_x]": "[plain]", "[dbo].[AsOf]": "[dbo].[AsOf].[@at]",
}

// corrected changes what Extract has wrong: the hidden columns of a temporal table are not in
// SELECT *, DOUBLE PRECISION(5) is a real, an ordered columnstore index has the order of ORDER, and
// the vectors of a table type have dimensions.
func corrected(m *model.Model) {
	for _, e := range m.Elements {
		switch e.Name {
		case "[dbo].[Star]", "[dbo].[AOverStar]", "[dbo].[StarOf]", "[dbo].[y_star]":
			for i, r := range e.Relationships {
				if r.Name == "Columns" {
					e.Relationships[i].Entries = slices.DeleteFunc(r.Entries, func(n model.Entry) bool {
						return strings.HasSuffix(n.Element.Name, ".[f]") || strings.HasSuffix(n.Element.Name, ".[t]")
					})
				}
			}
		case "[dbo].[OrderedClustered].[cci]", "[dbo].[OrderedNonclustered].[ncci]":
			slices.Reverse(e.Relationship("OrderedColumns"))
		case "[dbo].[VectorType]":
			for i, n := range e.Relationship("Columns") {
				typ := n.Element.Relationship("TypeSpecifier")[0].Element
				typ.Properties = [][]model.Property{{{Name: "Dimension", Value: "5"}}, {{Name: "Dimension", Value: "3"}, {Name: "BaseType", Value: "1"}}}[i]
			}
		case "[dbo].[Types]":
			for _, n := range e.Relationship("Parameters") {
				if n.Element.Name == "[dbo].[Types].[@ff]" {
					typ := n.Element.Relationship("Type")[0].Element
					typ.Properties = nil
					typ.Relationship("Type")[0].Reference.Name = "[real]"
				}
			}
		}
	}
}

// live is the server of the tests.
type live struct {
	db     *sql.DB
	smo    *gosmo.Server
	tool   *oracle.Tool
	server oracle.Server
	major  int
}

func connect(t *testing.T) *live {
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
	var port int
	if err := db.QueryRowContext(t.Context(), "SELECT local_tcp_port FROM sys.dm_exec_connections WHERE session_id = @@SPID").Scan(&port); err != nil {
		t.Fatal(err)
	}
	pass, _ := u.User.Password()
	return &live{db: db, smo: smo, tool: tool, major: smo.Info().VersionMajor,
		server: oracle.Server{Host: u.Hostname(), Port: strconv.Itoa(port), User: u.User.Username(), Password: pass}}
}

func (l *live) execute(ctx context.Context, t *testing.T, q string) {
	t.Helper()
	if _, err := l.db.ExecContext(ctx, q); err != nil {
		t.Errorf("%v\n%s", err, q)
	}
}

// create makes the database name anew, empty if source is, and drops it after the test.
func (l *live) create(t *testing.T, name, source string) {
	t.Helper()
	var batches []string
	if source != "" {
		var err error
		if batches, err = oracle.CorpusBatches(source, l.major); err != nil {
			t.Fatal(err)
		}
	}
	drop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		l.execute(ctx, t, "IF DB_ID('"+name+"') IS NOT NULL BEGIN ALTER DATABASE "+name+" SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE "+name+"; END")
	}
	drop()
	t.Cleanup(drop)
	c, err := l.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, b := range slices.Concat([]string{"CREATE DATABASE " + name, "USE " + name}, batches, []string{"USE master"}) {
		if _, err := c.ExecContext(t.Context(), b); err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
	}
}

// logins makes those of the corpus, which has users for them.
func (l *live) logins(t *testing.T) {
	for _, name := range []string{"gosmo_dac_login", "gosmo_dac_disabled"} {
		l.execute(t.Context(), t, "IF SUSER_ID('"+name+"') IS NULL CREATE LOGIN "+name+" WITH PASSWORD = 'Gosmo-dac-1!'")
		t.Cleanup(func() { l.execute(context.Background(), t, "DROP LOGIN "+name) })
	}
	l.execute(t.Context(), t, "ALTER LOGIN gosmo_dac_disabled DISABLE")
}

func TestLive(t *testing.T) {
	live := connect(t)
	tool, server, major := live.tool, live.server, live.major
	live.logins(t)

	t.Run("all", func(t *testing.T) {
		const corpus = "../../testdata/corpus/"
		for i, source := range []string{corpus + "empty.sql", corpus + "names.sql", corpus + "schema.sql", corpus + "types.sql", corpus + "options.sql",
			corpus + "server.sql", corpus + "memory.sql", corpus + "unimportable.sql", corpus + "heads.sql", corpus + "attributes.sql", "../../ddl/testdata/extra.sql", "../../ddl/testdata/order.sql", "../../ddl/testdata/database.sql", "testdata/extra.sql", "testdata/modules.sql", "testdata/principals.sql",
			corpus + "fulltext.sql", corpus + "search.sql", "testdata/fulltext.sql"} {
			t.Run(source, func(t *testing.T) {
				if major < 14 && (strings.HasSuffix(source, "fulltext.sql") || strings.HasSuffix(source, "search.sql")) {
					t.Skip("the test server of 2016 has no full-text search")
				}
				t.Parallel()
				name := "gosmo_catalog_" + strconv.Itoa(i)
				live.create(t, name, source)

				// The packages of the corpus are there, which TestLiveCorpus of the oracle checks.
				file := strings.TrimSuffix(filepath.Base(source), ".sql") + ".dacpac"
				if strings.HasPrefix(source, corpus) {
					file = filepath.Join("../../testdata/packages", strconv.Itoa(major), file)
				} else {
					file = filepath.Join(t.TempDir(), file)
					if err := tool.Extract(t.Context(), server, name, file); err != nil {
						t.Fatal(err)
					}
				}
				live.compare(t, name, file, Options{AllowUnsupportedObjects: true}, otherwise[source])
			})
		}
	})
}

// compare reads the database name and compares that with file, Extract's package of it.
func (l *live) compare(t *testing.T, name, file string, o Options, replace map[string]string) {
	t.Helper()
	b, err := oracle.ReadPart(file, "model.xml")
	if err != nil {
		t.Fatal(err)
	}
	want, err := model.Read(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	got, refused, err := Read(t.Context(), l.smo.DatabaseRef(name), o)
	for _, r := range refused {
		t.Log(r)
		if !strings.HasPrefix(r.Type, "Sql") {
			t.Errorf("a type that the inventory does not know: %s", r)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	if got.Provider != want.Provider {
		t.Errorf("Provider %s, want %s", got.Provider, want.Provider)
	}
	acceptedByScript(t, l.tool, file, want, got, replace)
	known := onlyRead(want)
	corrected(known)
	compareBodies(t, bodies(known), bodies(got))
	diff, err := oracle.ModelDiff(written(t, known, nil), written(t, got, replace))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range diff {
		t.Errorf("%.6000s", d)
	}
	if len(known.Elements) != len(got.Elements) {
		t.Errorf("%d elements, want %d", len(got.Elements), len(known.Elements))
	}
}

// TestLiveOptions leaves out what Extract does with the same properties.
func TestLiveOptions(t *testing.T) {
	live := connect(t)
	live.logins(t)
	t.Run("all", func(t *testing.T) {
		for i, source := range []string{"testdata/principals.sql", "../../testdata/corpus/options.sql"} {
			t.Run(source, func(t *testing.T) {
				t.Parallel()
				name := "gosmo_catalog_options_" + strconv.Itoa(i)
				live.create(t, name, source)
				for j, c := range []struct {
					properties string
					o          Options
				}{
					{"IgnorePermissions=True", Options{IgnorePermissions: true}},
					{"IgnorePermissions=False IgnoreExtendedProperties=True IgnoreUserLoginMappings=True", Options{IgnoreExtendedProperties: true, IgnoreLogins: true}},
					{"IgnorePermissions=False ExtractReferencedServerScopedElements=False", Options{IgnoreServerObjects: true}},
					{"IgnoreUserLoginMappings=True ExtractReferencedServerScopedElements=False", Options{IgnorePermissions: true, IgnoreLogins: true, IgnoreServerObjects: true}},
				} {
					t.Run(strconv.Itoa(j), func(t *testing.T) {
						t.Parallel()
						t.Log(c.properties)
						file := filepath.Join(t.TempDir(), "theirs.dacpac")
						if err := live.tool.Extract(t.Context(), live.server, name, file, strings.Fields(c.properties)...); err != nil {
							t.Fatal(err)
						}
						c.o.AllowUnsupportedObjects = true
						replace := otherwise[source]
						if c.o.IgnoreExtendedProperties { // which have the texts
							replace = nil
						}
						live.compare(t, name, file, c.o, replace)
					})
				}
			})
		}
	})
}

// acceptedByScript puts what was read in the place of what Extract has, and has Microsoft's
// Script compare the two packages.
func acceptedByScript(t *testing.T, tool *oracle.Tool, file string, want, got *model.Model, replace map[string]string) {
	mixed := *want
	mixed.Elements = slices.Clone(got.Elements)
	for _, e := range got.Elements {
		renumber(e)
	}
	for _, e := range want.Elements {
		if !slices.Contains(typesRead, e.Type) {
			mixed.Elements = append(mixed.Elements, e)
		}
	}
	// Script does not take the clauses of an edge constraint for a set, and ends with a failed
	// cast when their order differs: written sorts them.
	write := func(name string, m *model.Model, replace map[string]string) string {
		to := filepath.Join(t.TempDir(), name)
		if err := oracle.WriteWithModel(file, to, written(t, m, replace)); err != nil {
			t.Fatal(err)
		}
		return to
	}
	ours, theirs := write("ours.dacpac", &mixed, replace), write("theirs.dacpac", want, nil)
	self, err := tool.PackageDiff(t.Context(), theirs, theirs) // not always empty
	if err != nil {
		t.Fatal(err)
	}
	diff, err := tool.PackageDiff(t.Context(), ours, theirs)
	if err != nil {
		t.Fatal(err)
	}
	diff = slices.DeleteFunc(diff, func(s string) bool {
		return strings.Contains(s, "SENSITIVITY") || s == "Alter SqlTable [dbo].[Placed]" || // W36 reads them
			strings.Contains(s, "[dbo].[VectorType]") // without dimensions in Extract's
	})
	if !slices.Equal(diff, self) {
		t.Errorf("Script finds\n%.3000s\nand in the package itself\n%.1000s", strings.Join(diff, "\n"), strings.Join(self, "\n"))
	}
}

// renumber moves the numbers of e out of the way of those in Extract's package.
func renumber(e *model.Element) {
	const far = 1000000
	if e.ID != 0 {
		e.ID += far
	}
	for _, a := range e.Annotations {
		if a.ID != 0 {
			a.ID += far
		}
	}
	for i := range e.Attached {
		e.Attached[i] += far
	}
	for _, r := range e.Relationships {
		for _, n := range r.Entries {
			if n.Element != nil {
				renumber(n.Element)
			}
			if n.Reference != nil && n.Reference.ID != 0 {
				n.Reference.ID += far
			}
		}
	}
}

// onlyRead is m without what Read leaves to others, and without what it does not write: the
// types of the server that an expression names, which columns those of a view come from, and
// the temporary tables of a module.
func onlyRead(m *model.Model) *model.Model {
	var out []*model.Element
	for _, e := range m.Elements {
		if !slices.Contains(typesRead, e.Type) {
			continue
		}
		strip(e)
		if e.Type == "SqlView" || e.Type == "SqlInlineTableValuedFunction" {
			for _, c := range e.Relationship("Columns") {
				c.Element.Relationships = nil
			}
		}
		out = append(out, e)
	}
	c := *m
	c.Elements = out
	return &c
}

func strip(e *model.Element) {
	e.Properties = slices.DeleteFunc(e.Properties, func(p model.Property) bool { return strings.HasPrefix(p.Name, "Sensitivity") })
	for i, r := range e.Relationships {
		if !strings.HasSuffix(r.Name, "Dependencies") {
			continue
		}
		var to entries
		for _, n := range r.Entries {
			if n.Reference == nil || n.Reference.External == "" {
				to.add(n)
			}
		}
		e.Relationships[i].Entries = to.all
	}
	e.Relationships = slices.DeleteFunc(e.Relationships, func(r model.Relationship) bool { return r.Name == "DynamicObjects" || len(r.Entries) == 0 })
	for _, r := range e.Relationships {
		for _, n := range r.Entries {
			if n.Element != nil {
				strip(n.Element)
			}
		}
	}
}

// bodies takes what the bodies of modules depend on out of m: names, with those that are not
// resolved in braces.
func bodies(m *model.Model) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, e := range m.Elements {
		if e.Property("BodyScript") == nil && e.Property("QueryScript") == nil && e.Relationship("FunctionBody") == nil {
			continue
		}
		isBody := func(r model.Relationship) bool { return r.Name == "BodyDependencies" || r.Name == "QueryDependencies" }
		to := map[string]bool{}
		for _, r := range e.Relationships {
			if !isBody(r) {
				continue
			}
			for _, n := range r.Entries {
				name := n.Name()
				if len(n.Unresolved) > 0 {
					var names []string
					for _, a := range n.Unresolved {
						names = append(names, a.Name+" "+a.Property("TargetTypeStorage").Value)
					}
					slices.Sort(names)
					name = "{" + strings.Join(names, ", ") + "}"
				}
				to[name] = true
			}
		}
		out[e.Name] = to
		e.Relationships = slices.DeleteFunc(e.Relationships, isBody)
	}
	return out
}

func compareBodies(t *testing.T, want, got map[string]map[string]bool) {
	for module, names := range want {
		for name := range names {
			if !got[module][name] && !notWritten.MatchString(name) {
				t.Errorf("%s does not depend on %s", module, name)
			}
		}
		for name := range got[module] {
			if !names[name] && guessed[module] != name {
				t.Errorf("%s depends on %s", module, name)
			}
		}
	}
}

// written is the model.xml of m, with some texts replaced, each of which must be there.
func written(t *testing.T, m *model.Model, replace map[string]string) []byte {
	t.Helper()
	for _, e := range m.Elements {
		// The clauses of an edge constraint are a set, and the events of a trigger.
		sortClauses(e)
		for _, r := range e.Relationships {
			if r.Name == "EventType" {
				slices.SortFunc(r.Entries, func(a, b model.Entry) int {
					return strings.Compare(a.Element.Property("EventType").Value, b.Element.Property("EventType").Value)
				})
			}
		}
	}
	var b bytes.Buffer
	if err := m.Write(&b); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	for from, to := range replace {
		if !strings.Contains(s, from) {
			t.Errorf("%s is not there", from)
		}
		s = strings.ReplaceAll(s, from, to)
	}
	return []byte(s)
}

func sortClauses(e *model.Element) {
	for _, r := range e.Relationships {
		if r.Name == "Clauses" {
			slices.SortFunc(r.Entries, func(a, b model.Entry) int { return strings.Compare(clause(a), clause(b)) })
		}
	}
}

func clause(n model.Entry) string {
	return n.Element.Relationship("FromTable")[0].Name() + n.Element.Relationship("ToTable")[0].Name()
}
