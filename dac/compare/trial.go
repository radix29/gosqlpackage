package compare

import (
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/gosmo/tsql"

	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/model"
)

// trialTable is the temporary table that an expression is put on.
const trialTable = "#gosqlpackage_expression"

// trial is a batch that puts one expression on a table of the columns that it names, and reads it back.
//
// tempdb has no function or sequence of the user. A column of the type that it gives stands in for
// each call, [x1] for dbo.Tax(a + 1), and the argument is a computed column of its own, [x1_1] AS (a + 1).
// The server writes a column and a call alike, so that the call can be put back into what it made of the rest.
type trial struct {
	of  []property
	sql string

	side    *side
	library map[string]model.DataType
	table   *model.Element
	name    func(string) string // in the form that is compared
	prefix  string              // of the names that are ours
	columns []string
	named   map[string]bool // the columns of the table that are in columns
	calls   []call

	answers map[string]string // by the name of a computed column; "" is the expression
	refused string
}

// call is one that a column stands in for.
type call struct {
	column string
	before string   // the name of the function and what follows
	args   []string // the column that has it, or the keyword that it is
	after  string
}

// library is the type of what each function and sequence of s gives, by name.
func (c *comparer) library(s *side) map[string]model.DataType {
	out := map[string]model.DataType{}
	for _, e := range s.Elements {
		relation := ""
		switch e.Type {
		case "SqlScalarFunction":
			relation = "Type"
		case "SqlSequence":
			relation = "TypeSpecifier"
		case "SqlInlineTableValuedFunction": // of a security policy: the call is all of the expression
			out[c.name(s, e.Name)] = model.DataType{Type: model.Reference{Name: "[int]", External: "BuiltIns"}}
			continue
		default:
			continue
		}
		if t, err := dataType(e, relation); err == nil {
			out[c.name(s, e.Name)] = t
		}
	}
	return out
}

func dataType(e *model.Element, relation string) (model.DataType, error) {
	r := e.Relationship(relation)
	if len(r) != 1 || r[0].Element == nil {
		return model.DataType{}, fmt.Errorf("the type of %s is not known", e.Name)
	}
	return model.View[model.DataType](r[0].Element)
}

func (c *comparer) trial(s *side, library map[string]model.DataType, e expression) (*trial, error) {
	p := &trial{of: []property{e.property}, side: s, library: library, table: e.table, prefix: "x", named: map[string]bool{},
		name: func(n string) string { return c.name(s, n) }}
	for hasName(e.table, p.prefix) || strings.Contains(strings.ToLower(e.text), p.prefix) {
		p.prefix += "_"
	}
	text, err := p.rewrite(e.text)
	if err != nil {
		return nil, err
	}
	// The line end is for a comment at the end of the text.
	own, after, from := tsql.QuoteName(p.prefix), "", ""
	switch place := e.place; {
	case place == asCheck:
		p.columns = append(p.columns, "CHECK ("+text+"\n)")
		from = "check_constraints WHERE parent_object_id"
	case place == asFilter:
		p.columns = append(p.columns, own+" int")
		after = "CREATE STATISTICS " + own + " ON " + trialTable + " (" + own + ") WHERE (" + text + "\n);\n"
		from = "stats WHERE has_filter = 1 AND object_id"
	case place == asDefault && len(p.calls) == 0: // NEWSEQUENTIALID() can be nowhere else
		typ, err := p.forColumn(e.Element)
		if err != nil {
			return nil, err
		}
		p.columns = append(p.columns, own+" "+typ+" DEFAULT ("+text+"\n)")
		from = "default_constraints WHERE parent_object_id"
	default: // a default cannot name a column
		p.columns = append(p.columns, own+" AS ("+text+"\n)")
		from = "computed_columns WHERE name = N'" + p.prefix + "' AND object_id"
	}
	definition := "definition"
	if e.place == asFilter {
		definition = "filter_definition"
	}
	const id = " = OBJECT_ID(N'tempdb.." + trialTable + "')"
	// The same text each time, apart from the rest: compiling it takes the server longer than all else.
	p.sql = "CREATE TABLE " + trialTable + " (\n" + strings.Join(p.columns, ",\n") + "\n);\n" + after +
		"EXEC sys.sp_executesql " + tsql.QuoteLiteral("SELECT N'', "+definition+" FROM tempdb.sys."+from+id+
		" UNION ALL SELECT name, definition FROM tempdb.sys.computed_columns WHERE object_id"+id) + ";"
	return p, nil
}

// hasName reports whether a column of the table begins with prefix.
func hasName(table *model.Element, prefix string) bool {
	return slices.ContainsFunc(table.Relationship("Columns"), func(n model.Entry) bool {
		return n.Element != nil && strings.HasPrefix(strings.ToLower(lastPart(n.Element.Name)), prefix)
	})
}

func lastPart(name string) string {
	parts, err := model.SplitName(name)
	if err != nil {
		return ""
	}
	return parts[len(parts)-1]
}

// rewrite puts columns in the place of the calls in an expression, and makes those that it names.
func (p *trial) rewrite(text string) (string, error) {
	calls, names, ok := module.Calls(text, func(parts []string) bool {
		_, is := p.library[p.name(model.JoinName(parts...))]
		return is && len(parts) == 2
	})
	if !ok {
		return "", errNoExpression
	}
	for _, n := range names {
		if err := p.column(n); err != nil {
			return "", err
		}
	}
	var b strings.Builder
	end := 0
	for _, x := range calls {
		name := model.JoinName(x.Parts...)
		typ, ok := p.library[p.name(name)]
		if !ok && len(x.Parts) == 1 {
			typ, ok = p.library[p.name(model.JoinName("dbo", x.Parts[0]))]
		}
		if !ok {
			return "", fmt.Errorf("the sequence %s is not in the model", name)
		}
		c := call{column: fmt.Sprintf("%s%d", p.prefix, len(p.calls)+1), before: "NEXT VALUE FOR " + name}
		if !x.Sequence {
			c.before, c.after = name+"(", ")"
		}
		at := len(p.calls)
		p.calls = append(p.calls, c)
		declared, err := p.declare(typ, "")
		if err != nil {
			return "", err
		}
		p.columns = append(p.columns, tsql.QuoteName(c.column)+" "+declared)
		for i, a := range x.Args {
			if word := strings.ToUpper(strings.TrimSpace(a)); word == "DEFAULT" || word == "NULL" {
				c.args = append(c.args, word)
				continue
			}
			arg, err := p.rewrite(a)
			if err != nil {
				return "", err
			}
			column := tsql.QuoteName(fmt.Sprintf("%s_%d", c.column, i+1))
			p.columns = append(p.columns, column+" AS ("+arg+"\n)")
			c.args = append(c.args, column)
		}
		p.calls[at] = c
		b.WriteString(text[end:x.Start] + tsql.QuoteName(c.column))
		end = x.End
	}
	return b.String() + text[end:], nil
}

// column makes the column of a name, if the table has one: the name can be a keyword too.
func (p *trial) column(name string) error {
	for _, n := range p.table.Relationship("Columns") {
		e := n.Element
		if e == nil {
			continue
		}
		own := lastPart(e.Name)
		if k := p.name(model.JoinName(own)); k != p.name(model.JoinName(name)) {
			continue
		} else if p.named[k] {
			return nil
		} else {
			p.named[k] = true
		}
		own = tsql.QuoteName(own)
		if s := e.Property("ExpressionScript"); s != nil {
			text, err := p.rewrite(s.Value)
			if err != nil {
				return err
			}
			if v := e.Property("IsPersisted"); v != nil && strings.EqualFold(v.Value, "true") {
				p.columns = append(p.columns, own+" AS ("+text+"\n) PERSISTED")
			} else {
				p.columns = append(p.columns, own+" AS ("+text+"\n)")
			}
			return nil
		}
		typ, err := p.columnType(e)
		if err != nil {
			return err
		}
		p.columns = append(p.columns, own+" "+typ)
		return nil
	}
	return nil
}

func (p *trial) columnType(e *model.Element) (string, error) {
	t, err := dataType(e, "TypeSpecifier")
	if err != nil {
		return "", err
	}
	collation := ""
	if c := e.Property("Collation"); c != nil {
		collation = c.Value
	}
	return p.declare(t, collation)
}

// forColumn is the type of the column that a default is for.
func (p *trial) forColumn(e *model.Element) (string, error) {
	r := e.Relationship("ForColumn")
	for _, n := range p.table.Relationship("Columns") {
		if len(r) == 1 && n.Element != nil && p.name(n.Element.Name) == p.name(r[0].Name()) {
			return p.columnType(n.Element)
		}
	}
	return "", fmt.Errorf("the column of the default is not in %s", p.table.Name)
}

// declare writes a type: that under an alias type, and xml without its schemas, as tempdb has neither.
func (p *trial) declare(t model.DataType, collation string) (string, error) {
	t, err := p.side.index.BaseType(t)
	if err != nil {
		return "", err
	}
	name := strings.ToLower(lastPart(t.Type.Name))
	out := tsql.QuoteName(name)
	switch name {
	case "char", "nchar", "binary", "varchar", "nvarchar", "varbinary":
		switch {
		case t.IsMax:
			out += "(max)"
		case t.Length > 0:
			out += fmt.Sprintf("(%d)", t.Length)
		}
	case "decimal", "numeric":
		if t.Precision > 0 {
			out += fmt.Sprintf("(%d, %d)", t.Precision, t.Scale)
		}
	case "float":
		if t.Precision > 0 {
			out += fmt.Sprintf("(%d)", t.Precision)
		}
	case "datetime2", "datetimeoffset", "time":
		out += fmt.Sprintf("(%d)", t.Scale)
	case "vector":
		out += fmt.Sprintf("(%d)", t.Dimension)
	}
	switch name {
	case "char", "nchar", "varchar", "nvarchar", "text", "ntext", "sysname":
		// That of the database, not of tempdb: two that differ cannot be compared.
		if collation == "" {
			collation = p.side.option("Collation")
		}
		if collation != "" && !strings.ContainsFunc(collation, func(r rune) bool {
			return r != '_' && (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
		}) {
			out += " COLLATE " + collation
		}
	}
	return out, nil
}

// normal is what the server made of the expression, with the calls back in their places.
func (p *trial) normal() normalForm {
	if p.refused != "" {
		return normalForm{refused: p.refused}
	}
	text, ok := p.answers[""]
	if !ok {
		return normalForm{refused: "the catalog of tempdb does not show it"}
	}
	// An argument has only calls that come after its own.
	for _, c := range p.calls {
		args := make([]string, len(c.args))
		for i, a := range c.args {
			args[i] = a
			if !strings.HasPrefix(a, "[") {
				continue
			}
			s := p.answers[a[1:len(a)-1]]
			if !strings.HasPrefix(s, "(") || !strings.HasSuffix(s, ")") {
				return normalForm{refused: "the catalog of tempdb does not show an argument"}
			}
			args[i] = s[1 : len(s)-1] // the pair that a computed column has around it
		}
		text = strings.ReplaceAll(text, tsql.QuoteName(c.column), c.before+strings.Join(args, ",")+c.after)
	}
	return normalForm{text: text}
}
