package compare

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/gosmo/tsql"

	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/model"
)

// Normalizer is a connection to a server, such as a *sql.DB or a *sql.Conn. It needs no right but
// to connect, in any database: each expression is put on a #temp table without rows, and read
// back from the catalog of tempdb. A connection with an open transaction will not do.
//
// What is sent comes from the models. An expression goes only where T-SQL takes no more than
// one, and only if it cannot end before its closing parenthesis, so that a package from an
// untrusted place can run nothing.
type Normalizer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// property is a script of an element.
type property struct {
	*model.Element
	name string
}

// normalForm is what the server makes of an expression, in the form that is compared, or why
// it does not say.
type normalForm struct{ text, refused string }

// place is where an expression stands, which decides what may be in it and how the server writes it:
// IN stays as it is in a filter, and becomes a list of OR elsewhere.
type place uint8

const (
	asComputed place = iota + 1
	asCheck
	asDefault
	asFilter
)

// normalized are the expressions that the server rewrites. It keeps those of rules, of defaults made with
// CREATE DEFAULT and of parameters as they are.
var normalized = map[what]place{
	{"SqlCheckConstraint", "CheckExpressionScript"}:              asCheck,
	{"SqlTableTypeCheckConstraint", "CheckExpressionScript"}:     asCheck,
	{"SqlDefaultConstraint", "DefaultExpressionScript"}:          asDefault,
	{"SqlTableTypeDefaultConstraint", "DefaultExpressionScript"}: asDefault,
	{"SqlComputedColumn", "ExpressionScript"}:                    asComputed,
	{"SqlTableTypeComputedColumn", "ExpressionScript"}:           asComputed,
	{"SqlSecurityPredicate", "BodyScript"}:                       asComputed,
	{"SqlIndex", "FilterPredicate"}:                              asFilter,
	{"SqlColumnStoreIndex", "FilterPredicate"}:                   asFilter,
	{"SqlStatistic", "FilterPredicate"}:                          asFilter,
}

// expression is one that the server can be asked about.
type expression struct {
	property
	place place
	table *model.Element // a table type too
	text  string
}

// expressions are those of s, by the type they are in, its property and the table.
func (c *comparer) expressions(s *side) map[[3]string][]expression {
	out := map[[3]string][]expression{}
	var visit func(top, e *model.Element)
	visit = func(top, e *model.Element) {
		for _, p := range e.Properties {
			at := normalized[what{e.Type, p.Name}]
			if at == 0 || !p.Script {
				continue
			}
			table := top
			for _, r := range []string{"DefiningTable", "IndexedObject", "Subject", "TargetObject"} {
				if n := e.Relationship(r); len(n) == 1 {
					table = s.find(n[0].Name(), "SqlTable")
				}
			}
			if table == nil || table.Type != "SqlTable" && table.Type != "SqlTableType" {
				continue // the columns of a view and of a function: their text has them
			}
			k := [3]string{e.Type, p.Name, c.name(s, table.Name)}
			out[k] = append(out[k], expression{property{e, p.Name}, at, table, p.Value})
		}
		for _, r := range e.Relationships {
			for _, n := range r.Entries {
				if n.Element != nil {
					visit(top, n.Element)
				}
			}
		}
	}
	for _, e := range s.Elements {
		visit(e, e)
	}
	return out
}

func (s *side) find(name string, types ...string) *model.Element {
	for _, e := range s.index.Named(name) {
		if slices.Contains(types, e.Type) {
			return e
		}
	}
	return nil
}

// trialsAtOnce is how many tables one batch makes.
const trialsAtOnce = 100

// normalize asks the server about the expressions of each table that has others in the other
// model: all of one kind, as it is not known yet which belong together.
func (c *comparer) normalize(ctx context.Context, server Normalizer) error {
	source, target := c.expressions(c.source), c.expressions(c.target)
	written := func(es []expression) (out []string) {
		for _, e := range es {
			out = append(out, module.Canonical(e.text, c.fold))
		}
		slices.Sort(out)
		return out
	}
	c.normal = map[property]normalForm{}
	var trials []*trial
	asked := map[string]*trial{} // by what is sent
	ask := func(s *side, es []expression) {
		library := c.library(s)
		for _, e := range es {
			p, err := c.trial(s, library, e)
			if err != nil {
				c.normal[e.property] = normalForm{refused: err.Error()}
				continue
			}
			if was := asked[p.sql]; was != nil {
				was.of = append(was.of, e.property)
				continue
			}
			asked[p.sql] = p
			trials = append(trials, p)
		}
	}
	var fromSource, fromTarget []expression
	for k, es := range source {
		if fs := target[k]; fs != nil && !slices.Equal(written(es), written(fs)) {
			fromSource, fromTarget = append(fromSource, es...), append(fromTarget, fs...)
		}
	}
	if len(fromSource) == 0 {
		return nil
	}
	ask(c.source, fromSource)
	ask(c.target, fromTarget)
	for some := range slices.Chunk(trials, trialsAtOnce) {
		if err := run(ctx, server, some); err != nil {
			return fmt.Errorf("compare: ask the server for its form of the expressions: %w", err)
		}
		for _, p := range some {
			n := p.normal()
			if n.refused == "" {
				n.text = module.Canonical(n.text, c.fold)
			}
			for _, of := range p.of {
				c.normal[of] = n
			}
		}
	}
	return nil
}

// run makes the tables of trials and reads what became of the expressions. What the server refuses is
// an answer, and no error.
func run(ctx context.Context, server Normalizer, trials []*trial) error {
	var b strings.Builder
	for i, p := range trials {
		fmt.Fprintf(&b, "BEGIN TRY EXEC (%s) END TRY BEGIN CATCH SELECT CONVERT(nvarchar(128), NULL), ERROR_MESSAGE() END CATCH;\nSELECT %d;\n", tsql.QuoteLiteral(p.sql), i)
	}
	rows, err := server.QueryContext(ctx, b.String())
	if err != nil {
		return err
	}
	defer rows.Close()
	// The answers to a trial come before its number: an error can follow on rows.
	answers, refused := map[string]string{}, ""
	done := 0
	for {
		columns, err := rows.Columns()
		if err != nil {
			return err
		}
		for rows.Next() {
			if len(columns) == 1 {
				var i int
				if err := rows.Scan(&i); err != nil {
					return err
				}
				if i != done {
					return fmt.Errorf("answer %d in the place of %d", i, done)
				}
				trials[i].answers, trials[i].refused = answers, refused
				answers, refused = map[string]string{}, ""
				done++
				continue
			}
			var name, text sql.NullString
			if err := rows.Scan(&name, &text); err != nil {
				return err
			}
			switch {
			case !name.Valid:
				refused = text.String
			case text.Valid:
				answers[name.String] = text.String
			}
		}
		if !rows.NextResultSet() {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if done != len(trials) {
		return fmt.Errorf("%d answers to %d expressions", done, len(trials))
	}
	return nil
}

// sameNormal tells that the server would keep both as one text: it makes the same of them, or of
// one what the other is.
func (c *comparer) sameNormal(a, b *model.Element, name string) bool {
	p, q := a.Property(name), b.Property(name)
	if c.normal == nil || p == nil || q == nil {
		return false
	}
	own, other := module.Canonical(p.Value, c.fold), module.Canonical(q.Value, c.fold)
	x, okX := c.normal[property{a, name}]
	y, okY := c.normal[property{b, name}]
	okX, okY = okX && x.refused == "", okY && y.refused == ""
	return own == other || okX && okY && x.text == y.text || okX && x.text == other || okY && y.text == own
}

// doubt is why two expressions that differ may be the same to the server; empty when it says that
// they are not.
func (c *comparer) doubt(a, b *model.Element, name string) string {
	x, okX := c.normal[property{a, name}]
	y, okY := c.normal[property{b, name}]
	switch {
	case x.refused != "" || y.refused != "":
		why := x.refused
		if why == "" {
			why = y.refused
		}
		return uncertain + "; it does not take it on a #temp table: " + why
	case okX && okY:
		return ""
	}
	return uncertain
}

// doubtIn is that of the first expression in the parts of a set.
func (c *comparer) doubtIn(lists ...[]model.Entry) string {
	for _, n := range slices.Concat(lists...) {
		if n.Element == nil {
			continue
		}
		for _, p := range n.Element.Properties {
			if normalized[what{n.Element.Type, p.Name}] != 0 {
				if why := c.doubt(n.Element, n.Element, p.Name); why != "" {
					return why
				}
			}
		}
	}
	return uncertain
}

// scriptForm is how describe writes an expression.
type scriptForm uint8

const (
	asWritten scriptForm = iota
	asNormal             // as the server would, where that is known
	asKnown              // and otherwise only that there is one
)

func (c *comparer) script(e *model.Element, name, text string) string {
	if c.scripts != asWritten && normalized[what{e.Type, name}] != 0 {
		if n, ok := c.normal[property{e, name}]; ok && n.refused == "" {
			return n.text
		}
		if c.scripts == asKnown {
			return "?"
		}
	}
	return module.Canonical(text, c.fold)
}

var errNoExpression = errors.New("its quotes or parentheses do not add up")
