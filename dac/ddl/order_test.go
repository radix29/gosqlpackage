package ddl

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/model"
)

// dropDependencies makes elements those of a package without dependencies.
func dropDependencies(elements []*model.Element) {
	for _, e := range elements {
		e.Relationships = slices.DeleteFunc(e.Relationships, func(r model.Relationship) bool { return isDependency(r.Name) })
		for _, r := range e.Relationships {
			for _, n := range r.Entries {
				if n.Element != nil {
					dropDependencies([]*model.Element{n.Element})
				}
			}
		}
	}
}

func refs(names ...string) (out []model.Entry) {
	for _, n := range names {
		out = append(out, model.Entry{Reference: &model.Reference{Name: n}})
	}
	return out
}

// testModule has its text, and the dependencies on, unless on is nil.
func testModule(typ, name, text string, on ...string) *model.Element {
	script, dependencies := "BodyScript", "BodyDependencies"
	if typ == "SqlView" {
		script, dependencies = "QueryScript", "QueryDependencies"
	}
	body := &model.Element{Type: typ, Name: name, Properties: []model.Property{{Name: script, Value: text, Script: true}},
		Annotations: []*model.Annotation{{Type: "SysCommentsObjectAnnotation", Properties: []model.Property{
			{Name: "Length", Value: strconv.Itoa(len(text))}, {Name: "StartLine", Value: "1"}, {Name: "StartColumn", Value: "1"}, {Name: "HeaderContents", Value: ""}}}}}
	if on != nil {
		body.Relationships = []model.Relationship{{Name: dependencies, Entries: refs(on...)}}
	}
	return body
}

// wrapped is a scalar function as the file has it, the text in a part of its own.
func wrapped(name, text string, on ...string) *model.Element {
	body := testModule("SqlScriptFunctionImplementation", "", text, on...)
	dependencies := body.Relationships
	body.Relationships = nil
	return &model.Element{Type: "SqlScalarFunction", Name: name, Relationships: append(dependencies, model.Relationship{Name: "Schema", Entries: refs("[dbo]")},
		model.Relationship{Name: "FunctionBody", Entries: []model.Entry{{Element: body}}},
		model.Relationship{Name: "Type", Entries: []model.Entry{{Element: &model.Element{Type: "SqlTypeSpecifier", Relationships: []model.Relationship{{Name: "Type", Entries: []model.Entry{{Reference: &model.Reference{Name: "[int]", External: "BuiltIns"}}}}}}}}})}
}

// orderOf is the names of elements in the order they get. The batches stand in for
// those of Create: one for each element, after the rows for a late one.
func orderOf(t *testing.T, elements ...*model.Element) string {
	t.Helper()
	g := New(&model.Model{Elements: elements}, model.Platform{})
	batches := make([][]Statement, len(elements))
	for i, e := range elements {
		batches[i] = []Statement{{Element: e, AfterRows: g.late[e]}}
	}
	order, err := g.order(elements, batches)
	if err != nil {
		return err.Error()
	}
	var out []string
	for _, i := range order {
		out = append(out, strings.TrimPrefix(elements[i].Name, "[dbo]."))
	}
	return strings.Join(out, " ")
}

func TestOrder(t *testing.T) {
	relate := func(typ, name string, r ...model.Relationship) *model.Element {
		return &model.Element{Type: typ, Name: name, Relationships: r}
	}
	view := func(name, text string, on ...string) *model.Element { return testModule("SqlView", name, text, on...) }
	proc := func(name, text string, on ...string) *model.Element {
		return testModule("SqlProcedure", name, text, on...)
	}
	function := func(name, text string, on ...string) *model.Element {
		return testModule("SqlScalarFunction", name, text, on...)
	}
	synonym := func(name, of string) *model.Element {
		return relate("SqlSynonym", name, model.Relationship{Name: "ForObject", Entries: refs(of)})
	}
	bound := function("[dbo].[f]", "x", "[dbo].[a]")
	bound.Properties = append(bound.Properties, model.Property{Name: "IsSchemaBound", Value: "True"})
	computed := relate("SqlTable", "[dbo].[t]", model.Relationship{Name: "Columns", Entries: []model.Entry{{Element: &model.Element{Type: "SqlComputedColumn", Name: "[dbo].[t].[c]",
		Relationships: []model.Relationship{{Name: "ExpressionDependencies", Entries: refs("[dbo].[f]")}}}}}})
	for _, c := range []struct {
		name     string
		elements []*model.Element
		want     string
	}{
		{"a view of a view", []*model.Element{view("[dbo].[a]", "x", "[dbo].[b].[id]"), view("[dbo].[b]", "x", "[dbo].[t]"), relate("SqlTable", "[dbo].[t]")}, "[t] [b] [a]"},
		{"a function reads the view that calls it", []*model.Element{view("[dbo].[a]", "x", "[dbo].[f]"), function("[dbo].[f]", "x", "[dbo].[a]")}, "[f] [a]"},
		{"the same through a synonym", []*model.Element{view("[dbo].[a]", "x", "[dbo].[s]"), synonym("[dbo].[s]", "[dbo].[f]"), function("[dbo].[f]", "x", "[dbo].[a]")}, "[s] [f] [a]"},
		{"a bound function too", []*model.Element{view("[dbo].[a]", "x", "[dbo].[f]"), bound}, "ddl: not a valid model: elements that need each other: SqlScalarFunction [dbo].[f], SqlView [dbo].[a]"},
		{"a function reads the table that calls it", []*model.Element{computed, function("[dbo].[f]", "x", "[dbo].[t]")}, "[f] [t]"},
		{"procedures in a circle, one outside", []*model.Element{proc("[dbo].[a]", "x", "[dbo].[b]"), proc("[dbo].[b]", "x", "[dbo].[c]"), proc("[dbo].[c]", "x", "[dbo].[b]")}, "[b] [a] [c]"},
		{"a schema with the name of another's owner", []*model.Element{
			relate("SqlSchema", "[a]", model.Relationship{Name: "Authorizer", Entries: refs("[b]")}), relate("SqlSchema", "[b]", model.Relationship{Name: "Authorizer", Entries: refs("[a]")}),
			relate("SqlUser", "[a]", model.Relationship{Name: "DefaultSchema", Entries: refs("[a]")}), relate("SqlUser", "[b]")}, "[b] [a] [a] [b]"},
		{"names in the text", []*model.Element{view("[dbo].[a]", "select 1 from DBO . /* x */ [B] as q"), view("[dbo].[b]", "select id from c -- a"), view("[dbo].[c]", "select 'a'")}, "[c] [b] [a]"},
		{"names in the text that are something else", []*model.Element{view("[dbo].[a]", "select 1 as b"), view("[dbo].[b]", "select 1 as a")}, "[a] [b]"},
		{"dependencies go before names", []*model.Element{view("[dbo].[a]", "select 1 from b", "[dbo].[c]"), view("[dbo].[b]", "x", "[dbo].[c]"), view("[dbo].[c]", "x", "[dbo].[d]"), view("[dbo].[d]", "x", "[x].[y]")}, "[d] [c] [a] [b]"},
	} {
		if got := orderOf(t, c.elements...); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", c.name, got, c.want)
		}
	}
}

func TestNamesIn(t *testing.T) {
	for text, want := range map[string]string{
		"a.b":                             "a|b",
		"a . -- c\n [b.]]x] , \"d\"\"e\"": "a|b.]x; d\"e",
		"f(x)+dbo.g('h.i', N'j')":         "f; x; dbo|g",
		"a..b .c":                         "a; b|c",
		"@t.#u été.漢 \xff z":              "@t|#u; été|漢; z",
	} {
		var got []string
		for _, n := range namesIn(text) {
			got = append(got, strings.Join(n, "|"))
		}
		if s := strings.Join(got, "; "); s != want {
			t.Errorf("%q: got %s, want %s", text, s, want)
		}
	}
}

// Every statement of the corpus is in the stage that it has to be in, once, and those of
// one element that are in one stage follow each other.
func TestCreateAllStages(t *testing.T) {
	files, err := filepath.Glob("../testdata/packages/*/*.dacpac")
	if err != nil || len(files) < 20 {
		t.Fatal(len(files), err)
	}
	for _, file := range files {
		m := readPackage(t, file)
		g := New(m, model.Platform{Major: 17})
		var elements []*model.Element
		count := 0
		for _, e := range m.Elements {
			if out, err := g.Create(e); err == nil {
				elements = append(elements, e)
				count += len(out)
			}
		}
		all, err := g.CreateAll(elements)
		if err != nil || len(all) != count {
			t.Fatalf("%s: %d statements, want %d, %v", file, len(all), count, err)
		}
		type key struct {
			e *model.Element
			s stage
		}
		seen := map[key]bool{}
		for i, s := range all {
			if i > 0 {
				p := all[i-1]
				if p.stage > s.stage || p.AfterRows && !s.AfterRows || p.Last && !s.Last {
					t.Errorf("%s: %s comes after %s", file, s.SQL, p.SQL)
				}
				if k := (key{s.Element, s.stage}); p.Element != s.Element && seen[k] {
					t.Errorf("%s: something is between the statements of %s", file, label(s.Element))
				}
			}
			seen[key{s.Element, s.stage}] = true
			if s.AfterRows != (s.stage > stageObjects) {
				t.Errorf("%s: stage %d of %s", file, s.stage, s.SQL)
			}
		}
	}
}

func TestCreateAllRefuses(t *testing.T) {
	m := corpusModel(t, "17/server")
	for _, e := range m.Elements { // the corpus has none that is refused
		e.Type = cmp.Or(map[string]string{"SqlQueue": "SqlEventNotification", "SqlApplicationRole": "SqlCertificate"}[e.Type], e.Type)
	}
	out, err := New(m, model.Platform{}).CreateAll(m.Elements)
	if out != nil || !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "SqlEventNotification") || !strings.Contains(err.Error(), "SqlCertificate") {
		t.Errorf("%d statements, %v", len(out), err)
	}

	// A computed column that calls a function with FOR SYSTEM_TIME.
	m = corpusModel(t, "17/schema")
	tax := m.Index().Named("[sales].[Tax]")[0]
	*tax = *wrapped(tax.Name, "for system_time", "[dbo].[Temporal]")
	_, err = New(m, model.Platform{}).CreateAll([]*model.Element{m.Index().Named("[sales].[Customer]")[0], tax})
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "SqlTable [sales].[Customer]: not supported: it needs SqlScalarFunction [sales].[Tax]") {
		t.Errorf("a late function in a table: %v", err)
	}
}

func TestLateConstraint(t *testing.T) {
	m := corpusModel(t, "17/schema")
	ck, valid := m.Index().Named("[sales].[CK_Customer_grade]")[0], m.Index().Named("[dbo].[Valid]")[0]
	const text = "select 1 from dbo.Temporal for system_time all"
	*valid = *wrapped(valid.Name, text, "[dbo].[Temporal]")
	out, err := New(m, model.Platform{}).Create(ck)
	if err != nil || len(out) != 1 || !out[0].AfterRows {
		t.Errorf("%s, %v", text, err)
	}
}

func TestDisabledIndexes(t *testing.T) {
	m := corpusModel(t, "17/options")
	all, err := New(m, model.Platform{}).CreateAll(slices.DeleteFunc(m.Elements, func(e *model.Element) bool { return !slices.Contains(written, e.Type) }))
	if err != nil {
		t.Fatal(err)
	}
	last := -1
	for i, s := range all {
		if strings.Contains(s.SQL, " INDEX ") && strings.HasPrefix(s.SQL, "CREATE") {
			last = i
		}
		if s.disables && s.stage != stageDisable {
			t.Errorf("%s is in stage %d", s.SQL, s.stage)
		}
	}
	if i := slices.IndexFunc(all, func(s Statement) bool { return s.disables }); i < last {
		t.Errorf("statement %d disables an index, %d creates one", i, last)
	}
}

func TestOrderPermissions(t *testing.T) {
	grant := func(permission, grantee, grantor, object string, option bool) Statement {
		e := &model.Element{Type: "SqlPermissionStatement", Name: fmt.Sprintf("[Grant.X.Object].[%s].[%s].%s", grantee, grantor, object),
			Properties:    []model.Property{{Name: "Permission", Value: permission}},
			Relationships: []model.Relationship{{Name: "Grantee", Entries: refs("[" + grantee + "]")}, {Name: "SecuredObject", Entries: refs(object)}}}
		if option {
			e.Properties = append(e.Properties, model.Property{Name: "IsWithGrantOption", Value: "True"})
		}
		if _, err := model.View[model.Permission](e); err != nil {
			t.Fatal(err)
		}
		return Statement{Element: e, SQL: permission + grantee + "<" + grantor + strings.TrimPrefix(object, "[dbo].")}
	}
	for _, c := range []struct {
		in   []Statement
		want string
	}{
		{[]Statement{grant("2", "a", "dbo", "[dbo].[t].[c]", false), grant("2", "a", "dbo", "[dbo].[t]", false)}, "2a<dbo[t] 2a<dbo[t].[c]"},
		{[]Statement{grant("2", "a", "b", "[dbo].[t]", false), grant("2", "b", "c", "[dbo].[t]", true), grant("2", "c", "dbo", "[dbo].[t]", true)}, "2c<dbo[t] 2b<c[t] 2a<b[t]"},
		// b has it from the owner and from c, who has it from b.
		{[]Statement{grant("2", "b", "c", "[dbo].[t]", true), grant("2", "c", "b", "[dbo].[t]", true), grant("2", "b", "dbo", "[dbo].[t]", true)}, "2b<dbo[t] 2c<b[t] 2b<c[t]"},
		// Only from each other.
		{[]Statement{grant("2", "b", "c", "[dbo].[t]", true), grant("2", "c", "b", "[dbo].[t]", true)}, "2b<c[t] 2c<b[t]"},
	} {
		var got []string
		for _, s := range orderPermissions(c.in) {
			got = append(got, s.SQL)
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("got %s, want %s", s, c.want)
		}
	}
}

type refusal uint8

func (r refusal) Error() string        { return "refused" }
func (r refusal) SQLErrorClass() uint8 { return uint8(r) }

func TestRun(t *testing.T) {
	element := func(name string) *model.Element { return &model.Element{Type: "SqlView", Name: name} }
	a, b, c := element("[a]"), element("[b]"), element("[c]")
	list := func(s stage) []Statement {
		return []Statement{{Element: a, SQL: "a1", stage: s}, {Element: a, SQL: "a2", stage: s}, {Element: b, SQL: "b", stage: s}, {Element: c, SQL: "c", stage: stageLast}}
	}
	other := errors.New("connection lost")
	for _, x := range []struct {
		name  string
		stage stage
		fails func(sql string, done []string) error
		ran   string
		want  error
		text  string
	}{
		{"in order", stageObjects, func(string, []string) error { return nil }, "a1 a2 b c", nil, ""},
		{"again", stageObjects, func(sql string, done []string) error {
			if sql == "a1" && !slices.Contains(done, "b") {
				return refusal(16)
			}
			return nil
		}, "b a1 a2 c", nil, ""},
		{"never", stageObjects, func(sql string, _ []string) error {
			if sql != "b" {
				return refusal(16)
			}
			return nil
		}, "b", refusal(16), "ddl: create SqlView [a]: refused"},
		{"not again where the order counts", stagePermissions, func(sql string, _ []string) error {
			if sql == "a2" {
				return refusal(16)
			}
			return nil
		}, "a1", refusal(16), "ddl: create SqlView [a]: refused"},
		{"severe", stageObjects, func(sql string, _ []string) error {
			if sql == "a1" {
				return refusal(17)
			}
			return nil
		}, "", refusal(17), "ddl: create SqlView [a]: refused"},
		{"not of the server", stageObjects, func(sql string, _ []string) error {
			if sql == "b" {
				return other
			}
			return nil
		}, "a1 a2", other, "ddl: create SqlView [b]: connection lost"},
	} {
		var done []string
		err := Run(t.Context(), list(x.stage), func(_ context.Context, s Statement) error {
			err := x.fails(s.SQL, done)
			if err == nil {
				done = append(done, s.SQL)
			}
			return err
		})
		if strings.Join(done, " ") != x.ran || !errors.Is(err, x.want) || err != nil && err.Error() != x.text {
			t.Errorf("%s: ran %v, %v", x.name, done, err)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	ran := 0
	err := Run(ctx, list(stageObjects), func(context.Context, Statement) error { ran++; cancel(); return refusal(16) })
	if ran != 1 || err == nil {
		t.Errorf("cancelled: ran %d, %v", ran, err)
	}
	err = Run(ctx, list(stageObjects), func(context.Context, Statement) error { ran++; return nil })
	if ran != 1 || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled before: ran %d, %v", ran, err)
	}
}
