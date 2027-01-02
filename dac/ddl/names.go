package ddl

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// lexicon finds the objects that a text can name, by schema and name.
type lexicon struct {
	byName map[string][]*model.Element
	fold   bool // the names ignore case
}

func newLexicon(m *model.Model) lexicon {
	x := lexicon{byName: map[string][]*model.Element{}, fold: !m.CaseSensitive}
	for _, e := range m.Elements {
		switch e.Type {
		case "SqlTable", "SqlView", "SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction",
			"SqlSynonym", "SqlSequence", "SqlUserDefinedDataType", "SqlTableType", "SqlXmlSchemaCollection", "SqlQueue":
			if p, err := model.SplitName(e.Name); err == nil && len(p) == 2 {
				x.byName[x.key(p...)] = append(x.byName[x.key(p...)], e)
			}
		}
	}
	return x
}

func (x lexicon) key(parts ...string) string {
	k := model.JoinName(parts...)
	if x.fold {
		k = strings.ToLower(k)
	}
	return k
}

// named is what the text of e seems to name, for an element that has no dependency in the
// file. It has too much rather than too little: a column or an alias can have the name of
// a table. Dynamic SQL is not seen.
func (g *Generator) named(e *model.Element) []*model.Element {
	switch e.Type {
	case "SqlTable", "SqlTableType", "SqlCheckConstraint", "SqlDefaultConstraint", "SqlView", "SqlProcedure", "SqlScalarFunction",
		"SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction", "SqlDmlTrigger", "SqlSecurityPolicy":
	default:
		return nil
	}
	if hasDependencies(e) {
		return nil
	}
	schemas := []string{"dbo"}
	if p, err := model.SplitName(e.Name); err == nil && p[0] != "dbo" {
		schemas = append(schemas, p[0])
	}
	var out []*model.Element
	add := func(schema, name string) {
		for _, f := range g.lexicon.byName[g.lexicon.key(schema, name)] {
			if f != e && !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	for _, text := range scripts(e) {
		for _, name := range namesIn(text) {
			for _, s := range schemas {
				add(s, name[0])
			}
			if len(name) > 1 {
				add(name[0], name[1])
			}
		}
	}
	return g.throughSynonyms(out)
}

// hasDependencies counts those that the file could not resolve too: they tell that
// whoever wrote it looked for them.
func hasDependencies(e *model.Element) bool {
	for _, r := range e.Relationships {
		if isDependency(r.Name) && len(r.Entries) > 0 {
			return true
		}
		for _, n := range r.Entries {
			if n.Element != nil && hasDependencies(n.Element) {
				return true
			}
		}
	}
	return false
}

// scripts is the T-SQL of an element and its parts.
func scripts(e *model.Element) []string {
	var out []string
	for _, p := range e.Properties {
		if p.Script {
			out = append(out, p.Value)
		}
	}
	for _, r := range e.Relationships {
		for _, n := range r.Entries {
			if n.Element != nil {
				out = append(out, scripts(n.Element)...)
			}
		}
	}
	return out
}

// namesIn is every word in a T-SQL text, with those that dots join as one name.
func namesIn(text string) [][]string {
	var out [][]string
	var name []string
	dot := false // the last thing was a dot after a part of name
	end := func() {
		if len(name) > 0 {
			out = append(out, name)
		}
		name, dot = nil, false
	}
	part := func(s string) {
		if !dot {
			end()
		}
		name, dot = append(name, s), false
	}
	for s := range tsql.Spans(text) {
		t := text[s.Start:s.End]
		switch s.Kind {
		case tsql.SpanLineComment, tsql.SpanBlockComment: // can be between the parts
		case tsql.SpanLiteral, tsql.SpanNLiteral:
			end()
		case tsql.SpanBracketIdent, tsql.SpanQuotedIdent:
			part(tsql.UnquoteName(t))
		default:
			for t != "" {
				n := strings.IndexFunc(t, func(r rune) bool { return !isWord(r) })
				if n < 0 {
					n = len(t)
				}
				if n > 0 {
					part(t[:n])
					t = t[n:]
					continue
				}
				r, size := utf8.DecodeRuneInString(t)
				switch {
				case r == '.':
					dot = len(name) > 0 && !dot
				case !unicode.IsSpace(r):
					end()
				}
				t = t[size:]
			}
		}
	}
	end()
	return out
}

func isWord(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || strings.ContainsRune("_@#$", r)
}
