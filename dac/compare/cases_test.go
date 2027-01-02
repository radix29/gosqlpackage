package compare

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

const emptyPackage = "../testdata/packages/17/empty.dacpac"

// optionNames are the options that sqlpackage is asked about: all but those that hide
// nothing in a package.
var optionNames = []string{
	"IgnoreAnsiNulls", "IgnoreAuthorizer", "IgnoreColumnCollation", "IgnoreColumnOrder", "IgnoreComments", "IgnoreDdlTriggerOrder", "IgnoreDdlTriggerState",
	"IgnoreDefaultSchema", "IgnoreDmlTriggerOrder", "IgnoreDmlTriggerState", "IgnoreExtendedProperties", "IgnoreFilegroupPlacement", "IgnoreFillFactor",
	"IgnoreIdentitySeed", "IgnoreIncrement", "IgnoreIndexOptions", "IgnoreIndexPadding", "IgnoreKeywordCasing", "IgnoreLockHintsOnIndexes", "IgnoreLoginSids",
	"IgnoreNotForReplication", "IgnoreObjectPlacementOnPartitionScheme", "IgnorePartitionSchemes", "IgnorePermissions", "IgnoreQuotedIdentifiers",
	"IgnoreRoleMembership", "IgnoreSemicolonBetweenStatements", "IgnoreSensitivityClassifications", "IgnoreTableOptions", "IgnoreUserSettingsObjects",
	"IgnoreWhitespace", "IgnoreWithNocheckOnCheckConstraints", "IgnoreWithNocheckOnForeignKeys", "CompareUsingTargetCollation",
}

const anyOfText = "IgnoreComments IgnoreKeywordCasing IgnoreSemicolonBetweenStatements IgnoreWhitespace"

// deviations is where we answer otherwise than sqlpackage, on purpose.
var deviations = map[string]string{
	// It takes the head of a module from the model. To us it is text like the rest.
	"text/type": anyOfText, "text/variable": anyOfText, "text/brackets in the head": anyOfText,
	// It compares literals as the collation does: a changed message would stay as it was.
	"text/literal": "", "expression/literal": "",
	// The server made both names up.
	"check/made-up names, disabled": "equal",
	// It writes CR LF on Windows and LF elsewhere, so a package from there would differ from its own database.
	"xml schema/line end": "equal",
	// No compression is the default.
	"compression/table, none": "equal",
	// It says nothing of these, also where it has an option for them.
	"login/gone": "", "login/sid": "IgnoreLoginSids",
	"check/not trusted": "IgnoreWithNocheckOnCheckConstraints", "foreign key/not trusted": "IgnoreWithNocheckOnForeignKeys",
	// It ends with an error.
	"trigger/order": "IgnoreDmlTriggerOrder",

	// Mutations. The query has the columns of a view, and its text is compared.
	"SqlComputedColumn": "equal",
	// What modules make while they run is in their text.
	"SqlDynamicColumnSource": "equal",
	// The one taken out is -1, infinite: packages of 2016 leave it out.
	"SqlTable.RetentionUnit": "equal",
}

// twins are two small models with one difference, built on an empty database.
type twins struct {
	name     string
	src, dst func(m *model.Model)
}

func prop(name, value string) model.Property { return model.Property{Name: name, Value: value} }

func script(name, text string) model.Property {
	return model.Property{Name: name, Value: text, Script: true}
}

func refs(name string, to ...string) model.Relationship {
	r := model.Relationship{Name: name}
	for _, s := range to {
		x := model.Reference{Name: s}
		if s == "[dbo]" || s == "[int]" || s == "[varchar]" || s == "[datetime2]" || s == "[PRIMARY]" {
			x.External = "BuiltIns"
		}
		r.Entries = append(r.Entries, model.Entry{Reference: &x})
	}
	return r
}

func parts(name string, es ...*model.Element) model.Relationship {
	r := model.Relationship{Name: name}
	for _, e := range es {
		r.Entries = append(r.Entries, model.Entry{Element: e})
	}
	return r
}

// add makes an element of properties and relationships.
func add(m *model.Model, typ, name string, of ...any) *model.Element {
	e := &model.Element{Type: typ, Name: name}
	for _, x := range of {
		switch x := x.(type) {
		case model.Property:
			e.Properties = append(e.Properties, x)
		case model.Relationship:
			e.Relationships = append(e.Relationships, x)
		case *model.Annotation:
			e.Annotations = append(e.Annotations, x)
		}
	}
	if m != nil {
		m.Elements = append(m.Elements, e)
	}
	return e
}

// codeIn makes a procedure, view, function or trigger of its text.
func codeIn(m *model.Model, text string) {
	h, err := module.Parse(text)
	if err != nil {
		panic(err)
	}
	head, body, foot := h.Parts()
	n := 0
	for _, r := range h.Text {
		n += utf16.RuneLen(r)
	}
	a := &model.Annotation{Type: "SysCommentsObjectAnnotation", Properties: []model.Property{prop("Length", strconv.Itoa(n)),
		prop("StartLine", "1"), prop("StartColumn", "1"), prop("HeaderContents", head)}}
	if foot != "" {
		a.Properties = append(a.Properties, prop("FooterContents", foot))
	}
	s := script("BodyScript", body)
	s.Settings = &model.ScriptSettings{QuotedIdentifiers: true, AnsiNulls: true}
	typ, of := "SqlProcedure", []any{prop("IsAnsiNullsOn", "True"), refs("Schema", "[dbo]"), a}
	name := "[dbo].[" + h.Name.Object.Text + "]"
	switch h.Kind {
	case module.View:
		typ, s.Name = "SqlView", "QueryScript"
		of = append(of, parts("Columns", add(nil, "SqlComputedColumn", name+".[a]")))
	}
	var params []*model.Element
	for _, p := range h.Parameters {
		x := add(nil, "SqlSubroutineParameter", name+".["+p.Name+"]", parts("Type", add(nil, "SqlTypeSpecifier", "", refs("Type", "[int]"))))
		if p.Default != "" {
			x.Properties = append(x.Properties, script("DefaultExpressionScript", p.Default))
		}
		params = append(params, x)
	}
	if params != nil {
		of = append(of, parts("Parameters", params...))
	}
	add(m, typ, name, append([]any{s}, of...)...)
}

func column(table, name string, of ...any) *model.Element {
	return add(nil, "SqlSimpleColumn", table+".["+name+"]", append(of, parts("TypeSpecifier", add(nil, "SqlTypeSpecifier", "", refs("Type", "[int]"))))...)
}

func table(m *model.Model, name string, columns ...string) *model.Element {
	var cs []*model.Element
	for _, c := range columns {
		cs = append(cs, column(name, c))
	}
	return add(m, "SqlTable", name, prop("IsAnsiNullsOn", "True"), parts("Columns", cs...), refs("Schema", "[dbo]"))
}

// unnamed marks a constraint as one that the server named.
func unnamed(name string) *model.Annotation {
	return &model.Annotation{Type: "SqlInlineConstraintAnnotation", Name: name}
}

func check(m *model.Model, name, on, expression string, of ...any) *model.Element {
	return add(m, "SqlCheckConstraint", name, append(of, script("CheckExpressionScript", expression), refs("DefiningTable", on))...)
}

func defaultOf(m *model.Model, name, on, col, expression string, of ...any) *model.Element {
	return add(m, "SqlDefaultConstraint", name, append(of, script("DefaultExpressionScript", expression), refs("DefiningTable", on), refs("ForColumn", on+"."+col))...)
}

func key(m *model.Model, typ, name, on string, columns []string, of ...any) *model.Element {
	var cs []*model.Element
	for _, c := range columns {
		cs = append(cs, add(nil, "SqlIndexedColumnSpecification", "", refs("Column", on+"."+c)))
	}
	to := "DefiningTable"
	if typ == "SqlIndex" {
		to = "IndexedObject"
	}
	return add(m, typ, name, append(of, parts("ColumnSpecifications", cs...), refs(to, on))...)
}

// texts is a pair of modules that differ in the text only.
func texts(name, a, b string) twins {
	return twins{"text/" + name, func(m *model.Model) { codeIn(m, a) }, func(m *model.Model) { codeIn(m, b) }}
}

// onTable is a pair of models that both have table dbo.t with the columns a and b.
func onTable(name string, src, dst func(m *model.Model)) twins {
	with := func(f func(*model.Model)) func(*model.Model) {
		return func(m *model.Model) { table(m, "[dbo].[t]", "a", "b"); f(m) }
	}
	return twins{name, with(src), with(dst)}
}

func expressions(name, a, b string) twins {
	return onTable("expression/"+name, func(m *model.Model) { check(m, "[dbo].[ck]", "[dbo].[t]", a) }, func(m *model.Model) { check(m, "[dbo].[ck]", "[dbo].[t]", b) })
}

func withCase(c twins, sensitive bool) twins {
	set := func(f func(*model.Model)) func(*model.Model) {
		return func(m *model.Model) {
			m.CaseSensitive = sensitive
			for _, e := range m.Elements {
				if p := e.Property("Collation"); e.Type == "SqlDatabaseOptions" && p != nil && sensitive {
					p.Value = "SQL_Latin1_General_CP1_CS_AS"
				}
			}
			f(m)
		}
	}
	c.name += "/case-sensitive"
	c.src, c.dst = set(c.src), set(c.dst)
	return c
}

func setOption(name, value string) func(*model.Model) {
	return func(m *model.Model) {
		for _, e := range m.Elements {
			if e.Type == "SqlDatabaseOptions" {
				if p := e.Property(name); p != nil {
					p.Value = value
				} else {
					e.Properties = append(e.Properties, prop(name, value))
				}
			}
		}
	}
}

func nothing(*model.Model) {}

// both is what a pair of models has in common, before f.
func both(common func(m *model.Model), name string, src, dst func(m *model.Model)) twins {
	with := func(f func(*model.Model)) func(*model.Model) {
		return func(m *model.Model) { common(m); f(m) }
	}
	return twins{name, with(src), with(dst)}
}

func typed(name, typ string) *model.Element {
	return add(nil, "SqlTypeSpecifier", name, refs("Type", typ))
}

// storage has the filegroup [fg] and the partition scheme [ps] of a function [pf].
func storage(m *model.Model) {
	add(m, "SqlFilegroup", "[fg]")
	value := add(nil, "SqlPartitionValue", "", script("ExpressionScript", "10"))
	add(m, "SqlPartitionFunction", "[pf]", parts("BoundaryValues", value), parts("ParameterType", typed("", "[int]")))
	on := func() *model.Element { return add(nil, "SqlFilegroupSpecifier", "", refs("Filegroup", "[PRIMARY]")) }
	add(m, "SqlPartitionScheme", "[ps]", parts("Filegroups", on(), on()), refs("PartitionFunction", "[pf]"))
}

// tableWith is table dbo.t with more relationships or properties.
func tableWith(of ...any) func(*model.Model) {
	return func(m *model.Model) {
		e := table(m, "[dbo].[t]", "a", "b")
		for _, x := range of {
			switch x := x.(type) {
			case model.Property:
				e.Properties = append(e.Properties, x)
			case model.Relationship:
				e.Relationships = append(e.Relationships, x)
			}
		}
	}
}

func indexWith(of ...any) func(*model.Model) {
	return func(m *model.Model) {
		table(m, "[dbo].[t]", "a", "b")
		key(m, "SqlIndex", "[dbo].[t].[ix]", "[dbo].[t]", []string{"[a]"}, of...)
	}
}

func compression(partition, level string) *model.Element {
	return add(nil, "SqlDataCompressionOption", "", prop("CompressionLevel", level), prop("PartitionNumber", partition))
}

func roles(m *model.Model) {
	add(m, "SqlRole", "[r1]")
	add(m, "SqlRole", "[r2]")
}

func element(typ, name string, of ...any) func(*model.Model) {
	return func(m *model.Model) { add(m, typ, name, of...) }
}

func trigger(order string) func(*model.Model) {
	return func(m *model.Model) {
		s := script("BodyScript", " RETURN;")
		s.Settings = &model.ScriptSettings{QuotedIdentifiers: true, AnsiNulls: true}
		add(m, "SqlDmlTrigger", "[dbo].[tr]", s, prop("IsInsertTrigger", "True"), prop("SqlTriggerType", "2"), prop("InsertOrderRestriction", order),
			prop("IsAnsiNullsOn", "True"), refs("Parent", "[dbo].[t]"))
	}
}

// xmlSchema is an XML schema collection with text between the tags of its schema.
func xmlSchema(text string) func(*model.Model) {
	return element("SqlXmlSchemaCollection", "[dbo].[x]", refs("Schema", "[dbo]"), script("SchemaExpression",
		`N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema">`+text+`<xsd:element name="o" type="xsd:int" /></xsd:schema>'`))
}

func allOf(fs ...func(*model.Model)) func(*model.Model) {
	return func(m *model.Model) {
		for _, f := range fs {
			f(m)
		}
	}
}

const proc = "CREATE PROCEDURE dbo.p @x int = 1 AS\r\nSELECT a FROM dbo.t WHERE a = 'x';\r\nRETURN 1;"

var cases = []twins{
	texts("space", proc, strings.Replace(proc, "a FROM", "a   FROM", 1)),
	texts("line break", proc, strings.Replace(proc, " FROM", "\r\n\tFROM", 1)),
	texts("line end", proc, strings.ReplaceAll(proc, "\r\n", "\n")),
	texts("space around an operator", proc, strings.Replace(proc, "a = ", "a=", 1)),
	texts("space in front", proc, strings.Replace(proc, "AS\r\n", "AS\r\n\r\n", 1)),
	texts("space in the head", proc, strings.Replace(proc, " @x", "  @x", 1)),
	texts("line comment", proc, strings.Replace(proc, "SELECT", "-- c\r\nSELECT", 1)),
	texts("block comment", proc, strings.Replace(proc, "SELECT a", "SELECT /* c */ a", 1)),
	texts("comment for a space", proc, strings.Replace(proc, "SELECT a", "SELECT/* c */a", 1)),
	texts("another comment", strings.Replace(proc, "SELECT a", "SELECT /* d */ a", 1), strings.Replace(proc, "SELECT a", "SELECT /* c */ a", 1)),
	texts("comment before CREATE", proc, "/* c */ "+proc),
	texts("comment in the head", proc, strings.Replace(proc, " @x", " /* c */ @x", 1)),
	texts("comment at the end", proc, proc+" -- c"),
	texts("keyword", proc, strings.Replace(proc, "SELECT", "select", 1)),
	texts("keyword in the head", proc, strings.Replace(proc, "CREATE", "create", 1)),
	texts("type", proc, strings.Replace(proc, "int", "INT", 1)),
	texts("PROC", proc, strings.Replace(proc, "PROCEDURE", "PROC", 1)),
	texts("function name", "CREATE PROC dbo.p AS SELECT getdate()", "CREATE PROC dbo.p AS SELECT GETDATE()"),
	texts("not reserved", "CREATE PROC dbo.p AS SET NOCOUNT ON", "CREATE PROC dbo.p AS SET nocount ON"),
	texts("column name", proc, strings.Replace(proc, "SELECT a", "SELECT A", 1)),
	withCase(texts("column name", proc, strings.Replace(proc, "SELECT a", "SELECT A", 1)), true),
	withCase(texts("keyword", proc, strings.Replace(proc, "SELECT", "select", 1)), true),
	texts("variable", proc, strings.Replace(proc, "@x", "@X", 1)),
	texts("semicolon", proc, strings.Replace(proc, "'x';", "'x'", 1)),
	texts("semicolon at the end", proc, strings.Replace(proc, "1;", "1", 1)),
	texts("second semicolon", proc, strings.Replace(proc, "'x';", "'x';;", 1)),
	texts("brackets", proc, strings.Replace(proc, "SELECT a", "SELECT [a]", 1)),
	texts("double quotes", proc, strings.Replace(proc, "SELECT a", "SELECT \"a\"", 1)),
	texts("double quotes for brackets", strings.Replace(proc, "SELECT a", "SELECT [a]", 1), strings.Replace(proc, "SELECT a", "SELECT \"a\"", 1)),
	texts("brackets in the head", proc, strings.Replace(proc, "dbo.p", "[dbo].[p]", 1)),
	texts("no schema in the head", proc, strings.Replace(proc, "dbo.p", "p", 1)),
	texts("literal", proc, strings.Replace(proc, "'x'", "'X'", 1)),
	texts("space in a literal", proc, strings.Replace(proc, "'x'", "'x '", 1)),
	texts("line end in a literal", strings.Replace(proc, "'x'", "'x\r\n'", 1), strings.Replace(proc, "'x'", "'x\n'", 1)),
	texts("N literal", proc, strings.Replace(proc, "'x'", "N'x'", 1)),
	texts("operator", proc, strings.Replace(proc, "a = 'x'", "a <> 'x'", 1)),
	texts("same operator", strings.Replace(proc, "a = 'x'", "a != 'x'", 1), strings.Replace(proc, "a = 'x'", "a <> 'x'", 1)),
	texts("space in an operator", strings.Replace(proc, "a = 'x'", "a < > 'x'", 1), strings.Replace(proc, "a = 'x'", "a <> 'x'", 1)),
	texts("parameter default", proc, strings.Replace(proc, "= 1", "= 2", 1)),
	texts("AS of an alias", "CREATE VIEW dbo.v AS SELECT 1 AS a", "CREATE VIEW dbo.v AS SELECT 1 a"),
	texts("semicolon of a view", "CREATE VIEW dbo.v AS SELECT 1 AS a", "CREATE VIEW dbo.v AS SELECT 1 AS a;"),

	expressions("space", "([a]>(0))", "([a] > (0))"),
	expressions("parentheses", "([a]>(0))", "[a]>(0)"),
	expressions("column name", "([a]>(0))", "([A]>(0))"),
	withCase(expressions("column name", "([a]>(0))", "([A]>(0))"), true),
	expressions("keyword", "([a] IS NULL)", "([a] is null)"),
	expressions("brackets", "([a]>(0))", "(a>(0))"),
	expressions("comment", "([a]>(0))", "([a]/* c */>(0))"),
	expressions("literal", "([a]>'x')", "([a]>'X')"),
	expressions("text", "([a]>(0))", "([a]>(1))"),

	{"xml schema/line end", xmlSchema("\r\n  "), xmlSchema("\n  ")},
	{"xml schema/space", xmlSchema("\n  "), xmlSchema("\n   ")},
	{"xml schema/element", xmlSchema("\n  "), xmlSchema("<xsd:element name=\"p\" type=\"xsd:int\" />\n  ")},

	{"table/name in another case", func(m *model.Model) { table(m, "[dbo].[t]", "a") }, func(m *model.Model) { table(m, "[dbo].[T]", "a") }},
	withCase(twins{"table/name in another case", func(m *model.Model) { table(m, "[dbo].[t]", "a") }, func(m *model.Model) { table(m, "[dbo].[T]", "a") }}, true),
	{"column/name in another case", func(m *model.Model) { table(m, "[dbo].[t]", "a") }, func(m *model.Model) { table(m, "[dbo].[t]", "A") }},
	{"column/reference in another case", func(m *model.Model) {
		table(m, "[dbo].[t]", "a")
		key(m, "SqlIndex", "[dbo].[t].[ix]", "[dbo].[t]", []string{"[a]"})
	}, func(m *model.Model) {
		table(m, "[dbo].[t]", "A")
		key(m, "SqlIndex", "[dbo].[t].[ix]", "[dbo].[t]", []string{"[A]"})
	}},
	{"column/order", func(m *model.Model) { table(m, "[dbo].[t]", "a", "b") }, func(m *model.Model) { table(m, "[dbo].[t]", "b", "a") }},
	{"column/first", func(m *model.Model) { table(m, "[dbo].[t]", "b", "a") }, func(m *model.Model) { table(m, "[dbo].[t]", "a") }},
	{"column/last", func(m *model.Model) { table(m, "[dbo].[t]", "a", "b") }, func(m *model.Model) { table(m, "[dbo].[t]", "a") }},
	{"column/dropped", func(m *model.Model) { table(m, "[dbo].[t]", "b") }, func(m *model.Model) { table(m, "[dbo].[t]", "a", "b") }},

	onTable("check/made-up names", func(m *model.Model) { check(m, "", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__1]")) },
		func(m *model.Model) { check(m, "", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__2]")) }),
	onTable("check/made-up names, disabled", func(m *model.Model) {
		check(m, "[dbo].[CK__1]", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__1]"), prop("IsDisabled", "True"))
	}, func(m *model.Model) {
		check(m, "[dbo].[CK__2]", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__2]"), prop("IsDisabled", "True"))
	}),
	onTable("check/made-up name, named so", func(m *model.Model) {
		check(m, "[dbo].[CK__1]", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__1]"), prop("IsDisabled", "True"))
	}, func(m *model.Model) {
		check(m, "[dbo].[CK__1]", "[dbo].[t]", "([a]>(0))", prop("IsDisabled", "True"))
	}),
	onTable("check/named as the made-up name", func(m *model.Model) {
		check(m, "[dbo].[CK__1]", "[dbo].[t]", "([a]>(0))", prop("IsDisabled", "True"))
	}, func(m *model.Model) {
		check(m, "[dbo].[CK__1]", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__1]"), prop("IsDisabled", "True"))
	}),
	onTable("check/made-up name, named so, other text", func(m *model.Model) {
		check(m, "[dbo].[CK__1]", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__1]"), prop("IsDisabled", "True"))
	}, func(m *model.Model) {
		check(m, "[dbo].[CK__1]", "[dbo].[t]", "([a]>(1))", prop("IsDisabled", "True"))
	}),
	onTable("check/made-up name, named so, not disabled", func(m *model.Model) {
		check(m, "[dbo].[CK__1]", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__1]"), prop("IsDisabled", "True"))
	}, func(m *model.Model) {
		check(m, "[dbo].[CK__1]", "[dbo].[t]", "([a]>(0))")
	}),
	onTable("check/made-up name, another named", func(m *model.Model) {
		check(m, "[dbo].[CK__1]", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__1]"), prop("IsDisabled", "True"))
	}, func(m *model.Model) {
		check(m, "[dbo].[CK__2]", "[dbo].[t]", "([a]>(0))", prop("IsDisabled", "True"))
	}),
	onTable("check/made-up name, named so, and another made up", func(m *model.Model) {
		check(m, "[dbo].[CK__1]", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__1]"), prop("IsDisabled", "True"))
	}, func(m *model.Model) {
		check(m, "[dbo].[CK__1]", "[dbo].[t]", "([a]>(0))", prop("IsDisabled", "True"))
		check(m, "[dbo].[CK__2]", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__2]"), prop("IsDisabled", "True"))
	}),
	onTable("check/without a name, other text", func(m *model.Model) { check(m, "", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__1]")) },
		func(m *model.Model) { check(m, "", "[dbo].[t]", "([a]>(1))", unnamed("[dbo].[CK__2]")) }),
	onTable("check/named and not", func(m *model.Model) { check(m, "[dbo].[ck]", "[dbo].[t]", "([a]>(0))") },
		func(m *model.Model) { check(m, "", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__2]")) }),
	onTable("check/not and named", func(m *model.Model) { check(m, "", "[dbo].[t]", "([a]>(0))", unnamed("")) },
		func(m *model.Model) { check(m, "[dbo].[ck]", "[dbo].[t]", "([a]>(0))") }),
	onTable("check/two without a name", func(m *model.Model) {
		check(m, "", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__1]"))
		check(m, "", "[dbo].[t]", "([a]>(1))", unnamed("[dbo].[CK__2]"))
	}, func(m *model.Model) {
		check(m, "", "[dbo].[t]", "([a]>(1))", unnamed("[dbo].[CK__3]"))
		check(m, "", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__4]"))
	}),
	onTable("check/one of two equal", func(m *model.Model) {
		check(m, "", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__1]"))
	}, func(m *model.Model) {
		check(m, "", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__3]"))
		check(m, "", "[dbo].[t]", "([a]>(0))", unnamed("[dbo].[CK__4]"))
	}),
	onTable("check/other name", func(m *model.Model) { check(m, "[dbo].[c1]", "[dbo].[t]", "([a]>(0))") },
		func(m *model.Model) { check(m, "[dbo].[c2]", "[dbo].[t]", "([a]>(0))") }),
	onTable("default/made-up names", func(m *model.Model) { defaultOf(m, "", "[dbo].[t]", "[a]", "((0))", unnamed("[dbo].[DF__1]")) },
		func(m *model.Model) { defaultOf(m, "", "[dbo].[t]", "[a]", "((0))", unnamed("[dbo].[DF__2]")) }),
	onTable("default/without a name, other text", func(m *model.Model) { defaultOf(m, "", "[dbo].[t]", "[a]", "((0))", unnamed("[dbo].[DF__1]")) },
		func(m *model.Model) { defaultOf(m, "", "[dbo].[t]", "[a]", "((1))", unnamed("[dbo].[DF__2]")) }),
	onTable("default/named and not", func(m *model.Model) { defaultOf(m, "[dbo].[df]", "[dbo].[t]", "[a]", "((0))") },
		func(m *model.Model) { defaultOf(m, "", "[dbo].[t]", "[a]", "((0))", unnamed("[dbo].[DF__2]")) }),
	onTable("default/not and named", func(m *model.Model) { defaultOf(m, "", "[dbo].[t]", "[a]", "((0))", unnamed("[dbo].[DF__2]")) },
		func(m *model.Model) { defaultOf(m, "[dbo].[df]", "[dbo].[t]", "[a]", "((0))") }),
	onTable("default/parentheses", func(m *model.Model) { defaultOf(m, "[dbo].[df]", "[dbo].[t]", "[a]", "((0))") },
		func(m *model.Model) { defaultOf(m, "[dbo].[df]", "[dbo].[t]", "[a]", "0") }),
	onTable("key/made-up names", func(m *model.Model) {
		key(m, "SqlPrimaryKeyConstraint", "", "[dbo].[t]", []string{"[a]"}, unnamed("[dbo].[PK__1]"))
	}, func(m *model.Model) {
		key(m, "SqlPrimaryKeyConstraint", "", "[dbo].[t]", []string{"[a]"}, unnamed("[dbo].[PK__2]"))
	}),
	onTable("key/other column", func(m *model.Model) {
		key(m, "SqlPrimaryKeyConstraint", "", "[dbo].[t]", []string{"[a]"}, unnamed("[dbo].[PK__1]"))
	}, func(m *model.Model) {
		key(m, "SqlPrimaryKeyConstraint", "", "[dbo].[t]", []string{"[b]"}, unnamed("[dbo].[PK__2]"))
	}),
	onTable("key/named and not", func(m *model.Model) {
		key(m, "SqlPrimaryKeyConstraint", "[dbo].[pk]", "[dbo].[t]", []string{"[a]"})
	}, func(m *model.Model) {
		key(m, "SqlPrimaryKeyConstraint", "", "[dbo].[t]", []string{"[a]"}, unnamed("[dbo].[PK__2]"))
	}),
	onTable("key/other name", func(m *model.Model) {
		key(m, "SqlPrimaryKeyConstraint", "[dbo].[pk]", "[dbo].[t]", []string{"[a]"})
	}, func(m *model.Model) {
		key(m, "SqlPrimaryKeyConstraint", "[dbo].[pk2]", "[dbo].[t]", []string{"[a]"})
	}),
	onTable("key/unique for primary", func(m *model.Model) {
		key(m, "SqlUniqueConstraint", "[dbo].[k]", "[dbo].[t]", []string{"[a]"}, prop("IsClustered", "True"))
	}, func(m *model.Model) {
		key(m, "SqlPrimaryKeyConstraint", "[dbo].[k]", "[dbo].[t]", []string{"[a]"})
	}),
	onTable("unique/made-up names", func(m *model.Model) {
		key(m, "SqlUniqueConstraint", "", "[dbo].[t]", []string{"[a]"}, unnamed("[dbo].[UQ__1]"))
		key(m, "SqlUniqueConstraint", "", "[dbo].[t]", []string{"[b]"}, unnamed("[dbo].[UQ__2]"))
	}, func(m *model.Model) {
		key(m, "SqlUniqueConstraint", "", "[dbo].[t]", []string{"[b]"}, unnamed("[dbo].[UQ__3]"))
		key(m, "SqlUniqueConstraint", "", "[dbo].[t]", []string{"[a]"}, unnamed("[dbo].[UQ__4]"))
	}),
	onTable("unique/without a name, clustered", func(m *model.Model) {
		key(m, "SqlUniqueConstraint", "", "[dbo].[t]", []string{"[a]"}, unnamed("[dbo].[UQ__1]"), prop("IsClustered", "True"))
	}, func(m *model.Model) {
		key(m, "SqlUniqueConstraint", "", "[dbo].[t]", []string{"[a]"}, unnamed("[dbo].[UQ__4]"))
	}),
	{"object/view for a procedure", func(m *model.Model) { codeIn(m, "CREATE VIEW dbo.x AS SELECT 1 AS a") }, func(m *model.Model) { codeIn(m, "CREATE PROC dbo.x AS SELECT 1 AS a") }},
	{"object/new", func(m *model.Model) { table(m, "[dbo].[t]", "a") }, nothing},
	{"object/gone", nothing, func(m *model.Model) { table(m, "[dbo].[t]", "a") }},
	{"object/order", func(m *model.Model) { table(m, "[dbo].[a]", "a"); table(m, "[dbo].[b]", "a") }, func(m *model.Model) { table(m, "[dbo].[b]", "a"); table(m, "[dbo].[a]", "a") }},

	{"options/collation", nothing, setOption("Collation", "Latin1_General_CI_AS")},
	{"options/query store off and unsaid", nothing, setOption("QueryStoreDesiredState", "0")},
	{"options/query store on and unsaid", nothing, setOption("QueryStoreDesiredState", "2")},
	{"options/query store size", nothing, setOption("QueryStoreMaxStorageSize", "100")},
	{"options/query store capture", nothing, setOption("QueryStoreCaptureMode", "1")},
	{"options/compatibility of the platform", nothing, setOption("CompatibilityMode", "170")},
	{"options/accelerated recovery off and unsaid", nothing, setOption("IsAcceleratedDatabaseRecoveryOn", "False")},
	{"options/secondary as the primary", nothing, setOption("MaxDopForSecondary", "0")},
	{"options/secondary not as the primary", nothing, setOption("MaxDopForSecondary", "2")},

	withCase(texts("function name", "CREATE PROC dbo.p AS SELECT getdate()", "CREATE PROC dbo.p AS SELECT GETDATE()"), true),
	withCase(texts("not reserved", "CREATE PROC dbo.p AS SET NOCOUNT ON", "CREATE PROC dbo.p AS SET nocount ON"), true),
	withCase(texts("literal", proc, strings.Replace(proc, "'x'", "'X'", 1)), true),
	withCase(expressions("literal", "([a]>'x')", "([a]>'X')"), true),
	texts("quoted keyword", "CREATE PROC dbo.p AS SELECT USER", "CREATE PROC dbo.p AS SELECT [USER]"),
	{"view/columns", func(m *model.Model) { codeIn(m, "CREATE VIEW dbo.v AS SELECT 1 AS a") }, func(m *model.Model) {
		codeIn(m, "CREATE VIEW dbo.v AS SELECT 1 AS a")
		v := m.Elements[len(m.Elements)-1]
		v.Relationships = append(v.Relationships[:0:0], refs("Schema", "[dbo]"), parts("Columns", add(nil, "SqlComputedColumn", "[dbo].[v].[a]"), add(nil, "SqlComputedColumn", "[dbo].[v].[b]")))
	}},

	{"case/one sensitive", func(m *model.Model) {
		setOption("Collation", "SQL_Latin1_General_CP1_CS_AS")(m)
		m.CaseSensitive = true
		table(m, "[dbo].[t]", "a")
	},
		func(m *model.Model) { table(m, "[dbo].[T]", "a") }},
	{"case/target sensitive", func(m *model.Model) { table(m, "[dbo].[T]", "a") },
		func(m *model.Model) {
			setOption("Collation", "SQL_Latin1_General_CP1_CS_AS")(m)
			m.CaseSensitive = true
			table(m, "[dbo].[t]", "a")
		}},
	both(storage, "placement/table in a filegroup", tableWith(refs("Filegroup", "[fg]")), tableWith()),
	both(storage, "placement/table in PRIMARY", tableWith(refs("Filegroup", "[PRIMARY]")), tableWith()),
	both(storage, "placement/table on a scheme", tableWith(refs("PartitionScheme", "[ps]"), refs("PartitionColumn", "[dbo].[t].[a]")), tableWith()),
	both(storage, "placement/table on a scheme, by another column", tableWith(refs("PartitionScheme", "[ps]"), refs("PartitionColumn", "[dbo].[t].[a]")),
		tableWith(refs("PartitionScheme", "[ps]"), refs("PartitionColumn", "[dbo].[t].[b]"))),
	both(storage, "placement/index in a filegroup", indexWith(refs("Filegroup", "[fg]")), indexWith()),
	both(storage, "placement/index on a scheme", indexWith(refs("PartitionScheme", "[ps]"), refs("PartitionColumn", "[dbo].[t].[a]")), indexWith()),
	both(storage, "placement/index on a scheme, in a filegroup", indexWith(refs("PartitionScheme", "[ps]"), refs("PartitionColumn", "[dbo].[t].[a]")), indexWith(refs("Filegroup", "[fg]"))),
	both(storage, "placement/texts", tableWith(refs("FilegroupForTextImage", "[fg]")), tableWith()),
	both(storage, "compression/table", tableWith(parts("DataCompressionOptions", compression("1", "2"))), tableWith()),
	both(storage, "compression/table, none", tableWith(parts("DataCompressionOptions", compression("1", "0"))), tableWith()),
	both(storage, "compression/index", indexWith(parts("DataCompressionOptions", compression("1", "2"))), indexWith()),
	both(storage, "compression/order of partitions", tableWith(refs("PartitionScheme", "[ps]"), refs("PartitionColumn", "[dbo].[t].[a]"), parts("DataCompressionOptions", compression("1", "2"), compression("2", "1"))),
		tableWith(refs("PartitionScheme", "[ps]"), refs("PartitionColumn", "[dbo].[t].[a]"), parts("DataCompressionOptions", compression("2", "1"), compression("1", "2")))),
	both(storage, "compression/one partition", tableWith(refs("PartitionScheme", "[ps]"), refs("PartitionColumn", "[dbo].[t].[a]"), parts("DataCompressionOptions", compression("1", "2"))),
		tableWith(refs("PartitionScheme", "[ps]"), refs("PartitionColumn", "[dbo].[t].[a]"), parts("DataCompressionOptions", compression("1", "1")))),
	{"index/order of included columns", indexWith(refs("IncludedColumns", "[dbo].[t].[a]", "[dbo].[t].[b]")), indexWith(refs("IncludedColumns", "[dbo].[t].[b]", "[dbo].[t].[a]"))},
	{"index/disabled", indexWith(prop("IsDisabled", "True")), indexWith()},
	{"table/change tracking", allOf(setOption("IsChangeTrackingOn", "True"), tableWith(prop("IsChangeTrackingOn", "True"))), allOf(setOption("IsChangeTrackingOn", "True"), tableWith())},
	{"table/lock escalation", tableWith(prop("LockEscalation", "1")), tableWith()},

	both(roles, "authorizer/schema", element("SqlSchema", "[s]", refs("Authorizer", "[r1]")), element("SqlSchema", "[s]", refs("Authorizer", "[r2]"))),
	both(roles, "authorizer/role", element("SqlRole", "[s]", refs("Authorizer", "[r1]")), element("SqlRole", "[s]", refs("Authorizer", "[r2]"))),
	both(element("SqlSchema", "[s]"), "user/default schema", element("SqlUser", "[u]", prop("IsWithoutLogin", "True"), refs("DefaultSchema", "[s]")),
		element("SqlUser", "[u]", prop("IsWithoutLogin", "True"), refs("DefaultSchema", "[dbo]"))),
	{"user/new", element("SqlUser", "[u]", prop("IsWithoutLogin", "True"), refs("DefaultSchema", "[dbo]")), nothing},
	{"user/gone", nothing, element("SqlUser", "[u]", prop("IsWithoutLogin", "True"), refs("DefaultSchema", "[dbo]"))},
	{"role/new", element("SqlRole", "[r]"), nothing},
	{"role/gone", nothing, element("SqlRole", "[r]")},
	{"schema/new", element("SqlSchema", "[s]"), nothing},
	{"schema/gone", nothing, element("SqlSchema", "[s]")},
	{"login/new", element("SqlLogin", "[l]", prop("Password", "x1")), nothing},
	{"login/gone", nothing, element("SqlLogin", "[l]", prop("Password", "x1"))},
	{"login/sid", element("SqlLogin", "[l]", prop("Password", "x1"), prop("Sid", "0x01")), element("SqlLogin", "[l]", prop("Password", "x1"), prop("Sid", "0x02"))},
	{"login/password", element("SqlLogin", "[l]", prop("Password", "x1")), element("SqlLogin", "[l]", prop("Password", "x2"))},
	{"application role/new", element("SqlApplicationRole", "[r]", prop("Password", "x1")), nothing},

	onTable("trigger/order", trigger("1"), trigger("2")),
	onTable("trigger/new", trigger("0"), nothing),
	onTable("check/not trusted", func(m *model.Model) {
		check(m, "[dbo].[ck]", "[dbo].[t]", "([a]>(0))", &model.Annotation{Type: "IsNotTrustedPropertyAnnotation"})
	}, func(m *model.Model) { check(m, "[dbo].[ck]", "[dbo].[t]", "([a]>(0))") }),
	onTable("foreign key/not trusted", func(m *model.Model) {
		key(m, "SqlPrimaryKeyConstraint", "[dbo].[pk]", "[dbo].[t]", []string{"[a]"})
		add(m, "SqlForeignKeyConstraint", "[dbo].[fk]", refs("Columns", "[dbo].[t].[b]"), refs("DefiningTable", "[dbo].[t]"), refs("ForeignColumns", "[dbo].[t].[a]"), refs("ForeignTable", "[dbo].[t]"),
			&model.Annotation{Type: "IsNotTrustedPropertyAnnotation"})
	}, func(m *model.Model) {
		key(m, "SqlPrimaryKeyConstraint", "[dbo].[pk]", "[dbo].[t]", []string{"[a]"})
		add(m, "SqlForeignKeyConstraint", "[dbo].[fk]", refs("Columns", "[dbo].[t].[b]"), refs("DefiningTable", "[dbo].[t]"), refs("ForeignColumns", "[dbo].[t].[a]"), refs("ForeignTable", "[dbo].[t]"))
	}),
	{"sequence/current value", element("SqlSequence", "[dbo].[s]", refs("Schema", "[dbo]"), parts("TypeSpecifier", typed("", "[int]")), &model.Annotation{Type: "OnlinePropertyAnnotation", Name: "[CurrentValue]", Properties: []model.Property{prop("Value", "5")}}),
		element("SqlSequence", "[dbo].[s]", refs("Schema", "[dbo]"), parts("TypeSpecifier", typed("", "[int]")), &model.Annotation{Type: "OnlinePropertyAnnotation", Name: "[CurrentValue]", Properties: []model.Property{prop("Value", "6")}})},
	{"partitioning/new", storage, nothing},
	{"partitioning/gone", nothing, storage},
	onTable("edit/two options", trigger("0"), func(m *model.Model) {
		trigger("0")(m)
		e := m.Elements[len(m.Elements)-1]
		e.Properties = append(e.Properties, prop("IsDisabled", "True"))
	}),
	{"column/order, and a new one", func(m *model.Model) { table(m, "[dbo].[t]", "a", "c", "b") }, func(m *model.Model) { table(m, "[dbo].[t]", "b", "a") }},
}

// models gives the two model.xml of a case.
func (c twins) models(t testing.TB) (src, dst *model.Model) {
	t.Helper()
	b, err := oracle.ReadPart(emptyPackage, "model.xml")
	if err != nil {
		t.Fatal(err)
	}
	read := func(change func(*model.Model)) *model.Model {
		m, err := model.Read(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		change(m)
		return m
	}
	return read(c.src), read(c.dst)
}

// recordedCases is what sqlpackage makes of each case: the options that hide the difference
// one at a time, "equal" or "refused".
func recordedCases(t testing.TB) map[string]string {
	t.Helper()
	b, err := os.ReadFile("testdata/cases.txt")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for line := range strings.Lines(string(b)) {
		name, hidden, _ := strings.Cut(strings.TrimSuffix(line, "\n"), ":")
		out[name] = strings.TrimSpace(hidden)
	}
	return out
}
