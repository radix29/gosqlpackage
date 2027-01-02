package ddl

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// Rename is another name for an object or a column of the database, or another schema for an object.
type Rename struct {
	// Element is what it is done to, and Table the table of a column. Both are of the model of the database as it is.
	Element, Table *model.Element
	// From and To are its full names. From has those that renames before this one gave to it or to its table.
	From, To string
}

func (r Rename) top() *model.Element {
	if r.Table != nil {
		return r.Table
	}
	return r.Element
}

// IsMove reports whether it is the schema that changes.
func (r Rename) IsMove() bool {
	from, err := model.SplitName(r.From)
	to, err2 := model.SplitName(r.To)
	return err == nil && err2 == nil && len(to) == 2 && from[0] != to[0]
}

// renamedAs is the kind of thing that sp_rename wants to be told. Nothing else has another name without being created again.
var renamedAs = map[string]string{
	"SqlTable": "OBJECT", "SqlView": "OBJECT", "SqlProcedure": "OBJECT", "SqlScalarFunction": "OBJECT", "SqlInlineTableValuedFunction": "OBJECT",
	"SqlMultiStatementTableValuedFunction": "OBJECT", "SqlDmlTrigger": "OBJECT", "SqlSequence": "OBJECT", "SqlSynonym": "OBJECT", "SqlSecurityPolicy": "OBJECT",
	"SqlRule": "OBJECT", "SqlDefault": "OBJECT", "SqlPrimaryKeyConstraint": "OBJECT", "SqlUniqueConstraint": "OBJECT", "SqlForeignKeyConstraint": "OBJECT",
	"SqlCheckConstraint": "OBJECT", "SqlDefaultConstraint": "OBJECT", "SqlEdgeConstraint": "OBJECT",
	"SqlIndex": "INDEX", "SqlColumnStoreIndex": "INDEX", "SqlXmlIndex": "INDEX", "SqlSpatialIndex": "INDEX", "SqlStatistic": "STATISTICS",
	"SqlUserDefinedDataType": "USERDATATYPE", "SqlTableType": "USERDATATYPE", "SqlSimpleColumn": "COLUMN",
}

// transferred is the class of what ALTER SCHEMA … TRANSFER takes. The constraints and triggers of a table go with it.
var transferred = map[string]string{
	"SqlTable": "", "SqlView": "", "SqlProcedure": "", "SqlScalarFunction": "", "SqlInlineTableValuedFunction": "", "SqlMultiStatementTableValuedFunction": "",
	"SqlSequence": "", "SqlSynonym": "", "SqlSecurityPolicy": "", "SqlRule": "", "SqlDefault": "",
	"SqlUserDefinedDataType": "TYPE::", "SqlTableType": "TYPE::", "SqlXmlSchemaCollection": "XML SCHEMA COLLECTION::",
}

// CanRename reports whether the server gives an element of a type another name, or another schema if move, as it is.
func CanRename(typ string, move bool) bool {
	if move {
		_, ok := transferred[typ]
		return ok
	}
	return renamedAs[typ] != ""
}

// Way is what [Generator.MakeWay] gives.
type Way struct {
	Statements []Statement // drop what is in the way, and then rename
	// Drop is what these drop, and what goes along with it: it has to be created again, if it is to stay.
	Drop []*model.Element
	// Named is those of Drop whose text has the old name, so that they cannot come back as they were.
	Named map[*model.Element]bool
	// Columns is the computed columns that are dropped, by table.
	Columns map[*model.Element][]*model.Element
}

// MakeWay gives the batches for renames, in their order. The server refuses to rename what a constraint, a computed column, a filter or a
// module bound to the schema names (15336, 4922, 15348): these are dropped before the first. refused is as [Work.Refused]. An object in
// another schema loses the permissions on it, without a word.
//
// It is an error if something in the way cannot go, or if the server does not take the rename.
func (g *Generator) MakeWay(renames []Rename, refused map[*model.Element]error) (*Way, error) {
	way := &Way{Named: map[*model.Element]bool{}, Columns: map[*model.Element][]*model.Element{}}
	var problems []error
	touched := map[*model.Element]map[string]Touch{} // the columns of tables
	touch := func(table *model.Element, column string, t Touch) {
		if touched[table] == nil {
			touched[table] = map[string]Touch{}
		}
		k := g.columnKey(column)
		touched[table][k] = max(touched[table][k], t)
	}
	var last []Statement
	for _, r := range renames {
		s, err := g.rename(r)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		last = append(last, s)
		if r.Table != nil {
			touch(r.Table, r.Element.Name, Renamed)
			continue
		}
		if r.Element.Type == "SqlUserDefinedDataType" || r.Element.Type == "SqlTableType" || r.Element.Type == "SqlXmlSchemaCollection" {
			continue // nothing holds the name of a type
		}
		for _, e := range g.elements {
			for _, c := range append(columnsOf(e), e) {
				names := false
				g.references(c, func(relationship string, n model.Entry) {
					names = names || e != r.Element && !Renamed.lets(e, relationship) && holds(e, relationship, r.Element) && slices.Contains(g.targets(relationship, n), r.Element)
				})
				switch {
				case !names:
				case c != e && c.Type == "SqlComputedColumn":
					touch(e, c.Name, Gone)
				case c == e && e.Type != "SqlTable":
					way.Named[e] = true
				}
			}
		}
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	for _, r := range renames {
		if r.Table == nil {
			continue
		}
		at := column{r.Table, g.columnKey(r.Element.Name)}
		a := newAround(Work{Source: g, Target: g})
		for _, u := range a.users[at] {
			if !Renamed.lets(u.Element, u.relationship) {
				way.Named[u.Element] = true
			}
		}
	}

	w := Work{Source: g, Target: g, Pairs: map[*model.Element]*model.Element{}, Absent: map[*model.Element]bool{}, Refused: refused, AnyOrder: true, Wanted: func(*model.Element) bool { return false }}
	for _, e := range g.elements {
		w.Pairs[e] = e
	}
	var around Around
	for again := true; again; {
		again = false
		w.Changes = nil
		for _, e := range g.elements {
			if way.Named[e] {
				w.Changes = append(w.Changes, Change{Source: e, Target: e, Replace: true})
			}
			if t := touched[e]; t != nil {
				c := Change{Source: e, Target: e, Columns: t, anyOrder: true}
				c.Columns = alterationOf(g, g, c).touch
				w.Changes = append(w.Changes, c)
				touched[e] = c.Columns
			}
		}
		around = w.Around()
		for _, c := range around.Tables { // that have to let go of something
			if c.Rebuild {
				return nil, fmt.Errorf("ddl: rename: %w: %s would have to be made anew for it", ErrUnsupported, label(c.Target))
			}
			for name, t := range c.Columns {
				if t != Gone {
					return nil, fmt.Errorf("ddl: rename: %w: the column %s of %s has a type that is in the way", ErrUnsupported, name, label(c.Target))
				}
				if touched[c.Target][name] != Gone {
					touch(c.Target, name, Gone)
					again = true
				}
			}
		}
	}
	for _, k := range around.Kept {
		problems = append(problems, fmt.Errorf("ddl: rename: %s: %w: %w", label(k.Element), ErrUnsupported, k.Err))
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}

	taken := map[*model.Element]bool{}
	for _, c := range around.Replace {
		taken[c.Target] = true
		way.Drop = append(way.Drop, c.Target)
	}
	// What is there once all of that is gone.
	less := *g.model
	less.Elements = nil
	pairs := map[*model.Element]*model.Element{}
	var changes []Change
	for _, e := range g.elements {
		if taken[e] {
			if g.ownDrop(e, taken) {
				changes = append(changes, Change{Target: e})
			}
			continue
		}
		var gone []*model.Element
		for _, c := range columnsOf(e) {
			if touched[e][g.columnKey(c.Name)] == Gone {
				gone = append(gone, c)
			}
		}
		if len(gone) == 0 {
			less.Elements = append(less.Elements, e)
			pairs[e] = e
			continue
		}
		way.Columns[e] = gone
		t := withoutColumns(e, gone)
		less.Elements = append(less.Elements, t)
		pairs[e] = t
		changes = append(changes, Change{Source: t, Target: e, anyOrder: true})
	}
	if len(changes) > 0 {
		w = Work{Source: New(&less, g.target), Target: g, Pairs: pairs, AnyOrder: true}
		all, err := Migrate(w.Source, g, w.Settle(changes))
		if err != nil {
			return nil, err
		}
		way.Statements = all
	}
	way.Statements = append(way.Statements, last...)

	moved := map[*model.Element]bool{}
	for _, r := range renames {
		if r.IsMove() {
			moved[r.Element] = true
		}
	}
	for _, e := range g.elements {
		if e.Type == "SqlPermissionStatement" && !taken[e] && slices.ContainsFunc(g.On(e), func(x *model.Element) bool { return moved[x] }) {
			if err := errors.Join(append(g.build(e).problems, refused[e])...); err != nil {
				problems = append(problems, fmt.Errorf("ddl: rename: %s goes with another schema: %w", label(e), err))
			}
			way.Drop = append(way.Drop, e)
		}
	}
	for e := range maps.Keys(refused) {
		if e.Type == "SqlPermissionStatement" {
			continue
		}
		if moved[e] {
			problems = append(problems, fmt.Errorf("ddl: rename: %s: %w", label(e), refused[e]))
		}
	}
	return way, errors.Join(problems...)
}

// rename is the batch for one.
func (g *Generator) rename(r Rename) (Statement, error) {
	b := &builder{Generator: g, element: r.Element}
	typ := r.Element.Type
	memory := inMemory(r.top())
	if t := g.indexed(r.Element); t != nil {
		memory = inMemory(t)
	}
	to, err := model.SplitName(r.To)
	if err != nil {
		return Statement{}, err
	}
	b.refuse(memory && r.Table != nil, "another name for a column of a memory-optimized table")
	b.refuse(memory && r.IsMove(), "another schema for a memory-optimized table")
	b.refuse(!CanRename(typ, r.IsMove()), "another name or schema for an object of this type")
	if memory {
		b.since(14, "2017", "another name for a memory-optimized table, or anything of it,")
	}
	if r.IsMove() {
		b.add("ALTER SCHEMA " + tsql.QuoteName(to[0]) + " TRANSFER " + transferred[typ] + r.From + ";")
	} else {
		b.add(fmt.Sprintf("EXEC sys.sp_rename @objname = %s, @newname = %s, @objtype = N'%s';", tsql.QuoteLiteral(r.From), tsql.QuoteLiteral(to[len(to)-1]), renamedAs[typ]))
	}
	out, err := b.result("rename")
	if err != nil {
		return Statement{}, err
	}
	out[0].Action, out[0].Rename, out[0].stage = Alter, true, stageRenames
	return out[0], nil
}

// withoutColumns is a copy of a table that does not have some of its columns.
func withoutColumns(table *model.Element, gone []*model.Element) *model.Element {
	out := *table
	out.Relationships = slices.Clone(table.Relationships)
	for i, r := range out.Relationships {
		if r.Name == "Columns" {
			out.Relationships[i].Entries = slices.DeleteFunc(slices.Clone(r.Entries), func(n model.Entry) bool { return slices.Contains(gone, n.Element) })
		}
	}
	return &out
}

func isFalse(e *model.Element, property string) bool {
	p := e.Property(property)
	return p != nil && p.Value == "False"
}
