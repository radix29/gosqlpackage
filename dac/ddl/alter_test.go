package ddl

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/model"
)

func TestTouchLets(t *testing.T) {
	// What the server answers, by what refers to the column: Masked, Nullable, Wider, NotNull, Retyped, Gone.
	for _, c := range []struct{ typ, relationship, want string }{
		{"SqlIndex", "Column", "yyynnn"},
		{"SqlIndex", "BodyDependencies", "nnnnnn"}, // a filter
		{"SqlStatistic", "Columns", "yyynnn"},
		{"SqlColumnStoreIndex", "Column", "yyynnn"},
		{"SqlPrimaryKeyConstraint", "Column", "ynynnn"},
		{"SqlUniqueConstraint", "Column", "yyynnn"},
		{"SqlForeignKeyConstraint", "Columns", "yynynn"},
		{"SqlForeignKeyConstraint", "ForeignColumns", "yynnnn"},
		{"SqlCheckConstraint", "CheckExpressionDependencies", "yyyynn"},
		{"SqlDefaultConstraint", "ForColumn", "yyyynn"},
		{"SqlView", "QueryDependencies", "nnnnnn"},
		{"SqlSecurityPolicy", "BodyDependencies", "nnnnnn"},
	} {
		got := ""
		for touch := Masked; touch <= Gone; touch++ {
			got += map[bool]string{true: "y", false: "n"}[touch.lets(&model.Element{Type: c.typ}, c.relationship)]
		}
		if got != c.want {
			t.Errorf("%s by %s: %s, want %s", c.typ, c.relationship, got, c.want)
		}
	}
}

// computedModel is a table with a computed column that calls a function, in front of another column or behind it.
func computedModel(last bool) []*model.Element {
	es := aroundModel()
	computed := related("SqlComputedColumn", "[dbo].[t].[c]", to("ExpressionDependencies", "[dbo].[f]"))
	computed.Properties = []model.Property{{Name: "ExpressionScript", Value: "[dbo].[f]([a])", Script: true}}
	at := 1
	if last {
		at = 2
	}
	r := &es[0].Relationships[0]
	for i, n := range r.Entries {
		n.Element.Name = []string{"[dbo].[t].[a]", "[dbo].[t].[b]"}[i]
	}
	r.Entries = slices.Insert(r.Entries, at, model.Entry{Element: computed})
	f := wrapped("[dbo].[f]", "CREATE FUNCTION dbo.f (@a int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN @a END")
	index := aroundIndex("[dbo].[t]")
	index.Relationships[1].Entries[0].Element.Relationships[0].Entries[0].Reference.Name = "[dbo].[t].[c]"
	return append(es, schemaBound(f), index)
}

func computedWork(last bool) (w Work, named func(string) *model.Element) {
	from, on := computedModel(last), computedModel(last)
	w = Work{Source: New(&model.Model{Elements: from}, model.Platform{Major: 17}), Target: New(&model.Model{Elements: on}, model.Platform{Major: 17}),
		Wanted: func(*model.Element) bool { return true }, Pairs: map[*model.Element]*model.Element{}}
	for i, e := range on {
		w.Pairs[e] = from[i]
	}
	return w, func(name string) *model.Element {
		return on[slices.IndexFunc(on, func(e *model.Element) bool { return e.Name == name })]
	}
}

// A computed column is dropped for the function that it calls, with the index on it. If it is not the last, the table is made anew.
func TestAroundComputedColumn(t *testing.T) {
	w, named := computedWork(true)
	w.replace(named("[dbo].[f]"))
	a := w.Around()
	if len(a.Kept) > 0 || len(a.Tables) != 1 || a.Tables[0].Target != named("[dbo].[t]") || a.Tables[0].Columns["[c]"] != Gone || len(a.Tables[0].Columns) != 1 ||
		!slices.ContainsFunc(a.Replace, func(c Change) bool { return c.Target.Name == "[dbo].[t].[i]" }) {
		t.Fatalf("%+v", a)
	}

	w, named = computedWork(false)
	w.replace(named("[dbo].[f]"))
	a = w.Around()
	if len(a.Kept) > 0 || len(a.Tables) != 1 || !a.Tables[0].Rebuild || len(a.Replace) != 7 { // all that is there, but for what reads it and is not bound
		t.Errorf("it would come back in another place: %+v", a)
	}
	w.Refused = map[*model.Element]error{named("[dbo].[pk]"): errors.New("not known")}
	if a = w.Around(); len(a.Tables) > 0 || len(a.Kept) != 1 || a.Kept[0].Element != named("[dbo].[f]") || !strings.Contains(a.Kept[0].Err.Error(), "not known") {
		t.Errorf("with something on it that is not known: %+v", a)
	}
	w.Refused = nil
	w.AnyOrder = true
	if a = w.Around(); len(a.Tables) != 1 || a.Tables[0].Rebuild || len(a.Kept) > 0 {
		t.Errorf("which does not count: %+v", a)
	}
}

// Migrate does that in the order that the server takes.
func TestMigrateComputedColumn(t *testing.T) {
	w, named := computedWork(true)
	w.replace(named("[dbo].[f]"))
	a := w.Around()
	all, err := Migrate(w.Source, w.Target, w.Settle(append(a.Replace, a.Tables...)))
	if err != nil {
		t.Fatal(err)
	}
	const want = `DROP INDEX [i] ON [dbo].[t];
ALTER TABLE [dbo].[t] DROP COLUMN [c];
DROP FUNCTION [dbo].[f];
ANSI_NULLS OFF: CREATE FUNCTION dbo.f (@a int) RETURNS int WITH SCHEMABINDING AS BEGIN RETURN @a END
ALTER TABLE [dbo].[t] ADD [c] AS [dbo].[f]([a]);
CREATE NONCLUSTERED INDEX [i] ON [dbo].[t] ([c]);`
	if got := text(all); got != want {
		t.Errorf("got %s", got)
	}
}

// What cannot be altered asks for the table to be made anew, and is refused if whoever calls Migrate does not see to that.
func TestAlterTableAnew(t *testing.T) {
	for _, c := range []struct {
		name    string
		differs []string
		edit    func(source, target *model.Element)
		want    string
	}{
		{"an identity", []string{"Columns.[dbo].[t].[a].IsIdentity"}, nil, "made anew, for IsIdentity of column [a]"},
		{"something that is not known", []string{"Columns.[dbo].[t].[a].IsNew"}, nil, "IsNew of column [a]"},
		{"of the table", []string{"IsNew"}, nil, "made anew, for IsNew"},
		{"in memory", []string{"IsMemoryOptimized"}, nil, "made anew, for IsMemoryOptimized"},
		{"another filegroup for a heap", []string{"Filegroup"}, nil, "made anew, for Filegroup"},
		{"the order", []string{"Columns"}, nil, "the columns in another order"},
		{"a column before others", nil, func(source, _ *model.Element) {
			r := &source.Relationships[0]
			x := *r.Entries[0].Element
			x.Name = "[dbo].[t].[new]"
			r.Entries = slices.Insert(r.Entries, 1, model.Entry{Element: &x})
		}, "the columns in another order"},
	} {
		w, named := computedWork(true)
		t1 := named("[dbo].[t]")
		if c.name == "another filegroup for a heap" {
			t1 = named("[dbo].[u]")
		}
		if c.edit != nil {
			c.edit(w.Pairs[t1], t1)
		}
		change := w.Alteration(w.Pairs[t1], t1, c.differs)
		if !change.Rebuild {
			t.Errorf("%s: not made anew", c.name)
		}
		change.Rebuild = false
		if all, err := Migrate(w.Source, w.Target, []Change{change}); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), c.want) || all != nil {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// An index that changes takes its own place, unless a foreign key may rest on it or it is a key.
func TestIndexChange(t *testing.T) {
	w, named := computedWork(true)
	index, key := named("[dbo].[t].[i]"), named("[dbo].[pk]")
	source := *w.Pairs[index]
	source.Properties = []model.Property{{Name: "IsClustered", Value: "True"}}
	if !w.Alteration(&source, index, []string{"IsClustered"}).Replace {
		t.Error("one that becomes clustered is not replaced")
	}
	for _, c := range []struct {
		e       *model.Element
		differs []string
		replace bool
		want    string
	}{
		{index, []string{"IncludedColumns"}, false, "CREATE NONCLUSTERED INDEX [i] ON [dbo].[t] ([c]) WITH (DROP_EXISTING = ON, DATA_COMPRESSION = NONE);"},
		{index, []string{"DoAllowRowLocks", "DataCompressionOptions"}, false, "ALTER INDEX [i] ON [dbo].[t] SET (ALLOW_ROW_LOCKS = ON);\nALTER INDEX [i] ON [dbo].[t] REBUILD WITH (DATA_COMPRESSION = NONE);"},
		{index, []string{"IsDisabled"}, false, "ALTER INDEX [i] ON [dbo].[t] REBUILD;"},
		{index, []string{"FillFactor"}, false, "CREATE NONCLUSTERED INDEX [i] ON [dbo].[t] ([c]) WITH (DROP_EXISTING = ON, DATA_COMPRESSION = NONE);"},
		{key, []string{"DoAllowPageLocks"}, false, "ALTER INDEX [pk] ON [dbo].[t] SET (ALLOW_PAGE_LOCKS = ON);"},
		{key, []string{"DoIgnoreDuplicateKey"}, true, ""},
		{key, []string{"ColumnSpecifications.Column"}, true, ""},
	} {
		x := w.Alteration(w.Pairs[c.e], c.e, c.differs)
		if x.Replace != c.replace {
			t.Errorf("%s: replace is %v", c.differs, x.Replace)
		}
		if x.Replace {
			continue
		}
		if all, err := Migrate(w.Source, w.Target, []Change{x}); err != nil || text(all) != c.want {
			t.Errorf("%s: %v, %s", c.differs, err, text(all))
		}
	}
}

// pairOf is the work from one model to another with the same objects, all of which are wanted.
func pairOf(from, on *model.Model, major int) Work {
	w := Work{Source: New(from, model.Platform{Major: major}), Target: New(on, model.Platform{Major: major}),
		Wanted: func(*model.Element) bool { return true }, Pairs: map[*model.Element]*model.Element{}}
	for _, t := range on.Elements {
		for _, s := range from.Elements {
			if s.Type == t.Type && s.Name == t.Name && s.Name != "" {
				w.Pairs[t] = s
			}
		}
	}
	return w
}

func elementNamed(t *testing.T, elements []*model.Element, name string) *model.Element {
	t.Helper()
	i := slices.IndexFunc(elements, func(e *model.Element) bool { return e.Name == name })
	if i < 0 {
		t.Fatalf("no %s", name)
	}
	return elements[i]
}

// The versioning of a table cannot be off as long as a view is bound to it, so that goes before and comes back.
func TestAlterVersionedTable(t *testing.T) {
	read := func() *model.Model {
		m := corpusModel(t, "17/schema")
		view := testModule("SqlView", "[dbo].[on_temporal]", "CREATE VIEW dbo.on_temporal WITH SCHEMABINDING AS SELECT id FROM dbo.Temporal", "[dbo].[Temporal]", "[dbo].[Temporal].[id]")
		view.Relationships = append(view.Relationships, to("Schema", "[dbo]"))
		m.Elements = append(m.Elements, schemaBound(view))
		return m
	}
	from, on := read(), read()
	w := pairOf(from, on, 17)
	for _, name := range []string{"[dbo].[Temporal]", "[hist].[Temporal]"} {
		s, x := elementNamed(t, from.Elements, name), elementNamed(t, on.Elements, name)
		columns := s.Relationship("Columns")
		i := slices.IndexFunc(columns, func(n model.Entry) bool { return n.Element.Name == name+".[v]" })
		setProperty(columns[i].Element.Relationship("TypeSpecifier")[0].Element, "Length", "40")
		w.Changes = append(w.Changes, w.Alteration(s, x, []string{"Columns." + name + ".[v].TypeSpecifier.Length"}))
	}
	a := w.Around()
	if len(a.Kept) > 0 {
		t.Fatalf("%+v", a.Kept)
	}
	all, err := Migrate(w.Source, w.Target, w.Settle(slices.Concat(w.Changes, a.Replace, a.Tables)))
	if err != nil {
		t.Fatal(err)
	}
	got, last := text(all), -1
	for _, part := range []string{"DROP VIEW [dbo].[on_temporal]", "SET (SYSTEM_VERSIONING = OFF)", "ALTER COLUMN [v] nvarchar(40)", "SET (SYSTEM_VERSIONING = ON"} {
		i := strings.Index(got, part)
		if i <= last {
			t.Errorf("%s is not in its place: %s", part, got)
		}
		last = i
	}
	if !strings.Contains(got, "CREATE VIEW dbo.on_temporal") {
		t.Errorf("the view does not come back: %s", got)
	}

	// Each of the two asks for it alone.
	both := w.Changes
	for _, c := range both {
		w.Changes = []Change{c}
		if !slices.ContainsFunc(w.Around().Replace, func(x Change) bool { return x.Target.Name == "[dbo].[on_temporal]" }) {
			t.Errorf("%s: the view stays", c)
		}
	}
	w.Changes = both

	// Something in the view is not known: it stays, and the table with it.
	w.Refused = map[*model.Element]error{elementNamed(t, on.Elements, "[dbo].[on_temporal]"): errors.New("a signature")}
	var kept []string
	for _, k := range w.Around().Kept {
		kept = append(kept, k.String())
	}
	got = strings.Join(kept, "\n")
	if !strings.Contains(got, "[dbo].[Temporal]: its versioning cannot be off") || !strings.Contains(got, "[hist].[Temporal]: ") {
		t.Errorf("kept: %s", got)
	}
}

// The index by which the server deletes old versions only goes when their table has none any more.
func TestDropRetainedTable(t *testing.T) {
	m := corpusModel(t, "17/schema")
	g := New(m, model.Platform{Major: 17})
	all, err := Migrate(g, g, []Change{{Target: elementNamed(t, m.Elements, "[hist].[Retained].[ix_Retained]")}, {Target: elementNamed(t, m.Elements, "[dbo].[Retained]")}})
	if err != nil {
		t.Fatal(err)
	}
	const want = "ALTER TABLE [dbo].[Retained] SET (SYSTEM_VERSIONING = OFF);\nDROP TABLE [dbo].[Retained];\nDROP INDEX [ix_Retained] ON [hist].[Retained];"
	if got := text(all); got != want {
		t.Errorf("got %s", got)
	}
}

// With its clustered index disabled, a table takes no change of its columns (1974), unless that goes.
func TestAlterTableWithDisabledIndex(t *testing.T) {
	w, named := computedWork(true)
	index := named("[dbo].[t].[i]")
	index.Properties = append(index.Properties, model.Property{Name: "IsClustered", Value: "True"}, model.Property{Name: "IsDisabled", Value: "True"})
	w.Target = New(&model.Model{Elements: w.Target.elements}, model.Platform{Major: 17})
	from := w.Pairs[named("[dbo].[t]")]
	columns := &from.Relationships[0]
	columns.Entries = columns.Entries[:2]
	change := w.Alteration(from, named("[dbo].[t]"), nil)
	if _, err := Migrate(w.Source, w.Target, []Change{change}); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "[i] is disabled") {
		t.Errorf("%v", err)
	}
	if _, err := Migrate(w.Source, w.Target, []Change{change, {Target: index}}); err != nil {
		t.Errorf("without the index: %v", err)
	}
}

// SQL Server 2016 ends the session over a default that calls a bound function, if that comes with its column.
func TestAddColumnWithFunction(t *testing.T) {
	for _, c := range []struct {
		major    int
		nullable bool
		want     string
	}{
		{13, true, "ALTER TABLE [dbo].[t] ADD [n] int NULL;\nALTER TABLE [dbo].[t] ADD CONSTRAINT [df] DEFAULT ([dbo].[f]((1))) FOR [n];"},
		{13, false, ""},
		{14, false, "ALTER TABLE [dbo].[t] ADD [n] int NOT NULL CONSTRAINT [df] DEFAULT ([dbo].[f]((1)));"},
	} {
		from, on := computedModel(true), computedModel(true)
		table := elementNamed(t, from, "[dbo].[t]")
		r := &table.Relationships[0]
		x := *r.Entries[0].Element
		x.Name = "[dbo].[t].[n]"
		x.Properties = []model.Property{{Name: "IsNullable", Value: map[bool]string{true: "True", false: "False"}[c.nullable]}}
		r.Entries = append(slices.Clone(r.Entries), model.Entry{Element: &x})
		df := related("SqlDefaultConstraint", "[dbo].[df]", to("DefiningTable", "[dbo].[t]"), to("ForColumn", x.Name), to("ExpressionDependencies", "[dbo].[f]"))
		df.Properties = []model.Property{{Name: "DefaultExpressionScript", Value: "([dbo].[f]((1)))", Script: true}}
		from = append(from, df)
		for _, es := range [][]*model.Element{from, on} {
			schemaBound(elementNamed(t, es, "[dbo].[f]"))
		}
		w := pairOf(&model.Model{Elements: from}, &model.Model{Elements: on}, c.major)
		all, err := Migrate(w.Source, w.Target, []Change{w.Alteration(table, elementNamed(t, on, "[dbo].[t]"), nil), {Source: df}})
		if c.want == "" {
			if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "ends the session") {
				t.Errorf("%d: %v", c.major, err)
			}
			continue
		}
		if err != nil || text(all) != c.want {
			t.Errorf("%d: %v, %s", c.major, err, text(all))
		}
	}
}

// A rule that is bound to a type alone goes to each column of it that is made later: those that have none lose it again.
func TestRuleOfTypeIsTakenOff(t *testing.T) {
	typed := func(names ...string) *model.Element {
		r := model.Relationship{Name: "Columns"}
		for _, n := range names {
			typ := to("Type", "[dbo].[amount]")
			if n == "a" {
				typ = model.Relationship{Name: "Type", Entries: []model.Entry{{Reference: &model.Reference{Name: "[int]", External: "BuiltIns"}}}}
			}
			r.Entries = append(r.Entries, model.Entry{Element: related("SqlSimpleColumn", "[dbo].[t].["+n+"]",
				model.Relationship{Name: "TypeSpecifier", Entries: []model.Entry{{Element: related("SqlTypeSpecifier", "", typ)}}})})
		}
		return related("SqlTable", "[dbo].[t]", r, to("Schema", "[dbo]"))
	}
	for _, c := range []struct {
		name  string
		bound []string
		want  string
	}{
		{"only the type", []string{"[dbo].[amount]"}, "\nEXEC sys.sp_unbindrule N'[dbo].[t].[n]';"},
		{"nothing", nil, ""},
		{"the column too", []string{"[dbo].[amount]", "[dbo].[t].[n]"}, ""},
	} {
		rule := func(on ...string) *model.Element {
			return related("SqlRule", "[dbo].[r]", to("BoundTargets", on...), to("Schema", "[dbo]"))
		}
		from, on := []*model.Element{typed("a", "n"), rule(c.bound...)}, []*model.Element{typed("a"), rule(slices.DeleteFunc(slices.Clone(c.bound), func(n string) bool { return n != "[dbo].[amount]" })...)}
		w := pairOf(&model.Model{Elements: from}, &model.Model{Elements: on}, 17)
		all, err := Migrate(w.Source, w.Target, []Change{w.Alteration(from[0], on[0], nil)})
		if want := "ALTER TABLE [dbo].[t] ADD [n] [dbo].[amount] NULL;" + c.want; err != nil || text(all) != want {
			t.Errorf("%s: %v, %s", c.name, err, text(all))
		}
	}
}
