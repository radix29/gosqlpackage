package dac

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosmo"
	"github.com/radix29/gosmo/gosmotest"

	"github.com/radix29/gosqlpackage/dac/model"
)

func allTables(t *testing.T, m *model.Model) []*model.Element {
	t.Helper()
	tables, err := chosenTables(m, nil)
	if err != nil {
		t.Fatal(err)
	}
	return tables
}

// What is taken and refused is as Microsoft's tool was seen to do.
func TestParseTableName(t *testing.T) {
	for s, want := range map[string]string{
		"dbo.P": "[dbo].[P]", "[dbo].P": "[dbo].[P]", " dbo.P ": "[dbo].[P]", "[a.b].[c d]": "[a.b].[c d]", "[dbo].[x]]y]": "[dbo].[x]]y]",
		"P": "", "a.b.c d": "", "dbo.x]y": "", "d.dbo.P": "", "dbo.P,s.C": "", "": "", ".P": "", "dbo.": "",
	} {
		n, err := ParseTableName(s)
		if (err != nil) != (want == "") || err == nil && n.String() != want {
			t.Errorf("%q: %s, %v", s, n, err)
		}
	}
}

func TestChosenTables(t *testing.T) {
	m := &model.Model{Elements: []*model.Element{{Type: "SqlTable", Name: "[dbo].[a]"}, {Type: "SqlTable", Name: "[dbo].[b]"}, {Type: "SqlView", Name: "[dbo].[v]"}}}
	names := func(names ...TableName) string {
		tables, err := chosenTables(m, names)
		if err != nil {
			if !errors.Is(err, gosmo.ErrNotFound) {
				t.Error(err)
			}
			return "none"
		}
		var out []string
		for _, e := range tables {
			out = append(out, e.Name)
		}
		return strings.Join(out, " ")
	}
	for _, sensitive := range []bool{false, true} {
		m.CaseSensitive = sensitive
		folded := "[dbo].[b]"
		if sensitive {
			folded = "none"
		}
		for _, x := range []struct{ got, want string }{
			{names(), "[dbo].[a] [dbo].[b]"}, {names(TableName{"dbo", "b"}, TableName{"dbo", "b"}), "[dbo].[b]"}, {names(TableName{"DBO", "B"}), folded},
			{names(TableName{"dbo", "a"}, TableName{"dbo", "v"}), "none"},
		} {
			if x.got != x.want {
				t.Errorf("case-sensitive %t: %s, want %s", sensitive, x.got, x.want)
			}
		}
	}
}

func TestCutKeys(t *testing.T) {
	key := func(name, from, on string) *model.Element {
		return &model.Element{Type: "SqlForeignKeyConstraint", Name: name, Relationships: []model.Relationship{
			{Name: "DefiningTable", Entries: []model.Entry{to(from)}}, {Name: "ForeignTable", Entries: []model.Entry{to(on)}}}}
	}
	parent, child := &model.Element{Type: "SqlTable", Name: "[p]"}, &model.Element{Type: "SqlTable", Name: "[c]"}
	m := &model.Model{Elements: []*model.Element{parent, child, key("[fk]", "[c]", "[p]"), key("[self]", "[p]", "[p]")}}
	for _, x := range []struct {
		tables   []*model.Element
		inDacpac bool
		want     int
	}{
		{[]*model.Element{parent}, false, 0}, {[]*model.Element{child}, false, 1}, {[]*model.Element{parent, child}, false, 0},
		{[]*model.Element{parent}, true, 1}, {[]*model.Element{child}, true, 1}, {[]*model.Element{parent, child}, true, 0}, {nil, true, 0},
	} {
		if got := cutKeys(m, x.tables, x.inDacpac); len(got) != x.want || len(got) > 0 && got[0].Element.Name != "[fk]" {
			t.Errorf("%d tables, DACPAC %t: %q", len(x.tables), x.inDacpac, texts(got))
		}
	}
}

// The server gives other rows than there are, without an error.
func TestHiddenRows(t *testing.T) {
	_, m := openPackage(t, "testdata/packages/17/schema.dacpac") // it has masked columns, and a policy that is off
	other, err := chosenTables(m, []TableName{{"dbo", "CycleA"}})
	if err != nil {
		t.Fatal(err)
	}
	masked := func(tables []*model.Element) []string {
		t.Helper()
		f := gosmotest.New(t).On("sys.masked_columns", gosmotest.Rows([]any{"sales", "Customer"}))
		got, err := maskedFor(t.Context(), f.Server().DatabaseRef("d"), tables, 0)
		if err != nil {
			t.Fatal(err)
		}
		return texts(got)
	}
	if got := masked(allTables(t, m)); len(got) != 1 || !strings.HasPrefix(got[0], "[sales].[Customer] ") || !strings.Contains(got[0], "UNMASK") {
		t.Errorf("masked: %q", got)
	}
	if got := masked(other); len(got) > 0 {
		t.Errorf("another table: %q", got)
	}

	policy := m.Elements[slices.IndexFunc(m.Elements, func(e *model.Element) bool { return e.Type == "SqlSecurityPolicy" })]
	if got, err := filteredRows(m, allTables(t, m)); len(got) > 0 || err != nil {
		t.Errorf("a policy that is off: %q, %v", got, err)
	}
	policy.Properties = slices.DeleteFunc(policy.Properties, func(p model.Property) bool { return p.Name == "Enabled" })
	if got, err := filteredRows(m, allTables(t, m)); err != nil || len(got) != 1 || !strings.Contains(got[0], "[dbo].[OrderPolicy] filters the rows of [dbo].[Trust]") {
		t.Errorf("filtered: %q, %v", got, err)
	}
	if got, err := filteredRows(m, other); len(got) > 0 || err != nil {
		t.Errorf("another table filtered: %q, %v", got, err)
	}
}

func TestExportNeedsSnapshot(t *testing.T) {
	f := gosmotest.New(t).On("snapshot_isolation_state", gosmotest.Rows([]any{false}))
	var b bytes.Buffer
	if got, err := Export(t.Context(), f.Server().DatabaseRef("d"), &b, ExportOptions{SnapshotIsolation: true}); got != nil || !errors.Is(err, ErrNoSnapshot) || b.Len() > 0 {
		t.Errorf("%v, %v, %d bytes", got, err, b.Len())
	}
}
