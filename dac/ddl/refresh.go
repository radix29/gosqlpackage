package ddl

import (
	"slices"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// refresh has the server read a module again.
func (g *Generator) refresh(e *model.Element) ([]Statement, error) {
	b := &builder{Generator: g, element: e, afterRows: g.late[e]}
	b.add("EXECUTE sys.sp_refreshsqlmodule " + tsql.QuoteLiteral(b.name(e.Name, 2)) + ";").Action = Alter
	return b.result("refresh")
}

// Refreshes gives the modules that the server has to read again, as what they read changes: directly,
// through a synonym or through other modules. It keeps the columns of a view or function, and would
// go on giving the old ones. changes is all that is done, with what [Work.Around] gives.
//
// These are views, procedures and functions, as with Microsoft's Publish. What is bound to the schema
// has nothing to read again. A module that only the target has is left alone, since it may
// read what is no longer there, and one in Refused too: it can have a signature, which the
// server would drop without a word.
//
// Without all, these are only the views and inline functions that were read again while a column of a table had another type.
func (w Work) Refreshes(changes []Change, all bool) []Change {
	g := w.Source
	isChanged := map[*model.Element]bool{}
	var next []*model.Element
	add := func(e *model.Element) {
		if !isChanged[e] {
			isChanged[e] = true
			next = append(next, e)
		}
	}
	for _, c := range changes {
		if s := w.Pairs[c.Target]; len(c.free) > 0 && s != nil {
			add(s)
		}
	}
	for _, c := range w.Changes {
		if !all {
			break
		}
		switch c.Source.Type {
		case "SqlTable", "SqlView", "SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction", "SqlSynonym":
			// Or something else had its name.
			if c.Target != nil || slices.ContainsFunc(w.Target.index.Named(c.Source.Name), func(e *model.Element) bool { return slices.Contains(objects, e.Type) }) {
				add(c.Source)
			}
		}
	}
	if len(next) == 0 {
		return nil
	}
	readers := map[*model.Element][]*model.Element{}
	for _, e := range g.elements {
		if isRefreshed(e) {
			for _, x := range g.reads(e) {
				readers[x] = append(readers[x], e)
			}
		}
	}
	for len(next) > 0 {
		x := next[0]
		next = next[1:]
		for _, e := range readers[x] {
			add(e)
		}
	}
	busy := map[*model.Element]bool{}
	for _, c := range changes {
		busy[c.Target] = true
	}
	there := make(map[*model.Element]*model.Element, len(w.Pairs))
	for t, s := range w.Pairs {
		there[s] = t
	}
	var out []Change
	for _, e := range g.elements {
		if t := there[e]; isChanged[e] && isRefreshed(e) && (all || e.Type == "SqlView" || e.Type == "SqlInlineTableValuedFunction") && !isTrue(e, "IsSchemaBound") && t != nil && !busy[t] && w.Refused[t] == nil {
			out = append(out, Change{Source: e, Target: t, Refresh: true})
		}
	}
	return out
}

func isRefreshed(e *model.Element) bool {
	switch e.Type {
	case "SqlView", "SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction":
		return true
	}
	return false
}
