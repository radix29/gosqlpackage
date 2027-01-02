package dac

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

func modelOf(t *testing.T, name string) *model.Model {
	t.Helper()
	_, m := openPackage(t, "testdata/packages/"+name+".dacpac")
	return m
}

// without is a package without the elements whose type and name have one of parts in them. It
// keeps the order of the rest.
func without(t *testing.T, name string, parts ...string) *model.Model {
	t.Helper()
	m := modelOf(t, name)
	n := len(m.Elements)
	m.Elements = slices.DeleteFunc(m.Elements, func(e *model.Element) bool {
		k := e.Type + " " + e.Name
		for _, r := range []string{"DefiningTable", "ForColumn"} {
			if x := e.Relationship(r); e.Name == "" && len(x) == 1 {
				k += " on " + x[0].Name()
			}
		}
		return slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(k, p) })
	})
	if len(parts) > 0 && len(m.Elements) == n {
		t.Fatalf("nothing of %s is %q", name, parts)
	}
	return m
}

// workOf is what NewPlan works with, where there is no rename log.
func (o *PublishOptions) workOf(t *testing.T, source, target *model.Model, platform model.Platform) (*work, error) {
	t.Helper()
	kept, excluded, err := o.types()
	if err != nil {
		t.Fatal(err)
	}
	diff, err := compare.Compare(t.Context(), source, target, o.Compare)
	if err != nil {
		t.Fatal(err)
	}
	return o.work(source, target, ddl.New(source, platform), ddl.New(target, platform), diff, &renames{}, kept, excluded)
}

func statementsOf(p *Plan) string {
	var out []string
	for _, s := range p.Statements {
		if s.Guard { // TestPlanGuards has these
			continue
		}
		out = append(out, strings.Join(strings.Fields(s.SQL), " "))
	}
	return strings.Join(out, "\n")
}

func dropAll(o *PublishOptions) {
	o.DropObjectsNotInSource, o.DropPermissionsNotInSource, o.DropRoleMembersNotInSource = true, true, true
}

func TestPlanDrops(t *testing.T) {
	const schema = "17/schema"
	objects := func(o *PublishOptions) { o.DropObjectsNotInSource = true }
	// The view and the function that are bound to the table, and what is on it from elsewhere.
	customer := []string{"[sales].[Customer]", "[sales].[CK_Customer", "[sales].[DF_Customer", "[sales].[PK_Customer", "[sales].[UQ_Customer", "[dbo].[Cust]"}
	for _, c := range []struct {
		name    string
		source  *model.Model
		target  string
		options func(*PublishOptions)
		want    string
		kept    string
	}{
		{"nothing", modelOf(t, schema), schema, dropAll, "", ""},
		{"objects stay by default, and all that is on them", modelOf(t, "17/empty"), schema, func(o *PublishOptions) { o.ExcludeObjectTypes = []string{"DatabaseOptions"} }, "", ""},
		{"a table that a foreign key is in the way of, by the option for objects alone", without(t, schema, append(customer, "[sales].[FK_Order_Customer]", "[dbo].[FK_")...), schema, func(o *PublishOptions) {
			*o = PublishOptions{Compare: o.Compare, DropObjectsNotInSource: true}
		}, "DROP SYNONYM [dbo].[Cust];",
			"SqlTable [sales].[Customer]: SqlForeignKeyConstraint [dbo].[FK_disabled] stays, which needs it"},
		{"foreign keys before the table, and what calls a function", without(t, schema, append(customer, "[sales].[FK_Order_Customer]", "[dbo].[FK_disabled]", "[dbo].[FK_untrusted]", "[dbo].[Valid]", "[CK_Order_state]")...), schema, objects, `DROP SYNONYM [dbo].[Cust];
ALTER TABLE [dbo].[Trust] DROP CONSTRAINT [FK_disabled];
ALTER TABLE [dbo].[Trust] DROP CONSTRAINT [FK_untrusted];
ALTER TABLE [sales].[Order] DROP CONSTRAINT [FK_Order_Customer];
ALTER TABLE [sales].[Customer] DROP CONSTRAINT [CK__Customer__balanc__6C190EBB];
ALTER TABLE [sales].[Customer] DROP CONSTRAINT [CK_Customer_grade];
DROP FUNCTION [dbo].[Valid];
ALTER TABLE [sales].[Order] DROP CONSTRAINT [CK_Order_state];
ALTER TABLE [sales].[Customer] DROP CONSTRAINT [DF__Customer__create__693CA210];
ALTER TABLE [sales].[Customer] DROP CONSTRAINT [DF_Customer_balance];
ALTER TABLE [sales].[Customer] DROP CONSTRAINT [DF_Customer_grade];
ALTER TABLE [sales].[Customer] DROP CONSTRAINT [DF_Customer_guid];
DROP TABLE [sales].[Customer];`, ""},
		{"a role, its members and what it granted", without(t, schema, "SqlRoleMembership", "[app_role]"), schema, objects, "ALTER ROLE [app_role] DROP MEMBER [app_user];\nDROP ROLE [app_role];", ""},
		{"a user with a permission on it, by the option for objects alone", without(t, schema, "SqlRoleMembership", "[app_user]", "[sales].[Place]"), schema, objects,
			"REVOKE IMPERSONATE ON USER::[app_user] FROM [app_role] CASCADE AS [app_user];\nDROP PROCEDURE [sales].[Place];\nDROP USER [app_user];", ""},
		{"an owner whose schema stays", without(t, schema, "SqlRole [app_owner]"), schema, objects, "", "SqlRole [app_owner]: SqlSchema [sales] stays, which needs it"},
		{"the index of a view, the clustered one last", without(t, schema, "[CX_Totals]", "[IX_Totals]"), schema, nil, "DROP INDEX [IX_Totals] ON [sales].[Totals];\nDROP INDEX [CX_Totals] ON [sales].[Totals];", ""},
		{"the clustered index of a view alone", without(t, schema, "[CX_Totals]"), schema, nil, "", "SqlIndex [sales].[Totals].[CX_Totals]: SqlIndex [sales].[Totals].[IX_Totals] stays, which needs it"},
		{"secondary XML indexes before the primary, and the key of the table", without(t, schema, "SqlXmlIndex", "SqlSpatialIndex", "[PK_Docs]"), schema, nil, `DROP INDEX [SP_g] ON [dbo].[Docs];
DROP INDEX [SP_p] ON [dbo].[Docs];
DROP INDEX [XS_path] ON [dbo].[Docs];
DROP INDEX [XS_value] ON [dbo].[Docs];
DROP INDEX [XP] ON [dbo].[Docs];
ALTER TABLE [dbo].[Docs] DROP CONSTRAINT [PK_Docs];
ALTER TABLE [dbo].[Docs] REBUILD WITH (DATA_COMPRESSION = NONE);`, ""},
		{"a key that a spatial index needs", without(t, schema, "[PK_Docs]"), schema, nil, "", "SqlPrimaryKeyConstraint [dbo].[PK_Docs]: SqlSpatialIndex [dbo].[Docs].[SP_g] stays, which needs it"},
		{"a key that a foreign key rests on", without(t, schema, "[PK_CycleA]"), schema, nil, "", "SqlPrimaryKeyConstraint [dbo].[PK_CycleA]: SqlForeignKeyConstraint [dbo].[FK_BA] stays, which needs it"},
		{"a unique key that none rests on", without(t, schema, "[UQ_Customer_guid]"), schema, nil, "ALTER TABLE [sales].[Customer] DROP CONSTRAINT [UQ_Customer_guid];", ""},
		{"the key of a temporal table", without(t, schema, "[PK_Temporal]"), schema, nil, "", "SqlPrimaryKeyConstraint [dbo].[PK_Temporal]: SqlTable [dbo].[Temporal] stays, which needs it"},
		{"the history of a temporal table that stays", without(t, schema, "SqlTable [hist].[Temporal]"), schema, objects, "", "SqlTable [hist].[Temporal]: SqlTable [dbo].[Temporal] stays, which needs it"},
		{"a full-text index", without(t, "17/fulltext", "SqlFullTextIndex"), "17/fulltext", nil, `DROP FULLTEXT INDEX ON [dbo].[Disabled];
DROP FULLTEXT INDEX ON [dbo].[Doc];
DROP FULLTEXT INDEX ON [dbo].[Elsewhere];
DROP FULLTEXT INDEX ON [dbo].[Plain];
DROP FULLTEXT INDEX ON [dbo].[Titles];
DROP FULLTEXT INDEX ON [dbo].[Untracked];`, ""},
		{"a catalog in use", without(t, "17/fulltext", "SqlFullTextCatalog [ftc]", "[FullTextCatalog].[ftc]"), "17/fulltext", objects, "", "SqlFullTextCatalog [ftc]: SqlFullTextIndex [dbo].[Disabled] stays, which needs it"},
		{"an index of a memory-optimized table", without(t, "17/memory", "[dbo].[Mem].[ix"), "17/memory", nil, "ALTER TABLE [dbo].[Mem] DROP INDEX [ix_a];\nALTER TABLE [dbo].[Mem] DROP INDEX [ix_s];", ""},
		{"not to be dropped", without(t, schema, "SqlSequence [dbo].[Plain]", "SqlProcedure [dbo].[Log1]"), schema, func(o *PublishOptions) {
			o.DropObjectsNotInSource, o.DoNotDropObjectTypes = true, []string{"storedprocedures"}
		}, "DROP SEQUENCE [dbo].[Plain];", ""},
		{"left alone, with what is on it", without(t, schema, "[IX_Totals]", "[IX_Order_off]"), schema, func(o *PublishOptions) { o.ExcludeObjectTypes = []string{"Views"} }, "DROP INDEX [IX_Order_off] ON [sales].[Order];", ""},
		{"something that was left out is on it", without(t, schema, "SqlSequence [dbo].[Plain]", "SqlTable [dbo].[Resumable]", "[dbo].[Resumable]."), schema, func(o *PublishOptions) {
			o.DropObjectsNotInSource = true
			o.LeftOut = []ddl.Refused{{Element: &model.Element{Type: "SqlJsonIndex", Name: "[dbo].[Resumable].[j]"}, Err: errors.New("an index of the type JSON")}}
		}, "DROP SEQUENCE [dbo].[Plain];", "SqlTable [dbo].[Resumable]: SqlJsonIndex [dbo].[Resumable].[j]: an index of the type JSON, which would go with it"},
		{"a trigger that was left out is somewhere in the schema", without(t, schema, "SqlTable [dbo].[Resumable]", "[dbo].[Resumable]."), schema, func(o *PublishOptions) {
			o.DropObjectsNotInSource = true
			o.LeftOut = []ddl.Refused{{Element: &model.Element{Type: "SqlDmlTrigger", Name: "[dbo].[secret]"}, Err: errors.New("encrypted")}}
		}, "", "SqlTable [dbo].[Resumable]: SqlDmlTrigger [dbo].[secret]: encrypted, which would go with it"},
	} {
		o := DefaultPublishOptions()
		if c.options != nil {
			c.options(&o)
		}
		p, err := NewPlan(t.Context(), c.source, modelOf(t, c.target), o)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		var kept []string
		for _, k := range p.Kept {
			kept = append(kept, k.String())
		}
		if got := statementsOf(p); got != c.want || strings.Join(kept, "\n") != c.kept {
			t.Errorf("%s:\n got %s\nwant %s\nkept %s\nwant %s", c.name, got, c.want, strings.Join(kept, "\n"), c.kept)
		}
	}
}

// An index that only the target has, and is to stay, keeps its column: the plan is an error.
func TestPlanColumnInUse(t *testing.T) {
	source := without(t, "17/schema", "[dbo].[Docs].[SP_g]")
	for _, e := range source.Elements {
		for i, r := range e.Relationships {
			if e.Name == "[dbo].[Docs]" && r.Name == "Columns" {
				e.Relationships[i].Entries = slices.DeleteFunc(r.Entries, func(n model.Entry) bool { return n.Element.Name == "[dbo].[Docs].[g]" })
			}
		}
	}
	for _, drop := range []bool{false, true} {
		o := DefaultPublishOptions()
		o.DropIndexesNotInSource = drop
		p, err := NewPlan(t.Context(), source, modelOf(t, "17/schema"), o)
		if !drop {
			if !errors.Is(err, ddl.ErrUnsupported) || !strings.Contains(err.Error(), "[SP_g] stays, which needs it") {
				t.Errorf("%v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if got, want := statementsOf(p), "DROP INDEX [SP_g] ON [dbo].[Docs];\nALTER TABLE [dbo].[Docs] DROP COLUMN [g];"; got != want {
			t.Errorf("got %s", got)
		}
	}
}

func TestPlanRefuses(t *testing.T) {
	const schema = "17/schema"
	// A synonym in place of a procedure.
	swapped := without(t, schema, "SqlProcedure [dbo].[OldSettings]")
	for _, e := range swapped.Elements {
		if e.Name == "[dbo].[Cust]" {
			e.Name = "[dbo].[OldSettings]"
		}
	}
	changed := modelOf(t, schema)
	for _, e := range changed.Elements {
		if e.Type == "SqlTable" && e.Name == "[dbo].[Person]" { // a node
			reverseColumns(e)
		}
	}
	for _, c := range []struct {
		name   string
		source *model.Model
		o      func(*PublishOptions)
		want   error
		text   string
	}{
		{"a name that is taken", swapped, nil, ddl.ErrInTheWay, "create SqlSynonym [dbo].[OldSettings]: something else is in its place: SqlProcedure [dbo].[OldSettings], which stays"},
		{"an unknown type", swapped, func(o *PublishOptions) { o.ExcludeObjectTypes = []string{"Schemas"} }, ErrOptions, `ExcludeObjectTypes has no type "Schemas"`},
		{"nothing is dropped", swapped, func(o *PublishOptions) { o.DoNotDropObjectTypes = []string{"Tables"} }, ErrOptions, "only for DropObjectsNotInSource"},
		{"dropped and not", swapped, func(o *PublishOptions) {
			dropAll(o)
			o.DoNotDropObjectTypes = []string{"Permissions"}
		}, ErrOptions, "goes against DropPermissionsNotInSource"},
		{"an alteration", changed, nil, ddl.ErrUnsupported, "to make a graph table anew"},
	} {
		o := DefaultPublishOptions()
		if c.o != nil {
			c.o(&o)
		}
		if p, err := NewPlan(t.Context(), c.source, modelOf(t, schema), o); p != nil || !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.text) {
			t.Errorf("%s: %v", c.name, err)
		}
	}

	o := DefaultPublishOptions()
	dropAll(&o)
	p, err := NewPlan(t.Context(), swapped, modelOf(t, schema), o)
	const want = "DROP PROCEDURE [dbo].[OldSettings];\nDROP SYNONYM [dbo].[Cust];\nCREATE SYNONYM [dbo].[OldSettings] FOR [sales].[Customer];"
	if err != nil || statementsOf(p) != want {
		t.Errorf("a name that is free: %v, %s", err, statementsOf(p))
	}

	o = DefaultPublishOptions()
	o.LeftOut = []ddl.Refused{{Element: &model.Element{Type: "SqlSequence", Name: "[dbo].[PLAIN]"}, Err: errors.New("x")}}
	if _, err := NewPlan(t.Context(), modelOf(t, schema), without(t, schema, "SqlSequence [dbo].[Plain]"), o); !errors.Is(err, ddl.ErrInTheWay) {
		t.Errorf("there, but left out: %v", err)
	}
}

// TestPlanWholeCorpus drops all that there is: nothing is in the way of another.
func TestPlanWholeCorpus(t *testing.T) {
	for _, name := range []string{"schema", "names", "types", "attributes", "heads", "fulltext", "search", "memory", "broker", "server"} {
		o := DefaultPublishOptions()
		dropAll(&o)
		for _, major := range []int{13, 17} {
			if major == 13 && (name == "fulltext" || name == "search") {
				continue
			}
			full := fmt.Sprintf("%d/%s", major, name)
			m := modelOf(t, full)
			empty := modelOf(t, full)
			empty.Elements = slices.DeleteFunc(empty.Elements, func(e *model.Element) bool { return o.drops(e.Type) })
			p, err := NewPlan(t.Context(), empty, m, o)
			if err != nil || len(p.Kept) > 0 || len(p.Statements) == 0 {
				t.Errorf("%s: %v, kept %v", full, err, p)
				continue
			}
			for _, c := range p.Changes {
				if c.Kind != compare.Drop {
					t.Errorf("%s: %v", full, c)
				}
			}
		}
	}
}

// The index that the server makes for a graph table can have options, and is no difference.
func TestPlanGraphIndex(t *testing.T) {
	const person = "GRAPH_UNIQUE_INDEX_CA6912E339A24631BA08340BF6933DE5"
	p, err := NewPlan(t.Context(), modelOf(t, "17/schema"), without(t, "17/schema", "[dbo].[Person]", "[dbo].[PK_Person]", "[EC_Knows]"), DefaultPublishOptions())
	if err != nil {
		t.Fatal(err)
	}
	if got := statementsOf(p); strings.Count(got, "CREATE UNIQUE NONCLUSTERED INDEX ["+person+"]") != 1 {
		t.Error(got)
	}
	if p, err = NewPlan(t.Context(), modelOf(t, "17/schema"), modelOf(t, "17/schema"), DefaultPublishOptions()); err != nil || len(p.Changes) > 0 {
		t.Errorf("%v, %v", err, p)
	}
}

// What does not differ, but is in the way, is dropped and created again.
func TestPlanRestores(t *testing.T) {
	renamed := func() *model.Model { // the key that a foreign key rests on
		m := modelOf(t, "17/schema")
		for _, e := range m.Elements {
			if e.Name == "[dbo].[PK_CycleA]" {
				e.Name = "[dbo].[PK_CycleNew]"
			}
		}
		return m
	}
	o := DefaultPublishOptions()
	p, err := NewPlan(t.Context(), renamed(), modelOf(t, "17/schema"), o)
	if err != nil {
		t.Fatal(err)
	}
	const want = `ALTER TABLE [dbo].[CycleB] DROP CONSTRAINT [FK_BA];
ALTER TABLE [dbo].[CycleA] DROP CONSTRAINT [PK_CycleA];
ALTER TABLE [dbo].[CycleA] ADD CONSTRAINT [PK_CycleNew] PRIMARY KEY CLUSTERED ([id]);
ALTER TABLE [dbo].[CycleB] WITH CHECK ADD CONSTRAINT [FK_BA] FOREIGN KEY ([a]) REFERENCES [dbo].[CycleA] ([id]);`
	if got := statementsOf(p); got != want || len(p.Restored) != 1 || p.Restored[0].Name != "[dbo].[FK_BA]" || len(p.Changes) != 2 || len(p.Kept) > 0 {
		t.Errorf("got %s\nrestored %v, %d changes, kept %v", got, p.Restored, len(p.Changes), p.Kept)
	}
}

// A module that reads what is no longer the same object is read again, unless it is asked not to.
func TestPlanRefreshes(t *testing.T) {
	// The source has a view in place of the synonym Cust, and a view that reads it.
	source, target := modelOf(t, "17/schema"), modelOf(t, "17/schema")
	var view *model.Element
	for _, e := range source.Elements {
		if e.Type == "SqlView" && e.Property("IsSchemaBound") == nil {
			view = e
			break
		}
	}
	if view == nil {
		t.Fatal("no view in the corpus to use")
	}
	reader := *view
	for _, m := range []*model.Model{source, target} {
		e := reader
		e.Name = "[dbo].[reader]"
		e.Relationships = slices.Clone(reader.Relationships)
		for i, r := range e.Relationships {
			if r.Name == "QueryDependencies" {
				e.Relationships[i].Entries = []model.Entry{{Reference: &model.Reference{Name: "[dbo].[Cust]"}}}
			}
		}
		m.Elements = append(m.Elements, &e)
	}
	for _, e := range source.Elements {
		if e.Name == "[dbo].[Cust]" {
			made := reader
			made.Name = "[dbo].[Cust]"
			*e = made
		}
	}
	for _, on := range []bool{true, false} {
		o := DefaultPublishOptions()
		dropAll(&o)
		o.ScriptRefreshModule = on
		p, err := NewPlan(t.Context(), source, target, o)
		if err != nil {
			t.Fatal(err)
		}
		if got := statementsOf(p); strings.HasSuffix(got, "EXECUTE sys.sp_refreshsqlmodule N'[dbo].[reader]';") != on || !strings.HasPrefix(got, "DROP SYNONYM [dbo].[Cust];\n") {
			t.Errorf("%v: %s", on, got)
		}
	}
}

// A view that is bound to one that becomes a table, and that reads its new column, is dropped first: to
// alter it would take both at once.
func TestPlanCycle(t *testing.T) {
	source, target := modelOf(t, "17/schema"), modelOf(t, "17/schema")
	o := DefaultPublishOptions()
	dropAll(&o)
	var table *model.Element
	for _, e := range source.Elements {
		if e.Name == "[dbo].[Trust]" {
			table = e
		}
	}
	// In both models a bound view "over"; what it reads is the view "base" in one and a table in the other.
	over := func(m *model.Model, text string) {
		for _, e := range m.Elements {
			if e.Type == "SqlView" && e.Name == "[sales].[Totals]" {
				v := *e
				v.Name = "[dbo].[over]"
				v.Properties = slices.Clone(e.Properties)
				for i, p := range v.Properties {
					if p.Name == "QueryScript" {
						v.Properties[i].Value = strings.Replace(p.Value, " AS n", text, 1)
					}
				}
				v.Relationships = slices.DeleteFunc(slices.Clone(e.Relationships), func(r model.Relationship) bool { return r.Name == "Columns" })
				for i, r := range v.Relationships {
					if r.Name == "QueryDependencies" {
						v.Relationships[i].Entries = []model.Entry{{Reference: &model.Reference{Name: "[dbo].[base]"}}}
					}
				}
				base := v
				base.Name = "[dbo].[base]"
				base.Relationships = slices.DeleteFunc(slices.Clone(v.Relationships), func(r model.Relationship) bool { return r.Name == "QueryDependencies" })
				if m == source {
					base = *table
					base.Name = "[dbo].[base]"
				}
				m.Elements = append(m.Elements, &base, &v)
				return
			}
		}
		t.Fatal("no view")
	}
	over(source, " AS m") // as long, as the file has the length
	over(target, " AS n")
	verbs := func(p *Plan) string {
		var out []string
		for _, s := range p.Statements {
			if strings.HasSuffix(s.Element.Name, "[over]") || strings.HasSuffix(s.Element.Name, "[base]") {
				out = append(out, s.Action.String()+" "+s.Element.Name)
			}
		}
		return strings.Join(out, ", ")
	}
	const want = "drop [dbo].[over], drop [dbo].[base], create [dbo].[base], create [dbo].[over]"
	p, err := NewPlan(t.Context(), source, target, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := verbs(p); got != want {
		t.Errorf("got %s", got)
	}

	// One that is left alone although it differs is not to come back as in the source.
	o.ExcludeObjectTypes = []string{"Views"}
	w, err := o.workOf(t, source, target, model.Platform{Major: 17})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range target.Elements {
		if s := w.Pairs[e]; e.Type == "SqlView" && (s == nil) != (e.Name == "[dbo].[over]" || e.Name == "[dbo].[base]") {
			t.Errorf("%s is paired with %v", e.Name, s)
		}
	}
}

func TestPlanDatabaseOptions(t *testing.T) {
	edited := func(edit func(*model.Element)) *model.Model {
		m := modelOf(t, "17/empty")
		for _, e := range m.Elements {
			edit(e)
		}
		return m
	}
	set := func(e *model.Element, name, value string) {
		if p := e.Property(name); p != nil {
			p.Value = value
			return
		}
		e.Properties = append(e.Properties, model.Property{Name: name, Value: value})
	}
	source := edited(func(e *model.Element) {
		if e.Type == "SqlDatabaseOptions" {
			set(e, "Collation", "Latin1_General_BIN2")
			set(e, "CompatibilityMode", "130")
			set(e, "TargetRecoveryTimePeriod", "5")
		}
	})
	const collation, level, recovery = "ALTER DATABASE CURRENT COLLATE Latin1_General_BIN2;", "ALTER DATABASE CURRENT SET COMPATIBILITY_LEVEL = 130;", "ALTER DATABASE CURRENT SET TARGET_RECOVERY_TIME = 5 SECONDS;"
	for _, c := range []struct {
		o    func(*PublishOptions)
		want string
	}{
		{func(o *PublishOptions) {}, recovery},
		{func(o *PublishOptions) { o.ScriptDatabaseCollation, o.ScriptDatabaseCompatibility = true, true }, collation + "\n" + level + "\n" + recovery},
		{func(o *PublishOptions) {
			o.ScriptDatabaseOptions, o.ScriptDatabaseCollation, o.ScriptDatabaseCompatibility = false, true, true
		}, ""},
	} {
		o := DefaultPublishOptions()
		c.o(&o)
		p, err := NewPlan(t.Context(), source, modelOf(t, "17/empty"), o)
		if err != nil {
			t.Fatal(err)
		}
		if got := statementsOf(p); got != c.want || (len(p.Changes) == 0) != (c.want == "") {
			t.Errorf("got %s\nwant %s", got, c.want)
		}
	}
}

// Without the permissions nobody knows whether a new user is not to connect.
func TestPlanNewUser(t *testing.T) {
	for _, ignore := range []bool{true, false} {
		o := DefaultPublishOptions()
		o.Compare.IgnorePermissions = ignore
		user := &model.Element{Type: "SqlUser", Name: "[newcomer]", Properties: []model.Property{{Name: "IsWithoutLogin", Value: "True"}}}
		source := modelOf(t, "17/schema")
		source.Elements = append(source.Elements, user)
		p, err := NewPlan(t.Context(), source, modelOf(t, "17/schema"), o)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(statementsOf(p), "REVOKE CONNECT FROM [newcomer]"); got == ignore {
			t.Errorf("ignored %v: %s", ignore, statementsOf(p))
		}
	}
}

// What was left out of the model of the target holds its schema.
func TestLeftOutInSchema(t *testing.T) {
	m := modelOf(t, "17/schema")
	for name, want := range map[string]bool{"[sales].[x]": true, "[Grant.Select.Object].[u].[dbo].[sales].[x]": true, "[other].[x]": false} {
		typ := "SqlProcedure"
		if strings.HasPrefix(name, "[Grant") {
			typ = "SqlPermissionStatement"
		}
		on := leftOutOn(m, []ddl.Refused{{Element: &model.Element{Type: typ, Name: name}, Err: errors.New("x")}})
		got := false
		for e := range on {
			got = got || e.Type == "SqlSchema" && e.Name == "[sales]"
		}
		if got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// reverseColumns turns round the columns that a table has of its own.
func reverseColumns(table *model.Element) {
	for i, r := range table.Relationships {
		if r.Name != "Columns" {
			continue
		}
		n := slices.IndexFunc(r.Entries, func(n model.Entry) bool { return !strings.Contains(n.Element.Name, "[$") })
		own := slices.Clone(r.Entries[n:])
		slices.Reverse(own)
		table.Relationships[i].Entries = slices.Concat(r.Entries[:n], own)
	}
}

// What the options say of tables that are made anew, and that only a certain change makes one so.
func TestPlanRebuilds(t *testing.T) {
	const schema = "17/schema"
	source := func(edit func(e *model.Element)) *model.Model {
		m := modelOf(t, schema)
		for _, e := range m.Elements {
			switch e.Type {
			case "SqlTable":
				edit(e)
			case "SqlSecurityPolicy": // which is off there
				e.Properties = slices.DeleteFunc(e.Properties, func(p model.Property) bool { return p.Name == "Enabled" })
			}
		}
		return m
	}
	target := source(func(*model.Element) {})
	const filtered = "[dbo].[Trust]"
	turned := func(name string) *model.Model {
		return source(func(e *model.Element) {
			if e.Name == name {
				reverseColumns(e)
			}
		})
	}
	for _, c := range []struct {
		name                 string
		table                string
		recreation, rowLevel bool
		refused              string
	}{
		{"allowed", "[sales].[Customer]", true, false, ""},
		{"not allowed", "[sales].[Customer]", false, false, "AllowTableRecreation"},
		{"with a policy", filtered, true, false, "AllowUnsafeRowLevelSecurityDataMovement"},
		{"which is allowed", filtered, true, true, ""},
	} {
		o := DefaultPublishOptions()
		o.AllowTableRecreation, o.AllowUnsafeRowLevelSecurityDataMovement = c.recreation, c.rowLevel
		p, err := NewPlan(t.Context(), turned(c.table), target, o)
		switch {
		case c.refused != "":
			if !errors.Is(err, ErrRebuild) || !strings.Contains(err.Error(), c.refused) {
				t.Errorf("%s: %v", c.name, err)
			}
		case err != nil:
			t.Errorf("%s: %v", c.name, err)
		case len(p.Rebuilt) != 1 || p.Rebuilt[0].Name != c.table:
			t.Errorf("%s: %v", c.name, p.Rebuilt)
		}
	}

	// A computed column in front of others, of which only the text differs, alone and beside something else.
	for _, both := range []bool{false, true} {
		p, err := NewPlan(t.Context(), source(func(e *model.Element) {
			if e.Name != "[sales].[Customer]" {
				return
			}
			if both {
				e.Property("LockEscalation").Value = "2"
			}
			for _, n := range e.Relationship("Columns") {
				if n.Element.Name == "[sales].[Customer].[upname]" {
					n.Element.Property("ExpressionScript").Value = "(upper(([name])))"
				}
			}
		}), target, DefaultPublishOptions())
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Rebuilt) > 0 || len(p.Kept) != 1 || !errors.Is(p.Kept[0].Err, ErrRebuild) || len(p.Changes) != map[bool]int{true: 1}[both] || strings.Contains(statementsOf(p), "LOCK_ESCALATION") != both {
			t.Errorf("an uncertain change: %v, kept %v\n%s", p.Rebuilt, p.Kept, statementsOf(p))
		}
	}
}

// A guard comes before all else for each table whose rows can lose something, if it is asked for, and the alerts are there without.
func TestPlanGuards(t *testing.T) {
	column := func(m *model.Model, name string, f func(entries []model.Entry, at int) []model.Entry) *model.Model {
		for _, e := range m.Elements {
			for i, r := range e.Relationships {
				if at := slices.IndexFunc(r.Entries, func(n model.Entry) bool { return n.Element != nil && n.Element.Name == name }); e.Type == "SqlTable" && r.Name == "Columns" && at >= 0 {
					e.Relationships[i].Entries = f(slices.Clone(r.Entries), at)
					return m
				}
			}
		}
		t.Fatalf("no column %s", name)
		return nil
	}
	set := func(m *model.Model, name string, f func(*model.Element)) *model.Model {
		return column(m, name, func(all []model.Entry, at int) []model.Entry {
			e := *all[at].Element
			f(&e)
			all[at].Element = &e
			return all
		})
	}
	const schema = "17/schema"
	source := without(t, schema, "[dbo].[Docs].[SP_g]", "SqlTable [dbo].[Resumable]", "[dbo].[Resumable].")
	column(source, "[dbo].[Docs].[g]", func(all []model.Entry, at int) []model.Entry { return slices.Delete(all, at, at+1) })
	target := modelOf(t, schema)
	const trust = "[dbo].[Trust].[c]" // takes NULL
	set(target, trust, func(e *model.Element) {
		e.Properties = slices.DeleteFunc(slices.Clone(e.Properties), func(p model.Property) bool { return p.Name == "IsNullable" })
	})
	set(source, trust, func(e *model.Element) {
		e.Properties = append(slices.DeleteFunc(slices.Clone(e.Properties), func(p model.Property) bool { return p.Name == "IsNullable" }), model.Property{Name: "IsNullable", Value: "False"})
	})
	for _, c := range []struct {
		name         string
		block, smart bool
		guards       string
	}{
		{"the defaults", true, false, "[dbo].[Docs] [dbo].[Resumable] [dbo].[Trust]"},
		{"with a value for NULL", true, true, "[dbo].[Docs] [dbo].[Resumable]"},
		{"without guards", false, false, ""},
	} {
		o := DefaultPublishOptions()
		o.DropObjectsNotInSource = true
		if !o.BlockOnPossibleDataLoss || o.GenerateSmartDefaults {
			t.Error("not the defaults of Microsoft's")
		}
		o.BlockOnPossibleDataLoss, o.GenerateSmartDefaults = c.block, c.smart
		p, err := NewPlan(t.Context(), source, target, o)
		if err != nil {
			t.Fatal(err)
		}
		var guards, blocking, parts []string
		for i, s := range p.Statements {
			if s.Guard {
				guards = append(guards, s.Element.Name)
				if i != len(guards)-1 || !strings.Contains(s.SQL, "RAISERROR (N'Rows were detected in "+s.Element.Name) {
					t.Errorf("%s: statement %d is %s", c.name, i, s.SQL)
				}
			}
		}
		for _, a := range p.Alerts {
			switch {
			case a.Blocks:
				blocking = append(blocking, a.Message)
			case a.Kind == ddl.DroppedPart:
				parts = append(parts, a.Message)
			default:
				t.Errorf("%s: %s %s", c.name, a.Kind, a.Message)
			}
		}
		slices.Sort(guards)
		if got := strings.Join(guards, " "); got != c.guards {
			t.Errorf("%s: guards for %s, want %s", c.name, got, c.guards)
		}
		if want := map[bool]int{false: 3, true: 2}[c.smart]; len(blocking) != want {
			t.Errorf("%s: %q", c.name, blocking)
		}
		if got := strings.Join(parts, "\n"); got != "SqlSpatialIndex [dbo].[Docs].[SP_g] is dropped, which only the target has." {
			t.Errorf("%s: parts %s", c.name, got)
		}
		if got := strings.Contains(statementsOf(p), "UPDATE [dbo].[Trust] SET [c] = 0 WHERE [c] IS NULL; ALTER TABLE [dbo].[Trust] ALTER COLUMN [c] int NOT NULL;"); got != c.smart {
			t.Errorf("%s: fills %v\n%s", c.name, got, statementsOf(p))
		}
	}
}
