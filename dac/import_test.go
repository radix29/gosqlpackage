package dac

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/gosmo"
	"github.com/radix29/gosmo/gosmotest"

	mssql "github.com/microsoft/go-mssqldb"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// writes is what f was told to do.
func writes(f *gosmotest.Fake) []string {
	var out []string
	for _, q := range f.Queries() {
		if q.Exec {
			out = append(out, q.Text)
		}
	}
	return out
}

// What cannot be imported is refused before the server is told to do anything.
func TestImportRefuses(t *testing.T) {
	full := func(name string) *dacpac.Package {
		p, _ := openPackage(t, "testdata/packages/17/"+name+".bacpac")
		return p
	}
	_, refused := openPackage(t, "testdata/packages/17/memory.bacpac") // an index that the server would not take, so neither its table
	for _, e := range refused.Elements {
		if e.Name == "[dbo].[Mem].[ix_a]" {
			e.Properties = append(e.Properties, model.Property{Name: "FillFactor", Value: "50"})
		}
	}
	for _, c := range []struct {
		name string
		p    *dacpac.Package
		o    ImportOptions
		info func(*gosmotest.Info)
		want error
		says string
	}{
		{"unsupported", full("memory"), ImportOptions{Model: refused}, nil, nil, "cannot be created"},
		{"wrong checksum", changedModel(t, "testdata/packages/17/empty.bacpac"), ImportOptions{}, nil, dacpac.ErrChecksum, ""},
		{"rows of no table", full("types"), ImportOptions{Model: func() *model.Model { _, m := openPackage(t, "testdata/packages/17/empty.bacpac"); return m }()}, nil, dacpac.ErrFormat, "no table for the rows"},
		{"unknown schema version", full("empty"), ImportOptions{AllowUnsupportedObjects: true, Model: &model.Model{SchemaVersion: "9.9", Provider: "Microsoft.Data.Tools.Schema.Sql.Sql160DatabaseSchemaProvider"}}, nil, nil, "schema version"},
		{"old server", full("empty"), ImportOptions{}, func(i *gosmotest.Info) { i.ProductVersion = "12.0.5000.0" }, gosmo.ErrUnsupportedVersion, "2016 SP1"},
		{"Synapse", full("empty"), ImportOptions{}, func(i *gosmotest.Info) { i.EngineEdition = gosmo.EngineAzureSynapse }, gosmo.ErrUnsupported, ""},
	} {
		f := gosmotest.New(t)
		if c.info != nil {
			c.info(&f.Info)
		}
		got, err := Import(t.Context(), f.Server(), c.p, "d", c.o)
		if err == nil || got != nil || c.want != nil && !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %+v, %v", c.name, got, err)
		}
		if w := writes(f); len(w) > 0 {
			t.Errorf("%s: it ran %s", c.name, w)
		}
	}
	// All of it is listed, and nothing else: a full-text index has the name of its table. Without full-text search there are
	// its six indexes, and the three modules that search one; the procedure that reads one of these is none of them.
	for name, n := range map[string]int{"fulltext": 9} {
		_, err := Import(t.Context(), fullTextServer(t, false).Server(), full(name), "d", ImportOptions{})
		if e, ok := errors.AsType[*UnsupportedError](err); !ok || len(e.Refused) != n {
			t.Errorf("%s: want %d: %v", name, n, err)
		}
	}
}

// fullTextServer answers whether full-text search is installed.
func fullTextServer(t *testing.T, installed bool) *gosmotest.Fake {
	n := map[bool]int64{true: 1}[installed]
	return gosmotest.New(t).On("IsFullTextInstalled", gosmotest.Rows([]any{n, int64(0), int64(1), int64(2)})).
		On("sys.fulltext_languages", gosmotest.Rows()).On("sys.fulltext_document_types", gosmotest.Rows())
}

// importServer answers as a server would that has no database d until it is told to make
// it; there is the row of it when it was there before.
func importServer(t *testing.T, there bool) *gosmotest.Fake {
	f := gosmotest.New(t)
	f.OnExec("CREATE DATABASE", func(gosmotest.Query) gosmotest.Result { there = true; return gosmotest.Result{} })
	row := gosmotest.Rows([]any{"d", int64(7), "ONLINE", "FULL", int64(160), "Latin1_General_CI_AS", "Latin1_General_CI_AS", false, time.Now(), int64(0), false})
	f.On("FROM sys.databases", func(q gosmotest.Query) gosmotest.Result {
		if !there {
			return gosmotest.Rows()(q)
		}
		return row(q)
	})
	return f
}

// After a failure behind the first change there is a result, with the phase and what was
// made. No statement comes after it, and the settings of a batch are those of its text.
func TestImportFails(t *testing.T) {
	p, _ := openPackage(t, "testdata/packages/17/schema.bacpac")
	f := importServer(t, false)
	f.OnExec("CREATE SCHEMA [hist]", gosmotest.Fail(mssql.Error{Number: 9001, Class: 21, Message: "the log is gone"}))
	var phases []ImportPhase
	got, err := Import(t.Context(), f.Server(), p, "d", ImportOptions{MaxSizeGB: 5, Progress: func(p ImportProgress) { phases = append(phases, p.Phase) }})
	if e, ok := gosmo.AsSQLError(err); !ok || e.Number != 9001 {
		t.Fatal(err)
	}
	if !got.Created || got.Phase != ImportSchema || got.Rows != 0 || len(got.Notes) != 1 || !slices.Equal(phases, []ImportPhase{ImportDatabase, ImportSchema}) {
		t.Errorf("%+v, %v", got, phases)
	}
	w := writes(f)
	if len(w) < 3 || w[0] != "CREATE DATABASE [d] COLLATE SQL_Latin1_General_CP1_CI_AS" || !strings.Contains(w[len(w)-1], "CREATE SCHEMA [hist]") {
		t.Errorf("%q", w)
	}
}

// A database that is there is looked at only, when it will not do.
func TestImportNotEmpty(t *testing.T) {
	p, _ := openPackage(t, "testdata/packages/17/schema.bacpac")
	for _, c := range []struct {
		answer []any // objects, one of them, whether case is ignored
		want   error
		says   string
	}{
		{[]any{int64(2), "[dbo].[t]", true}, ErrNotEmpty, "2 objects, among them [dbo].[t]"},
		{[]any{int64(0), nil, false}, gosmo.ErrUnsupported, "is case-sensitive"},
	} {
		f := importServer(t, true)
		f.On("FROM sys.objects o", gosmotest.Rows(c.answer))
		got, err := Import(t.Context(), f.Server(), p, "D", ImportOptions{})
		if got != nil || !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%+v, %v", got, err)
		}
		if w := writes(f); len(w) > 0 {
			t.Errorf("it ran %q", w)
		}
	}
}

// What a database has that is there: its triggers go before all else, what the package has is altered, the rest is dropped, and logins are left alone.
func TestImportAdapts(t *testing.T) {
	to := func(relationship, name string) model.Relationship {
		return model.Relationship{Name: relationship, Entries: []model.Entry{{Reference: &model.Reference{Name: name}}}}
	}
	schema := func(name string, owner ...model.Relationship) *model.Element {
		return &model.Element{Type: "SqlSchema", Name: name, Relationships: owner}
	}
	filegroup := func(name string) *model.Element {
		return &model.Element{Type: "SqlFilegroup", Name: name, Properties: []model.Property{{Name: "ContainsMemoryOptimizedData", Value: "True"}}}
	}
	role := &model.Element{Type: "SqlRole", Name: "[r]"}
	still := &model.Element{Type: "SqlFilegroup", Name: "[still]", Properties: []model.Property{{Name: "IsReadOnly", Value: "True"}}}
	of := func(elements ...*model.Element) *model.Model {
		return &model.Model{SchemaVersion: "3.5", Provider: "Microsoft.Data.Tools.Schema.Sql.Sql170DatabaseSchemaProvider", CollationLCID: 1033, Elements: elements}
	}
	adapt := func(m *model.Model, there *ReadResult) (*importer, error) {
		im := &importer{name: "d", model: m, elements: m.Elements, target: model.Platform{Major: 17}, result: &ImportResult{}, memory: []ddl.Statement{{SQL: "one"}}}
		return im, im.adapt(t.Context(), there)
	}
	im, err := adapt(of(role, still, schema("[s]", to("Authorizer", "[r]"))), &ReadResult{Model: of(role, still, schema("[S]"), schema("[old]"), filegroup("[f]"),
		&model.Element{Type: "SqlLogin", Name: "[l]"},
		&model.Element{Type: "SqlDatabaseDdlTrigger", Name: "[g]"},
		&model.Element{Type: "SqlExtendedProperty", Name: "[SqlDatabaseDdlTrigger].[g].[p]", Relationships: []model.Relationship{to("Host", "[g]")}}),
		LeftOut: []ddl.Refused{{Element: &model.Element{Type: "SqlCertificate", Name: "[c]"}, Err: ddl.ErrUnsupported}}})
	if err != nil {
		t.Fatal(err)
	}
	var did []string
	for _, x := range im.before {
		did = append(did, x.SQL)
	}
	if want := []string{"DROP TRIGGER [g] ON DATABASE;", "ALTER DATABASE CURRENT MODIFY FILEGROUP [still] READ_WRITE;", "DROP SCHEMA [old];", "ALTER AUTHORIZATION ON SCHEMA::[s] TO [r];"}; !slices.Equal(did, want) || len(im.after) != 1 || !strings.HasSuffix(im.after[0].SQL, "[still] READ_ONLY;") || len(im.inMaster)+len(im.memory) > 0 {
		t.Errorf("%q, %+v", did, im)
	}
	if got := elementNames(im.result.Dropped); got != "[g], [old]" {
		t.Errorf("dropped %s", got)
	}
	if n := im.result.Notes; len(n) != 1 || !strings.Contains(n[0], "1 things of it are not supported and stay: SqlCertificate [c]") {
		t.Errorf("%q", n)
	}
	if _, err := adapt(of(filegroup("[a]")), &ReadResult{Model: of(filegroup("[b]"))}); !errors.Is(err, ErrNotEmpty) || !strings.Contains(err.Error(), "the filegroup [b]") {
		t.Error(err)
	}
	if _, err := adapt(of(role), &ReadResult{Model: of(), LeftOut: []ddl.Refused{{Element: role, Err: ddl.ErrUnsupported}}}); !errors.Is(err, ddl.ErrInTheWay) {
		t.Error(err)
	}
}

// Azure SQL Database: the service tier, and the login in master.
func TestImportAzure(t *testing.T) {
	p, m := openPackage(t, "testdata/packages/17/empty.bacpac")
	login := &model.Element{Type: "SqlLogin", Name: "[l]", Properties: []model.Property{{Name: "Password", Value: "secret"}}}
	m.Elements = append(m.Elements, login)
	f := importServer(t, false)
	f.Info.EngineEdition = gosmo.EngineAzureSQLDatabase
	f.Info.ProductVersion = "12.0.2000.8"
	if _, err := Import(t.Context(), f.Server(), p, "d", ImportOptions{Model: m, Edition: "Standard", ServiceObjective: "S0", MaxSizeGB: 5}); err != nil {
		t.Fatal(err)
	}
	made, in := false, []string{}
	for _, q := range f.Queries() {
		made = made || strings.HasSuffix(q.Text, " (MAXSIZE = 5 GB, EDITION = 'Standard', SERVICE_OBJECTIVE = 'S0')")
		if strings.Contains(q.Text, "CREATE LOGIN") {
			in = append(in, q.Database)
		}
	}
	if !made || !slices.Equal(in, []string{"master"}) {
		t.Errorf("made %v, the login in %q", made, in)
	}
}

func TestReseed(t *testing.T) {
	got := reseed("[a].[b']", "-7")
	for _, want := range []string{"@last decimal(38, 0) = -7,", "OBJECT_ID(N'[a].[b'']')", "DBCC CHECKIDENT (N'[a].[b'']', RESEED, @step)"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
}

// The first error ends the others and is the one that is told; order and number hold.
func TestParallel(t *testing.T) {
	first := errors.New("first")
	var ran []int
	job := func(n int, err error) func(context.Context) error {
		return func(context.Context) error { ran = append(ran, n); return err }
	}
	err := parallel(t.Context(), 1, []func(context.Context) error{job(0, nil), job(1, first), job(2, errors.New("second")), job(3, nil)})
	if err != first || len(ran) < 2 || !slices.Equal(ran[:2], []int{0, 1}) || len(ran) == 4 {
		t.Errorf("%v, %v", err, ran)
	}
	waits := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	if err := parallel(t.Context(), 3, []func(context.Context) error{waits, waits, func(context.Context) error { return first }}); err != first {
		t.Error(err)
	}
	if err := parallel(t.Context(), 8, nil); err != nil {
		t.Error(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := parallel(ctx, 2, []func(context.Context) error{waits}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestServerErrorsOfImport(t *testing.T) {
	number := func(n ...int32) error {
		e := mssql.Error{Number: n[len(n)-1]}
		for _, x := range n {
			e.All = append(e.All, mssql.Error{Number: x})
		}
		return e
	}
	for _, c := range []struct {
		err                error
		collided, conflict bool
	}{
		{number(1205), true, false}, {number(4891, 3621), true, false}, {number(547), false, true}, {number(547, 3621), false, true},
		{number(2627), false, false}, {errors.New("deadlock"), false, false},
	} {
		if collided(c.err) != c.collided || conflict(c.err) != c.conflict {
			t.Errorf("%v: %v, %v", c.err, collided(c.err), conflict(c.err))
		}
	}
}
