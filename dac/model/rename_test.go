package model

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"testing"
)

const schemaPackage = "../testdata/packages/17/schema.dacpac"

func named(t *testing.T, m *Model, typ, name string) *Element {
	t.Helper()
	for _, e := range m.Elements {
		if e.Type == typ && e.Name == name {
			return e
		}
		for _, n := range e.Relationship("Columns") {
			if n.Element != nil && n.Element.Type == typ && n.Element.Name == name {
				return n.Element
			}
		}
	}
	t.Fatalf("no %s %s", typ, name)
	return nil
}

// Each rename leaves a file without a reference to nothing, and its way back gives the one that it came from.
func TestRename(t *testing.T) {
	testRename(t, schemaPackage, []renameCase{
		{"SqlTable", "[sales].[Order]", "[sales].[Orders]", []string{`"[sales].[Orders].[state]"`, `"[sales].[Orders].[CX_Order]"`}, []string{`"[sales].[Order]"`, `"[sales].[Order].[`}},
		{"SqlTable", "[sales].[Order]", "[hist].[Order]", []string{`"[hist].[Order].[CX_Order]"`, `"[hist].[CK_Order_state]"`, `"[hist].[TR_Order1]"`}, []string{`"[sales].[Order]`, `"[sales].[CK_Order`, `"[sales].[TR_Order`}},
		{"SqlSimpleColumn", "[sales].[Order].[state]", "[sales].[Order].[s]", []string{`"[sales].[Order].[s]"`}, []string{`"[sales].[Order].[state]"`}},
		{"SqlIndex", "[sales].[Order].[CX_Order]", "[sales].[Order].[state]", []string{`"[sales].[Order].[state]"`}, []string{`"[sales].[Order].[CX_Order]"`}},
		{"SqlUserDefinedDataType", "[dbo].[Code]", "[dbo].[Kode]", []string{`"[dbo].[Kode]"`}, []string{`"[dbo].[Code]"`}},
		{"SqlCheckConstraint", "[sales].[CK_Order_state]", "[sales].[c]", []string{`"[sales].[c]"`}, []string{`"[sales].[CK_Order_state]"`}},
	})
	// The paths of a selective XML index have its name in theirs, and its secondary ones refer to both.
	testRename(t, "../testdata/packages/17/broker.dacpac", []renameCase{
		{"SqlSelectiveXmlIndex", "[dbo].[Sxi].[sxi]", "[dbo].[Sxi].[z]", []string{`"[dbo].[Sxi].[z]"`, `"[dbo].[Sxi].[z].[ab]"`}, []string{`"[dbo].[Sxi].[sxi]`}},
		{"SqlTable", "[dbo].[Sxi]", "[dbo].[T]", []string{`"[dbo].[T].[sxi].[ab]"`}, []string{`"[dbo].[Sxi]`}},
	})
}

type renameCase struct {
	typ, from, to string
	names, still  []string // what is in the file then, and what is no longer
}

func testRename(t *testing.T, file string, cases []renameCase) {
	t.Helper()
	before := mustRead(t, corpusModel(t, file))
	was := written(t, before)
	clean := len(before.Check())
	for _, c := range cases {
		m := before.Clone()
		if err := m.Rename(named(t, m, c.typ, c.from), c.to); err != nil {
			t.Fatal(err)
		}
		got := string(written(t, m))
		for _, x := range c.names {
			if !strings.Contains(got, x) {
				t.Errorf("%s to %s: no %s", c.from, c.to, x)
			}
		}
		for _, x := range c.still {
			if i := strings.Index(got, x); i >= 0 {
				t.Errorf("%s to %s: still %.200s", c.from, c.to, got[max(0, i-100):])
			}
		}
		if p := m.Check(); len(p) > clean {
			t.Errorf("%s to %s: %v", c.from, c.to, p[:min(3, len(p))])
		}
		if c.to == "[sales].[Order].[state]" {
			continue // an index and a column of one name
		}
		if err := m.Rename(named(t, m, c.typ, c.to), c.from); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(written(t, m), was) {
			t.Errorf("%s to %s and back is another", c.from, c.to)
		}
	}
	if !bytes.Equal(written(t, before), was) {
		t.Error("the first was changed through its clone")
	}
}

func TestRenameRefuses(t *testing.T) {
	m := mustRead(t, corpusModel(t, schemaPackage))
	if err := m.Rename(named(t, m, "SqlTable", "[sales].[Order]"), "[x]"); err == nil {
		t.Error("a table without a schema")
	}
}

func TestSubstitute(t *testing.T) {
	m := mustRead(t, corpusModel(t, "../testdata/packages/projects/shop.dacpac"))
	if got := m.Variables(); !slices.Equal(got, []string{"Region"}) {
		t.Errorf("variables %q", got)
	}
	was := written(t, m)
	_, changed := m.Substitute(map[string]string{"REGION": "nörth"})
	p := slices.Collect(maps.Keys(changed))
	if len(p) != 1 || p[0].Name != "[stock].[AddPart]" {
		t.Fatalf("changed %v", p)
	}
	if text, whole := p[0].ModuleText(); !whole || !strings.Contains(text, "N'nörth'") || strings.Contains(text, "$(") {
		t.Errorf("whole %v: %s", whole, text)
	}
	if !bytes.Equal(written(t, m), was) {
		t.Error("the model itself was changed")
	}
	if out, changed := m.Substitute(map[string]string{"Other": "x"}); len(changed) > 0 || !bytes.Equal(written(t, out), was) {
		t.Errorf("another variable changes %d", len(changed))
	}

	// In a name, a value is no more than a part of it.
	m = m.Clone()
	named(t, m, "SqlRole", "[clerk]").Name = "[clerk $(Region)]"
	out, changed := m.Substitute(map[string]string{"Region": "a].[b"})
	r := named(t, out, "SqlRole", "[clerk a]].[b]")
	if want := [][2]string{{"[clerk a]].[b]", "[clerk $(Region)]"}}; !slices.Equal(changed[r], want) {
		t.Errorf("got %q", changed[r])
	}
}
