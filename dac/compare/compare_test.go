package compare

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

func packageModel(t testing.TB, file string) *model.Model {
	t.Helper()
	b, err := oracle.ReadPart(file, "model.xml")
	if err != nil {
		t.Fatal(err)
	}
	m, err := model.Read(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (d *Diff) String() string {
	var b strings.Builder
	for _, c := range d.Changes {
		e := c.Source
		if e == nil {
			e = c.Target
		}
		fmt.Fprintf(&b, "%s %s %s\n", [...]string{"", "create", "drop", "alter"}[c.Kind], e.Type, e.Name)
		for _, p := range c.Properties {
			fmt.Fprintf(&b, "\t%s: %q, was %q\n", p.Path, p.SourceValue, p.TargetValue)
		}
	}
	return b.String()
}

func diff(t testing.TB, a, b *model.Model, o Options) *Diff {
	t.Helper()
	d, err := Compare(t.Context(), a, b, o)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func with(t testing.TB, names ...string) Options {
	t.Helper()
	var o Options
	for _, n := range names {
		f := reflect.ValueOf(&o).Elem().FieldByName(n)
		if !f.IsValid() {
			t.Fatalf("no option %s", n)
		}
		f.SetBool(true)
	}
	return o
}

func packages(t testing.TB, pattern string) []string {
	t.Helper()
	files, err := filepath.Glob("../testdata/packages/" + pattern)
	if err != nil || len(files) == 0 {
		t.Fatalf("%s: %d packages, %v", pattern, len(files), err)
	}
	return files
}

// A package is equal to itself, and the DACPAC of a database to its BACPAC.
func TestEqual(t *testing.T) {
	for _, file := range packages(t, "*/*.*pac") {
		m := packageModel(t, file)
		if d := diff(t, m, packageModel(t, file), Options{}); len(d.Changes) > 0 {
			t.Errorf("%s differs from itself:\n%s", file, d)
		}
		if dacpac := strings.TrimSuffix(file, ".bacpac") + ".dacpac"; dacpac != file+".dacpac" {
			if d := diff(t, packageModel(t, dacpac), m, Options{}); len(d.Changes) > 0 {
				t.Errorf("%s and the DACPAC of its database:\n%.3000s", file, d)
			}
		}
	}
}

// noticed are the options of optionNames that each hide the whole difference alone; ok is
// false when there is none.
func noticed(t testing.TB, a, b *model.Model) (hidden []string, ok bool) {
	t.Helper()
	if len(diff(t, a, b, Options{}).Changes) == 0 {
		return nil, false
	}
	for _, n := range optionNames {
		if len(diff(t, a, b, with(t, n)).Changes) == 0 {
			hidden = append(hidden, n)
		}
	}
	return hidden, true
}

func answer(hidden []string, ok bool) string {
	if !ok {
		return "equal"
	}
	return strings.Join(hidden, " ")
}

func TestCases(t *testing.T) {
	recorded := recordedCases(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want, ok := recorded[c.name]
			if !ok {
				t.Fatal("sqlpackage was not asked")
			}
			if ours, ok := deviations[c.name]; ok {
				if ours == want {
					t.Error("it is no deviation")
				}
				want = ours
			}
			a, b := c.models(t)
			if got := answer(noticed(t, a, b)); got != want {
				t.Errorf("got %q, want %q\n%s", got, want, diff(t, a, b, Options{}))
			}
		})
	}
}

// optionsFile has, for each property and type of element, one that was taken out of a package
// (file and number), and the options that hide that from sqlpackage one at a time.
const optionsFile = "testdata/options.txt"

// Every property and element that sqlpackage notices when it is missing is noticed, and the
// same options hide it.
func TestMutations(t *testing.T) {
	t.Parallel()
	lines, err := os.ReadFile(optionsFile)
	if err != nil {
		t.Fatal(err)
	}
	type source struct {
		raw    []byte
		model  *model.Model
		groups map[string][]oracle.Mutation
	}
	sources := map[string]source{}
	n := 0
	for line := range strings.Lines(string(lines)) {
		f := strings.Fields(line)
		if len(f) < 4 { // sqlpackage did not see it
			continue
		}
		key, file := f[0], "../testdata/packages/"+f[1]+".dacpac"
		if sources[file].model == nil {
			raw, err := oracle.ReadPart(file, "model.xml")
			if err != nil {
				t.Fatal(err)
			}
			groups, err := oracle.Mutations(raw)
			if err != nil {
				t.Fatal(err)
			}
			s := source{raw, packageModel(t, file), map[string][]oracle.Mutation{}}
			for _, g := range groups {
				s.groups[g[0].String()] = g
			}
			sources[file] = s
		}
		s := sources[file]
		i, err := strconv.Atoi(f[2])
		if err != nil || i >= len(s.groups[key]) {
			t.Fatalf("%s: no such element", strings.TrimSpace(line))
		}
		m, err := model.Read(bytes.NewReader(s.groups[key][i].Apply(s.raw)))
		if err != nil {
			t.Fatal(err)
		}
		got, ok := noticed(t, m, s.model)
		n++
		want := strings.Join(f[4:], " ")
		if f[3] == "refused" && ok {
			continue
		}
		if ours, ok := deviations[key]; ok {
			want = ours
		}
		if answer(got, ok) != want {
			t.Errorf("%s: got %q, want %q\n%s", key, answer(got, ok), want, diff(t, m, s.model, Options{}))
		}
	}
	if n < 300 {
		t.Errorf("only %d mutations", n)
	}
}

// What no option of sqlpackage sees is noticed too, but for what is derived.
func TestMutationsNoticed(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, file := range append(packages(t, "*/*.dacpac"), packages(t, "17/*.bacpac")...) {
		raw, err := oracle.ReadPart(file, "model.xml")
		if err != nil {
			t.Fatal(err)
		}
		whole := packageModel(t, file)
		groups, err := oracle.Mutations(raw)
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range groups {
			key := g[0].String()
			for _, x := range g[:min(len(g), 5)] {
				if seen[key] {
					break
				}
				m, err := model.Read(bytes.NewReader(x.Apply(raw)))
				if err != nil {
					t.Fatal(err)
				}
				seen[key] = len(diff(t, m, whole, Options{}).Changes) > 0
			}
		}
	}
	var missed []string
	for key, ok := range seen {
		if !ok {
			missed = append(missed, key)
		}
	}
	slices.Sort(missed)
	want := []string{"SqlApplicationRole.Password",
		"SqlDatabaseOptions.DefaultFullTextLanguage", "SqlDatabaseOptions.DefaultLanguage", // empty in every package, as when left out
		"SqlDatabaseOptions.IsTornPageProtectionOn", "SqlDynamicColumnSource",
		"SqlLogin.DefaultDatabase", "SqlLogin.DefaultLanguage", "SqlLogin.IsCheckExpirationOn", "SqlLogin.IsCheckPolicyOn", "SqlLogin.IsPasswordMustChange",
		"SqlLogin.Password", "SqlLogin.Sid",
		"SqlQueue.IsSelf", // without a user at all it is no queue
		"SqlRoute", "SqlRoute.Address", "SqlRoute.BrokerInstanceIdentifier", "SqlRoute.Lifetime", "SqlRoute.MirrorAddress", "SqlRoute.Service",
		"SqlTable.IsAutoGeneratedHistoryTable", "SqlUser.LoginIdentifierScript", "SqlUser.Password"}
	if !slices.Equal(missed, want) {
		t.Errorf("missed %q", missed)
	}
}

func TestOptionNames(t *testing.T) {
	var fields []string
	for f := range reflect.TypeFor[Options]().Fields() {
		if f.Name != "Normalize" { // ours
			fields = append(fields, f.Name)
		}
	}
	names := slices.Clone(optionNames)
	names = append(names, fields...)
	slices.Sort(names)
	for _, n := range slices.Compact(names) {
		if !slices.Contains(optionNames, n) {
			t.Errorf("sqlpackage is not asked about %s", n)
		}
	}
}

// kinds are the changes without what is in them.
func (d *Diff) kinds() (out []string) {
	for line := range strings.Lines(d.String()) {
		if line[0] != '\t' {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

// The source's collation decides which names are the same, or with the option the target's.
func TestCollation(t *testing.T) {
	for _, c := range cases {
		a, b := c.models(t)
		var source, target []string
		switch c.name {
		case "case/one sensitive":
			source, target = []string{"alter SqlDatabaseOptions", "create SqlTable [dbo].[t]", "drop SqlTable [dbo].[T]"}, []string{"alter SqlDatabaseOptions"}
		case "case/target sensitive":
			source, target = []string{"alter SqlDatabaseOptions"}, []string{"alter SqlDatabaseOptions", "create SqlTable [dbo].[T]", "drop SqlTable [dbo].[t]"}
		default:
			continue
		}
		if got := diff(t, a, b, Options{}).kinds(); !slices.Equal(got, source) {
			t.Errorf("%s: %q, want %q", c.name, got, source)
		}
		if got := diff(t, a, b, with(t, "CompareUsingTargetCollation")).kinds(); !slices.Equal(got, target) {
			t.Errorf("%s, with the target's: %q, want %q", c.name, got, target)
		}
	}
}

// A constraint that the server named is found by what it is about, and what refers to it by
// that name belongs to it.
func TestUnnamed(t *testing.T) {
	made := func(name, expression, value string) *model.Model {
		m := &model.Model{}
		table(m, "[dbo].[t]", "a", "b")
		check(m, "[dbo].["+name+"]", "[dbo].[t]", expression, unnamed("[dbo].["+name+"]"), refs("CheckExpressionDependencies", "[dbo].[t].[a]"))
		check(m, "", "[dbo].[t]", "([b]>(0))", unnamed("[dbo].[CK_other]"), refs("CheckExpressionDependencies", "[dbo].[t].[b]"))
		add(m, "SqlExtendedProperty", "[SqlCheckConstraint].[dbo].["+name+"].[note]", script("Value", value), refs("Host", "[dbo].["+name+"]"))
		return m
	}
	a := made("CK__t__1", "([a]>(0))", "'x'")
	if d := diff(t, a, made("CK__t__2", "([a]>(0))", "'x'"), Options{}); len(d.Changes) > 0 {
		t.Errorf("equal but for made-up names:\n%s", d)
	}
	d := diff(t, a, made("CK__t__2", "([a]>=(1))", "'y'"), Options{})
	if got, want := d.kinds(), []string{"alter SqlCheckConstraint [dbo].[CK__t__1]", "alter SqlExtendedProperty [SqlCheckConstraint].[dbo].[CK__t__1].[note]"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if d.Changes[0].Uncertain == "" || d.Changes[1].Uncertain != "" {
		t.Errorf("uncertain: the expression %q, the value %q", d.Changes[0].Uncertain, d.Changes[1].Uncertain)
	}
}

// What is not known to package model is compared all the same.
func TestUnknown(t *testing.T) {
	made := func(property, to, note string) *model.Model {
		m := &model.Model{}
		add(m, "SqlNewThing", "[x]", prop("New", property), refs("To", to), &model.Annotation{Type: "NewAnnotation", Name: note})
		return m
	}
	a := made("1", "[y]", "[n]")
	for path, b := range map[string]*model.Model{"": made("1", "[y]", "[n]"), "New": made("2", "[y]", "[n]"), "To": made("1", "[z]", "[n]"), "Annotations": made("1", "[y]", "[m]")} {
		got := ""
		for _, c := range diff(t, a, b, Options{}).Changes {
			for _, p := range c.Properties {
				got += p.Path
			}
		}
		if got != path {
			t.Errorf("got %q, want %q", got, path)
		}
	}
}

func TestColumns(t *testing.T) {
	a, b := &model.Model{}, &model.Model{}
	table(a, "[dbo].[t]", "a", "new", "b")
	x := table(b, "[dbo].[t]", "b", "a", "old")
	typ := x.Relationship("Columns")[1].Element.Relationship("TypeSpecifier")[0].Element
	typ.Properties = append(typ.Properties, prop("Length", "5"))
	var got []string
	for _, p := range diff(t, a, b, Options{}).Changes[0].Properties {
		got = append(got, fmt.Sprintf("%s %q %q %v %v", p.Path, p.SourceValue, p.TargetValue, p.Source != nil, p.Target != nil))
	}
	want := []string{`Columns.[dbo].[t].[a].TypeSpecifier.Length "0" "5" true true`, `Columns.[dbo].[t].[new] "" "" true false`,
		`Columns.[dbo].[t].[old] "" "" false true`, `Columns "[dbo].[t].[a], [dbo].[t].[b]" "[dbo].[t].[b], [dbo].[t].[a]" true true`}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A project does not say who granted a permission, which Microsoft's Script does not notice.
func TestGrantor(t *testing.T) {
	find := func(m *model.Model) *model.Element {
		for _, e := range m.Elements {
			if e.Type == "SqlPermissionStatement" && len(e.Relationship("Grantor")) == 1 {
				return e
			}
		}
		t.Fatal("no permission")
		return nil
	}
	const file = "../testdata/packages/17/schema.dacpac"
	for _, c := range []struct {
		edit func(*model.Element)
		want int
	}{
		{func(e *model.Element) {
			e.Relationships = slices.DeleteFunc(e.Relationships, func(r model.Relationship) bool { return r.Name == "Grantor" })
		}, 0},
		{func(e *model.Element) { *e.Relationship("Grantor")[0].Reference = model.Reference{Name: "[other]"} }, 1},
	} {
		a, b := packageModel(t, file), packageModel(t, file)
		c.edit(find(a))
		d, err := Compare(t.Context(), a, b, Options{})
		if err != nil || len(d.Changes) != c.want {
			t.Errorf("%d changes, want %d, %v", len(d.Changes), c.want, err)
		}
	}
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	m := packageModel(t, emptyPackage)
	if d, err := Compare(ctx, m, m, Options{}); d != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, %v", d, err)
	}
}

// Two ways to write one type are no difference.
func TestFloat(t *testing.T) {
	made := func(typ, precision string) *model.Model {
		m := &model.Model{}
		x := add(nil, "SqlTypeSpecifier", "", refs("Type", typ))
		if precision != "" {
			x.Properties = append(x.Properties, prop("Precision", precision))
		}
		add(m, "SqlTable", "[dbo].[t]", parts("Columns", add(nil, "SqlSimpleColumn", "[dbo].[t].[a]", parts("TypeSpecifier", x))))
		return m
	}
	for _, c := range []struct {
		a, b *model.Model
		same bool
	}{
		{made("[float]", "24"), made("[real]", ""), true},
		{made("[float]", "5"), made("[float]", "24"), true},
		{made("[float]", "25"), made("[float]", "53"), true},
		{made("[float]", ""), made("[float]", "53"), true},
		{made("[float]", "25"), made("[real]", ""), false},
		{made("[float]", "24"), made("[float]", "53"), false},
		{made("[decimal]", "5"), made("[decimal]", "24"), false},
	} {
		if d := diff(t, c.a, c.b, Options{}); (len(d.Changes) == 0) != c.same {
			t.Errorf("want the same: %v\n%s", c.same, d)
		}
	}
}
