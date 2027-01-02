package ddl

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// ErrInTheWay is that something has to be created where something else is and stays.
var ErrInTheWay = errors.New("something else is in its place")

// Change is a difference to take out of a database: an element that only Source has is
// created, one that only Target has is dropped, and one that both have is altered.
type Change struct {
	Source, Target *model.Element
	// Replace is to drop Target and create Source instead of altering it. What is on Target goes along,
	// and has to be among the changes to come back: [Work.Around] sees to it. Source is the same
	// element as Target if it is to come back as it was.
	Replace bool
	// Rebuild is to make a table anew instead of altering it, with its rows copied. All that is on the table or refers to it goes along,
	// as with Replace.
	Rebuild bool
	// Differs is the paths of what differs, as package compare has them, of an alteration.
	Differs []string
	// Columns is, of a table that is altered, what is done to columns of Target, by quoted name (in
	// lower case where names ignore it), so that what refers to them has to make way. A computed
	// column that is Gone, and in Source too, is dropped and created again. [Work.Alteration] gives it.
	Columns map[string]Touch
	// Refresh is to have the server read a module again, which does not differ itself.
	Refresh bool

	// Unchecked has a new constraint created without a look at the rows: [Generator.Validation] does that later.
	Unchecked bool
	// Advance has a new sequence go on after the value that the model has for it.
	Advance bool

	anyOrder bool // of the columns of a table
	smart    bool // Work.SmartDefaults
	// What others want of a table: see [Work.Settle].
	suspend, untrack, heap, heapXML bool

	// free is the columns whose type, or the function that they call, is replaced, as those of Columns: they let go of it first. freeScheme is
	// the same for the partition scheme of the table.
	free       map[string]bool
	freeScheme bool

	replaces *model.Element // of what Migrate makes of one with Replace: what was there before
	// These are parts of an alteration of the table Target; Source is nil. off has its versioning and change
	// tracking off, before its key or its history change. release has columns, those of released, let go of what they refer to, before that goes.
	off, release bool
	released     map[string]bool
	inline       []Change // the defaults that are created with the columns of a table
}

func (c Change) action() Action {
	switch {
	case c.Target == nil:
		return Create
	case c.Source == nil:
		return Drop
	}
	return Alter
}

func (c Change) element() *model.Element { return cmp.Or(c.Source, c.Target) }

func (c Change) String() string {
	if c.off || c.release {
		return Alter.String() + " " + label(c.element())
	}
	return c.action().String() + " " + label(c.element())
}

// Migrate gives the batches that make changes to a database that is as the model of target, in
// the order in which [Run] runs them. Both generators are for the version of that database; the
// sources are of the model of source. What [Work.Around] gives is to be among changes.
//
// The stages are those of [Generator.CreateAll]. Something is dropped as early as it can be:
// after all that rests on it, or that does so no longer once it is altered. Something is created
// after what had its name or its place, and after what it needs.
//
// What the server has no ALTER for needs Replace: [Work.Alteration] tells. Changes that wait
// for each other are a [CycleError]; one that is altered may do with Replace then.
func Migrate(source, target *Generator, changes []Change) ([]Statement, error) {
	changes = withDefaults(source, target, target.expand(changes))
	batches := make([][]Statement, len(changes))
	isDropped := func(e *model.Element) bool {
		return slices.ContainsFunc(changes, func(x Change) bool { return x.Target == e && x.action() == Drop })
	}
	// messagesOf is the message types that hold a schema collection of the target, and still do afterwards.
	messagesOf := func(x *model.Element) []*model.Element {
		if x.Type != "SqlXmlSchemaCollection" {
			return nil
		}
		return slices.DeleteFunc(slices.Clone(target.elements), func(e *model.Element) bool {
			return e.Type != "SqlMessageType" || !slices.Contains(target.related(e, "XmlSchemaCollection"), x) || slices.ContainsFunc(changes, func(c Change) bool {
				return c.Target == e && (c.Source == nil || c.differing()["XmlSchemaCollection"])
			})
		})
	}
	compressed := target.compressedTables(changes)
	rebuilt := map[string]bool{}
	var lasts [][]Statement // what comes last of tables
	var lastOf []*model.Element
	var parts []Change // of alterations of tables
	var theirs [][]Statement
	var problems, alterations []error
	for i, c := range changes {
		var err error
		switch c.action() {
		case Create:
			g := c.maker(source, target)
			if t := g.inlineIn(c.Source); t != nil && !slices.ContainsFunc(changes, func(x Change) bool { return x.Source == t && (x.Target == nil || x.Rebuild) }) {
				batches[i], err = g.addInline(t, c.Source)
				break
			}
			if xml, ok := compressed[target.tableKey(g, c.Source)]; ok && isClustered(c.Source) {
				b := &builder{Generator: g, element: c.Source, afterRows: g.late[c.Source]}
				b.spell(xml)
				b.create()
				batches[i], err = b.result("create")
				break
			}
			b := &builder{Generator: g, element: c.Source, afterRows: g.late[c.Source], unchecked: c.Unchecked}
			b.create()
			if batches[i], err = b.result("create"); err != nil {
				break
			}
			switch {
			case c.replaces != nil:
				if batches[i], err = again(source, target, c, batches[i], isDropped); err == nil {
					var more []Statement
					more, err = target.validate(c.Source, messagesOf(c.replaces), false)
					batches[i] = append(batches[i], more...)
				}
			case c.Advance && c.Source.Type == "SqlSequence":
				var more []Statement
				more, err = g.Advance(c.Source)
				batches[i] = append(batches[i], more...)
			}
		case Drop:
			if batches[i], err = target.Drop(c.Target); err == nil && slices.ContainsFunc(changes, func(x Change) bool { return x.replaces == c.Target }) {
				var first []Statement
				first, err = target.validate(c.Target, messagesOf(c.Target), true)
				batches[i] = append(first, batches[i]...)
			}
		case Alter:
			if c.Refresh {
				batches[i], err = source.refresh(c.Source)
				break
			}
			switch c.Source.Type {
			case "SqlTable":
				defaults := map[string]*model.Element{}
				for _, d := range c.inline {
					defaults[source.columnKey(nameIn(d.Source, "ForColumn"))] = d.Source
				}
				var p tableParts
				if p, err = alterTable(source, target, c, defaults, isDropped); err != nil {
					break
				}
				if len(p.last) > 0 {
					lasts, lastOf = append(lasts, p.last), append(lastOf, c.Source)
				}
				if len(p.off) > 0 {
					parts, theirs = append(parts, Change{Target: c.Target, off: true}), append(theirs, p.off)
				}
				batches[i] = p.main
				if len(p.release) > 0 {
					parts, theirs = append(parts, Change{Target: c.Target, freeScheme: c.freeScheme, released: p.released, release: true}), append(theirs, p.release)
				}
				if p.rebuilt {
					rebuilt[target.lexicon.key(c.Target.Name)] = true
				}
			case "SqlPrimaryKeyConstraint", "SqlUniqueConstraint", "SqlIndex", "SqlColumnStoreIndex":
				batches[i], err = alterIndex(source, target, c)
			case "SqlForeignKeyConstraint", "SqlCheckConstraint", "SqlEdgeConstraint":
				batches[i], err = alterConstraint(source, target, c)
			default:
				batches[i], err = alterObject(source, target, c, isDropped)
			}
			if err != nil {
				if len(batches[i]) == 0 {
					batches[i], _ = source.Create(c.Source) // for its stage
				}
				alterations, err = append(alterations, err), nil
			}
		}
		if err != nil {
			problems = append(problems, err)
		}
	}
	if len(problems) > 0 {
		return nil, errors.Join(append(problems, alterations...)...)
	}
	changes, batches = append(changes, parts...), append(batches, theirs...)
	order, from, err := orderChanges(source, target, changes, batches)
	if _, waits := errors.AsType[*CycleError](err); len(alterations) > 0 && !waits {
		return nil, errors.Join(append(alterations, err)...)
	}
	if err != nil {
		return nil, err
	}
	permissions, given, err := target.ownerPermissions(changes)
	if err != nil {
		return nil, err
	}
	onTables, err := target.tablePermissions(changes)
	if err != nil {
		return nil, err
	}
	onTables = slices.DeleteFunc(onTables, func(s Statement) bool { return given[s.Element] })
	off, err := disabledAgain(source, target, changes, rebuilt)
	if err != nil {
		return nil, err
	}
	rest := append(slices.Concat(permissions, onTables, off), inherited(source, target, changes, isDropped)...)
	bound, err := boundToRebuilt(source, target, changes, isDropped)
	if err != nil {
		return nil, err
	}
	rest = append(rest, bound...)
	from = append(from, stageNone)
	order, batches = append(order, len(batches)), append(batches, rest)
	// A table has its versions again when its keys and its history are there: and no later, as the modules that ask for them come then. One that
	// waits for another table did that.
	for k, t := range lastOf {
		of := map[string]bool{source.lexicon.key(t.Name): true}
		for _, h := range source.related(t, "TemporalSystemVersioningHistoryTable") {
			of[source.lexicon.key(h.Name)] = true
		}
		late := stageNone
		for i, c := range changes {
			for g, e := range map[*Generator]*model.Element{source: c.Source, target: c.Target} {
				if e == nil {
					continue
				}
				if on := g.indexed(e); on != nil {
					e = on
				}
				if e.Type == "SqlTable" && of[source.lexicon.key(e.Name)] {
					late = max(late, from[i])
				}
			}
		}
		order, batches, from = append(order, len(batches)), append(batches, lasts[k]), append(from, late)
	}
	return inStages(order, batches, from), nil
}

// again adds to the batches that create something in place of what c.replaces was what the file of the source does not have: the
// value that a sequence had, and what was bound to it.
func again(source, target *Generator, c Change, batches []Statement, isDropped func(*model.Element) bool) ([]Statement, error) {
	var more []Statement
	var err error
	switch c.replaces.Type {
	case "SqlSequence":
		more, err = target.Advance(c.replaces)
	case "SqlRule", "SqlDefault", "SqlUserDefinedDataType":
		more, err = boundAgain(source, target, c, isDropped)
	}
	return append(batches, more...), err
}

// withDefaults takes the new defaults of columns that are added to a table out of changes, and gives them to that.
func withDefaults(source, target *Generator, changes []Change) []Change {
	adds := map[*model.Element]map[string]int{} // by table of the source and column, the change
	for i, c := range changes {
		if c.action() != Alter || c.Source.Type != "SqlTable" || c.Source == c.Target {
			continue
		}
		columns := map[string]int{}
		for _, e := range alterationOf(source, target, c).added {
			if e.Type == "SqlSimpleColumn" {
				columns[source.columnKey(e.Name)] = i
			}
		}
		adds[c.Source] = columns
	}
	out := slices.Clone(changes)
	taken := map[int]bool{}
	for i, c := range changes {
		if c.action() != Create || c.Source.Type != "SqlDefaultConstraint" || c.Source == c.replaces || source.late[c.Source] {
			continue
		}
		endsSession := source.target.Major == 13 && !source.target.Azure && source.callsBound(c.Source)
		for _, t := range source.On(c.Source) {
			if j, ok := adds[t][source.columnKey(nameIn(c.Source, "ForColumn"))]; ok && (!endsSession || changes[j].Rebuild) {
				out[j].inline, taken[i] = append(slices.Clone(out[j].inline), c), true
			}
		}
	}
	all := out
	out = nil
	for i, c := range all {
		if !taken[i] {
			out = append(out, c)
		}
	}
	return out
}

// tableKey is the name of the table or view that e, of the model of from, is an index of.
func (g *Generator) tableKey(from *Generator, e *model.Element) string {
	if t := from.indexed(e); t != nil {
		return g.lexicon.key(t.Name)
	}
	return ""
}

// compressedTables is the tables that stay and whose rows are compressed, and whether as XML too: a
// clustered index that is created takes that over, if it does not say otherwise.
func (g *Generator) compressedTables(changes []Change) map[string]bool {
	gone := map[*model.Element]bool{}
	for _, c := range changes {
		gone[c.Target] = gone[c.Target] || c.action() == Drop || c.Rebuild
	}
	out := map[string]bool{}
	for _, e := range g.elements {
		if e.Type != "SqlTable" || gone[e] {
			continue
		}
		if data, xml := g.compressionOf(e); data || xml {
			out[g.lexicon.key(e.Name)] = xml
		}
	}
	return out
}

// maker is the generator for what c creates: that of target for what comes back as it was.
func (c Change) maker(source, target *Generator) *Generator {
	if c.isOwn() {
		return target
	}
	return source
}

// isOwn reports whether what c makes is of the target's own model.
func (c Change) isOwn() bool {
	return c.Source != nil && (c.Source == c.replaces || c.Source == c.Target)
}

// expand makes a drop and a creation of each change with Replace. What goes along with
// something else has no drop of its own.
func (g *Generator) expand(changes []Change) []Change {
	if !slices.ContainsFunc(changes, func(c Change) bool { return c.Replace }) {
		return changes
	}
	taken := map[*model.Element]bool{}
	rebuilt := map[*model.Element]bool{}
	var next []*model.Element
	for _, c := range changes {
		// What is on a table that is made anew goes with the old one, unless the table has to let go of something before.
		rebuilt[c.Target] = c.Rebuild && (len(c.free) == 0 && !c.freeScheme || inMemory(c.Target))
		if c.Target != nil && (c.Source == nil || c.Replace || rebuilt[c.Target]) && !taken[c.Target] {
			taken[c.Target] = true
			next = append(next, c.Target)
		}
	}
	with := map[*model.Element][]*model.Element{}
	for _, e := range g.elements {
		for _, x := range g.goesWith(e) {
			with[x] = append(with[x], e)
		}
	}
	for len(next) > 0 {
		x := next[0]
		next = next[1:]
		for _, e := range with[x] {
			if !taken[e] {
				taken[e] = true
				next = append(next, e)
			}
		}
	}
	// The new table can need what takes the place of something that goes, so that what is on the old one may not wait for that with it.
	inWay := func(e *model.Element) bool {
		on := g.goesWith(e)
		return slices.ContainsFunc(on, func(t *model.Element) bool { return rebuilt[t] && !inMemory(t) }) && slices.ContainsFunc(g.restsOn(e), func(x *model.Element) bool {
			return taken[x] && !slices.ContainsFunc(g.goesWith(x), func(t *model.Element) bool { return slices.Contains(on, t) })
		})
	}
	var out []Change
	for _, c := range changes {
		if !c.Replace {
			out = append(out, c)
			continue
		}
		if g.ownDrop(c.Target, taken) || inWay(c.Target) {
			out = append(out, Change{Target: c.Target})
		}
		out = append(out, Change{Source: c.Source, replaces: c.Target, Unchecked: c.Unchecked})
	}
	return out
}

// CycleError is changes that wait for each other. It is an [ErrUnsupported].
type CycleError struct{ Changes []Change }

func (e *CycleError) Error() string {
	var names []string
	for _, c := range e.Changes {
		names = append(names, c.String())
	}
	return fmt.Sprintf("ddl: %v: changes that wait for each other: %s", ErrUnsupported, strings.Join(names, ", "))
}

func (e *CycleError) Unwrap() error { return ErrUnsupported }

// addInline gives the batch that adds a key or an index to a memory-optimized table that is there.
func (g *Generator) addInline(table, e *model.Element) ([]Statement, error) {
	b := &builder{Generator: g, element: e}
	part := b.inlinePart(e)
	b.add("ALTER TABLE " + b.name(table.Name, 2) + " ADD " + part + ";")
	return b.result("create")
}

// disabledAgain disables once more the indexes that are and stay so, on a table that gets or loses
// its clustered index, or is a heap in rebuilt: the server makes the others anew then, and enables them.
func disabledAgain(source, target *Generator, changes []Change, rebuilt map[string]bool) ([]Statement, error) {
	tables := maps.Clone(rebuilt)
	for _, c := range changes {
		if c.action() == Alter {
			continue // in place of itself, or only options
		}
		for g, e := range map[*Generator]*model.Element{source: c.Source, target: c.Target} {
			if e == nil {
				continue
			}
			if t := g.indexed(e); t != nil && isClustered(e) {
				tables[target.lexicon.key(t.Name)] = true
			}
		}
	}
	if len(tables) == 0 {
		return nil, nil
	}
	at := target.byTarget(changes)
	var out []Statement
	for _, e := range target.elements {
		t := target.indexed(e)
		if _, changes := at[e]; changes || t == nil || !isTrue(e, "IsDisabled") || !tables[target.lexicon.key(t.Name)] {
			continue
		}
		all, err := target.Create(e)
		if err != nil {
			return nil, err
		}
		off, _ := part(all, func(s Statement) bool { return s.disables })
		for _, s := range off {
			s.Action = Alter
			out = append(out, s)
		}
	}
	return out, nil
}

// tablePermissions gives once more the permissions on a table and its columns that stay, where the
// server changes them with another of the same right and user, without a word. One on the table,
// granted, denied or revoked, takes away those on the columns. One revoked on a column makes that an
// exception of the one on the table, which a DENY then no longer covers.
func (g *Generator) tablePermissions(changes []Change) ([]Statement, error) {
	type right struct {
		permission  int
		table, whom string
	}
	of := func(e *model.Element) (r right, column, ok bool) {
		if e.Type != "SqlPermissionStatement" || classOf(e) != "Object" {
			return r, false, false
		}
		p, err := model.View[model.Permission](e)
		name, err2 := model.SplitName(p.SecuredObject.Name)
		if err != nil || err2 != nil || len(name) < 2 {
			return r, false, false // Create and Drop refuse it
		}
		return right{p.Permission, g.lexicon.key(name[:2]...), g.lexicon.key(p.Grantee.Name)}, len(name) == 3, true
	}
	onTable, offColumn := map[right]bool{}, map[right]bool{}
	for _, c := range changes {
		r, column, ok := of(c.element())
		switch {
		case ok && !column:
			onTable[r] = true
		case ok && c.action() == Drop:
			offColumn[r] = true
		}
	}
	if len(onTable) == 0 && len(offColumn) == 0 {
		return nil, nil
	}
	at := g.byTarget(changes)
	var stay []*model.Element
	again := map[right]bool{} // that on the table
	for _, e := range g.elements {
		if _, goes := at[e]; goes {
			continue
		}
		if r, column, ok := of(e); ok {
			stay = append(stay, e)
			again[r] = again[r] || !column && offColumn[r]
		}
	}
	var out []Statement
	for _, e := range stay {
		r, column, _ := of(e)
		if !again[r] && !(column && onTable[r]) {
			continue
		}
		s, err := g.Create(e)
		if err != nil {
			return nil, err
		}
		out = append(out, s...)
	}
	return out, nil
}
