package ddl

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/radix29/gosmo/deporder"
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
				batches[i], err = again(source, target, c, batches[i], isDropped)
			case c.Advance && c.Source.Type == "SqlSequence":
				var more []Statement
				more, err = g.Advance(c.Source)
				batches[i] = append(batches[i], more...)
			}
		case Drop:
			batches[i], err = target.Drop(c.Target)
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

// orderChanges sorts the indexes of changes, and gives the stage before which each cannot be.
func orderChanges(source, target *Generator, changes []Change, batches [][]Statement) (order []int, from []stage, err error) {
	edges, guessed, err := source.sourceNeeds(changes, batches)
	if err != nil {
		return nil, nil, err
	}
	e, g := target.targetNeeds(changes)
	edges, guessed = slices.Concat(edges, e, target.releaseNeeds(changes), target.offNeeds(changes), target.ownerNeeds(changes)), append(guessed, g...)
	if e, g, err = target.keptNeeds(changes, batches); err != nil {
		return nil, nil, err
	}
	edges, guessed = append(edges, e...), append(guessed, g...)
	if e, err = inTheWay(source, target, changes); err != nil {
		return nil, nil, err
	}
	edges = append(edges, e...)

	compare := func(a, b int) int {
		x, y := changes[a], changes[b]
		dropX, dropY := x.action() == Drop, y.action() == Drop
		switch {
		case dropX && dropY:
			return cmp.Or(cmp.Compare(rank(y.Target), rank(x.Target)), cmp.Compare(a, b))
		case dropX:
			return -1
		case dropY:
			return 1
		}
		return cmp.Or(cmp.Compare(rank(x.Source), rank(y.Source)), cmp.Compare(a, b))
	}
	order, cycle, err := sortByNeeds(len(changes), compare, edges, guessed)
	if cycle != nil {
		waits := &CycleError{}
		for _, i := range cycle {
			waits.Changes = append(waits.Changes, changes[i])
		}
		return nil, nil, waits
	}
	if err != nil {
		return nil, nil, err
	}
	return order, stagesFrom(order, edges, changes, batches), nil
}

// sourceNeeds is what those that are created or altered need of each other.
func (g *Generator) sourceNeeds(changes []Change, batches [][]Statement) (edges, guessed []deporder.Edge[int], err error) {
	after := map[*model.Element]int{}
	kept := map[int]bool{}
	for i, c := range changes {
		if c.Source == nil {
			continue
		}
		if !c.isOwn() {
			after[c.Source] = i
			for _, d := range c.inline {
				after[d.Source] = i
			}
			continue
		}
		// It comes back as it was, but what is of the source can need it by its name.
		kept[i] = true
		for _, e := range g.index.Named(c.Source.Name) {
			if e.Type == c.Source.Type && g.isTop[e] {
				after[e] = i
			}
		}
	}
	return g.needsAfter(after, func(i int) bool { return !kept[i] }, changes, batches)
}

// keptNeeds is the same for those that only the target has and that come back.
func (g *Generator) keptNeeds(changes []Change, batches [][]Statement) (edges, guessed []deporder.Edge[int], err error) {
	kept := func(i int) bool { return changes[i].isOwn() }
	after := map[*model.Element]int{}
	some := false
	for i, c := range changes {
		switch some = some || kept(i); {
		case c.replaces != nil:
			after[c.replaces] = i
		case c.Source != nil && c.Target != nil:
			after[c.Target] = i
		}
	}
	if !some {
		return nil, nil, nil
	}
	return g.needsAfter(after, kept, changes, batches)
}

// needsAfter is what the changes of who need of the others, where after is the change that makes an
// element of the model of g what it is to be.
func (g *Generator) needsAfter(after map[*model.Element]int, who func(int) bool, changes []Change, batches [][]Statement) (edges, guessed []deporder.Edge[int], err error) {
	var elements []*model.Element
	var at []int
	var theirs [][]Statement
	for _, e := range g.elements {
		if i, ok := after[e]; ok {
			elements, at, theirs = append(elements, e), append(at, i), append(theirs, batches[i])
		}
	}
	edges, guessed = g.needs(elements, isBound)
	others := func(x deporder.Edge[int]) bool { return !who(at[x.From]) || at[x.From] == at[x.To] }
	edges, guessed = slices.DeleteFunc(edges, others), slices.DeleteFunc(guessed, others)
	// What is only refreshed is there all the time.
	early := slices.DeleteFunc(slices.Clone(edges), func(x deporder.Edge[int]) bool { return changes[at[x.To]].Refresh })
	if err := checkEarly(early, elements, theirs); err != nil {
		return nil, nil, err
	}
	for _, all := range [][]deporder.Edge[int]{edges, guessed} {
		for i := range all {
			all[i].From, all[i].To = at[all[i].From], at[all[i].To]
		}
	}
	return edges, guessed, nil
}

// byTarget is the change that each element of the model of g changes or goes with: an index goes
// with its table, whether or not it is among changes, also when that is made anew.
func (g *Generator) byTarget(changes []Change) map[*model.Element]int {
	at := map[*model.Element]int{}
	takes := map[*model.Element]int{} // the change that takes along what is on it
	for i, c := range changes {
		if c.Target == nil || c.off {
			continue
		}
		at[c.Target] = i // that is the last
		if c.Source == nil && !c.release || c.Rebuild {
			takes[c.Target] = i
		}
	}
	for again := true; again; {
		again = false
		for _, e := range g.elements {
			if _, ok := at[e]; ok {
				continue
			}
			for _, x := range g.goesWith(e) {
				if i, ok := takes[x]; ok {
					at[e], takes[e], again = i, i, true
					break
				}
			}
		}
	}
	return at
}

// targetNeeds is what has to go, or to be altered, before something can be dropped or altered: all
// that refers to it in the model of g.
func (g *Generator) targetNeeds(changes []Change) (edges, guessed []deporder.Edge[int]) {
	at := g.byTarget(changes)
	var elements []*model.Element
	for _, e := range g.elements {
		if _, ok := at[e]; ok {
			elements = append(elements, e)
		}
	}
	turn := func(all []deporder.Edge[int]) (out []deporder.Edge[int]) {
		for _, x := range all {
			refers, to := at[elements[x.From]], at[elements[x.To]]
			if changes[refers].Refresh || changes[to].Refresh {
				continue // it refers to the same before and after
			}
			if changes[refers].Target == changes[to].Target && (changes[refers].release || changes[to].release) {
				continue // of a table that is made anew: releaseNeeds
			}
			if changes[refers].action() == Alter && changes[to].action() == Alter {
				continue // in the order of the source
			}
			if changes[to].action() != Drop && changes[refers].action() != Drop {
				continue
			}
			if changes[to].release && changes[refers].action() != Drop {
				continue // it is not on a column that goes: that would have been replaced
			}
			out = append(out, deporder.Edge[int]{From: to, To: refers, Bound: x.Bound})
		}
		return out
	}
	all, names := g.needs(elements, holds)
	index := make(map[*model.Element]int, len(elements))
	for i, e := range elements {
		index[e] = i
	}
	connects := map[*model.Element]int{} // by user
	for i, e := range elements {
		if p := e.Property("Permission"); e.Type == "SqlPermissionStatement" && p != nil && p.Value == fmt.Sprint(permissionConnect) {
			for _, u := range g.related(e, "Grantee") {
				connects[u] = i
			}
		}
	}
	for i, e := range elements {
		var to []*model.Element
		switch e.Type { // needs leaves out what has a stage of its own
		case "SqlPermissionStatement":
			to = append(append(g.On(e), g.related(e, "Grantee")...), g.grantor(e)...)
		case "SqlExtendedProperty":
			to = g.On(e)
		}
		for _, x := range to {
			if j, ok := index[x]; ok {
				all = append(all, deporder.Edge[int]{From: i, To: j, Bound: true})
			}
		}
		if e.Type != "SqlPermissionStatement" {
			continue
		}
		for _, x := range g.options(e) {
			// Revoked before it, that takes e along, and the server finds no grant of e's grantor then.
			if j, ok := index[x]; ok {
				all = append(all, deporder.Edge[int]{From: i, To: j})
			}
		}
		for _, u := range g.grantor(e) {
			// REVOKE … AS u wants u to have access to the database.
			if j, ok := connects[u]; ok && j != i {
				all = append(all, deporder.Edge[int]{From: i, To: j, Bound: true})
			}
		}
	}
	return turn(all), turn(names)
}

// releaseNeeds is the order of the two parts of an alteration of a table: what a column refers to that stays, or goes
// only later, is dropped after the second, when that has another type.
func (g *Generator) releaseNeeds(changes []Change) (edges []deporder.Edge[int]) {
	main := map[*model.Element]int{}
	for i, c := range changes {
		if c.Target != nil && c.action() == Alter {
			main[c.Target] = i
		}
	}
	at := map[*model.Element]int{}
	for i, c := range changes {
		if c.Target != nil && c.action() == Drop && !c.release && !c.off {
			at[c.Target] = i
		}
	}
	for i, c := range changes {
		if !c.release {
			continue
		}
		j := main[c.Target]
		edges = append(edges, deporder.Edge[int]{From: j, To: i, Bound: true})
		wait := func(relationship string, n model.Entry) {
			for _, x := range g.targets(relationship, n) {
				if k, ok := at[x]; ok && x != c.Target && holds(c.Target, relationship, x) {
					edges = append(edges, deporder.Edge[int]{From: k, To: j, Bound: true})
				}
			}
		}
		for _, r := range c.Target.Relationships {
			for _, n := range r.Entries {
				switch {
				case n.Element == nil:
					if r.Name != "PartitionScheme" || !c.freeScheme {
						wait(r.Name, n)
					}
				case r.Name != "Columns" || !c.released[g.columnKey(n.Element.Name)]:
					g.references(n.Element, wait)
				}
			}
		}
	}
	return edges
}

// boundTo is the modules and security policies among resting, which is what rests on a table, that are bound
// to it. As long as one is there, its versioning cannot be taken off (3729).
func (g *Generator) boundTo(resting []*model.Element) []*model.Element {
	return slices.DeleteFunc(slices.Clone(resting), func(e *model.Element) bool {
		return e.Type != "SqlSecurityPolicy" && !isTrue(e, "IsSchemaBound")
	})
}

// offNeeds has the versioning and change tracking of a table off after what is bound to it goes, and before the rest of its
// alteration, that of its history, and the drop of its key or its history's index.
func (g *Generator) offNeeds(changes []Change) (edges []deporder.Edge[int]) {
	for i, c := range changes {
		if !c.off && !(c.Target != nil && c.action() == Drop && !c.release && isVersioned(c.Target)) { // or it goes as a whole
			continue
		}
		history := g.related(c.Target, "TemporalSystemVersioningHistoryTable")
		for j, x := range changes {
			if x.Target == nil || j == i || x.off {
				continue
			}
			t := g.indexed(x.Target)
			switch {
			case !c.off:
				if x.action() == Drop && t != nil && slices.Contains(history, t) {
					edges = append(edges, deporder.Edge[int]{From: j, To: i, Bound: true})
				}
			case x.Target == c.Target, slices.Contains(history, x.Target), x.action() == Drop && t != nil && (t == c.Target || slices.Contains(history, t)):
				edges = append(edges, deporder.Edge[int]{From: j, To: i, Bound: true})
			case x.action() == Drop && len(g.boundTo([]*model.Element{x.Target})) > 0 && slices.Contains(g.restsOn(x.Target), c.Target):
				edges = append(edges, deporder.Edge[int]{From: i, To: j, Bound: true})
			}
		}
	}
	return edges
}

// objects are the types whose names have to differ from each other's in a schema.
var objects = []string{"SqlTable", "SqlView", "SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction", "SqlDmlTrigger",
	"SqlSequence", "SqlSynonym", "SqlRule", "SqlDefault", "SqlSecurityPolicy", "SqlQueue", "SqlAggregate", "SqlPrimaryKeyConstraint", "SqlUniqueConstraint", "SqlForeignKeyConstraint",
	"SqlCheckConstraint", "SqlDefaultConstraint", "SqlEdgeConstraint"}

type place struct{ what, name string }

// places is what only one element can have at a time, and e has: its name, among the types that
// share their names, and that of a clustered index, a primary key, a full-text index of a table or
// the default of a column.
func (g *Generator) places(e *model.Element, fold bool) []place {
	var out []place
	add := func(what, name string) {
		if fold {
			name = strings.ToLower(name)
		}
		out = append(out, place{what, name})
	}
	kind := e.Type
	switch {
	case slices.Contains(objects, e.Type):
		kind = "object"
	case slices.Contains(principals, e.Type):
		kind = "principal"
	case e.Type == "SqlUserDefinedDataType" || e.Type == "SqlTableType" || e.Type == "SqlUserDefinedType":
		kind = "type"
	case g.indexed(e) != nil:
		kind = "index"
	case e.Type == "SqlRoleMembership" || e.Type == "SqlFullTextIndex":
		kind = "" // without a name of its own
	}
	if name := constraintNameIn(e); kind != "" && name != "" {
		add(kind, name)
	}
	if t := g.indexed(e); t != nil {
		if isClustered(e) {
			add("the clustered index", t.Name)
		}
		if e.Type == "SqlPrimaryKeyConstraint" {
			add("the primary key", t.Name)
		}
	}
	switch e.Type {
	case "SqlFullTextIndex":
		for _, t := range g.On(e) {
			add("the full-text index", t.Name)
		}
	case "SqlDefaultConstraint":
		if n := e.Relationship("ForColumn"); len(n) == 1 {
			add("the default", n[0].Name())
		}
	}
	return out
}

// inTheWay has each that is created wait for what is dropped from its place, and refuses it
// when that is not dropped.
func inTheWay(source, target *Generator, changes []Change) ([]deporder.Edge[int], error) {
	at := target.byTarget(changes)
	fold := target.lexicon.fold
	there := map[place][]*model.Element{}
	for _, e := range target.elements {
		for _, p := range target.places(e, fold) {
			there[p] = append(there[p], e)
		}
	}
	var edges []deporder.Edge[int]
	var problems []error
	type made struct {
		Change
		i int
	}
	var all []made
	for i, c := range changes {
		if c.action() == Create {
			all = append(all, made{c, i})
		}
		for _, d := range c.inline {
			all = append(all, made{d, i})
		}
	}
	for _, c := range all {
		i := c.i
		if j, ok := at[c.replaces]; ok {
			edges = append(edges, deporder.Edge[int]{From: i, To: j, Bound: true})
		}
		maker := c.maker(source, target)
		if t := maker.indexed(c.Source); t != nil && c.Source.Type != "SqlStatistic" {
			for _, e := range target.index.Named(t.Name) {
				for _, k := range target.clustered[e] {
					if _, changes := at[k]; !changes && isTrue(k, "IsDisabled") {
						problems = append(problems, fmt.Errorf("ddl: %s: %w: %s is disabled, and the server takes no other then", c.Change, ErrInTheWay, label(k)))
					}
				}
			}
		}
		for _, p := range maker.places(c.Source, fold) {
			if _, inline := c.Source.InlineName(); inline && !strings.HasPrefix(p.what, "the ") {
				continue // the server makes up another
			}
			for _, e := range there[p] {
				j, ok := at[e]
				switch {
				case !ok:
					problems = append(problems, fmt.Errorf("ddl: %s: %w: %s, which stays", c.Change, ErrInTheWay, label(e)))
				default:
					edges = append(edges, deporder.Edge[int]{From: i, To: j, Bound: true})
				}
			}
		}
	}
	return edges, errors.Join(problems...)
}

// stagesFrom is the stage that each change has to wait for. The stages keep to what those that
// are created need of each other, but something may only be dropped once a module of a late stage
// is altered, and something else created in its place after that.
func stagesFrom(order []int, edges []deporder.Edge[int], changes []Change, batches [][]Statement) []stage {
	needs := make([][]int, len(changes))
	for _, x := range edges {
		needs[x.From] = append(needs[x.From], x.To)
	}
	from, last := make([]stage, len(changes)), make([]stage, len(changes))
	done := make([]bool, len(changes))
	for _, i := range order {
		for _, j := range needs[i] {
			switch {
			case !done[j]: // the edge was broken
			case changes[i].action() == Drop || changes[j].action() == Drop:
				from[i] = max(from[i], last[j])
			default:
				from[i] = max(from[i], from[j])
			}
		}
		last[i], done[i] = from[i], true
		for _, s := range batches[i] {
			last[i] = max(last[i], s.stageOf())
		}
	}
	return from
}
