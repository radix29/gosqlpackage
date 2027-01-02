package catalog

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/radix29/gosmo"
	"github.com/radix29/gosmo/gosmotest"

	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/model"
)

// The live test has the texts of Extract; these are the ones that differ from it, and the
// limits between two forms.
func TestConstant(t *testing.T) {
	for _, c := range []struct{ typ, text, want string }{
		{"int", "-5", "-5"},
		{"varbinary", "0xAB", "0xAB"},
		{"varchar", "a'b", "'a''b'"},
		{"nvarchar", "a'b", "N'a''b'"},
		{"uniqueidentifier", "ABCDEF00-0000-0000-0000-000000000001", "'abcdef00-0000-0000-0000-000000000001'"},
		{"date", "2024-02-03T00:00:00", "'02/03/2024 00:00:00'"},
		{"datetime2", "2024-02-03T04:05:06.0000000", "'02/03/2024 04:05:06'"},
		{"datetime2", "2024-02-03T04:05:06.1230000", "'2024-02-03T04:05:06.123'"},
		{"datetime", "2024-02-03T04:05:06.007", "'2024-02-03T04:05:06.007'"},
		{"datetimeoffset", "2024-02-03T04:05:06.0000000-03:30", "'02/03/2024 04:05:06 -03:30'"},
		{"datetimeoffset", "2024-02-03T04:05:06Z", "'02/03/2024 04:05:06 +00:00'"},
		{"datetimeoffset", "2024-02-03T04:05:06.1234567Z", "'2024-02-03T04:05:06.1234567+00:00'"},
		{"time", "04:05:06.0000000", "'04:05:06'"},
		{"time", "04:05:06.1000000", "'04:05:06.1000000'"},
		{"float", "1.0000000000000000e+016", "10000000000000000"},
		{"float", "1.0000000000000000e+017", "1E+17"},
		{"float", "1.0000000000000000e-004", "0.0001"},
		{"float", "9.9999999999999991e-005", "9.999999999999999E-05"},
		{"real", "1.0000000e-004", "0.0001"},
		{"real", "1.2345679e+008", "123456790"},
		{"real", "1.0000000e+009", "1E+09"},
	} {
		if got, err := constant(c.typ, c.text); err != nil || got != c.want {
			t.Errorf("%s %s: %s, %v; want %s", c.typ, c.text, got, err, c.want)
		}
	}
	for typ, text := range map[string]string{"date": "03.02.2024", "float": "x"} {
		if got, err := constant(typ, text); err == nil {
			t.Errorf("%s %s: %s and no error", typ, text, got)
		}
	}
}

func TestIndentXML(t *testing.T) {
	got, err := indentXML(`<a x="1" y=">'"><b/><c z="&#x09;&#x0A;"><d /></c></a><e></e>`)
	const want = "<a x=\"1\" y=\">'\">\n  <b />\n  <c z=\"&#x9;&#xA;\">\n    <d />\n  </c>\n</a>\n<e>\n</e>"
	if err != nil || got != want {
		t.Errorf("%s, %v", got, err)
	}
	for _, s := range []string{"<a>text</a>", "<a><!-- c --></a>", "<a"} {
		if got, err := indentXML(s); err == nil {
			t.Errorf("%s: %s and no error", s, got)
		}
	}
}

const inventoryQuery = "x (t, s, n, p, d)"

// catalog answers as a database with the table dbo.T (a int, b AS (…)), but for what the
// replacements answer instead, by a part of the query.
func catalog(t *testing.T, replace map[string]gosmotest.Responder) *gosmotest.Fake {
	f := gosmotest.New(t)
	inventory := gosmotest.Rows()
	if r := replace[inventoryQuery]; r != nil {
		inventory = r
	}
	f.On(inventoryQuery, inventory) // first, as it names nearly every view
	f.On("v.schema_id = 4", gosmotest.Rows())
	for part, r := range replace {
		f.On(part, r)
	}
	rows := func(part string, row ...any) { f.On(part, gosmotest.Rows(row)) }
	rows("COLLATIONPROPERTY", "Latin1_General_BIN2", int64(1033), int64(0), int64(1))
	f.On("rule_object_id", gosmotest.Rows())
	f.On("FROM sys.schemas", gosmotest.Rows([]any{int64(1), "dbo", int64(1)}))
	f.On("FROM sys.database_principals p", gosmotest.Rows(principalRow(0, "public", "R", 1, 0), principalRow(1, "dbo", "S", 0, 1), principalRow(5, "u", "S", 0, 0)))
	f.On("FROM sys.databases d", gosmotest.Rows(databaseRow()))
	rows("FROM sys.database_query_store_options", int64(0), int64(1), int64(100), int64(900), int64(60), int64(30), int64(200))
	rows("FROM sys.data_spaces", int64(1), "PRIMARY", "FG", true, false)
	rows("FROM sys.types", int64(56), int64(4), "int", false, false, "int", int64(4), int64(10), int64(0), true)
	rows("FROM sys.tables t", int64(7), int64(1), "T", true, int64(0), int64(0), false, int64(0), int64(0), int64(0), int64(0), int64(0), false, false, false, false, int64(0), false, false)
	column := func(id int, name string, computed bool, definition any) []any {
		return []any{int64(7), int64(id), name, int64(56), int64(4), int64(10), int64(0), int64(0), int64(0), nil, true, false, false, computed, false, int64(0), nil, nil,
			false, false, int64(0), false, int64(0), definition, false, nil, nil, nil, nil, false}
	}
	f.On("FROM sys.columns c", gosmotest.Rows(column(1, "a", false, nil), column(2, "b", true, "([a]+(1))")))
	rows("FROM sys.indexes i\n", int64(7), int64(0), int64(0), "HEAP", "", int64(1), "", false, false, int64(0), false, false, false, true, true,
		false, false, false, nil, int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), nil, nil, nil, nil, nil, int64(0), int64(0), int64(0), int64(0), nil)
	f.On("FROM sys.", gosmotest.Rows())
	return f
}

func principalRow(id int, name, kind string, owner, authentication int) []any {
	return []any{int64(id), name, kind, int64(owner), int64(authentication), "", int64(0), "", "", "", "", "", false, ""}
}

// databaseRow has every switch off, no recovery and no page verification.
func databaseRow() []any {
	row := []any{int64(100)}
	for range 25 { // up to is_parameterization_forced
		row = append(row, false)
	}
	return append(row, int64(3), int64(3), int64(0), int64(0), int64(1033), "", int64(1033), "", int64(0), int64(0), true, false, false, false, true, true, int64(2), int64(3))
}

// permissionRow is one on the table dbo.T, or on a column of it.
func permissionRow(minor int, name, state, column string) []any {
	return []any{int64(1), int64(7), int64(minor), int64(5), int64(1), name, state, int64(1), "T", column}
}

func find(t *testing.T, m *model.Model, typ string) *model.Element {
	t.Helper()
	i := slices.IndexFunc(m.Elements, func(e *model.Element) bool { return e.Type == typ })
	if i < 0 {
		t.Fatalf("no %s", typ)
	}
	return m.Elements[i]
}

func TestRead(t *testing.T) {
	m, _, err := Read(t.Context(), catalog(t, nil).Server().DatabaseRef("d"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Elements) != 3 || !m.CaseSensitive || m.CollationLCID != 1033 || len(m.Check()) > 0 {
		t.Fatalf("%+v, %v", m, m.Check())
	}
	v, err := model.View[model.Table](find(t, m, "SqlTable"))
	if err != nil || v.Name != "[dbo].[T]" || len(v.Columns) != 2 {
		t.Fatalf("%+v, %v", v, err)
	}
	if c, err := model.View[model.ComputedColumn](v.Columns[1]); err != nil || c.ExpressionScript.Text != "([a]+(1))" {
		t.Errorf("%+v, %v", c, err)
	}
	o, err := model.View[model.DatabaseOptions](find(t, m, "SqlDatabaseOptions"))
	if err != nil || o.CompatibilityMode != 100 || o.RecoveryMode != model.RecoverySimple || o.PageVerifyMode != model.PageVerifyNone || o.ServiceBrokerOption != model.BrokerDisabled ||
		!o.IsAllowSnapshotIsolation || !o.IsChangeTrackingOn || !o.IsCursorDefaultScopeGlobal || o.IsAnsiPaddingOn || o.DefaultFilegroup.Name != "[PRIMARY]" {
		t.Errorf("%+v, %v", o, err)
	}
}

// A column that is taken out of a permission belongs to the permission on its table.
func TestReadPermission(t *testing.T) {
	m, _, err := Read(t.Context(), catalog(t, map[string]gosmotest.Responder{"FROM sys.database_permissions": gosmotest.Rows(
		permissionRow(0, "SELECT", "W", ""), permissionRow(1, "SELECT", "R", "a"), permissionRow(2, "SELECT", "R", "b"), permissionRow(2, "UPDATE", "D", "b"),
	)}).Server().DatabaseRef("d"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range m.Elements {
		if e.Type != "SqlPermissionStatement" {
			continue
		}
		s := e.Name
		for _, n := range e.Relationship("ExcludedColumns") {
			s += " -" + n.Name()
		}
		got = append(got, s)
	}
	want := []string{"[Grant.Select.Object].[u].[dbo].[dbo].[T] -[dbo].[T].[a] -[dbo].[T].[b]", "[Deny.Update.Object].[u].[dbo].[dbo].[T].[b]"}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// Elements of one name are told apart by numbers, and the references with them.
func TestNumber(t *testing.T) {
	r := &reader{m: &model.Model{}}
	user, login, schema := r.add("SqlUser", "[a]"), r.add("SqlLogin", "[A]"), r.add("SqlSchema", "[a]")
	relate(user, "Login", refer("[A]"))
	relate(user, "DefaultSchema", refer("[a]"))
	relate(schema, "Authorizer", refer("[a]"))
	alone := r.add("SqlRole", "[b]")
	relate(alone, "Authorizer", refer("[a]"))
	r.number()
	id := func(e *model.Element, relationship string) int { return e.Relationship(relationship)[0].Reference.ID }
	if user.ID != 0 || alone.ID != 0 || login.ID == 0 || schema.ID == 0 || login.ID == schema.ID {
		t.Errorf("user %d, role %d, login %d, schema %d", user.ID, alone.ID, login.ID, schema.ID)
	}
	if id(user, "Login") != login.ID || id(user, "DefaultSchema") != schema.ID || id(schema, "Authorizer") != 0 || id(alone, "Authorizer") != 0 {
		t.Errorf("%+v %+v %+v", user.Relationships, schema.Relationships, alone.Relationships)
	}
}

func TestReadPlatform(t *testing.T) {
	for want, change := range map[string]func(*gosmotest.Info){
		"Sql130": func(i *gosmotest.Info) { i.ProductVersion = "13.0.6500.1" },
		"SqlAzureV12": func(i *gosmotest.Info) {
			i.ProductVersion, i.EngineEdition = "12.0.2000.8", gosmo.EngineAzureSQLDatabase
		},
		"Sql170": func(i *gosmotest.Info) {
			i.ProductVersion, i.EngineEdition = "12.0.2000.8", gosmo.EngineAzureManagedInst
		},
	} {
		f := catalog(t, nil)
		change(&f.Info)
		m, _, err := Read(t.Context(), f.Server().DatabaseRef("d"), Options{})
		if err != nil || !strings.HasSuffix(m.Provider, "."+want+"DatabaseSchemaProvider") {
			t.Errorf("%s: %+v, %v", want, m, err)
			continue
		}
		// Graph columns are new in 2017, edge constraints in 2019.
		var graph, edges bool
		for _, q := range f.Queries() {
			graph = graph || strings.Contains(q.Text, "graph_type")
			edges = edges || strings.Contains(q.Text, "edge_constraints")
		}
		if old := want == "Sql130"; graph == old || edges == old {
			t.Errorf("%s: graph %v, edges %v", want, graph, edges)
		}
	}
}

const modulesQuery = "JOIN sys.sql_modules m ON m.object_id = o.object_id\nLEFT JOIN"

func moduleRow(id int, name string, text any, encrypted bool) []any {
	return []any{int64(id), "P", int64(1), name, text, encrypted, true, true, int64(0), nil, false, int64(0), int64(0), nil}
}

// needRow is a dependency on an object, or on a column of it. Without an id it is not there.
func needRow(class, id, minor int, schema any, name string, on, column, schemaOn int, nameOn string) []any {
	return []any{int64(class), int64(id), int64(minor), int64(1), "", "", schema, name, int64(on), int64(column), column != 0, false, int64(schemaOn), nameOn}
}

func TestReadModule(t *testing.T) {
	const text = "-- é😀\nCREATE PROC Old @A int = 3, @b int AS SELECT x.A, x.a, [b] AS a, @a, \"b\" FROM T AS x; EXEC Gone; SELECT dbo.Lost(1)"
	f := catalog(t, map[string]gosmotest.Responder{
		modulesQuery: gosmotest.Rows(moduleRow(20, "New", text, false)),
		"FROM sys.parameters p": gosmotest.Rows(
			[]any{int64(20), int64(0), int64(1), "@A", int64(56), int64(4), int64(10), int64(0), int64(0), int64(0), false, nil, nil, false, false},
			[]any{int64(20), int64(0), int64(2), "@b", int64(56), int64(4), int64(10), int64(0), int64(0), int64(0), false, nil, nil, false, false}),
		"sql_expression_dependencies": gosmotest.Rows(needRow(1, 7, 2, "dbo", "T", 7, 1, 1, "T"), needRow(1, 20, 0, "", "T", 7, 0, 1, "T"),
			needRow(1, 20, 0, "", "Gone", 0, 0, 0, ""), needRow(1, 20, 0, "dbo", "Lost", 0, 0, 0, "")),
	})
	m, _, err := Read(t.Context(), f.Server().DatabaseRef("d"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if problems := m.Check(); len(problems) > 0 {
		t.Error(problems)
	}
	e := m.Elements[slices.IndexFunc(m.Elements, func(e *model.Element) bool { return e.Type == "SqlProcedure" })]
	if got, ok := e.ModuleText(); !ok || got != strings.Replace(text, "Old", "[New]", 1) {
		t.Errorf("%q, %v", got, ok)
	}
	if got := e.Annotation(annModuleText).Property("CreateOffset"); got == nil || got.Value != "7" { // in UTF-16
		t.Errorf("CreateOffset %+v", got)
	}
	names := func(entries []model.Entry) (out []string) {
		for _, n := range entries {
			s := n.Name()
			for _, a := range n.Unresolved {
				s += " " + a.Property("TargetTypeStorage").Value
			}
			out = append(out, s)
		}
		return out
	}
	// The database tells A from a.
	want := []string{"[dbo].[T]", "[dbo].[Gone] SqlSubroutine", "[dbo].[Lost] ISqlScalarModule", "[dbo].[T].[a]", "[dbo].[T].[b]"}
	if got := names(e.Relationship("BodyDependencies")); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	table, err := model.View[model.Table](m.Elements[slices.IndexFunc(m.Elements, func(e *model.Element) bool { return e.Type == "SqlTable" })])
	if err != nil {
		t.Fatal(err)
	}
	if got := names(table.Columns[1].Relationship("ExpressionDependencies")); !slices.Equal(got, []string{"[dbo].[T].[a]"}) {
		t.Errorf("the computed column: %q", got)
	}
	if p, err := model.View[model.Procedure](e); err != nil || len(p.Parameters) != 2 || p.Parameters[0].DefaultExpressionScript.Text != "3" {
		t.Errorf("%+v, %v", p, err)
	}
}

func TestRenameHead(t *testing.T) {
	for _, c := range []struct{ text, schema, name, tableSchema, table, want string }{
		{"CREATE PROC dbo.P AS RETURN", "dbo", "P", "", "", "CREATE PROC dbo.P AS RETURN"},
		{"CREATE PROC DBO.p AS RETURN", "dbo", "P", "", "", "CREATE PROC DBO.[P] AS RETURN"}, // Extract too
		{"CREATE PROC [a] . P AS RETURN", "b", "P", "", "", "CREATE PROC [b] . P AS RETURN"},
		{"CREATE PROC a.P AS RETURN", "b]", "Q.x", "", "", "CREATE PROC [b]]].[Q.x] AS RETURN"},
		{"CREATE PROC P AS RETURN", "dbo", "P", "", "", "CREATE PROC P AS RETURN"},
		{"CREATE PROC P AS RETURN", "s", "Q", "", "", "CREATE PROC [s].[Q] AS RETURN"},
		{"CREATE TRIGGER T ON x FOR INSERT AS RETURN", "dbo", "T", "dbo", "X", "CREATE TRIGGER T ON x FOR INSERT AS RETURN"},
		{"CREATE TRIGGER T ON x FOR INSERT AS RETURN", "s", "U", "s", "x", "CREATE TRIGGER [s].[U] ON [s].[x] FOR INSERT AS RETURN"},
		{"CREATE TRIGGER s.T ON s.x FOR INSERT AS RETURN", "s", "T", "s", "y", "CREATE TRIGGER s.T ON [s].[y] FOR INSERT AS RETURN"},
		{"CREATE TRIGGER T ON DATABASE FOR DROP_TABLE AS RETURN", "", "U", "", "", "CREATE TRIGGER [U] ON DATABASE FOR DROP_TABLE AS RETURN"},
	} {
		h, err := module.Parse(c.text)
		if err != nil {
			t.Fatal(err)
		}
		_, body, _ := h.Parts()
		r := &reader{m: &model.Model{}}
		r.renameHead(&sqlModule{schema: c.schema, name: c.name, head: h}, [2]string{c.tableSchema, c.table})
		if _, got, _ := h.Parts(); h.Text != c.want || got != body {
			t.Errorf("%s: %s, body %q", c.text, h.Text, got)
		}
	}
}

// Nothing is left out without an error.
func TestReadFails(t *testing.T) {
	down := errors.New("the connection is gone")
	for name, c := range map[string]struct {
		part string
		r    gosmotest.Responder
		want error
		says string
	}{
		"no permission":     {"COLLATIONPROPERTY", gosmotest.Rows([]any{"Latin1_General_BIN2", int64(1033), int64(0), int64(0)}), ErrNoDefinitions, ""},
		"hidden definition": {"FROM sys.check_constraints", gosmotest.Rows([]any{int64(8), int64(7), "CK", false, nil, false, false, false}), ErrNoDefinitions, "CK"},
		"dropped column":    {"FROM sys.default_constraints", gosmotest.Rows([]any{int64(8), int64(7), int64(9), "DF", false, "((1))"}), nil, "column 9 is not there"},
		"dropped type":      {"FROM sys.types", gosmotest.Rows(), nil, "type 56 is not there"},
		"encrypted":         {modulesQuery, gosmotest.Rows(moduleRow(20, "P", nil, true), moduleRow(21, "Q", nil, true)), ErrEncrypted, "[dbo].[Q]"},
		"hidden module":     {modulesQuery, gosmotest.Rows(moduleRow(20, "P", nil, false)), ErrNoDefinitions, "[dbo].[P]"},
		"unknown syntax":    {modulesQuery, gosmotest.Rows(moduleRow(20, "P", "CREATE PROC P WITH X AS RETURN", false)), module.ErrSyntax, "[dbo].[P]"},
		"other parameters":  {modulesQuery, gosmotest.Rows(moduleRow(20, "P", "CREATE PROC P @a int AS RETURN", false)), nil, "parameter of module 20"},
		"dropped parent":    {modulesQuery, gosmotest.Rows(append(moduleRow(20, "P", "CREATE TRIGGER P ON T FOR INSERT AS RETURN", false)[:11], int64(9), int64(0), nil)), nil, "table of the trigger 20"},
		"column of a need":  {"sql_expression_dependencies", gosmotest.Rows(needRow(1, 7, 2, "dbo", "T", 7, 5, 1, "T")), nil, "column 5 is not there"},
		"key as a user": {"FROM sys.database_principals p", gosmotest.Rows(principalRow(0, "public", "R", 1, 0), principalRow(1, "dbo", "S", 0, 1), principalRow(5, "u", "K", 0, 0)),
			ErrNotKnown, "[u]"},
		"dropped owner":      {"FROM sys.database_principals p", gosmotest.Rows(principalRow(1, "dbo", "S", 0, 1), principalRow(5, "r", "R", 9, 0)), nil, "principal 9 is not there"},
		"new permission":     {"FROM sys.database_permissions", gosmotest.Rows(permissionRow(0, "FLY", "G", "")), ErrNotKnown, "FLY"},
		"revoked of nothing": {"FROM sys.database_permissions", gosmotest.Rows(permissionRow(1, "SELECT", "R", "a")), nil, "object 7 is not there"},
		"hidden database":    {"FROM sys.databases d", gosmotest.Rows(), nil, "sys.databases"},
		"hidden Query Store": {"FROM sys.database_query_store_options", gosmotest.Rows(), nil, "query_store_options"},
		"broken off":         {"FROM sys.stats s", gosmotest.Fail(down), down, "statistics"},
	} {
		m, _, err := Read(t.Context(), catalog(t, map[string]gosmotest.Responder{c.part: c.r}).Server().DatabaseRef("d"), Options{})
		if err == nil || m != nil || c.want != nil && !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %+v, %v", name, m, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	f := catalog(t, map[string]gosmotest.Responder{"FROM sys.foreign_keys": func(q gosmotest.Query) gosmotest.Result {
		cancel()
		return gosmotest.Hold(nil, gosmotest.Rows())(q)
	}})
	if m, _, err := Read(ctx, f.Server().DatabaseRef("d"), Options{}); !errors.Is(err, context.Canceled) || m != nil {
		t.Errorf("cancelled: %+v, %v", m, err)
	}
}

// inventoryRow is what one of the searches found; of that kind.
func inventoryRow(kind finding, typ string, schema int, name string, part any, problem string) []any {
	i := slices.IndexFunc(searches, func(s search) bool { return s.kind == kind })
	return []any{int64(i), typ, int64(schema), name, part, problem}
}

// Without the option all that is refused is in one error; with it the rest is read.
func TestReadRefused(t *testing.T) {
	replace := map[string]gosmotest.Responder{
		inventoryQuery: gosmotest.Rows(inventoryRow(whole, "SQ", 1, "Q", nil, "service queue"), inventoryRow(whole, "SqlTable", 1, "T", nil, "x"),
			inventoryRow(held, "SqlTable", 1, "T", "a", "goes with the table"), inventoryRow(held, "SqlDatabaseOptions", 0, "", nil, "an option")),
		modulesQuery:                    gosmotest.Rows(moduleRow(20, "P", nil, true), moduleRow(21, "R", "CREATE PROC R AS SELECT a FROM T; EXEC P", false)),
		"sql_expression_dependencies":   gosmotest.Rows(needRow(1, 21, 0, "", "T", 7, 0, 1, "T"), needRow(1, 21, 0, "", "P", 20, 0, 1, "P")),
		"FROM sys.database_permissions": gosmotest.Rows(permissionRow(0, "SELECT", "G", "")),
	}
	want := []string{"SqlQueue [dbo].[Q]: not supported: service queue", "SqlTable [dbo].[T]: not supported: x", "SqlDatabaseOptions: not supported: an option",
		"SqlProcedure [dbo].[P]: the module is encrypted"}
	m, _, err := Read(t.Context(), catalog(t, replace).Server().DatabaseRef("d"), Options{})
	e, ok := errors.AsType[*RefusedError](err)
	if !ok || m != nil || len(e.Refused) != len(want) || !errors.Is(err, ErrEncrypted) || !errors.Is(err, ErrNotKnown) {
		t.Fatalf("%v, %v", m, err)
	}
	if !strings.Contains(err.Error(), want[0]) || !strings.HasSuffix(err.Error(), "and 1 more") {
		t.Error(err)
	}
	m, refused, err := Read(t.Context(), catalog(t, replace).Server().DatabaseRef("d"), Options{AllowUnsupportedObjects: true})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range refused {
		got = append(got, r.String())
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	var left []string
	for _, e := range m.Elements {
		left = append(left, e.Type+" "+e.Name)
	}
	if !slices.Equal(left, []string{"SqlDatabaseOptions ", "SqlUser [u]", "SqlProcedure [dbo].[R]"}) {
		t.Errorf("%q", left)
	}
	var body []string // its names are still there, but the columns
	for _, n := range find(t, m, "SqlProcedure").Relationship("BodyDependencies") {
		if len(n.Unresolved) != 1 {
			t.Fatalf("%+v", n)
		}
		body = append(body, n.Unresolved[0].Name+" "+n.Unresolved[0].Property("TargetTypeStorage").Value)
	}
	if !slices.Equal(body, []string{"[dbo].[T] ISqlColumnSource", "[dbo].[P] SqlSubroutine"}) {
		t.Errorf("%q", body)
	}
}

// What Extract loses too is a warning, and refuses nothing.
func TestReadLost(t *testing.T) {
	m, refused, err := Read(t.Context(), catalog(t, map[string]gosmotest.Responder{
		inventoryQuery: gosmotest.Rows(inventoryRow(lost, "SqlTable", 1, "T", "a", "ANSI_PADDING OFF")),
	}).Server().DatabaseRef("d"), Options{})
	if err != nil || len(refused) != 1 || !refused[0].Lost || refused[0].Name != "[dbo].[T].[a]" {
		t.Fatalf("%v, %v", refused, err)
	}
	find(t, m, "SqlTable")
}

// What is lost of something that is not wanted is not looked for.
func TestReadIgnores(t *testing.T) {
	const ofPermissions, ofProperties = "SELECT 'SqlPermissionStatement', 0", "'the extended property '"
	for _, o := range []Options{{}, {IgnorePermissions: true}, {IgnoreExtendedProperties: true}} {
		f := catalog(t, nil)
		if _, _, err := Read(t.Context(), f.Server().DatabaseRef("d"), o); err != nil {
			t.Fatal(err)
		}
		all := ""
		for _, q := range f.Queries() {
			all += q.Text
		}
		if strings.Contains(all, ofPermissions) == o.IgnorePermissions || strings.Contains(all, "sys.database_permissions p\nLEFT JOIN") == o.IgnorePermissions {
			t.Errorf("%+v: permissions", o)
		}
		if strings.Contains(all, ofProperties) == o.IgnoreExtendedProperties {
			t.Errorf("%+v: extended properties", o)
		}
	}
}

// What needs a refused object goes, over any number of steps; its parts go without a word, and
// a user and a certificate of one name are not taken for each other.
func TestLeaveOut(t *testing.T) {
	r := &reader{m: &model.Model{}, gone: map[thing]string{}}
	r.refuse("SqlCertificate", "[kept]", ErrNotKnown)
	r.refuse("SqlUser", "[owner]", ErrNotKnown)
	r.refuse("SqlUserDefinedType", "[dbo].[Point]", ErrNotKnown)
	r.refuse("SqlScalarFunction", "[dbo].[F]", ErrNotKnown)
	listed := len(r.refused)
	last := r.add("SqlView", "[dbo].[V2]") // before what it needs
	relate(last, "QueryDependencies", refer("[DBO].[v1]"), refer("[dbo].[V1].[a]"))
	relate(r.add("SqlView", "[dbo].[V1]"), "QueryDependencies", refer("[dbo].[Points].[p]"))
	points := r.add("SqlTable", "[dbo].[Points]")
	typ := &model.Element{Type: "SqlTypeSpecifier"}
	relate(typ, "Type", refer("[dbo].[Point]"))
	column := &model.Element{Type: "SqlSimpleColumn", Name: "[dbo].[Points].[p]"}
	relateParts(column, "TypeSpecifier", []*model.Element{typ})
	relateParts(points, "Columns", []*model.Element{column})
	relate(r.add("SqlIndex", "[dbo].[Points].[ix]"), "IndexedObject", refer("[dbo].[Points]"))
	user := r.add("SqlUser", "[kept]")
	permission := r.add("SqlPermissionStatement", "[Grant.Select.Object].[kept].[dbo].[dbo].[Points]")
	relate(permission, "Grantee", refer("[kept]"))
	relate(permission, "SecuredObject", refer("[dbo].[Points]"))
	schema := r.add("SqlSchema", "[s]")
	relate(schema, "Authorizer", refer("[owner]"))
	table := r.add("SqlTable", "[dbo].[T]")
	check := r.add("SqlCheckConstraint", "")
	relate(check, "CheckExpressionDependencies", refer("[dbo].[F]"))
	relate(check, "DefiningTable", refer("[dbo].[T]"))
	r.annotate(check, annInlineConstraint, "[dbo].[CK]", table)
	synonym := r.add("SqlSynonym", "[dbo].[Y]")
	relate(synonym, "ForObject", refer("[dbo].[Points]"))
	bound, late := r.add("SqlScalarFunction", "[dbo].[Bound]"), r.add("SqlScalarFunction", "[dbo].[Late]")
	set(bound, "IsSchemaBound", "True")
	relate(bound, "BodyDependencies", refer("[dbo].[F]"))
	relate(late, "BodyDependencies", refer("[dbo].[F]"))
	takes := r.add("SqlProcedure", "[dbo].[Declares]")
	relate(takes, "BodyDependencies", refer("[dbo].[Point]"))
	r.leaveOut()
	if want := []*model.Element{user, schema, table, synonym, late}; !slices.Equal(r.m.Elements, want) {
		for _, e := range r.m.Elements {
			t.Errorf("left: %s %s", e.Type, e.Name)
		}
	}
	if len(table.Attached) > 0 || len(schema.Relationships) > 0 || len(synonym.Relationship("ForObject")[0].Unresolved) != 2 || len(late.Relationship("BodyDependencies")[0].Unresolved) != 1 {
		t.Errorf("%v %+v %+v %+v", table.Attached, schema.Relationships, synonym.Relationships, late.Relationships)
	}
	var got []string
	for _, x := range r.refused[listed:] {
		got = append(got, x.String())
	}
	slices.Sort(got)
	want := []string{
		"SqlCheckConstraint [dbo].[CK]: not supported: it needs SqlScalarFunction [dbo].[F], which is refused",
		"SqlProcedure [dbo].[Declares]: not supported: it needs SqlUserDefinedType [dbo].[Point], which is refused",
		"SqlScalarFunction [dbo].[Bound]: not supported: it needs SqlScalarFunction [dbo].[F], which is refused",
		"SqlSchema [s]: not supported: its owner [owner], which is refused",
		"SqlTable [dbo].[Points]: not supported: it needs SqlUserDefinedType [dbo].[Point], which is refused",
		"SqlView [dbo].[V1]: not supported: it needs SqlTable [dbo].[Points], which is refused",
		"SqlView [dbo].[V2]: not supported: it needs SqlView [dbo].[V1], which is refused",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %s\nwant %s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// What LeaveOut finds goes with its parts, and is listed once.
func TestReadLeaveOut(t *testing.T) {
	f := catalog(t, map[string]gosmotest.Responder{"FROM sys.database_permissions": gosmotest.Rows(permissionRow(0, "SELECT", "G", ""))})
	m, refused, err := Read(t.Context(), f.Server().DatabaseRef("d"), Options{LeaveOut: func(m *model.Model) []model.Problem {
		find(t, m, "SqlPermissionStatement") // it is there so far
		u := find(t, m, "SqlUser")
		return []model.Problem{{Element: u, Text: "one"}, {Element: u, Text: "two"}}
	}, AllowUnsupportedObjects: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(refused) != 1 || refused[0].String() != "SqlUser [u]: not supported: one" {
		t.Errorf("%v", refused)
	}
	for _, e := range m.Elements {
		if e.Type == "SqlUser" || e.Type == "SqlPermissionStatement" {
			t.Errorf("%s %s is there", e.Type, e.Name)
		}
	}
}

// A module that searches a full-text index that is left out goes too, one that only reads the table
// stays. The properties of a search property list go with it, without a word.
func TestLeaveOutFullText(t *testing.T) {
	r := &reader{m: &model.Model{}, gone: map[thing]string{}}
	r.add("SqlTable", "[dbo].[T]")
	module := func(typ, name, dependencies, body string, to ...model.Entry) {
		e := r.add(typ, name)
		script := "BodyScript"
		if typ == "SqlView" {
			script = "QueryScript"
		}
		setScript(e, script, body)
		e.Annotations = append(e.Annotations, &model.Annotation{Type: annModuleText, Properties: []model.Property{{Name: "HeaderContents", Value: "CREATE x AS"}, {Name: "Length", Value: strconv.Itoa(len("CREATE x AS" + body))}}})
		relate(e, dependencies, to...)
	}
	module("SqlView", "[dbo].[Searches]", "QueryDependencies", " SELECT a FROM dbo.T WHERE CONTAINS(a, 'x')", refer("[dbo].[T]"), refer("[dbo].[T].[a]"))
	module("SqlProcedure", "[dbo].[ByColumn]", "BodyDependencies", " SELECT a FROM dbo.S WHERE FREETEXT(a, 'x')", refer("[dbo].[S]"), refer("[dbo].[T].[a]"))
	module("SqlView", "[dbo].[Reads]", "QueryDependencies", " SELECT a FROM dbo.T -- CONTAINS(a, 'x')", refer("[dbo].[T]"))
	list := r.add("SqlSearchPropertyList", "[l]")
	relate(r.add("SqlSearchProperty", "[l].[p]"), "SearchPropertyList", refer("[l]"))
	index := r.add("SqlFullTextIndex", "[dbo].[T]")
	relate(index, "SearchPropertyList", refer("[l]"))
	relate(index, "IndexedObject", refer("[dbo].[T]"))
	r.leaveOutMore([]model.Problem{{Element: list, Text: "x"}})
	r.leaveOut()
	var got, left []string
	for _, x := range r.refused {
		got = append(got, x.String())
	}
	for _, e := range r.m.Elements {
		left = append(left, e.Type+" "+e.Name)
	}
	const needs = ": not supported: it needs SqlFullTextIndex [dbo].[T], which is refused"
	if want := []string{"SqlSearchPropertyList [l]: not supported: x", "SqlFullTextIndex [dbo].[T]: not supported: it needs SqlSearchPropertyList [l], which is refused",
		"SqlView [dbo].[Searches]" + needs, "SqlProcedure [dbo].[ByColumn]" + needs}; !slices.Equal(got, want) {
		t.Errorf("refused:\n%s", strings.Join(got, "\n"))
	}
	if want := []string{"SqlTable [dbo].[T]", "SqlView [dbo].[Reads]"}; !slices.Equal(left, want) {
		t.Errorf("left: %q", left)
	}
}
