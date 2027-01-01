package ddl

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/model"
)

// The server creates a module that searches an index only when that is there, which comes
// after the rows, and the file does not tell. What reads such a module comes after it. Without dependencies the
// names in the texts do.
func TestFullTextOrder(t *testing.T) {
	for _, blind := range []bool{false, true} {
		m := corpusModel(t, "17/fulltext")
		if blind {
			dropDependencies(m.Elements)
		}
		all, err := New(m, model.Platform{Major: 17}).CreateAll(m.Elements)
		if err != nil {
			t.Fatal(err)
		}
		at := func(prefix string) int {
			t.Helper()
			i := slices.IndexFunc(all, func(s Statement) bool { return strings.HasPrefix(s.SQL, prefix) })
			if i < 0 {
				t.Fatalf("no %s", prefix)
			}
			return i
		}
		plain, titles := at("CREATE FULLTEXT INDEX ON [dbo].[Plain]"), at("CREATE FULLTEXT INDEX ON [dbo].[Titles]")
		for _, x := range [][2]int{{at("CREATE FULLTEXT STOPLIST [sl]"), plain}, {plain, at("CREATE VIEW dbo.AView")}, {titles, at("CREATE FUNCTION dbo.AFunction")},
			{plain, at("CREATE PROCEDURE dbo.AProcedure")}, {at("CREATE VIEW dbo.AView"), at("CREATE PROCEDURE dbo.ZReads")}} {
			if x[0] > x[1] {
				t.Errorf("blind %v: %s comes after %s", blind, all[x[0]].SQL, all[x[1]].SQL)
			}
		}
		if !all[plain].AfterRows {
			t.Error("the index is made before the rows")
		}
	}
}

func TestFullTextIndex(t *testing.T) {
	m := corpusModel(t, "17/fulltext")
	index := func(table string) *model.Element {
		for _, e := range m.Elements {
			if e.Type == "SqlFullTextIndex" && e.Name == table {
				return e
			}
		}
		t.Fatalf("no index on %s", table)
		return nil
	}
	create := func(table string, target model.Platform) string {
		t.Helper()
		out, err := New(m, target).Create(index(table))
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(text(out), "after: ", "")
	}
	for table, want := range map[string]string{
		"[dbo].[Doc]": "CREATE FULLTEXT INDEX ON [dbo].[Doc] ([title] LANGUAGE 1033, [body] TYPE COLUMN [ext] LANGUAGE 0) KEY INDEX [PK_Doc] ON ([ftc], FILEGROUP [PRIMARY]) WITH (CHANGE_TRACKING = MANUAL, STOPLIST = [sl]);",
		// Extract leaves out PRIMARY, and the server would take the filegroup of the table.
		"[dbo].[Elsewhere]": "CREATE FULLTEXT INDEX ON [dbo].[Elsewhere] ([t] LANGUAGE 1033) KEY INDEX [PK_Elsewhere] ON ([ftc], FILEGROUP [PRIMARY]);",
		"[dbo].[Untracked]": "CREATE FULLTEXT INDEX ON [dbo].[Untracked] ([t] LANGUAGE 1033, [x] LANGUAGE 1033) KEY INDEX [ux] ON ([keeper], FILEGROUP [fg]) WITH (CHANGE_TRACKING = OFF, STOPLIST = OFF);",
	} {
		if got := create(table, model.Platform{}); !strings.HasSuffix(got, want) {
			t.Errorf("got %s\nwant %s", got, want)
		}
	}
	if got := create("[dbo].[Disabled]", model.Platform{}); !strings.Contains(got, "ALTER FULLTEXT INDEX ON [dbo].[Disabled] DISABLE;") {
		t.Errorf("%s", got)
	}
	m.CustomData = []model.CustomData{{}} // a project
	if got := create("[dbo].[Elsewhere]", model.Platform{}); strings.Contains(got, "FILEGROUP") {
		t.Errorf("of a project: %s", got)
	}
	e := index("[dbo].[Doc]")
	for name, change := range map[string]func(){
		"tracking 9": func() { e.Property("ChangeTrackingOption").Value = "9" },
		"no stoplist": func() {
			e.Relationships = slices.DeleteFunc(e.Relationships, func(r model.Relationship) bool { return r.Name == "StopList" })
		},
		"a key that is not": func() { e.Relationship("KeyName")[0].Reference.Name = "[dbo].[PK_Gone]" },
	} {
		change()
		if out, err := New(m, model.Platform{}).Create(e); err == nil {
			t.Errorf("%s: %s", name, text(out))
		}
	}
}

// What searches an index that is refused is refused with it.
func TestFullTextRefused(t *testing.T) {
	m := corpusModel(t, "17/fulltext")
	bad := map[*model.Element]error{}
	for _, e := range m.Elements {
		if e.Type == "SqlFullTextIndex" {
			bad[e] = ErrUnsupported
		}
	}
	g := New(m, model.Platform{Major: 17})
	kept, refused := g.Supported(m.Elements, bad)
	var names []string
	for _, r := range refused {
		if r.Element.Type != "SqlFullTextIndex" {
			names = append(names, r.Element.Name)
		}
	}
	slices.Sort(names)
	if want := []string{"[dbo].[AFunction]", "[dbo].[AProcedure]", "[dbo].[AView]"}; !slices.Equal(names, want) {
		t.Errorf("%s, want %s", names, want)
	}
	if _, err := g.CreateAll(kept); err != nil {
		t.Error(err)
	}
	m = corpusModel(t, "17/search")
	for _, e := range m.Elements {
		if _, err := New(m, model.Platform{Azure: true}).Create(e); errors.Is(err, ErrUnsupported) != (e.Type == "SqlSearchPropertyList" || e.Type == "SqlSearchProperty" || e.Type == "SqlFullTextIndex") {
			t.Errorf("%s in Azure: %v", label(e), err)
		}
	}
}
