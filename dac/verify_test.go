package dac

import (
	"errors"
	"slices"
	"testing"

	"github.com/radix29/gosmo/gosmotest"

	"github.com/radix29/gosqlpackage/dac/model"
)

func texts(problems []model.Problem) []string {
	var out []string
	for _, x := range problems {
		out = append(out, x.Element.Name+" "+x.Text)
	}
	return out
}

func to(name string) model.Entry { return model.Entry{Reference: &model.Reference{Name: name}} }

func element(typ, name, relationship string, entries ...model.Entry) *model.Element {
	return &model.Element{Type: typ, Name: name, Relationships: []model.Relationship{{Name: relationship, Entries: entries}}}
}

func TestUnresolved(t *testing.T) {
	gone := func(name string) model.Entry { return model.Entry{Unresolved: []*model.Annotation{{Name: name}}} }
	far, temp, missing := gone("[msdb]|[dbo].[x]"), gone("[TEMPDB]|[sys].[x]"), gone("[dbo].[x]")
	orphan := element("SqlUser", "[orphan]", "DefaultSchema", to("[dbo]"))
	orphan.Annotations = []*model.Annotation{{Type: "UndeployableElementAnnotation"}}
	m := &model.Model{Elements: []*model.Element{
		element("SqlSynonym", "[dbo].[far]", "ForObject", far),
		element("SqlSynonym", "[dbo].[temp]", "ForObject", temp),
		element("SqlSynonym", "[dbo].[none]", "ForObject", missing),
		element("SqlSynonym", "[dbo].[near]", "ForObject", to("[dbo].[v]")),
		element("SqlView", "[dbo].[v]", "QueryDependencies", to("[dbo].[near]")),
		element("SqlView", "[dbo].[bad]", "QueryDependencies", to("[dbo].[v]"), missing),
		element("SqlView", "[dbo].[v_temp]", "QueryDependencies", temp),
		element("SqlView", "[dbo].[over_temp]", "QueryDependencies", to("[dbo].[temp]")),
		element("SqlInlineTableValuedFunction", "[dbo].[f]", "BodyDependencies", to("[dbo].[far]")),
		element("SqlProcedure", "[dbo].[p]", "BodyDependencies", missing, temp, gone("[srv].[tempdb]|[dbo].[x]")),
		element("SqlDatabaseDdlTrigger", "[t]", "BodyDependencies", far),
		orphan,
	}}
	columns := map[string][]string{"[dbo].[v]": {"No a."}, "[dbo].[p]": {"No b.", "No c."}, "[orphan]": {"another"}}
	got := texts(unresolved(m, columns))
	want := []string{
		"[dbo].[v] it names a column that is not there: No a.",
		"[dbo].[bad] it names [dbo].[x], which is not in the database",
		"[dbo].[v_temp] it names [TEMPDB].[sys].[x], which is not in the database",
		"[dbo].[over_temp] it names the synonym [dbo].[temp] of [TEMPDB].[sys].[x], which is not in the database",
		"[dbo].[f] it names the synonym [dbo].[far] of [msdb].[dbo].[x], which is not in the database",
		"[dbo].[p] it names a column that is not there: No b. No c.",
		"[orphan] its login is not there",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Extract:\n%q, want\n%q", got, want)
	}
	got = texts(unresolvedInBacpac(m, columns))
	want = []string{
		"[dbo].[far] it is for [msdb].[dbo].[x], which is not in the database",
		"[dbo].[v] it names a column that is not there: No a.",
		"[dbo].[bad] it names [dbo].[x], which is not in the database",
		"[dbo].[over_temp] it names the synonym [dbo].[temp] of [TEMPDB].[sys].[x], which is not in the database",
		"[dbo].[f] it names the synonym [dbo].[far] of [msdb].[dbo].[x], which is not in the database",
		"[dbo].[p] it names [srv].[tempdb].[dbo].[x], which is not in the database",
		"[t] it names [msdb].[dbo].[x], which is not in the database",
		"[orphan] its login is not there",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Export:\n%q, want\n%q", got, want)
	}
}

// What Microsoft's Export took has nothing in it that a BACPAC cannot hold.
func TestNotInBacpac(t *testing.T) {
	for _, name := range []string{"attributes", "empty", "fulltext", "memory", "names", "schema", "types", "unimportable"} {
		_, m := openPackage(t, "testdata/packages/17/"+name+".bacpac")
		if got := texts(notInBacpac(m)); len(got) > 0 {
			t.Errorf("%s: %q", name, got)
		}
	}
	_, m := openPackage(t, "testdata/packages/17/search.dacpac")
	if got, want := texts(notInBacpac(m)), []string{"[dbo].[Meaning] it has STATISTICAL_SEMANTICS", "[spl] Azure SQL Database has no search property lists", "[spl].[Author] Azure SQL Database has no search property lists",
		"[spl].[Title] Azure SQL Database has no search property lists", "[spl_owned] Azure SQL Database has no search property lists"}; !slices.Equal(slices.Sorted(slices.Values(got)), want) {
		t.Errorf("search: %q", got)
	}
	_, m = openPackage(t, "testdata/packages/17/options.dacpac")
	got := texts(notInBacpac(m))
	slices.Sort(got)
	want := []string{`[NT AUTHORITY\SYSTEM] it is a Windows login`, "[dbo].[Q] Azure SQL Database has no Service Broker", "[guests] it is a user of a Windows account", "[sys_acc] it is a user of a Windows account"}
	if !slices.Equal(got, want) {
		t.Errorf("options: %q", got)
	}
}

// Without verify the server is asked for tables that cannot be read only, and what the names stand for is no matter.
func TestCheckExport(t *testing.T) {
	windows := &model.Element{Type: "SqlLogin", Name: `[d\u]`, Properties: []model.Property{{Name: "IsMappedToWindowsLogin", Value: "True"}}}
	view := element("SqlView", "[dbo].[v]", "QueryDependencies", model.Entry{Unresolved: []*model.Annotation{{Name: "[dbo].[x]"}}})
	check := func(f *gosmotest.Fake, verify bool, all ...*model.Element) ([]string, error) {
		m := &model.Model{Elements: all}
		err := checkExport(t.Context(), f.Server().DatabaseRef("d"), m, allTables(t, m), verify, 0)
		if e, ok := errors.AsType[*NotExportableError](err); ok {
			return texts(e.Problems), nil
		}
		return nil, err
	}
	asked := func(disabled ...[]any) *gosmotest.Fake {
		return gosmotest.New(t).On("i.is_disabled = 1", gosmotest.Rows(disabled...))
	}
	bound := func(r gosmotest.Responder) *gosmotest.Fake { return asked().On("sys.dm_sql_referenced_entities", r) }
	none := gosmotest.Rows([]any{int64(0)})
	if got, err := check(asked(), false, windows, view); err != nil || !slices.Equal(got, []string{`[d\u] it is a Windows login`}) {
		t.Errorf("not verified: %q, %v", got, err)
	}
	table := &model.Element{Type: "SqlTable", Name: "[dbo].[t]"}
	if got, err := check(asked([]any{"dbo", "t", "PK"}), false, table); err != nil || !slices.Equal(got, []string{"[dbo].[t] its rows cannot be read, as its clustered index [PK] is disabled"}) {
		t.Errorf("a disabled index: %q, %v", got, err)
	}
	want := []string{`[d\u] it is a Windows login`, "[dbo].[v] it names [dbo].[x], which is not in the database"}
	if got, err := check(bound(none), true, windows, view); err != nil || !slices.Equal(got, want) {
		t.Errorf("verified: %q, %v", got, err)
	}
	if got, err := check(bound(none), true); got != nil || err != nil {
		t.Errorf("nothing wrong: %q, %v", got, err)
	}
	lost := errors.New("connection lost")
	if got, err := check(bound(gosmotest.Fail(lost)), true, windows); got != nil || !errors.Is(err, lost) {
		t.Errorf("no answer: %q, %v", got, err)
	}
}
