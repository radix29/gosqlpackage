package ddl

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/model"
)

// aroundModel is a schema with two tables, a foreign key between them and modules that read each other.
func aroundModel() []*model.Element {
	index := func(typ, name, on, table, column string, properties ...string) *model.Element {
		e := related(typ, name, to(on, table), model.Relationship{Name: "ColumnSpecifications", Entries: []model.Entry{{Element: related("SqlIndexedColumnSpecification", "", to("Column", column))}}})
		for _, p := range properties {
			e.Properties = append(e.Properties, model.Property{Name: p, Value: "True"})
		}
		return e
	}
	module := func(typ, name, head string, on ...string) *model.Element {
		e := testModule(typ, name, "CREATE "+head+" AS SELECT 1 AS a", on...)
		e.Relationships = append(e.Relationships, to("Schema", "[dbo]"))
		return e
	}
	table := func(name string) *model.Element {
		column := func(c string) model.Entry {
			return model.Entry{Element: related("SqlSimpleColumn", name+"."+c, model.Relationship{Name: "TypeSpecifier", Entries: []model.Entry{{Element: related("SqlTypeSpecifier", "", model.Relationship{Name: "Type", Entries: []model.Entry{{Reference: &model.Reference{Name: "[int]", External: "BuiltIns"}}}})}}})}
		}
		return related("SqlTable", name, model.Relationship{Name: "Columns", Entries: []model.Entry{column("[a]"), column("[b]")}}, to("Schema", "[dbo]"))
	}
	return []*model.Element{
		table("[dbo].[t]"), table("[dbo].[u]"),
		index("SqlPrimaryKeyConstraint", "[dbo].[pk]", "DefiningTable", "[dbo].[t]", "[dbo].[t].[a]"),
		index("SqlIndex", "[dbo].[t].[ix]", "IndexedObject", "[dbo].[t]", "[dbo].[t].[b]"),
		related("SqlForeignKeyConstraint", "[dbo].[fk]", to("DefiningTable", "[dbo].[u]"), to("Columns", "[dbo].[u].[a]"), to("ForeignTable", "[dbo].[t]"), to("ForeignColumns", "[dbo].[t].[a]")),
		schemaBound(module("SqlView", "[dbo].[bound]", "VIEW dbo.bound WITH SCHEMABINDING", "[dbo].[t]", "[dbo].[t].[b]")),
		schemaBound(module("SqlView", "[dbo].[on]", "VIEW dbo.[on] WITH SCHEMABINDING", "[dbo].[bound]")),
		module("SqlView", "[dbo].[free]", "VIEW dbo.free", "[dbo].[t]"),
		module("SqlProcedure", "[dbo].[reads]", "PROCEDURE dbo.reads", "[dbo].[free]"),
		module("SqlProcedure", "[dbo].[other]", "PROCEDURE dbo.other", "[dbo].[u]"),
	}
}

func TestAround(t *testing.T) {
	yes := func(*model.Element) bool { return true }
	for _, c := range []struct {
		name string
		// edit changes the elements of the source or of the target.
		source, target func([]*model.Element) []*model.Element
		work           func(w *Work, named func(string) *model.Element)
		want           string
	}{
		{"nothing", nil, nil, nil, ""},
		{"another key", func(es []*model.Element) []*model.Element { es[2].Name = "[dbo].[pk2]"; return es }, nil, nil, "-pk ~fk"},
		{"a foreign key that only the target has comes back", func(es []*model.Element) []*model.Element { return slices.Delete(es, 4, 5) }, nil, func(w *Work, named func(string) *model.Element) {
			w.Wanted = func(e *model.Element) bool { return e.Name != "[dbo].[fk]" }
			w.replace(named("[dbo].[pk]"))
		}, "~pk =fk"},
		{"and keeps the key that is not to come back", func(es []*model.Element) []*model.Element { return slices.Delete(es, 2, 5) }, nil, func(w *Work, _ func(string) *model.Element) {
			w.Wanted = func(e *model.Element) bool { return e.Name != "[dbo].[fk]" }
		}, "-t.ix !pk: SqlForeignKeyConstraint [dbo].[fk] stays, which needs it"},
		{"a column", nil, nil, func(w *Work, named func(string) *model.Element) {
			w.Changes = append(w.Changes, Change{Source: w.Pairs[named("[dbo].[t]")], Target: named("[dbo].[t]"), Columns: map[string]Touch{"[b]": Gone}})
		}, "~t.ix ~bound ~on"},
		{"a column of a key", nil, nil, func(w *Work, named func(string) *model.Element) {
			w.Changes = append(w.Changes, Change{Source: w.Pairs[named("[dbo].[t]")], Target: named("[dbo].[t]"), Columns: map[string]Touch{"[a]": Gone}})
		}, "~pk ~fk"},
		{"a column under something that is not known", nil, nil, func(w *Work, named func(string) *model.Element) {
			w.Changes = append(w.Changes, Change{Source: w.Pairs[named("[dbo].[t]")], Target: named("[dbo].[t]"), Columns: map[string]Touch{"[b]": Gone}})
			w.Refused[named("[dbo].[on]")] = errors.New("signed")
		}, `!t: its columns [b] cannot change: SqlView [dbo].[bound] stays, which needs it: SqlView [dbo].[on] stays, which needs it: signed`},
		{"a table never", nil, nil, func(w *Work, named func(string) *model.Element) { w.replace(named("[dbo].[t]")) }, "!t: it cannot be created again"},
		{"one that is altered comes along if it is bound to what comes back", nil, nil, func(w *Work, named func(string) *model.Element) {
			w.Changes = append(w.Changes, Change{Source: w.Pairs[named("[dbo].[on]")], Target: named("[dbo].[on]")})
			w.replace(named("[dbo].[bound]"))
		}, "~bound ~on"},
		{"but not if it is so no longer", func(es []*model.Element) []*model.Element {
			es[6] = testModule("SqlView", "[dbo].[on]", "CREATE VIEW dbo.[on] AS SELECT 1 AS a", "[dbo].[u]")
			return es
		}, nil, func(w *Work, named func(string) *model.Element) {
			w.Changes = append(w.Changes, Change{Source: w.Pairs[named("[dbo].[on]")], Target: named("[dbo].[on]")})
			w.replace(named("[dbo].[bound]"))
		}, "~bound"},
		{"what it needs is not to be there", func(es []*model.Element) []*model.Element { es[2].Name = "[dbo].[pk2]"; return es }, nil, func(w *Work, _ func(string) *model.Element) {
			for _, e := range w.Source.elements {
				w.Absent[e] = e.Name == "[dbo].[pk2]"
			}
		}, "!pk: SqlForeignKeyConstraint [dbo].[fk] stays, which needs it"},
		{"an index beside a disabled clustered one", nil, func(es []*model.Element) []*model.Element {
			es[2].Properties = append(es[2].Properties, model.Property{Name: "IsDisabled", Value: "True"})
			return es
		}, func(w *Work, named func(string) *model.Element) { w.replace(named("[dbo].[t].[ix]")) },
			"!t.ix: it cannot be created again: SqlPrimaryKeyConstraint [dbo].[pk] is disabled, and the server takes no other index then"},
		{"an index whose view becomes something else with such an index", func(es []*model.Element) []*model.Element {
			es[6] = related("SqlTable", "[dbo].[on]", to("Schema", "[dbo]"))
			return append(es, aroundIndex("[dbo].[on]"))
		}, func(es []*model.Element) []*model.Element { return append(es, aroundIndex("[dbo].[on]")) }, func(w *Work, named func(string) *model.Element) {
			w.Gone = append(w.Gone, named("[dbo].[on]"))
			delete(w.Pairs, named("[dbo].[on]"))
		}, "-on ~on.i"},
		{"the index by which the server deletes old rows", nil, func(es []*model.Element) []*model.Element {
			es[0].Relationships = append(es[0].Relationships, to("TemporalSystemVersioningHistoryTable", "[dbo].[u]"))
			es[0].Properties = append(es[0].Properties, model.Property{Name: "RetentionValue", Value: "6"})
			i := aroundIndex("[dbo].[u]")
			i.Properties = []model.Property{{Name: "IsClustered", Value: "True"}}
			return append(es, i)
		}, func(w *Work, named func(string) *model.Element) {
			w.Gone = append(w.Gone, named("[dbo].[u].[i]"))
		}, "!u.i: SqlTable [dbo].[t] stays, which needs it"},
		{"the clustered index of a view, and its statistic", nil, func(es []*model.Element) []*model.Element {
			i := aroundIndex("[dbo].[on]")
			i.Properties = []model.Property{{Name: "IsClustered", Value: "True"}}
			return append(es, i, related("SqlStatistic", "[dbo].[on].[st]", to("Subject", "[dbo].[on]"), to("Columns", "[dbo].[on].[a]")))
		}, func(w *Work, named func(string) *model.Element) {
			w.Gone = nil
			w.replace(named("[dbo].[on].[i]"))
		}, "=on.i =on.st"},
		{"a view and a procedure in a circle", nil, func(es []*model.Element) []*model.Element {
			es[7] = testModule("SqlView", "[dbo].[free]", "CREATE VIEW dbo.free AS SELECT 1 AS a", "[dbo].[reads]")
			return es
		}, func(w *Work, named func(string) *model.Element) { w.replace(named("[dbo].[reads]")) }, "!reads: it cannot be created again: it and SqlView [dbo].[free] read each other"},
	} {
		edit := func(f func([]*model.Element) []*model.Element) *Generator {
			es := aroundModel()
			if f != nil {
				es = f(es)
			}
			return New(&model.Model{Elements: es}, model.Platform{Major: 17})
		}
		w := Work{Source: edit(c.source), Target: edit(c.target), Wanted: yes, Pairs: map[*model.Element]*model.Element{}, Absent: map[*model.Element]bool{}, Refused: map[*model.Element]error{}}
		there := map[string]*model.Element{}
		for _, e := range w.Source.elements {
			there[e.Name] = e
		}
		for _, e := range w.Target.elements {
			if s := there[e.Name]; s != nil {
				w.Pairs[e] = s
			} else {
				w.Gone = append(w.Gone, e)
			}
		}
		if c.work != nil {
			c.work(&w, func(name string) *model.Element {
				return w.Target.elements[slices.IndexFunc(w.Target.elements, func(e *model.Element) bool { return e.Name == name })]
			})
		}
		a := w.Around()
		var got []string
		short := strings.NewReplacer("[dbo].", "", "[", "", "]", "")
		for _, e := range a.Drop {
			got = append(got, "-"+short.Replace(e.Name))
		}
		for _, r := range a.Replace {
			sign := "~"
			if r.Source == r.Target {
				sign = "="
			}
			got = append(got, sign+short.Replace(r.Target.Name))
		}
		for _, k := range a.Kept {
			got = append(got, "!"+short.Replace(k.Element.Name)+": "+k.Err.Error())
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, s, c.want)
		}
	}
}

func aroundIndex(on string) *model.Element {
	return related("SqlIndex", on+".[i]", to("IndexedObject", on), model.Relationship{Name: "ColumnSpecifications", Entries: []model.Entry{{Element: related("SqlIndexedColumnSpecification", "", to("Column", on+".[a]"))}}})
}

func (w *Work) replace(e *model.Element) {
	s := w.Pairs[e]
	if s == nil {
		s = e
	}
	w.Changes = append(w.Changes, Change{Source: s, Target: e, Replace: true})
}

func TestRefreshes(t *testing.T) {
	g := New(&model.Model{Elements: aroundModel()}, model.Platform{Major: 17})
	of := func(name string) *model.Element {
		return g.elements[slices.IndexFunc(g.elements, func(e *model.Element) bool { return e.Name == name })]
	}
	work := func(changed string) Work {
		w := Work{Source: g, Target: g, Pairs: map[*model.Element]*model.Element{}, Refused: map[*model.Element]error{}}
		for _, e := range g.elements {
			w.Pairs[e] = e
		}
		w.Changes = []Change{{Source: of(changed), Target: of(changed)}}
		return w
	}
	sql := func(w Work) string {
		var out []string
		for _, c := range w.Refreshes(w.Changes, true) {
			s, err := g.refresh(c.Source)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, text(s))
		}
		return strings.Join(out, " ")
	}
	const view, procedure = "EXECUTE sys.sp_refreshsqlmodule N'[dbo].[free]';", "EXECUTE sys.sp_refreshsqlmodule N'[dbo].[reads]';"
	if got := sql(work("[dbo].[t]")); got != view+" "+procedure {
		t.Errorf("a table: %s", got)
	}
	if got := sql(work("[dbo].[free]")); got != procedure {
		t.Errorf("a view, which is altered itself: %s", got)
	}
	if got := sql(work("[dbo].[pk]")); got != "" {
		t.Errorf("a key: %s", got)
	}
	signed := work("[dbo].[t]")
	signed.Refused[of("[dbo].[reads]")] = errors.New("a signature")
	if got := sql(signed); got != view {
		t.Errorf("one with a signature: %s", got)
	}
	own := work("[dbo].[t]")
	delete(own.Pairs, of("[dbo].[reads]"))
	if got := sql(own); got != view {
		t.Errorf("one that only the target has: %s", got)
	}
}

// Of changes that wait for each other an alteration can be one that drops first.
func TestMigrateCycle(t *testing.T) {
	bound := func() *model.Element { return aroundModel()[5] }
	old, now := bound(), bound()
	was := schemaBound(testModule("SqlView", "[dbo].[t]", "CREATE VIEW dbo.t WITH SCHEMABINDING AS SELECT 1 AS b"))
	was.Relationships = append(was.Relationships, to("Schema", "[dbo]"))
	will := aroundModel()[0]
	from, on := New(&model.Model{Elements: []*model.Element{will, now}}, model.Platform{Major: 17}), New(&model.Model{Elements: []*model.Element{was, old}}, model.Platform{Major: 17})
	changes := []Change{{Source: will}, {Source: now, Target: old}, {Target: was}}
	_, err := Migrate(from, on, changes)
	if c, ok := errors.AsType[*CycleError](err); !ok || !errors.Is(err, ErrUnsupported) || len(c.Changes) != 3 {
		t.Fatalf("%v", err)
	}
	changes[1].Replace = true
	out, err := Migrate(from, on, changes)
	var did []string
	for _, s := range out {
		did = append(did, s.Action.String()+" "+s.Element.Name)
	}
	if got := strings.Join(did, ", "); err != nil || got != "drop [dbo].[bound], drop [dbo].[t], create [dbo].[t], create [dbo].[bound]" {
		t.Errorf("%v, %s", err, got)
	}
}

// What only the target has comes back from its model, after what it needs, and one that the server named
// after the old one is gone.
func TestMigrateReplaces(t *testing.T) {
	m := corpusModel(t, "17/schema")
	g := New(m, model.Platform{Major: 17})
	empty := New(&model.Model{}, model.Platform{Major: 17})
	key, foreign := named(t, m, "SqlPrimaryKeyConstraint", "[dbo].[PK_CycleA]"), named(t, m, "SqlForeignKeyConstraint", "[dbo].[FK_BA]")
	out, err := Migrate(empty, g, []Change{{Source: foreign, Target: foreign, Replace: true}, {Source: key, Target: key, Replace: true}})
	const want = `ALTER TABLE [dbo].[CycleB] DROP CONSTRAINT [FK_BA];
ALTER TABLE [dbo].[CycleA] DROP CONSTRAINT [PK_CycleA];
ALTER TABLE [dbo].[CycleA] ADD CONSTRAINT [PK_CycleA] PRIMARY KEY CLUSTERED ([id]);
ALTER TABLE [dbo].[CycleB] WITH CHECK ADD CONSTRAINT [FK_BA] FOREIGN KEY ([a]) REFERENCES [dbo].[CycleA] ([id]);`
	if got := text(out); err != nil || got != want {
		t.Errorf("%v\ngot  %s\nwant %s", err, got, want)
	}

	// What is of the source waits for it too.
	source := New(corpusModel(t, "17/schema"), model.Platform{Major: 17})
	other := named(t, &model.Model{Elements: source.elements}, "SqlForeignKeyConstraint", "[dbo].[FK_BA]")
	changes := g.expand([]Change{{Source: other, Target: foreign, Replace: true}, {Source: key, Target: key, Replace: true}})
	edges, _, err := source.sourceNeeds(changes, make([][]Statement, len(changes)))
	if err != nil || len(edges) != 1 || changes[edges[0].From].Source != other || changes[edges[0].To].Source != key {
		t.Errorf("%v, %v", edges, err)
	}

	// Without the edge the order of the names of the types would do; so ask for it.
	var unnamed *model.Element
	for _, e := range m.Elements {
		if _, inline := e.InlineName(); inline && e.Type == "SqlCheckConstraint" {
			unnamed = e
		}
	}
	if unnamed == nil {
		t.Fatal("no constraint that the server named")
	}
	changes = g.expand([]Change{{Source: unnamed, Target: unnamed, Replace: true}})
	edges, err = inTheWay(empty, g, changes)
	if err != nil || len(changes) != 2 || len(edges) != 1 || edges[0].From != 1 || edges[0].To != 0 || !edges[0].Bound {
		t.Errorf("%v, %v, %v", changes, edges, err)
	}
}

// What is dropped does not wait for a module that is only refreshed, which would wait for what is created instead.
func TestRefreshIsNotWaitedFor(t *testing.T) {
	table := related("SqlTable", "[dbo].[t]")
	index := related("SqlFullTextIndex", "[dbo].[t]", to("IndexedObject", "[dbo].[t]"))
	searches := testModule("SqlProcedure", "[dbo].[p]", "CREATE PROCEDURE dbo.p AS SELECT 1 FROM dbo.t WHERE CONTAINS(a, 'x')", "[dbo].[t]")
	g := New(&model.Model{Elements: []*model.Element{table, index, searches}}, model.Platform{})
	if len(g.searched(searches)) != 1 {
		t.Fatal("it searches nothing")
	}
	edges, _ := g.targetNeeds([]Change{{Target: index}, {Source: searches, Target: searches, Refresh: true}})
	if len(edges) > 0 {
		t.Errorf("%v", edges)
	}
	if edges, _ = g.targetNeeds([]Change{{Target: index}, {Target: searches}}); len(edges) != 1 {
		t.Errorf("one that goes is waited for: %v", edges)
	}
}
