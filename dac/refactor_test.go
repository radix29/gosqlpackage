package dac

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

const (
	key1 = "11111111-1111-1111-1111-111111111111"
	key2 = "22222222-2222-2222-2222-222222222222"
)

func TestRefactorLog(t *testing.T) {
	p, _ := openPackage(t, "testdata/packages/projects/shop.dacpac")
	log, err := RefactorLog(p)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Refactoring{{Key: "5b7a3f0e-7f5d-4f57-8a11-6d1f0a2c9b01", ElementType: "SqlSimpleColumn", ElementName: "[stock].[Part].[amount]", NewName: "qty"}}; !slices.Equal(log, want) {
		t.Errorf("got %v", log)
	}
	// As Microsoft's writes it for a move, and a name that has a dot in it.
	const operation = `<Operations Version="1.0"><Operation Name="NAME" Key="KEY"><Property Name="ElementName" Value="[a].[b]"/><Property Name="ElementType" Value="SqlTable"/><Property Name="NEW" Value="VALUE"/></Operation></Operations>`
	with := func(name, key, what, value string) ([]Refactoring, error) {
		return readRefactorLog([]byte("\ufeff" + strings.NewReplacer("NAME", name, "KEY", key, "NEW", what, "VALUE", value).Replace(operation)))
	}
	if log, err = with("Move Schema", strings.ToUpper(key1), "NewSchema", "x"); err != nil || len(log) != 1 || log[0] != (Refactoring{Key: key1, ElementType: "SqlTable", ElementName: "[a].[b]", NewSchema: "x"}) {
		t.Errorf("%v, %v", log, err)
	}
	if log, err = with("Rename Refactor", key1, "NewName", "[x.y]"); err != nil || len(log) != 1 || log[0].NewName != "x.y" {
		t.Errorf("%v, %v", log, err)
	}
	for _, x := range [][4]string{{"Other", key1, "NewName", "x"}, {"Rename Refactor", "1'; DROP TABLE x; --", "NewName", "x"}, {"Rename Refactor", key1, "NewSchema", "x"}} {
		if _, err := with(x[0], x[1], x[2], x[3]); err == nil {
			t.Errorf("%v is taken", x)
		}
	}
	if _, err := readRefactorLog([]byte("<x/>")); err == nil || errors.Is(err, dacpac.ErrFormat) {
		t.Errorf("another document: %v", err)
	}
}

const (
	placed = "[sales].[Order].[placed]"
	was    = "[sales].[Order].[given]"
)

// before is the model of a database with a column under a former name, after which the log of TestPlanRenames is.
func before(t *testing.T, more ...[2]string) *model.Model {
	t.Helper()
	m := modelOf(t, "17/schema").Clone()
	for _, r := range append([][2]string{{placed, was}}, more...) {
		if err := m.Rename(elementOf(t, m, r[0]), r[1]); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func elementOf(t *testing.T, m *model.Model, name string) *model.Element {
	t.Helper()
	for _, e := range m.Elements {
		if e.Name == name {
			return e
		}
		for _, n := range e.Relationship("Columns") {
			if n.Element != nil && n.Element.Name == name {
				return n.Element
			}
		}
	}
	t.Fatalf("no %s", name)
	return nil
}

func TestPlanRenames(t *testing.T) {
	column := Refactoring{Key: key1, ElementType: "SqlSimpleColumn", ElementName: "[sales].[order].[GIVEN]", NewName: "placed"}
	table := Refactoring{Key: key2, ElementType: "SqlTable", ElementName: "[sales].[Item]", NewName: "Order"}
	source := modelOf(t, "17/schema")
	plan := func(t *testing.T, target *model.Model, edit func(*PublishOptions)) *Plan {
		t.Helper()
		o := DefaultPublishOptions()
		o.Refactorings = []Refactoring{column}
		edit(&o)
		p, err := NewPlan(t.Context(), source, target, o)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	rename := func(p *Plan) (out []string) {
		for _, s := range p.Statements {
			if s.Rename {
				out = append(out, s.SQL)
			}
		}
		return out
	}

	p := plan(t, before(t), func(*PublishOptions) {})
	if got := rename(p); !slices.Equal(got, []string{"EXEC sys.sp_rename @objname = N'[sales].[Order].[given]', @newname = N'placed', @objtype = N'COLUMN';"}) {
		t.Errorf("%q", got)
	}
	// The only differences are of modules, whose text is the developer's: none is one of a table.
	for _, c := range p.Changes {
		if e := c.Source; e == nil || e.Type == "SqlTable" {
			t.Errorf("%s %v", c.Kind, c)
		}
	}
	if !slices.Equal(p.RefactorKeys(), []string{key1}) {
		t.Errorf("keys %v", p.RefactorKeys())
	}

	p = plan(t, before(t), func(o *PublishOptions) { o.Deployed = []string{strings.ToUpper(key1)} })
	if got := rename(p); got != nil || len(p.RefactorKeys()) > 0 {
		t.Errorf("done twice: %q, %v", got, p.RefactorKeys())
	}
	if p = plan(t, modelOf(t, "17/schema"), func(*PublishOptions) {}); len(p.Statements) > 0 || len(p.Skipped) != 1 {
		t.Errorf("one that is not needed: %q, %v", statementsOf(p), p.Skipped)
	}
	p = plan(t, before(t), func(o *PublishOptions) { o.ExcludeObjectTypes = []string{"Tables"} })
	if got := rename(p); got != nil || len(p.Skipped) != 1 {
		t.Errorf("excluded: %q, %v", got, p.Skipped)
	}
	lost := column
	lost.NewName = "nobody"
	if p = plan(t, before(t), func(o *PublishOptions) { o.Refactorings = []Refactoring{lost} }); rename(p) != nil || !strings.Contains(p.Skipped[0].Why, "source") {
		t.Errorf("one that the source does not have: %q, %v", rename(p), p.Skipped)
	}

	// A table and then its column: the guards come first, and have the name that the table has then.
	target := before(t, [2]string{"[sales].[Order]", "[sales].[Item]"})
	p = plan(t, target, func(o *PublishOptions) { o.Refactorings = []Refactoring{table, column} })
	if got := rename(p); len(got) != 2 || !strings.Contains(got[1], was) {
		t.Errorf("%q", got)
	}
	if target.Elements[0] == nil || elementOf(t, target, "[sales].[Item]") == nil {
		t.Error("the target is another now")
	}
}

// What only the target has, and has the old name in its text, cannot be put back.
func TestPlanRenameInTheWay(t *testing.T) {
	source, target := modelOf(t, "17/schema"), before(t)
	elementOf(t, target, "[sales].[CK_Order_placed]").Name = "[sales].[CK_own]"
	o := DefaultPublishOptions()
	o.Refactorings = []Refactoring{{Key: key1, ElementType: "SqlSimpleColumn", ElementName: was, NewName: "placed"}}
	o.DropConstraintsNotInSource = false
	if _, err := NewPlan(t.Context(), source, target, o); !errors.Is(err, ddl.ErrUnsupported) || !strings.Contains(err.Error(), "CK_own") {
		t.Errorf("got %v", err)
	}
	o.DropConstraintsNotInSource = true
	p, err := NewPlan(t.Context(), source, target, o)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(p.Changes, func(c compare.Change) bool { return c.Target != nil && c.Target.Name == "[sales].[CK_own]" }) {
		t.Error("the check that is dropped is not among the changes")
	}
}
