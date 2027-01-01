package ddl

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/model"
)

// altered is the batches that alter one element, and whether it is dropped and created again instead.
func altered(t *testing.T, source, target *model.Element, major int, differs ...string) (string, bool, error) {
	t.Helper()
	w := pairOf(&model.Model{Elements: []*model.Element{source}}, &model.Model{Elements: []*model.Element{target}}, major)
	c := w.Alteration(source, target, differs)
	all, err := Migrate(w.Source, w.Target, []Change{c})
	return text(all), c.Replace, err
}

func withProperties(typ, name string, p ...string) *model.Element {
	e := &model.Element{Type: typ, Name: name}
	for i := 0; i < len(p); i += 2 {
		e.Properties = append(e.Properties, model.Property{Name: p[i], Value: p[i+1]})
	}
	return e
}

func sequence(typ, current string, p ...string) *model.Element {
	e := withProperties("SqlSequence", "[dbo].[s]", p...)
	e.Relationships = []model.Relationship{to("Schema", "[dbo]"), {Name: "TypeSpecifier", Entries: []model.Entry{{Element: &model.Element{Type: "SqlTypeSpecifier",
		Relationships: []model.Relationship{{Name: "Type", Entries: []model.Entry{{Reference: &model.Reference{Name: "[" + typ + "]", External: "BuiltIns"}}}}}}}}}}
	if current != "" {
		e.Annotations = []*model.Annotation{{Type: "OnlinePropertyAnnotation", Name: "[CurrentValue]", Properties: []model.Property{{Name: "Value", Value: current}}}}
	}
	return e
}

func TestAlterSequence(t *testing.T) {
	for _, c := range []struct {
		name           string
		source, target *model.Element
		major          int
		differs        []string
		want           string // a part of it
		replace        bool
		refused        string
	}{
		{"what differs alone", sequence("int", "", "Increment", "5", "IsCached", "False"), sequence("int", "3"), 17, []string{"Increment", "IsCached"},
			"ALTER SEQUENCE [dbo].[s] INCREMENT BY 5 NO CACHE;", false, ""},
		{"limits that go", sequence("int", ""), sequence("int", "3", "HasNoMaxValue", "False", "MaxValue", "9"), 17, []string{"HasNoMaxValue", "MaxValue"}, "ALTER SEQUENCE [dbo].[s] NO MAXVALUE;", false, ""},
		{"its value above the new range", sequence("int", "", "HasNoMaxValue", "False", "MaxValue", "9"), sequence("int", "10"), 17, []string{"HasNoMaxValue", "MaxValue"}, "", false, "without its current value 10"},
		{"its value below the new range, and to come", sequence("int", "", "StartValue", "100", "HasNoMinValue", "False", "MinValue", "100"), sequence("int", "10", "StartValue", "1"), 17,
			[]string{"StartValue", "HasNoMinValue", "MinValue"}, "RESTART WITH 100 MINVALUE 100;", false, ""},
		{"its value below the new range, downwards", sequence("int", "", "Increment", "-1", "StartValue", "500", "HasNoMinValue", "False", "MinValue", "100"), sequence("int", "10", "Increment", "-1", "StartValue", "400"), 17,
			[]string{"StartValue", "HasNoMinValue", "MinValue"}, "", false, "without its current value 10"},
		{"an unused one", sequence("int", "", "StartValue", "5"), sequence("int", "1", "StartValue", "1"), 17, []string{"StartValue"}, "@used = IIF(last_used_value IS NULL, 0, 1)", false, ""},
		{"which 2016 does not tell", sequence("int", "", "StartValue", "5"), sequence("int", "1", "StartValue", "1"), 13, []string{"StartValue"}, "@used = 1", false, ""},
		{"a first value that is only written out", sequence("tinyint", "", "StartValue", "0"), sequence("tinyint", "3"), 17, []string{"StartValue"}, "", false, ""},
		{"the lowest value of the type", sequence("smallint", ""), sequence("smallint", "3", "StartValue", "1"), 17, []string{"StartValue"}, "RESTART WITH -32768;", false, ""},
		{"another type, from the value that it had", sequence("bigint", "", "StartValue", "1"), sequence("int", "7", "StartValue", "1"), 17, []string{"TypeSpecifier.Type"}, "DECLARE @value decimal(38, 0) = 7,", true, ""},
		{"something that is not known", sequence("int", ""), sequence("int", "3"), 17, []string{"IsNew"}, "", false, "another IsNew"},
	} {
		got, replace, err := altered(t, c.source, c.target, c.major, c.differs...)
		switch {
		case c.refused != "":
			if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), c.refused) {
				t.Errorf("%s: not refused: %v, %s", c.name, err, got)
			}
		case err != nil || replace != c.replace || !strings.Contains(got, c.want) || c.want == "" && got != "":
			t.Errorf("%s: %v, %v, %s", c.name, err, replace, got)
		}
	}
}

func TestAlterPrincipals(t *testing.T) {
	login := func(on string) model.Relationship { return to("Login", on) }
	user := func(p []string, r ...model.Relationship) *model.Element {
		e := withProperties("SqlUser", "[u]", p...)
		e.Relationships = r
		return e
	}
	for _, c := range []struct {
		name           string
		source, target *model.Element
		differs        []string
		want           string
		replace        bool
		refused        string
	}{
		{"its login and schema", user([]string{"AuthenticationType", "1"}, login("[b]")), user([]string{"AuthenticationType", "1"}, login("[a]"), to("DefaultSchema", "[s]")), []string{"Login", "DefaultSchema"},
			"ALTER USER [u] WITH LOGIN = [b], DEFAULT_SCHEMA = [dbo];", false, ""},
		{"no language any more", user([]string{"AuthenticationType", "1"}, login("[a]")), user([]string{"AuthenticationType", "1", "DefaultLanguage", "German"}, login("[a]")), []string{"DefaultLanguage"},
			"ALTER USER [u] WITH DEFAULT_LANGUAGE = NONE;", false, ""},
		{"a login that is not known", user([]string{"AuthenticationType", "1"}), user([]string{"AuthenticationType", "1"}, login("[a]")), []string{"Login"}, "", false, "whose login is not known"},
		{"without a login from now on", user([]string{"IsWithoutLogin", "True"}), user([]string{"AuthenticationType", "1"}, login("[a]")), []string{"IsWithoutLogin", "AuthenticationType", "Login"},
			"DROP USER [u];\nCREATE USER [u] WITHOUT LOGIN;\nREVOKE CONNECT FROM [u];", true, ""},
		{"a login that is off", withProperties("SqlLogin", "[l]", "IsDisabled", "True", "Password", "x"), withProperties("SqlLogin", "[l]"), []string{"IsDisabled"}, "ALTER LOGIN [l] DISABLE;", false, ""},
		{"a login with another SID", withProperties("SqlLogin", "[l]", "Sid", "0x01"), withProperties("SqlLogin", "[l]", "Sid", "0x02"), []string{"Sid"}, "", false, "another Sid"},
		{"an owner that is only written out", related("SqlSchema", "[s]", to("Authorizer", "[dbo]")), related("SqlSchema", "[s]"), []string{"Authorizer"}, "", false, ""},
	} {
		got, replace, err := altered(t, c.source, c.target, 17, c.differs...)
		switch {
		case c.refused != "":
			if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), c.refused) {
				t.Errorf("%s: not refused: %v, %s", c.name, err, got)
			}
		case err != nil || replace != c.replace || got != c.want:
			t.Errorf("%s: %v, %v, %s", c.name, err, replace, got)
		}
	}
}

// What would go without a word, and is not known here, keeps an alteration from being done.
func TestAlterationThatLoses(t *testing.T) {
	procedure := func(name, text string) *model.Element { return wrapped(name, text) }
	grant := related("SqlPermissionStatement", "[Grant.Select.Schema].[u].[dbo].[s]", to("SecuredObject", "[s]"), to("Grantee", "[u]"))
	schema := func(owner string) *model.Element { return related("SqlSchema", "[s]", to("Authorizer", owner)) }
	unknown := errors.New("a signature")
	for _, c := range []struct {
		name           string
		source, target *model.Element
		more           []*model.Element
		differs        string
		refused        *model.Element // nil for the target
		kept           bool
	}{
		{"the signature of a procedure", procedure("[dbo].[p]", "CREATE PROC dbo.p AS SELECT 1"), procedure("[dbo].[p]", "CREATE PROC dbo.p AS SELECT 2"), nil, "ModuleText", nil, true},
		{"a permission on a schema", schema("[a]"), schema("[b]"), []*model.Element{grant}, "Authorizer", grant, true},
		{"what was left out of a schema", schema("[a]"), schema("[b]"), nil, "Authorizer", nil, true},
		{"the same owner", schema("[a]"), schema("[a]"), nil, "Authorizer", nil, false},
	} {
		target := append([]*model.Element{c.target}, c.more...)
		w := pairOf(&model.Model{Elements: []*model.Element{c.source}}, &model.Model{Elements: target}, 17)
		at := c.refused
		if at == nil {
			at = c.target
		}
		w.Refused = map[*model.Element]error{at: unknown}
		w.Changes = []Change{w.Alteration(c.source, c.target, []string{c.differs})}
		a := w.Around()
		if kept := slices.ContainsFunc(a.Kept, func(r Refused) bool { return r.Element == c.target && errors.Is(r.Err, unknown) }); kept != c.kept {
			t.Errorf("%s: kept %v", c.name, a.Kept)
		}
	}
}

// A grant option that goes takes along what was granted by it, so that it stays if that does.
func TestGrantOptionInUse(t *testing.T) {
	option := func(with string) *model.Element {
		e := withProperties("SqlPermissionStatement", "[Grant.Select.Object].[u].[dbo].[dbo].[t]", "Permission", "2", "IsWithGrantOption", with)
		e.Relationships = []model.Relationship{to("SecuredObject", "[dbo].[t]"), to("Grantee", "[u]")}
		return e
	}
	by := withProperties("SqlPermissionStatement", "[Grant.Select.Object].[v].[u].[dbo].[t]", "Permission", "2")
	by.Relationships = []model.Relationship{to("SecuredObject", "[dbo].[t]"), to("Grantee", "[v]"), to("Grantor", "[u]")}
	others := []*model.Element{related("SqlTable", "[dbo].[t]"), related("SqlUser", "[u]"), related("SqlUser", "[v]")}
	source, target := option("False"), option("True")
	for _, wanted := range []bool{true, false} {
		w := pairOf(&model.Model{Elements: append(slices.Clone(others), source)}, &model.Model{Elements: append(slices.Clone(others), target, by)}, 17)
		w.Pairs = map[*model.Element]*model.Element{target: source}
		for _, e := range others {
			w.Pairs[e] = e
		}
		w.Gone, w.Wanted = []*model.Element{by}, func(*model.Element) bool { return wanted }
		w.Changes = []Change{w.Alteration(source, target, []string{"IsWithGrantOption"})}
		a := w.Around()
		if kept := len(a.Kept) == 1 && a.Kept[0].Element == target; kept == wanted {
			t.Errorf("wanted %v: %+v", wanted, a)
		}
	}
}

func TestRepartition(t *testing.T) {
	for _, c := range []struct {
		name         string
		r            repartition
		groups, want string
		after, next  string
	}{
		// The partition of a boundary is on its left for RANGE LEFT, and on its right for RANGE RIGHT.
		{"left: a boundary less", repartition{merges: []int{1}, from: []string{"1", "2", "3"}, to: []string{"1", "3"}}, "a b c d", "", "a c d", ""},
		{"right: a boundary less", repartition{isRight: true, merges: []int{1}, from: []string{"1", "2", "3"}, to: []string{"1", "3"}}, "a b c d", "", "a b d", ""},
		{"left: one more", repartition{splits: []int{1}, from: []string{"1", "3"}, to: []string{"1", "2", "3"}}, "a b c", "a x b c", "a x b c", "x"},
		{"right: one more", repartition{isRight: true, splits: []int{1}, from: []string{"1", "3"}, to: []string{"1", "2", "3"}}, "a b c", "a b x c", "a b x c", "x"},
		{"a scheme that only the target has", repartition{splits: []int{0, 2}, from: []string{"2"}, to: []string{"1", "2", "3"}}, "a b next", "", "a a b b", "a b"},
		{"too few", repartition{from: []string{"1"}, to: []string{"1"}}, "a", "", "", "none"},
	} {
		var want []string
		if c.want != "" {
			want = strings.Fields(c.want)
		}
		after, next, ok := c.r.filegroups(strings.Fields(c.groups), want)
		if ok != (c.next != "none") || ok && (strings.Join(after, " ") != c.after || strings.Join(next, " ") != c.next) {
			t.Errorf("%s: %v, %v, %v", c.name, after, next, ok)
		}
	}
}

func TestBoundaryKey(t *testing.T) {
	typ := func(name string) model.DataType {
		return model.DataType{Type: model.Reference{Name: "[" + name + "]", External: "BuiltIns"}}
	}
	for _, c := range []struct {
		typ, a, b string
		same      bool
	}{
		{"date", "'2023-01-31'", "'01/31/2023 00:00:00'", true},
		{"datetime2", "'20230131'", "N'2023-01-31T00:00:00'", true},
		{"datetime2", "'2023-01-31T00:00:00.5'", "'2023-01-31'", false},
		{"datetimeoffset", "'01/31/2023 02:00:00 +02:00'", "'2023-01-31 00:00:00 +00:00'", true},
		{"int", "(1)", "1", true},
		{"nvarchar", "N'a'", "'a'", true},
		{"nvarchar", "'2023-01-31'", "'20230131'", false},
	} {
		if same := boundaryKey(typ(c.typ), c.a) == boundaryKey(typ(c.typ), c.b); same != c.same {
			t.Errorf("%s: %s and %s are the same: %v", c.typ, c.a, c.b, same)
		}
	}
}

// A module is altered, unless something rests on it: then both are dropped and created again.
func TestAlterModule(t *testing.T) {
	view := func(text string) *model.Element {
		v := testModule("SqlView", "[dbo].[v]", "CREATE VIEW dbo.v WITH SCHEMABINDING AS SELECT "+text)
		v.Relationships = append(v.Relationships, to("Schema", "[dbo]"), model.Relationship{Name: "Columns", Entries: []model.Entry{{Element: &model.Element{Type: "SqlComputedColumn", Name: "[dbo].[v].[" + text + "]"}}}})
		return schemaBound(v)
	}
	property := related("SqlExtendedProperty", "[SqlColumn].[dbo].[v].[a].[p]", to("Host", "[dbo].[v].[a]"))
	index := withProperties("SqlIndex", "[dbo].[v].[cx]", "IsClustered", "True")
	index.Relationships = []model.Relationship{to("IndexedObject", "[dbo].[v]")}
	bound := schemaBound(testModule("SqlView", "[dbo].[w]", "CREATE VIEW dbo.w WITH SCHEMABINDING AS SELECT a FROM dbo.v", "[dbo].[v]"))
	for _, c := range []struct {
		name string
		more []*model.Element
		want bool
	}{{"nothing else", nil, false}, {"a property", []*model.Element{property}, false}, {"an index", []*model.Element{index}, true}, {"a view that is bound to it", []*model.Element{bound}, true}} {
		is, was := view("b"), view("a")
		w := pairOf(&model.Model{Elements: append([]*model.Element{is}, c.more...)}, &model.Model{Elements: append([]*model.Element{was}, c.more...)}, 17)
		if a := w.Alteration(is, was, []string{"ModuleText"}); a.Replace != c.want {
			t.Errorf("%s: replaced %v", c.name, a.Replace)
		}
	}

	// What only the target has on a column goes with that.
	is, was := view("b"), view("a")
	w := pairOf(&model.Model{Elements: []*model.Element{is}}, &model.Model{Elements: []*model.Element{was, property}}, 17)
	w.replace(was)
	if a := w.Around(); len(a.Kept) > 0 || slices.ContainsFunc(a.Replace, func(c Change) bool { return c.Target == property }) {
		t.Errorf("%+v", a)
	}

	// A function refers to its own parameters, which is no circle.
	f := wrapped("[dbo].[f]", "CREATE FUNCTION dbo.f (@a int) RETURNS TABLE AS RETURN SELECT @a AS a")
	f.Type = "SqlInlineTableValuedFunction"
	f.Relationships = append(f.Relationships, to("BodyDependencies", "[dbo].[f].[@a]"))
	if v := New(&model.Model{Elements: []*model.Element{f}}, model.Platform{}).circle(f); v != nil {
		t.Errorf("a circle with %s", v.Name)
	}
}

// Another owner takes the permissions away. Those that stay are given again, by the new owner where the old one did.
func TestPermissionsOfNewOwner(t *testing.T) {
	grant := func(grantee, grantor string) *model.Element {
		e := withProperties("SqlPermissionStatement", "[Grant.Select.Object].["+grantee+"].["+grantor+"].[s].[t]", "Permission", "2")
		e.Relationships = []model.Relationship{to("SecuredObject", "[s].[t]"), to("Grantee", "["+grantee+"]")}
		return e
	}
	schema := func(owner string) *model.Element { return related("SqlSchema", "[s]", to("Authorizer", owner)) }
	is, was := schema("[b]"), schema("[a]")
	table := related("SqlTable", "[s].[t]", to("Schema", "[s]"))
	w := pairOf(&model.Model{Elements: []*model.Element{is, table}}, &model.Model{Elements: []*model.Element{was, table, grant("u", "a"), grant("v", "x"), grant("w", "a")}}, 17)
	gone := w.Target.elements[4]
	all, err := Migrate(w.Source, w.Target, []Change{w.Alteration(is, was, []string{"Authorizer"}), {Target: gone}})
	const want = `REVOKE SELECT ON OBJECT::[s].[t] FROM [w] CASCADE AS [a];
ALTER AUTHORIZATION ON SCHEMA::[s] TO [b];
after rows: GRANT SELECT ON OBJECT::[s].[t] TO [u];
after rows: GRANT SELECT ON OBJECT::[s].[t] TO [v] AS [x];`
	if got := text(all); err != nil || got != want {
		t.Errorf("%v, got %s", err, got)
	}
}
