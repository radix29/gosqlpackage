package ddl

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/model"
)

func related(typ, name string, r ...model.Relationship) *model.Element {
	return &model.Element{Type: typ, Name: name, Relationships: r}
}

func to(relationship string, names ...string) model.Relationship {
	return model.Relationship{Name: relationship, Entries: refs(names...)}
}

func schemaBound(e *model.Element) *model.Element {
	e.Properties = append(e.Properties, model.Property{Name: "IsSchemaBound", Value: "True"})
	return e
}

// migrated is the order of changes between two models: -x is dropped, +x created and ~x altered, with
// the stage where that is another than that of the objects. What is in both models, and of the
// same pointer, does not change. Alterations and the rest have one batch, in the stage of late.
func migrated(t *testing.T, source, target []*model.Element, late ...string) string {
	t.Helper()
	from, on := New(&model.Model{Elements: source}, model.Platform{}), New(&model.Model{Elements: target}, model.Platform{})
	var changes []Change
	names := map[string]*model.Element{}
	for _, e := range target {
		names[e.Type+e.Name] = e
	}
	for _, e := range source {
		switch was := names[e.Type+e.Name]; was {
		case e:
		case nil:
			changes = append(changes, Change{Source: e})
		default:
			changes = append(changes, Change{Source: e, Target: was})
		}
		delete(names, e.Type+e.Name)
	}
	for _, e := range target {
		if names[e.Type+e.Name] != nil {
			changes = append(changes, Change{Target: e})
		}
	}
	batches := make([][]Statement, len(changes))
	for i, c := range changes {
		sign := map[Action]string{Create: "+", Alter: "~", Drop: "-"}[c.action()]
		name := sign + strings.NewReplacer("[dbo].", "", "[", "", "]", "").Replace(c.element().Name)
		batches[i] = []Statement{{Element: c.element(), Action: c.action(), SQL: name, AfterRows: slices.Contains(late, name)}}
	}
	order, stages, err := orderChanges(from, on, changes, batches)
	if err != nil {
		return err.Error()
	}
	var out []string
	for _, s := range inStages(order, batches, stages) {
		if s.stage != stageObjects {
			s.SQL += fmt.Sprintf("(%d)", s.stage)
		}
		out = append(out, s.SQL)
	}
	return strings.Join(out, " ")
}

func TestOrderChanges(t *testing.T) {
	type elements = []*model.Element
	table := func(name string) *model.Element { return related("SqlTable", name) }
	view := func(name string, on ...string) *model.Element { return testModule("SqlView", name, "x", on...) }
	proc := func(name string, on ...string) *model.Element {
		return testModule("SqlProcedure", name, "x", on...)
	}
	key := func(typ, name, table string) *model.Element {
		return related(typ, name, to("DefiningTable", table))
	}
	for _, c := range []struct {
		name           string
		source, target elements
		late           []string
		want           string
	}{
		{"a table after what is bound to it", nil, elements{table("[dbo].[a]"), schemaBound(view("[dbo].[b]", "[dbo].[a]")), schemaBound(view("[dbo].[c]", "[dbo].[b]"))}, nil, "-c -b -a"},
		{"procedures in a circle", nil, elements{proc("[dbo].[a]", "[dbo].[b]"), proc("[dbo].[b]", "[dbo].[a]")}, nil, "-a -b"},
		{"a table after the view that reads it no longer", elements{view("[dbo].[v]", "[dbo].[new]"), table("[dbo].[new]")}, elements{table("[dbo].[old]"), schemaBound(view("[dbo].[v]", "[dbo].[old]"))}, nil,
			"+new ~v -old"},
		{"the same with a view that is late", elements{view("[dbo].[v]", "[dbo].[new]"), table("[dbo].[new]")}, elements{table("[dbo].[old]"), schemaBound(view("[dbo].[v]", "[dbo].[old]"))}, []string{"~v"},
			fmt.Sprintf("+new ~v(%d) -old(%[1]d)", stageModules)},
		{"what then takes the place is as late, and what needs it", elements{view("[dbo].[v]", "[dbo].[new]"), table("[dbo].[new]"), view("[dbo].[old]", "[dbo].[new]"), view("[dbo].[on]", "[dbo].[old]")},
			elements{table("[dbo].[old]"), schemaBound(view("[dbo].[v]", "[dbo].[old]"))}, []string{"~v"},
			fmt.Sprintf("+new ~v(%d) -old(%[1]d) +old(%[1]d) +on(%[1]d)", stageModules)},
		{"another type with the name, in another case", elements{view("[dbo].[X]")}, elements{table("[dbo].[x]")}, nil, "-x +X"},
		{"a constraint with the name of a new table", elements{table("[dbo].[x]"), table("[dbo].[c]")}, elements{table("[dbo].[x]"), key("SqlCheckConstraint", "[dbo].[c]", "[dbo].[x]")}, nil, "-c ~x +c"},
		{"one that goes with its table", elements{table("[dbo].[pk]")}, elements{table("[dbo].[x]"), key("SqlPrimaryKeyConstraint", "[dbo].[pk]", "[dbo].[x]")}, nil, "-pk -x +pk"},
		{"another primary key", elements{table("[dbo].[x]"), key("SqlPrimaryKeyConstraint", "[dbo].[a]", "[dbo].[x]")}, elements{table("[dbo].[x]"), key("SqlPrimaryKeyConstraint", "[dbo].[b]", "[dbo].[x]")}, nil, "-b ~x +a"},
		{"an alteration after what is on it goes", elements{table("[dbo].[x]")}, elements{table("[dbo].[x]"), key("SqlCheckConstraint", "[dbo].[c]", "[dbo].[x]")}, nil, "-c ~x"},
		{"a user for a role of its name", elements{related("SqlRole", "[a]")}, elements{related("SqlUser", "[a]")}, nil, "-a +a"},
		{"a schema and a user of one name", elements{related("SqlSchema", "[a]")}, elements{related("SqlUser", "[a]")}, nil, "-a +a"},
		{"that wait for each other", elements{schemaBound(view("[dbo].[v]", "[dbo].[x]")), table("[dbo].[x]")}, elements{view("[dbo].[x]"), schemaBound(view("[dbo].[v]", "[dbo].[x]"))}, nil,
			"ddl: not supported: changes that wait for each other: drop SqlView [dbo].[x], create SqlTable [dbo].[x], alter SqlView [dbo].[v]"},
	} {
		if got := migrated(t, c.source, c.target, c.late...); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", c.name, got, c.want)
		}
	}
}

// REVOKE … AS u needs u to have CONNECT.
func TestConnectIsRevokedLast(t *testing.T) {
	permission := func(name, number, grantee, on string) *model.Element {
		e := related("SqlPermissionStatement", name, to("Grantee", grantee), to("SecuredObject", on))
		e.Properties = []model.Property{{Name: "Permission", Value: number}}
		return e
	}
	target := []*model.Element{related("SqlUser", "[u]"), related("SqlUser", "[v]"), related("SqlTable", "[dbo].[t]"),
		permission("[Grant.Connect.Database].[u].[dbo]", "1035", "[u]", "[x]"), permission("[Grant.Select.Object].[v].[u].[dbo].[t]", "2", "[v]", "[dbo].[t]")}
	if got, want := migrated(t, target[:3], target), "-Grant.Select.Object.v.u.t -Grant.Connect.Database.u.dbo"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// A membership or a permission that goes with the former owner does not hold up the new one, which that user waits for.
func TestFormerOwnerGoes(t *testing.T) {
	owned := func(typ, owner string) *model.Element { return related(typ, "[x]", to("Authorizer", owner)) }
	permission := related("SqlPermissionStatement", "[Grant.Control.Schema].[u].[dbo].[x]", to("Grantee", "[u]"), model.Relationship{Name: "SecuredObject", Entries: []model.Entry{{Reference: &model.Reference{Name: "[x]"}}}})
	for typ, on := range map[string]*model.Element{"SqlRole": related("SqlRoleMembership", "", to("Role", "[x]"), to("Member", "[u]")), "SqlSchema": permission} {
		user := related("SqlUser", "[u]")
		is, was := owned(typ, "[dbo]"), owned(typ, "[u]")
		w := pairOf(&model.Model{Elements: []*model.Element{is}}, &model.Model{Elements: []*model.Element{was, user, on}}, 17)
		all, err := Migrate(w.Source, w.Target, []Change{w.Alteration(is, was, []string{"Authorizer"}), {Target: user}})
		want := "ALTER AUTHORIZATION ON " + strings.ToUpper(strings.TrimPrefix(typ, "Sql")) + "::[x] TO [dbo];\nDROP USER [u];"
		if got := text(all); err != nil || got != want {
			t.Errorf("%s: %v, got %s", typ, err, got)
		}
	}
}

func TestDropRule(t *testing.T) {
	m := corpusModel(t, "projects/shop")
	rule := &model.Element{Type: "SqlRule", Name: "[dbo].[ru]", Properties: []model.Property{{Name: "ExpressionScript", Value: "@x > 0", Script: true}},
		Relationships: []model.Relationship{to("BoundTargets", "[dbo].[ty]", "[dbo].[t].[a]"), to("Schema", "[dbo]")}}
	out, err := New(m, model.Platform{}).Drop(rule)
	const want = "EXEC sys.sp_unbindrule N'[dbo].[t].[a]';\nEXEC sys.sp_unbindrule N'[dbo].[ty]', N'futureonly';\nDROP RULE [dbo].[ru];"
	if err != nil || text(out) != want {
		t.Errorf("%v, %s", err, text(out))
	}
}

// Everything of the corpus that can be created can be dropped, or is in the statement of something else.
func TestDropCorpus(t *testing.T) {
	never := []string{"SqlLogin", "SqlFilegroup", "SqlDatabaseOptions", "SqlGenericDatabaseScopedConfigurationOptions"}
	for _, name := range []string{"13/schema", "17/schema", "17/names", "17/types", "17/attributes", "17/heads", "17/options", "17/fulltext", "17/search", "17/memory", "projects/shop"} {
		m := corpusModel(t, name)
		g := New(m, model.Platform{Major: 17})
		for _, e := range m.Elements {
			made, err := g.Create(e)
			if err != nil || g.inlineIn(e) == nil && len(made) == 0 {
				continue
			}
			out, err := g.Drop(e)
			switch {
			case slices.Contains(never, e.Type):
				if !errors.Is(err, ErrUnsupported) {
					t.Errorf("%s: %s: %v", name, label(e), err)
				}
			case err != nil && name == "projects/shop" && e.Name == "" && strings.HasSuffix(e.Type, "Constraint"):
				// A project does not know the name that the server makes up.
			case err != nil || len(out) == 0:
				t.Errorf("%s: %s: %d statements, %v", name, label(e), len(out), err)
			}
			for _, s := range out {
				if s.Action != Drop || s.AfterRows {
					t.Errorf("%s: %+v", name, s)
				}
			}
		}
	}
}

// The server takes those on a column away with one on the table, and one that is revoked on a column
// makes an exception of that on the table.
func TestTablePermissionsAgain(t *testing.T) {
	permission := func(action, grantee, object string) *model.Element {
		return &model.Element{Type: "SqlPermissionStatement", Name: "[" + action + ".Select.Object].[" + grantee + "].[dbo]." + object,
			Properties:    []model.Property{{Name: "Permission", Value: "2"}, {Name: "PermissionAction", Value: map[string]string{"Grant": "0", "Deny": "1"}[action]}},
			Relationships: []model.Relationship{to("Grantee", "["+grantee+"]"), to("SecuredObject", object)}}
	}
	onTable, onColumn, other := permission("Grant", "u", "[dbo].[t]"), permission("Deny", "u", "[dbo].[t].[b]"), permission("Grant", "v", "[dbo].[t].[b]")
	if _, err := model.View[model.Permission](onColumn); err != nil {
		t.Fatal(err)
	}
	of := func(es ...*model.Element) *Generator {
		return New(&model.Model{Elements: append(es, related("SqlTable", "[dbo].[t]"), related("SqlUser", "[u]"), related("SqlUser", "[v]"))}, model.Platform{})
	}
	for _, c := range []struct {
		name           string
		source, target *Generator
		change         Change
		want           string
	}{
		{"revoked", of(onColumn, other), of(onTable, onColumn, other), Change{Target: onTable}, "REVOKE SELECT ON OBJECT::[dbo].[t] FROM [u] CASCADE;\nafter rows: DENY SELECT ON OBJECT::[dbo].[t] ([b]) TO [u] CASCADE;"},
		{"granted", of(onTable, onColumn, other), of(onColumn, other), Change{Source: onTable},
			"after rows: GRANT SELECT ON OBJECT::[dbo].[t] TO [u];\nafter rows: DENY SELECT ON OBJECT::[dbo].[t] ([b]) TO [u] CASCADE;"},
		{"on a column", of(onTable, other), of(onTable, onColumn, other), Change{Target: onColumn},
			"REVOKE SELECT ON OBJECT::[dbo].[t] ([b]) FROM [u] CASCADE;\nafter rows: GRANT SELECT ON OBJECT::[dbo].[t] TO [u];"},
		{"on a column alone", of(onTable), of(onTable, other), Change{Target: other}, "REVOKE SELECT ON OBJECT::[dbo].[t] ([b]) FROM [v] CASCADE;"},
	} {
		out, err := Migrate(c.source, c.target, []Change{c.change})
		if got := text(out); err != nil || got != c.want {
			t.Errorf("%s: %v\ngot  %s\nwant %s", c.name, err, got, c.want)
		}
	}
}

// The server enables the disabled indexes of a table that gets or loses its clustered one.
func TestDisabledAgain(t *testing.T) {
	index := func(name string, properties ...string) *model.Element {
		e := related("SqlIndex", "[dbo].[t].["+name+"]", to("IndexedObject", "[dbo].[t]"), model.Relationship{Name: "ColumnSpecifications", Entries: []model.Entry{{Element: related("SqlIndexedColumnSpecification", "", to("Column", "[dbo].[t].[a]"))}}})
		for _, p := range properties {
			e.Properties = append(e.Properties, model.Property{Name: p, Value: "True"})
		}
		return e
	}
	clustered, off, on := index("c", "IsClustered"), index("off", "IsDisabled"), index("on")
	of := func(es ...*model.Element) *Generator {
		return New(&model.Model{Elements: append(es, related("SqlTable", "[dbo].[t]"))}, model.Platform{})
	}
	with, without := of(clustered, off, on), of(off, on)
	const again = "\nafter rows: ALTER INDEX [off] ON [dbo].[t] DISABLE;"
	for _, c := range []struct {
		source, target *Generator
		change         Change
		want           string
	}{
		{without, with, Change{Target: clustered}, "DROP INDEX [c] ON [dbo].[t];" + again},
		{with, without, Change{Source: clustered}, "CREATE CLUSTERED INDEX [c] ON [dbo].[t] ([a]);" + again},
		{of(clustered, off), with, Change{Target: on}, "DROP INDEX [on] ON [dbo].[t];"},
		{of(clustered, on), of(clustered, off, on), Change{Target: off}, "DROP INDEX [off] ON [dbo].[t];"},
	} {
		out, err := Migrate(c.source, c.target, []Change{c.change})
		if got := text(out); err != nil || got != c.want {
			t.Errorf("%s: %v\ngot  %s\nwant %s", c.change, err, got, c.want)
		}
	}
}

func TestIndexOnDisabledTable(t *testing.T) {
	m := corpusModel(t, "17/schema")
	on := related("SqlIndex", "[sales].[Order].[more]", to("IndexedObject", "[sales].[Order]"))
	c := named(t, m, "SqlIndex", "[sales].[Order].[CX_Order]")
	c.Properties = append(c.Properties, model.Property{Name: "IsDisabled", Value: "True"})
	g := New(m, model.Platform{})
	if _, err := inTheWay(g, g, []Change{{Source: on}}); !errors.Is(err, ErrInTheWay) || !strings.Contains(err.Error(), "[CX_Order] is disabled") {
		t.Error(err)
	}
}

// A memory-optimized table has its indexes in its statement, unless it is there already.
func TestInlineIndexOfTableThatStays(t *testing.T) {
	m := corpusModel(t, "17/memory")
	g := New(m, model.Platform{Major: 17})
	table, index, key := named(t, m, "SqlTable", "[dbo].[Mem]"), named(t, m, "SqlIndex", "[dbo].[Mem].[ix_a]"), named(t, m, "SqlPrimaryKeyConstraint", "[dbo].[PK_Mem]")
	less := New(&model.Model{Elements: []*model.Element{table, key}}, model.Platform{Major: 17})
	out, err := Migrate(g, less, []Change{{Source: index}})
	if got := text(out); err != nil || !strings.HasPrefix(got, "ALTER TABLE [dbo].[Mem] ADD INDEX [ix_a] NONCLUSTERED") {
		t.Errorf("%v, %s", err, got)
	}
	out, err = Migrate(g, New(&model.Model{}, model.Platform{Major: 17}), []Change{{Source: table}, {Source: index}, {Source: key}})
	if got := text(out); err != nil || strings.Contains(got, "ADD INDEX") {
		t.Errorf("%v, %s", err, got)
	}

	last := named(t, m, "SqlIndex", "[dbo].[MemOnly].[ix_only]")
	if drop, kept := drops(g, last); len(drop) > 0 || len(kept) != 1 || !strings.Contains(kept[0].String(), "needs an index such") {
		t.Errorf("the last index: %v, %v", drop, kept)
	}
}

// drops is what becomes of gone when all else stays as it is, but for what has to make way.
func drops(g *Generator, gone ...*model.Element) (drop []*model.Element, kept []Refused) {
	a := Work{Source: New(&model.Model{}, g.target), Target: g, Gone: gone, Wanted: func(*model.Element) bool { return true }}.Around()
	return a.Drop, a.Kept
}

// A permission goes before the option that it rests on, which stays as long as it does.
func TestRevokeOptions(t *testing.T) {
	m := corpusModel(t, "17/schema")
	grant := func(grantee, grantor string, option bool) *model.Element {
		e := related("SqlPermissionStatement", "[Grant.Select.Object].["+grantee+"].["+grantor+"].[dbo].[Docs]", to("Grantee", "["+grantee+"]"), to("SecuredObject", "[dbo].[Docs]"))
		e.Properties = []model.Property{{Name: "Permission", Value: "2"}}
		if option {
			e.Properties = append(e.Properties, model.Property{Name: "IsWithGrantOption", Value: "True"})
		}
		return e
	}
	first, second := grant("app_user", "dbo", true), grant("app_role", "app_user", false)
	m.Elements = append(m.Elements, first, second)
	g := New(m, model.Platform{})
	out, err := Migrate(New(&model.Model{}, model.Platform{}), g, []Change{{Target: first}, {Target: second}})
	const want = "REVOKE SELECT ON OBJECT::[dbo].[Docs] FROM [app_role] CASCADE AS [app_user];\nREVOKE SELECT ON OBJECT::[dbo].[Docs] FROM [app_user] CASCADE;"
	if got := text(out); err != nil || got != want {
		t.Errorf("%v, %s", err, got)
	}
	if drop, kept := drops(g, first); len(drop) > 0 || len(kept) != 1 {
		t.Errorf("%v, %v", drop, kept)
	}
	// Nor can the user who granted the option go.
	third := grant("app_owner", "app_role", false)
	second.Properties = append(second.Properties, model.Property{Name: "IsWithGrantOption", Value: "True"})
	m.Elements = append(m.Elements, third)
	user := named(t, m, "SqlUser", "[app_user]")
	m.Elements = slices.DeleteFunc(m.Elements, func(e *model.Element) bool { return e.Type == "SqlProcedure" }) // one runs as the user
	_, kept := drops(New(m, model.Platform{}), user)
	if len(kept) != 1 || !strings.Contains(kept[0].String(), "[Grant.Select.Object].[app_role].[app_user].[dbo].[Docs] would go with it") {
		t.Errorf("%v", kept)
	}
}

func TestLastGraphIndex(t *testing.T) {
	index := func(name string) *model.Element {
		e := related("SqlIndex", "[dbo].[n].["+name+"]", to("IndexedObject", "[dbo].[n]"), model.Relationship{Name: "ColumnSpecifications", Entries: []model.Entry{{Element: related("SqlIndexedColumnSpecification", "", to("Column", "[dbo].[n].[$node_id]"))}}})
		e.Properties = []model.Property{{Name: "IsUnique", Value: "True"}}
		return e
	}
	a, b := index("a"), index("b")
	g := New(&model.Model{Elements: []*model.Element{related("SqlTable", "[dbo].[n]"), a, b}}, model.Platform{})
	if drop, _ := drops(g, a); len(drop) != 1 {
		t.Errorf("one of two: %v", drop)
	}
	if drop, kept := drops(g, a, b); len(drop) != 1 || len(kept) != 1 {
		t.Errorf("both: %v, %v", drop, kept)
	}
}
