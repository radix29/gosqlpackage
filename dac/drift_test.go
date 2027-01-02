package dac

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

func refs(name string, to ...string) model.Relationship {
	r := model.Relationship{Name: name}
	for _, n := range to {
		r.Entries = append(r.Entries, model.Entry{Reference: &model.Reference{Name: n}})
	}
	return r
}

func driftModel(elements ...*model.Element) *model.Model {
	return &model.Model{Provider: "Microsoft.Data.Tools.Schema.Sql.Sql170DatabaseSchemaProvider", Elements: elements}
}

func property(name, value string) []model.Property {
	return []model.Property{{Name: name, Value: value}}
}

func driftTable(name string, columns ...string) *model.Element {
	r := model.Relationship{Name: "Columns"}
	for _, c := range columns {
		c, nullable, _ := strings.Cut(c, " ")
		typ := "SqlSimpleColumn"
		if nullable == "computed" {
			typ, nullable = "SqlComputedColumn", ""
		}
		e := &model.Element{Type: typ, Name: name + ".[" + c + "]"}
		if nullable != "" {
			e.Properties = property("IsNullable", nullable)
		}
		r.Entries = append(r.Entries, model.Entry{Element: e})
	}
	return &model.Element{Type: "SqlTable", Name: name, Relationships: []model.Relationship{r}}
}

func on(typ, name, relationship, host string) *model.Element {
	return &model.Element{Type: typ, Name: name, Relationships: []model.Relationship{refs(relationship, host)}}
}

func TestFindDrift(t *testing.T) {
	permission := func(name, on string) *model.Element {
		e := &model.Element{Type: "SqlPermissionStatement", Name: name, Relationships: []model.Relationship{refs("SecuredObject", on)}}
		if on == "" {
			e.Relationships = nil
		}
		return e
	}
	with := func(e *model.Element, p []model.Property) *model.Element { e.Properties = p; return e }
	member := &model.Element{Type: "SqlRoleMembership", Relationships: []model.Relationship{refs("Member", "[u]"), refs("Role", "[r]")}}
	registered := driftModel(
		driftTable("[dbo].[T]", "a", "ab False", "gone", "turns"),
		driftTable("[dbo].[Old]", "a"), on("SqlIndex", "[dbo].[Old].[I]", "IndexedObject", "[dbo].[Old]"),
		driftTable("[dbo].[Same]", "a"),
		on("SqlDmlTrigger", "[dbo].[Moves]", "Parent", "[dbo].[T]"),
		with(on("SqlDmlTrigger", "[dbo].[After]", "Parent", "[dbo].[T]"), property("SqlTriggerType", "2")),
		&model.Element{Type: "SqlUser", Name: "[u]", Relationships: []model.Relationship{{Name: "Login", Entries: []model.Entry{{}}}}},
		&model.Element{Type: "SqlQueue", Name: "[dbo].[Q]"},
		&model.Element{Type: "SqlFile", Name: "[f]"},
		&model.Element{Type: "SqlDatabaseDdlTrigger", Name: "[TD]"},
	)
	now := driftModel(
		driftTable("[dbo].[T]", "a", "ab True", "turns computed", "new"),
		driftTable("[dbo].[New]", "a"), on("SqlIndex", "[dbo].[New].[I]", "IndexedObject", "[dbo].[New]"),
		driftTable("[dbo].[Same]", "a"),
		on("SqlIndex", "[dbo].[Same].[I]", "IndexedObject", "[dbo].[Same]"),
		on("SqlDmlTrigger", "[dbo].[Moves]", "Parent", "[dbo].[Same]"),
		on("SqlDmlTrigger", "[dbo].[After]", "Parent", "[dbo].[T]"),
		&model.Element{Type: "SqlUser", Name: "[u]", Relationships: []model.Relationship{refs("Login", "[l]")}},
		&model.Element{Type: "SqlQueue", Name: "[dbo].[Q]", Properties: property("IsStatusOn", "False")},
		member,
		permission("[1]", "[dbo].[T]"), permission("[2]", "[dbo].[T]"), permission("[3]", "[dbo].[Q]"), permission("[4]", ""),
		on("SqlExtendedProperty", "[SqlColumn].[dbo].[T].[a].[p]", "Host", "[dbo].[T].[a]"),
	)
	d, err := FindDrift(t.Context(), registered, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := d.Report(&b); err != nil {
		t.Fatal(err)
	}
	got, err := oracle.DriftItems(b.Bytes())
	if err != nil {
		t.Fatalf("%v\n%s", err, b.Bytes())
	}
	want := []string{
		"Additions ExtendedProperty HostName=[a] HostParent=[dbo].[T] HostType=SqlSimpleColumn Count=1",
		"Additions Object Name= Parent=[r] Type=SqlRoleMembership",
		"Additions Object Name=[I] Parent=[dbo].[Same] Type=SqlIndex",
		"Additions Object Name=[Moves] Parent=[dbo].[Same] Type=SqlDmlTrigger",
		"Additions Object Name=[New] Parent=[dbo] Type=SqlTable",
		"Additions Object Name=[new] Parent=[dbo].[T] Type=SqlSimpleColumn",
		"Additions Object Name=[turns] Parent=[dbo].[T] Type=SqlComputedColumn",
		"Additions Permission SecurableName=[T] SecurableParent=[dbo] SecurableType=SqlTable Count=2",
		"Modifications Object Name=[T] Parent=[dbo] Type=SqlTable",
		"Modifications Object Name=[ab] Parent=[dbo].[T] Type=SqlSimpleColumn",
		"Removals Object Name=[Moves] Parent=[dbo].[T] Type=SqlDmlTrigger",
		"Removals Object Name=[Old] Parent=[dbo] Type=SqlTable",
		"Removals Object Name=[gone] Parent=[dbo].[T] Type=SqlSimpleColumn",
		"Removals Object Name=[turns] Parent=[dbo].[T] Type=SqlSimpleColumn",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	var others []string
	for _, c := range d.Others {
		others = append(others, fmt.Sprint(c.Kind, " ", cmpElement(c).Name))
	}
	slices.Sort(others)
	if want := []string{"Alter [dbo].[Q]", "Create [TD]", "Drop [3]", "Drop [4]"}; !slices.Equal(others, want) {
		t.Errorf("others: %q, want %q", others, want)
	}
	if d, err = FindDrift(t.Context(), now, now, nil); err != nil || d.IsDrifted() || len(d.Others) > 0 {
		t.Errorf("from itself: %+v, %v", d, err)
	}
}

// What is registered has to be equal to the database that it is of, and leave the model of it alone.
func TestAsRegistered(t *testing.T) {
	_, m := openPackage(t, "testdata/packages/17/options.dacpac")
	before := len(m.Elements)
	r := asRegistered(m)
	d, err := FindDrift(t.Context(), r, m, nil)
	if err != nil || d.IsDrifted() {
		t.Errorf("%+v, %v", d, err)
	}
	same := true
	for i, e := range r.Elements {
		same = same && len(e.Properties) == len(m.Elements[i].Properties)
		if e.Type == "SqlUser" && hasName(e, "Login") {
			t.Errorf("%s still has its login", e.Name)
		}
	}
	if same || before != len(m.Elements) || !slices.ContainsFunc(m.Elements, func(e *model.Element) bool { return e.Type == "SqlUser" && hasName(e, "Login") }) {
		t.Error("the model was changed, or nothing was")
	}
}
