package module

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/model"
)

func parse(t *testing.T, text string) *Head {
	t.Helper()
	h, err := Parse(text)
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	return h
}

// Every module of the corpus is parted as Microsoft's packages have it, and says what
// their elements do.
func TestCorpus(t *testing.T) {
	files, err := filepath.Glob("../../testdata/packages/*/*.dacpac")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[Kind]int{}
	for _, file := range files {
		p, err := dacpac.Open(file, dacpac.Limits{})
		if err != nil {
			t.Fatal(err)
		}
		r, err := p.OpenModel()
		if err != nil {
			t.Fatal(err)
		}
		m, err := model.Read(r)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range m.Elements {
			if text, ok := e.ModuleText(); text != "" {
				if !ok && !strings.Contains(file, "projects") {
					t.Errorf("%s %s: no whole text", file, e.Name)
				}
				h, err := Parse(text)
				if err != nil {
					t.Errorf("%s %s: %v", file, e.Name, err)
					continue
				}
				kinds[h.Kind]++
				t.Run(filepath.Base(filepath.Dir(file))+"/"+filepath.Base(file)+"/"+e.Name, func(t *testing.T) { checkElement(t, e, h) })
			}
		}
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	}
	for k := View; k <= DatabaseTrigger; k++ {
		if kinds[k] == 0 {
			t.Errorf("no module of kind %d", k)
		}
	}
}

func checkElement(t *testing.T, e *model.Element, h *Head) {
	equal := func(what string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %q, want %q", what, got, want)
		}
	}
	has := func(e *model.Element, name string) bool {
		p := e.Property(name)
		return p != nil && p.Value == "True"
	}
	value := func(e *model.Element, name string) string {
		if p := e.Property(name); p != nil {
			return p.Value
		}
		return ""
	}
	entries := func(e *model.Element, name string) (out []*model.Element) {
		for _, x := range e.Relationship(name) {
			out = append(out, x.Element)
		}
		return out
	}

	equal("kind", h.Kind, map[string]Kind{"SqlView": View, "SqlProcedure": Procedure, "SqlScalarFunction": ScalarFunction,
		"SqlInlineTableValuedFunction": InlineFunction, "SqlMultiStatementTableValuedFunction": TableFunction,
		"SqlDmlTrigger": Trigger, "SqlDatabaseDdlTrigger": DatabaseTrigger}[e.Type])

	text := e
	if f := entries(e, "FunctionBody"); f != nil {
		text = f[0]
	}
	a := text.Annotation("SysCommentsObjectAnnotation")
	body := text.Property("BodyScript")
	if body == nil {
		body = text.Property("QueryScript")
	}
	var foot string
	if p := a.Property("FooterContents"); p != nil {
		foot = p.Value
	}
	gotHead, gotBody, gotFoot := h.Parts()
	equal("the head", gotHead, a.Property("HeaderContents").Value)
	equal("the body", gotBody, body.Value)
	equal("the foot", gotFoot, foot)

	name, err := model.SplitName(e.Name)
	if err != nil {
		t.Fatal(err)
	}
	if h.Kind != DatabaseTrigger {
		schema := h.Name.Schema.Text
		if schema == "" {
			schema = "dbo"
		}
		equal("name", []string{schema, h.Name.Object.Text}, name)
	} else {
		equal("name", h.Name.Object.Text, name[0])
	}

	var got, want []Parameter
	for _, p := range h.Parameters {
		p.Type, p.NotNull = "", false // the element has them in another form, or not
		got = append(got, p)
	}
	for _, p := range entries(e, "Parameters") {
		parts, err := model.SplitName(p.Name)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, Parameter{Name: parts[len(parts)-1], Default: value(p, "DefaultExpressionScript"),
			Output: has(p, "IsOutput"), ReadOnly: has(p, "IsReadOnly"), Varying: has(p, "IsVarying")})
	}
	equal("parameters", got, want)

	equal("the variable", h.Variable, value(e, "ReturnTableVariable"))
	if h.Kind == TableFunction {
		var columns []Column
		for _, c := range entries(e, "Columns") {
			parts, err := model.SplitName(c.Name)
			if err != nil {
				t.Fatal(err)
			}
			columns = append(columns, Column{parts[len(parts)-1], value(c, "ExpressionScript")})
		}
		equal("the table", h.Table, columns)
	}

	o := h.Options
	equal("SCHEMABINDING", o.SchemaBinding, has(e, "IsSchemaBound"))
	equal("NATIVE_COMPILATION", o.NativeCompilation, has(e, "IsNativeCompiled"))
	equal("RECOMPILE", o.Recompile, has(e, "IsRecompiled"))
	equal("FOR REPLICATION", h.ForReplication, has(e, "IsForReplication"))
	equal("VIEW_METADATA", o.ViewMetadata, has(e, "IsMetadataReported"))
	equal("CHECK OPTION", h.CheckOption, has(e, "IsWithCheckOption"))
	equal("a list of columns", h.Columns != nil, has(e, "IsColumnExplicitlyDefined"))
	equal("RETURNS NULL", o.ReturnsNullOnNullInput, has(e, "DoReturnNullForNullInput"))
	equal("INLINE", o.Inline != nil, has(e, "IsInline"))
	equal("SELF", o.ExecuteAs == ExecuteAsSelf, has(e, "IsSelf"))
	equal("OWNER", o.ExecuteAs == ExecuteAsOwner, has(e, "IsOwner"))
	equal("CALLER", o.ExecuteAs <= ExecuteAsCaller, value(e, "IsCaller") != "False")
	var user string
	if u := e.Relationship("User"); u != nil {
		user = u[0].Reference.Name
	}
	if o.User != "" {
		o.User = "[" + o.User + "]"
	}
	equal("the user", o.User, user)

	if h.Kind == Trigger || h.Kind == DatabaseTrigger {
		equal("timing", strconv.Itoa(int(h.Timing)), value(e, "SqlTriggerType"))
		equal("NOT FOR REPLICATION", h.NotForReplication, has(e, "IsNotForReplication"))
	}
	if h.Kind == Trigger {
		for event, p := range map[string]string{"INSERT": "IsInsertTrigger", "UPDATE": "IsUpdateTrigger", "DELETE": "IsDeleteTrigger"} {
			equal(event, slices.Contains(h.Events, event), has(e, p))
		}
		on, err := model.SplitName(e.Relationship("Parent")[0].Reference.Name)
		if err != nil {
			t.Fatal(err)
		}
		equal("the table", h.On.Object.Text, on[1])
	}
}

// What the corpus cannot have.
func TestParse(t *testing.T) {
	h := parse(t, "alter procedure p;2 with recompile for replication as select 1 \t\u200b\r\n")
	if h.Number != 2 || !h.Options.Recompile || !h.ForReplication || h.Text[h.Body:] != " select 1" {
		t.Errorf("%+v", h)
	}

	// Seen from Extract of SQL Server 2025, the expressions of the computed columns too.
	h = parse(t, `CREATE FUNCTION dbo.F () RETURNS @r TABLE (a int DEFAULT 1 CHECK (a>1), INDEX ix (a), b AS a+ 1 /* c */ , "c d" AS/**/-(a) PERSISTED UNIQUE,
	e AS ([id )] * 2) PERSISTED NOT NULL, d as cast(a as varchar(9)) + ',' + "a" -- e
	, persisted AS (1), PRIMARY KEY(a), f AS CASE WHEN a = 1 THEN N'not null, x' END, g AS CASE a WHEN 1 THEN persisted ELSE 2 END PERSISTED,
	h AS persisted, i AS a + persisted PERSISTED, [check] int) WITH SCHEMABINDING BEGIN RETURN END`)
	want := []Column{{"a", ""}, {"b", "a+ 1"}, {"c d", "-(a)"}, {"e", "([id )] * 2)"}, {"d", `cast(a as varchar(9)) + ',' + "a"`}, {"persisted", "(1)"},
		{"f", "CASE WHEN a = 1 THEN N'not null, x' END"}, {"g", "CASE a WHEN 1 THEN persisted ELSE 2 END"}, {"h", "persisted"}, {"i", "a + persisted"}, {"check", ""}}
	if !slices.Equal(h.Table, want) {
		t.Errorf("got  %q\nwant %q", h.Table, want)
	}
	if _, body, _ := h.Parts(); body != " BEGIN RETURN END" {
		t.Errorf("body %q", body)
	}

	h = parse(t, "CREATE PROC P @a dec (5, 2)=1, @b char varying(3), @c [s].[t x] NOT NULL, @d xml(CONTENT s.c), @e ncharacter varying(776) AS RETURN")
	var types []string
	for _, p := range h.Parameters {
		types = append(types, p.Type)
	}
	if want := []string{"dec (5, 2)", "char varying(3)", "[s].[t x]", "xml(CONTENT s.c)", "ncharacter varying(776)"}; !slices.Equal(types, want) || !h.Parameters[2].NotNull {
		t.Errorf("types %q, want %q", types, want)
	}

	const text = "CREATE TRIGGER /* x */ [d]]o] . T ON \"a\"\"b\".[c] FOR INSERT AS RETURN"
	h = parse(t, text)
	for _, x := range []struct {
		part         Part
		name, quoted string
	}{{h.Name.Schema, "d]o", "[d]]o]"}, {h.Name.Object, "T", "T"}, {h.On.Schema, `a"b`, `"a""b"`}, {h.On.Object, "c", "[c]"}} {
		if x.part.Text != x.name || text[x.part.Start:x.part.End] != x.quoted {
			t.Errorf("%+v, want %s", x.part, x.quoted)
		}
	}

	for on, want := range map[string][3]string{"t": {"", "", "t"}, "[s].t": {"", "s", "t"}, "d.s.t": {"d", "s", "t"}, "d . . t": {"d", "", "t"}} {
		h = parse(t, "CREATE TRIGGER x ON "+on+" FOR INSERT AS RETURN")
		if got := [3]string{h.On.Database.Text, h.On.Schema.Text, h.On.Object.Text}; got != want {
			t.Errorf("%s: %q", on, got)
		}
	}

	h = parse(t, "CREATE FUNCTION F () RETURNS int WITH INLINE = OFF, EXECUTE AS 'it''s' AS BEGIN RETURN 1 END")
	if h.Options.Inline == nil || *h.Options.Inline || h.Options.User != "it's" || h.Returns != "int" {
		t.Errorf("%+v", h)
	}
}

// The constraints are in the author's words, which Extract keeps.
func TestConstraints(t *testing.T) {
	h := parse(t, `CREATE FUNCTION dbo.F () RETURNS @r TABLE (a int UNIQUE CLUSTERED, c datetime DEFAULT getdate(), UNIQUE NONCLUSTERED (b, a) WITH (FILLFACTOR = 50), CHECK (b > 1), check(1=1),
	i int check (i between 1 and 2 or not i in (3)), k int default null primary key check( /* p */ k<>2 /* q */ ), s varchar(9) DEFAULT 'x' COLLATE Latin1_General_BIN NOT NULL,
	m int DEFAULT 1 + 1 NOT NULL, g int DEFAULT CASE WHEN 1 = 2 THEN 3 END INDEX [unique], INDEX q UNIQUE (a), n int INDEX u UNIQUE NULL) BEGIN RETURN END`)
	want := []Constraint{{Unique, "a", ""}, {DefaultConstraint, "c", "getdate()"}, {Unique, "", ""}, {CheckConstraint, "", "b > 1"}, {CheckConstraint, "", "1=1"},
		{CheckConstraint, "i", "i between 1 and 2 or not i in (3)"}, {DefaultConstraint, "k", "null"}, {PrimaryKey, "k", ""}, {CheckConstraint, "k", "k<>2"},
		{DefaultConstraint, "s", "'x' COLLATE Latin1_General_BIN"}, {DefaultConstraint, "m", "1 + 1"}, {DefaultConstraint, "g", "CASE WHEN 1 = 2 THEN 3 END"}}
	if !slices.Equal(h.Constraints, want) {
		t.Errorf("got  %+v\nwant %+v", h.Constraints, want)
	}
}

func TestRuleAndDefault(t *testing.T) {
	for text, want := range map[string]Head{
		"/* x */ create default De as 5 -- c":                             {Kind: Default, Expression: "5", Create: 8},
		"CREATE RULE dbo.R AS @r >= $1000 /* x */ AND @r < 2 /* y */ ; ;": {Kind: Rule, Expression: "@r >= $1000 /* x */ AND @r < 2"},
	} {
		if h := parse(t, text); h.Kind != want.Kind || h.Expression != want.Expression || h.Create != want.Create {
			t.Errorf("%s: %+v", text, h)
		}
	}
}

func TestNames(t *testing.T) {
	got := Names(`SELECT a.[b c] AS x, "q", f(a.z) y FROM db..t AS t JOIN s . /* c */ [as] ON 1 = 1; EXEC @i = dbo.p 'n'; EXECUTE q2; SELECT NEXT VALUE FOR sq, x.value('a').m`, true)
	want := []NameUse{{Parts: []string{"SELECT"}}, {Parts: []string{"a", "b c"}, Before: "SELECT", Alias: "x"}, {Parts: []string{"x"}, Before: "AS"}, {Parts: []string{"q"}, Before: ","},
		{Parts: []string{"f"}, Before: ",", Call: true, Alias: "y"}, {Parts: []string{"a", "z"}, Before: "("}, {Parts: []string{"y"}, Before: ")", Alias: "FROM"}, {Parts: []string{"FROM"}, Before: "Y"},
		{Parts: []string{"db", "", "t"}, Before: "FROM", Alias: "t"}, {Parts: []string{"t"}, Before: "AS", Alias: "JOIN"}, {Parts: []string{"JOIN"}, Before: "T"},
		{Parts: []string{"s", "as"}, Before: "JOIN", Alias: "ON"}, {Parts: []string{"ON"}}, {Parts: []string{"EXEC"}, Before: ";", Alias: "@i"}, {Parts: []string{"@i"}, Before: "EXEC"},
		{Parts: []string{"dbo", "p"}, Before: "EXEC"}, {Parts: []string{"EXECUTE"}, Before: ";", Alias: "q2"}, {Parts: []string{"q2"}, Before: "EXEC"}, {Parts: []string{"SELECT"}, Before: ";", Alias: "NEXT"},
		{Parts: []string{"NEXT"}, Before: "SELECT", Alias: "VALUE"}, {Parts: []string{"VALUE"}, Before: "NEXT", Alias: "FOR"}, {Parts: []string{"FOR"}, Before: "VALUE", Alias: "sq"},
		{Parts: []string{"sq"}, Before: "NEXT VALUE FOR"}, {Parts: []string{"x", "value"}, Before: ",", Call: true}, {Parts: []string{"m"}, Before: "."}}
	for i := range max(len(got), len(want)) {
		if i >= len(got) || i >= len(want) || !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("%d: got\n%+v\nwant\n%+v", i, got[min(i, len(got)):], want[min(i, len(want)):])
		}
	}
	if got := Names(`SELECT "q"`, false); len(got) != 1 {
		t.Errorf("a string is a name: %+v", got)
	}
}

func TestParseRefuses(t *testing.T) {
	for _, text := range []string{
		"", "SELECT 1", "CREATE TABLE t (a int)", "CREATE", "CREATE OR PROC p AS SELECT 1",
		"CREATE PROC p", "CREATE PROC p SELECT 1", "CREATE PROC p () AS SELECT 1", "CREATE PROC p (@a int AS SELECT 1",
		"CREATE PROC p @a int, AS SELECT 1", "CREATE PROC p @a AS SELECT 1", "CREATE PROC p @a int = AS", "CREATE PROC p @a int = (1) AS SELECT 1",
		"CREATE PROC p @a int = -x AS SELECT 1", "CREATE PROC p @a int = 1 NULL AS SELECT 1", "CREATE PROC p @a int = {d '1' AS SELECT 1",
		"CREATE PROC p @a a.b.c AS SELECT 1", "CREATE PROC p @a varchar(9 AS SELECT 1", "CREATE PROC p;x AS SELECT 1", "CREATE PROC p;1.5 AS SELECT 1",
		"CREATE PROC p WITH SOMETHING AS SELECT 1", "CREATE PROC p WITH EXECUTE AS AS SELECT 1", "CREATE PROC p WITH INLINE AS SELECT 1",
		"CREATE PROC p AS SELECT 'x", "CREATE PROC p AS SELECT 1 /* x", "CREATE PROC [p AS SELECT 1",
		"CREATE VIEW v AS", "CREATE VIEW v AS ;", "CREATE VIEW v AS WITH CHECK OPTION", "CREATE VIEW v (a AS SELECT 1", "CREATE VIEW v () AS SELECT 1",
		"CREATE FUNCTION f RETURNS int AS BEGIN RETURN 1 END", "CREATE FUNCTION f () AS BEGIN RETURN 1 END",
		"CREATE FUNCTION f () RETURNS int AS EXTERNAL NAME a.b.c", "CREATE FUNCTION f () RETURNS TABLE (a int) AS EXTERNAL NAME a.b.c",
		"CREATE FUNCTION f () RETURNS @r TABLE (a AS) BEGIN RETURN END", "CREATE FUNCTION f () RETURNS @r TABLE (a int BEGIN RETURN END",
		"CREATE FUNCTION f () RETURNS @r TABLE (a AS (1 BEGIN RETURN END", "CREATE FUNCTION f () RETURNS @r TABLE () BEGIN RETURN END",
		"CREATE FUNCTION f () RETURNS @r TABLE (a int CHECK) BEGIN RETURN END", "CREATE FUNCTION f () RETURNS @r TABLE (a int CHECK ()) BEGIN RETURN END",
		"CREATE FUNCTION f () RETURNS @r TABLE (a int DEFAULT) BEGIN RETURN END", "CREATE RULE r AS ;", "CREATE DEFAULT d 5",
		"CREATE TRIGGER t ON ALL SERVER FOR LOGON AS RETURN", "CREATE TRIGGER t ON x FOR CREATE_TABLE AS RETURN",
		"CREATE TRIGGER t ON DATABASE INSTEAD OF CREATE_TABLE AS RETURN", "CREATE TRIGGER t ON x INSERT AS RETURN", "CREATE TRIGGER t ON x FOR INSERT, AS RETURN",
	} {
		if h, err := Parse(text); !errors.Is(err, ErrSyntax) || h != nil {
			t.Errorf("%q: %+v, %v", text, h, err)
		}
	}
	_, err := Parse("CREATE PROC p\n\t@é int = 'secret' oops AS RETURN")
	if want := "line 2, column 20: expected AS"; err == nil || !strings.HasSuffix(err.Error(), want) || strings.Contains(err.Error(), "secret") {
		t.Errorf("got %v, want %s", err, want)
	}
}

func FuzzParse(f *testing.F) {
	f.Add("CREATE PROC dbo.P @a dec(5, 2) = -1.5, @b [s].[t] READONLY WITH EXECUTE AS 'x' AS SELECT 1")
	f.Add("CREATE FUNCTION F (@a int) RETURNS @r TABLE (a int, b AS (a + 1) PERSISTED, CHECK (a > 1)) AS BEGIN RETURN END")
	f.Add("CREATE VIEW v (a) AS SELECT 1 WITH CHECK OPTION;")
	f.Add("CREATE TRIGGER t ON DATABASE FOR A, B AS RETURN")
	f.Add("CREATE FUNCTION F () RETURNS @r TABLE (a int DEFAULT 1 + 1 CHECK (a > 1) UNIQUE, INDEX i (a)) BEGIN RETURN END")
	f.Add("CREATE RULE r AS @x > 1;")
	f.Fuzz(func(t *testing.T, text string) {
		h, err := Parse(text)
		if err != nil {
			if h != nil || !errors.Is(err, ErrSyntax) {
				t.Fatalf("%+v, %v", h, err)
			}
			return
		}
		Names(text, false)
		Names(text, true)
		head, body, foot := h.Parts() // in range, or it panics
		if head+body+foot != h.Text || !strings.HasPrefix(text, h.Text) {
			t.Fatalf("%q %q %q", head, body, foot)
		}
	})
}

func TestSearchesFullText(t *testing.T) {
	for text, want := range map[string]bool{
		"SELECT 1 FROM t WHERE CONTAINS(a, N'x')":               true,
		"select [KEY] from freetexttable /* */ (t, a, N'x') k":  true,
		"SELECT * FROM SEMANTICKEYPHRASETABLE(t, a)":            true,
		"SELECT 1 -- CONTAINS(a, N'x')":                         false,
		"SELECT 'CONTAINS(a)'":                                  false,
		"SELECT contains FROM t":                                false,
		"SELECT [CONTAINS](1), dbo.CONTAINS(1)":                 false,
		"SELECT x.value('contains(/a, \"b\")', 'bit') FROM dbo": false,
	} {
		if got := SearchesFullText(text); got != want {
			t.Errorf("%s: %v", text, got)
		}
	}
}

func TestAlter(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"CREATE VIEW v AS SELECT 1", "ALTER VIEW v AS SELECT 1"},
		{"-- CREATE\n/* create */ create\n or  alter proc p AS CREATE TABLE #t (a int)", "-- CREATE\n/* create */ ALTER proc p AS CREATE TABLE #t (a int)"},
		{"alter VIEW v AS SELECT 1", "alter VIEW v AS SELECT 1"},
		{"SELECT 1", ""},
		{"/* CREATE VIEW v", ""},
	} {
		if got, err := Alter(c.text); got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%q: %q, %v", c.text, got, err)
		}
	}
}
