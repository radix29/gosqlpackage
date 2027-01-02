package ddl

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// Work is what there is to do between two models, for [Work.Around] to tell what has to
// make way for it.
type Work struct {
	Source, Target *Generator
	// Changes is what is created and altered.
	Changes []Change
	// Gone is the elements that only the target has, and Wanted tells which of them are asked
	// to go.
	Gone   []*model.Element
	Wanted func(*model.Element) bool
	// Pairs is the element of the source for each of the target that both have. One of the
	// target that is left alone although it differs is not among them.
	Pairs map[*model.Element]*model.Element
	// Absent is the elements of the source that the target does not have and does not get.
	Absent map[*model.Element]bool
	// Refused is the elements of the target that cannot go, as they have something that is not
	// known here, and what.
	Refused map[*model.Element]error
	// AnyOrder is that the order of the columns of a table does not count.
	AnyOrder bool
	// SmartDefaults is to put a value of its type in place of NULL in the rows of a column that is to take none.
	SmartDefaults bool
	// Former is the names that tables of the target have before they are renamed, which the guards come before too.
	Former map[*model.Element]string
}

// Around is what [Work.Around] gives.
type Around struct {
	Drop []*model.Element // of Gone, and what goes with it but needs a statement of its own
	// Replace is what has to be dropped and created again: what is in the way of a change, and
	// what goes along with that. Each has Change.Replace, and is in Work.Changes too if it
	// differs. Of one that only the target has, both sides are that element.
	Replace []Change
	// Tables is the alterations of tables that have to do more than what is asked, for something that they refer to is replaced: a
	// function that a computed column calls, the type of a column, the partition scheme. A table that does not differ is here too.
	Tables []Change
	// Kept is what should go but stays, and why. An element of Work.Changes here cannot be
	// altered as that asks.
	Kept []Refused
}

// restorable are the types of what can be dropped and created again without losing anything but
// time. All else has rows, a value or an identity, or can only be in the way of something that does.
var restorable = map[string]bool{
	"SqlPrimaryKeyConstraint": true, "SqlUniqueConstraint": true, "SqlForeignKeyConstraint": true, "SqlCheckConstraint": true, "SqlDefaultConstraint": true, "SqlEdgeConstraint": true,
	"SqlIndex": true, "SqlColumnStoreIndex": true, "SqlXmlIndex": true, "SqlSelectiveXmlIndex": true, "SqlSpatialIndex": true, "SqlStatistic": true, "SqlFullTextIndex": true,
	"SqlView": true, "SqlProcedure": true, "SqlScalarFunction": true, "SqlInlineTableValuedFunction": true, "SqlMultiStatementTableValuedFunction": true,
	"SqlDmlTrigger": true, "SqlSecurityPolicy": true, "SqlTableType": true, "SqlPermissionStatement": true, "SqlExtendedProperty": true,
	"SqlUserDefinedDataType": true, "SqlXmlSchemaCollection": true, "SqlSynonym": true, "SqlRule": true, "SqlDefault": true,
	"SqlSequence": true, // Migrate takes it to its value
	"SqlUser":     true, "SqlRoleMembership": true, "SqlFullTextCatalog": true, "SqlSearchProperty": true, "SqlPartitionFunction": true, "SqlPartitionScheme": true,
	"SqlRemoteServiceBinding": true, "SqlBrokerPriority": true,
}

type fate uint8

const (
	stays fate = iota
	returns
	goes
)

type around struct {
	Work
	isGone  map[*model.Element]bool
	altered map[*model.Element]Change
	rests   map[*model.Element][]*model.Element // what each rests on
	resting map[*model.Element][]*model.Element // and the other way round
	along   map[*model.Element][]*model.Element // what goes with each
	users   map[column][]user                   // what refers to each column, and would hold it
	parts   map[column][]*model.Element         // the permissions and properties on each column
	tables  map[*model.Element]Change           // the alterations of tables, with what else has to go
	moved   map[*model.Element]bool             // the tables that are here for others
	stops   map[*model.Element]bool             // the tables whose versioning is off for a while
	hinder  map[*model.Element]bool             // the altered tables that cannot be, for something in the way
	why     map[*model.Element]error            // it cannot go
	cannot  map[*model.Element]error            // it cannot be created again, whatever becomes of the rest
}

// column is one of a table, by its name in the form that is compared.
type column struct {
	table *model.Element
	name  string
}

type user struct {
	*model.Element
	relationship string
}

// Around tells what has to go and what has to make way, and come back, for the changes of w.
//
// Only what is in Gone and wanted is asked to go. An element on another of Gone goes only with
// that. With an element goes what is on it. Of that, Drop has only what needs a statement of its own:
// the foreign keys, checks and defaults of a table, which can be in the way of something else,
// its full-text index, the members of a role, and what a user or role granted or others have on it.
//
// What the server would not let go as long as something else is there makes that go first, and it is
// created again afterwards if it is to stay: a foreign key around another key, or a view that is bound
// to another. So does what is on a column that an altered table wants free, and what goes along, such
// as the permissions on a view.
//
// A table is never one of these, though computed columns of one can be (Tables), and a table can be made anew, with its rows, for which
// all that is on it or refers to it has to come back. Nor is anything else that would lose what it holds, nor what could not
// be created again: because it is not supported, or what it needs is not there any more. What
// it is in the way of stays then, and is in Kept. An element in Refused stays, and so does what it
// is on, which would take it along.
func (w Work) Around() Around {
	a := newAround(w)
	var fates map[*model.Element]fate
	for again := true; again; {
		fates = a.follow()
		again = a.block(fates)
	}
	taken := make(map[*model.Element]bool, len(fates))
	for e := range fates {
		taken[e] = true
	}
	for t, c := range a.tables {
		// The last index of such a table cannot go by itself.
		taken[t] = taken[t] || c.Rebuild && inMemory(t) && a.why[t] == nil
	}
	g := w.Target
	var out Around
	for _, e := range g.elements {
		_, isAltered := a.altered[e]
		switch {
		case fates[e] == goes && g.ownDrop(e, taken):
			out.Drop = append(out.Drop, e)
		case fates[e] == returns:
			c := Change{Source: w.Pairs[e], Target: e, Replace: true}
			if c.Source == nil {
				c.Source = e
			}
			out.Replace = append(out.Replace, c)
		case fates[e] == stays && a.moved[e]:
			out.Tables = append(out.Tables, a.tables[e])
		case fates[e] == stays && a.why[e] != nil && (a.isGone[e] && w.Wanted(e) || isAltered && a.asks(e)):
			out.Kept = append(out.Kept, Refused{e, a.why[e]})
		}
	}
	return out
}

func newAround(w Work) *around {
	g := w.Target
	a := &around{Work: w, isGone: map[*model.Element]bool{}, altered: map[*model.Element]Change{},
		along: map[*model.Element][]*model.Element{}, users: map[column][]user{}, hinder: map[*model.Element]bool{}, parts: map[column][]*model.Element{}, why: map[*model.Element]error{}, cannot: map[*model.Element]error{}}
	a.rests, a.resting = g.relations()
	for _, e := range w.Gone {
		a.isGone[e] = true
	}
	for _, c := range w.Changes {
		if c.Source != nil && c.Target != nil {
			a.altered[c.Target] = c
		}
	}
	for _, e := range g.elements {
		for _, x := range g.goesWith(e) {
			a.along[x] = append(a.along[x], e)
		}
		a.onColumns(e)
	}
	var refuse func(e *model.Element, err error)
	refuse = func(e *model.Element, err error) {
		if a.why[e] != nil {
			return
		}
		a.why[e] = err
		for _, x := range g.On(e) {
			refuse(x, fmt.Errorf("%s is on it, which is not known: %w", label(e), err))
		}
	}
	for _, e := range g.elements {
		if err := w.Refused[e]; err != nil {
			refuse(e, err)
		}
	}
	for e, c := range a.altered {
		if err := a.loses(c); err != nil {
			a.why[e], a.hinder[e] = err, true
		}
	}
	for _, e := range w.Gone {
		if a.why[e] == nil && w.Wanted(e) {
			a.why[e] = errors.Join(g.buildDrop(e).problems...)
		}
	}
	return a
}

// loses is what the server would take along without a word when c is altered, and that is not known here.
func (a *around) loses(c Change) error {
	if c.Replace {
		return nil // as with a drop
	}
	g := a.Target
	switch c.Target.Type {
	case "SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction":
		return a.Refused[c.Target] // its signature
	case "SqlDmlTrigger", "SqlDatabaseDdlTrigger":
		if hasOther(c.differing(), "IsDisabled", "EventType", "InsertOrderRestriction", "UpdateOrderRestriction", "DeleteOrderRestriction") {
			return a.Refused[c.Target]
		}
	}
	isMadeAnew := c.Target.Type == "SqlContract" && c.differing()["Messages"]
	if !g.changesOwner(c) && !isMadeAnew {
		return nil
	}
	if err := a.Refused[c.Target]; err != nil {
		return err
	}
	for _, p := range g.permissionsOn(c.Target) {
		if err := errors.Join(append(g.build(p).problems, a.Refused[p])...); err != nil {
			return fmt.Errorf("%s goes with that: %w", label(p), err)
		}
	}
	return nil
}

// losesPart reports whether e, a permission or a property that only the target has, is on a column or a parameter that x,
// which is created again or made anew, does not have any more.
func (a *around) losesPart(e, x *model.Element) bool {
	s := a.Pairs[x]
	if s == nil || a.Pairs[e] != nil || e.Type != "SqlPermissionStatement" && e.Type != "SqlExtendedProperty" || !isRefreshed(x) && x.Type != "SqlTable" {
		return false
	}
	name, err := model.SplitName(nameIn(e, map[string]string{"SqlPermissionStatement": "SecuredObject", "SqlExtendedProperty": "Host"}[e.Type]))
	if err != nil || len(name) != 3 {
		return false
	}
	for _, r := range []string{"Columns", "Parameters"} {
		for _, n := range s.Relationship(r) {
			if n.Element != nil && a.Target.columnKey(n.Element.Name) == a.Target.lexicon.key(name[2]) {
				return false
			}
		}
	}
	return true
}

// onColumns notes the columns that e refers to, of tables other than itself.
func (a *around) onColumns(e *model.Element) {
	g := a.Target
	if e.Type == "SqlTable" {
		return
	}
	isPart := e.Type == "SqlPermissionStatement" || e.Type == "SqlExtendedProperty"
	g.references(e, func(relationship string, n model.Entry) {
		for _, t := range g.targets(relationship, n) {
			if p, err := model.SplitName(n.Name()); err != nil || len(p) != 3 || t.Type != "SqlTable" {
				continue
			}
			at := column{t, g.columnKey(n.Name())}
			switch {
			case isPart:
				a.parts[at] = append(a.parts[at], e)
			case holds(e, relationship, t):
				a.users[at] = append(a.users[at], user{e, relationship})
			}
		}
	})
}

// asks reports whether the alteration of e has something else make way.
func (a *around) asks(e *model.Element) bool {
	c := a.altered[e]
	return c.Replace || c.Rebuild || len(c.Columns) > 0 || a.hinder[e]
}

// stop has the versioning of a table off for a while. It gives what is bound to it, and has to go.
func (a *around) stop(t *model.Element) []*model.Element {
	if a.stops[t] {
		return nil
	}
	a.stops[t] = true
	return a.Target.boundTo(a.resting[t])
}

// freed is what has to make way for the alteration of a table.
func (a *around) freed(c Change) (out []*model.Element) {
	if c.Rebuild {
		for _, e := range slices.Concat(a.along[c.Target], a.resting[c.Target]) {
			if e.Type != "SqlTable" && !slices.Contains(out, e) { // whose history it is: its versioning is off
				out = append(out, e)
			}
		}
		return out
	}
	back := map[string]bool{}
	for _, e := range columnsOf(c.Source) {
		back[a.Target.columnKey(e.Name)] = true
	}
	for _, name := range slices.Sorted(maps.Keys(c.Columns)) {
		touch, at := c.Columns[name], column{c.Target, name}
		for _, u := range a.users[at] {
			if !touch.lets(u.Element, u.relationship) && !slices.Contains(out, u.Element) {
				out = append(out, u.Element)
			}
		}
		if touch == Gone && back[name] {
			out = append(out, a.parts[at]...)
		}
	}
	return out
}

// recompute has the table e let go of x: the computed columns that refer to it are dropped and created again, those of a type that it is
// have another for a while, and the partitions of a scheme go with the table being made anew. It reports whether that, or taking its
// versions or change tracking off for a while, is all that e has to do for x to go.
func (a *around) recompute(e, x *model.Element, fates map[*model.Element]fate) (Change, bool) {
	if e.Type != "SqlTable" || a.why[e] != nil {
		return Change{}, false
	}
	g := a.Target
	c, isAltered := a.tables[e]
	if !isAltered {
		c = Change{Source: a.Pairs[e], Target: e, anyOrder: a.AnyOrder}
		if c.Source == nil {
			c.Source = e
		}
	}
	// What the file does not say of the table: its key, and the index of its history.
	if c.Rebuild && slices.Contains(g.On(x), e) || c.Rebuild && g.indexed(x) == e {
		return c, true
	}
	if x.Type == "SqlPrimaryKeyConstraint" && slices.Contains(g.keysOf[e], x) {
		return c, !inMemory(e) && a.hasAgain(e, x, fates, func(g *Generator, t *model.Element) []*model.Element {
			return slices.DeleteFunc(slices.Clone(g.keysOf[t]), func(k *model.Element) bool { return k.Type != x.Type })
		})
	}
	if t := g.indexed(x); t != nil {
		return c, a.hasAgain(t, x, fates, func(g *Generator, t *model.Element) []*model.Element { return g.clustered[t] })
	}
	columns, free := maps.Clone(c.Columns), maps.Clone(c.free)
	if columns == nil {
		columns = map[string]Touch{}
	}
	if free == nil {
		free = map[string]bool{}
	}
	possible := true
	for _, r := range e.Relationships {
		for _, n := range r.Entries {
			refers := slices.Contains(g.targets(r.Name, n), x) && holds(e, r.Name, x)
			if n.Element != nil {
				g.references(n.Element, func(relationship string, n model.Entry) {
					refers = refers || slices.Contains(g.targets(relationship, n), x)
				})
			}
			switch {
			case !refers:
			case n.Element != nil && n.Element.Type == "SqlComputedColumn":
				k := g.columnKey(n.Element.Name)
				columns[k], free[k] = Gone, true
			case n.Element != nil && n.Element.Type == "SqlSimpleColumn" && (x.Type == "SqlUserDefinedDataType" || x.Type == "SqlXmlSchemaCollection"):
				k := g.columnKey(n.Element.Name)
				columns[k], free[k] = max(columns[k], Retyped), true
				// The views that have the column hold the type as well, until they are read again.
				possible = possible && !slices.ContainsFunc(g.viewsOn(e), func(v *model.Element) bool { return a.Refused[v] != nil })
			case r.Name == "PartitionScheme":
				c.freeScheme, c.Rebuild = true, true
			default:
				possible = false
			}
		}
	}
	c.Columns, c.free = columns, free
	from := a.Source
	if c.Source == e {
		from = g
	}
	c.Rebuild = c.Rebuild || len(alterationOf(from, g, c).reasons(c.anyOrder)) > 0
	for _, n := range e.Relationship("PartitionColumn") {
		c.freeScheme = c.freeScheme || free[g.columnKey(n.Name())]
	}
	return c, possible && !(c.Rebuild && isGraph(e))
}

func (c Change) sameTable(x Change) bool {
	return c.Rebuild == x.Rebuild && c.freeScheme == x.freeScheme && maps.Equal(c.Columns, x.Columns) && maps.Equal(c.free, x.free)
}

// hasAgain reports whether the table t has one of a kind of indexes afterwards, if x goes.
func (a *around) hasAgain(t, x *model.Element, fates map[*model.Element]fate, kind func(*Generator, *model.Element) []*model.Element) bool {
	if s := a.Pairs[t]; s != nil {
		return slices.ContainsFunc(kind(a.Source, s), func(k *model.Element) bool { return !a.Absent[k] })
	}
	return fates[x] == returns
}

// follow is what becomes of each element when all goes that may, and what has to go for it.
func (a *around) follow() map[*model.Element]fate {
	a.tables, a.moved, a.stops = map[*model.Element]Change{}, map[*model.Element]bool{}, map[*model.Element]bool{}
	for e, c := range a.altered {
		if e.Type == "SqlTable" && !c.Replace {
			a.tables[e] = c
		}
	}
	fates := map[*model.Element]fate{}
	var next []*model.Element
	take := func(e *model.Element, f fate) {
		if fates[e] < f {
			fates[e] = f
			next = append(next, e)
		}
	}
	// free takes what has to make way for an alteration of a table.
	free := func(c Change) {
		for _, e := range a.freed(c) {
			if c.Rebuild && a.losesPart(e, c.Target) {
				take(e, goes)
			} else {
				take(e, returns)
			}
		}
	}
	// stopFor is the same for the versioning of the tables whose history t is.
	stopFor := func(t *model.Element) {
		for _, e := range a.resting[t] {
			if e.Type == "SqlTable" && slices.Contains(a.Target.related(e, "TemporalSystemVersioningHistoryTable"), t) {
				for _, on := range a.stop(e) {
					take(on, returns)
				}
			}
		}
	}
	asked := map[*model.Element]bool{}
	for _, e := range a.Gone {
		asked[e] = a.why[e] == nil && a.Wanted(e)
	}
	for again := true; again; { // on something on something
		again = false
		for _, e := range a.Gone {
			if asked[e] && slices.ContainsFunc(a.Target.On(e), func(x *model.Element) bool { return a.isGone[x] && !asked[x] }) {
				asked[e], again = false, true
			}
		}
	}
	for _, e := range a.Gone {
		if asked[e] {
			take(e, goes)
		}
	}
	for _, c := range a.Changes {
		if c.Target == nil || a.why[c.Target] != nil {
			continue
		}
		if c.Replace {
			take(c.Target, returns)
		}
		free(c)
		if c.Target.Type != "SqlTable" || c.Replace {
			continue
		}
		if stopsVersions(a.Source, a.Target, c) {
			for _, e := range a.stop(c.Target) {
				take(e, returns)
			}
		}
		if c.Rebuild || alterationOf(a.Source, a.Target, c).isStructural() {
			stopFor(c.Target)
		}
	}
	for len(next) > 0 {
		x := next[0]
		next = next[1:]
		for _, e := range a.along[x] {
			if fates[x] == goes && a.Pairs[e] == nil || a.losesPart(e, x) {
				take(e, goes)
			} else {
				take(e, returns)
			}
		}
		for _, e := range a.resting[x] {
			if e.Type == "SqlMessageType" && x.Type == "SqlXmlSchemaCollection" && fates[x] == returns {
				continue // it lets go for that while: messagesOf
			}
			if !a.follows(e, x) {
				continue
			}
			c, ok := a.recompute(e, x, fates)
			if !ok {
				take(e, returns)
				continue
			}
			if isVersioned(e) && a.Target.indexed(x) != nil || isVersioned(e) && !c.sameTable(a.tables[e]) {
				for _, on := range a.stop(e) {
					take(on, returns)
				}
			}
			if !c.sameTable(a.tables[e]) {
				a.tables[e], a.moved[e] = c, true
				free(c)
				stopFor(e)
			}
		}
	}
	return fates
}

// follows reports whether e, which rests on x, has to go for that. One that is altered
// rests on it no longer, unless it does so afterwards too.
func (a *around) follows(e, x *model.Element) bool {
	c, isAltered := a.altered[e]
	if !isAltered || c.Replace {
		return true
	}
	y := a.Pairs[x] // nil for what goes for good
	return y != nil && slices.Contains(a.Source.restsOn(c.Source), y)
}

// block finds what cannot go, or not come back, and keeps what would make it go. It reports
// whether there was any.
func (a *around) block(fates map[*model.Element]fate) (found bool) {
	keep := func(x *model.Element, err error) {
		if fates[x] != stays && a.why[x] == nil {
			a.why[x], found = err, true
		}
	}
	taken := make(map[*model.Element]bool, len(fates))
	for e := range fates {
		taken[e] = true
	}
	for _, e := range a.Target.elements {
		if fates[e] == stays {
			if x := a.Target.lastIndex(e, taken); x != nil && !a.tables[e].Rebuild {
				keep(x, fmt.Errorf("%s stays, which needs an index such as this", label(e)))
			}
			continue
		}
		err := a.refused(e, fates)
		if err == nil {
			continue
		}
		if c, ok := a.altered[e]; ok && c.Replace {
			keep(e, err)
		}
		for _, x := range a.rests[e] {
			if fates[x] != stays && a.follows(e, x) {
				keep(x, inNeed(e, err))
			}
		}
		for t := range a.stops {
			if a.why[t] == nil && slices.Contains(a.Target.boundTo(a.resting[t]), e) {
				a.why[t], a.hinder[t], found = fmt.Errorf("its versioning cannot be off: %w", inNeed(e, err)), true, true
				for _, h := range a.Target.related(t, "TemporalSystemVersioningHistoryTable") {
					if a.why[h] == nil && a.altered[h].Target != nil {
						a.why[h], a.hinder[h] = fmt.Errorf("%s keeps its versions there: %w", label(t), a.why[t]), true
					}
				}
			}
		}
		for t, c := range a.tables {
			if a.why[t] == nil && slices.Contains(a.freed(c), e) {
				what := "its columns " + strings.Join(slices.Sorted(maps.Keys(c.Columns)), ", ") + " cannot change"
				if c.Rebuild {
					what = "it cannot be made anew"
				}
				a.why[t], found = fmt.Errorf("%s: %w", what, inNeed(e, err)), true
			}
		}
	}
	for _, e := range a.Target.elements { // the less telling reason
		if fates[e] == stays {
			continue
		}
		if err := a.refused(e, fates); err != nil {
			for _, x := range a.Target.goesWith(e) {
				keep(x, fmt.Errorf("%s would go with it: %w", label(e), err))
			}
		}
	}
	return found
}

// errNeedsIt is the plain reason: something holds on to it, and has to.
var errNeedsIt = errors.New("it cannot be created again")

func inNeed(e *model.Element, err error) error {
	if err == errNeedsIt {
		return fmt.Errorf("%s stays, which needs it", label(e))
	}
	return fmt.Errorf("%s stays, which needs it: %w", label(e), err)
}

// refused is why e cannot go, or cannot come back.
func (a *around) refused(e *model.Element, fates map[*model.Element]fate) error {
	switch {
	case a.why[e] != nil:
		return a.why[e]
	case fates[e] == goes:
		return nil
	}
	err, known := a.cannot[e]
	if !known {
		err = a.unsupported(e)
		a.cannot[e] = err
	}
	if err != nil {
		return err
	}
	if t := a.Target.indexed(e); t != nil && e.Type != "SqlStatistic" {
		for _, k := range a.Target.clustered[t] {
			if fates[k] == stays && isTrue(k, "IsDisabled") {
				return fmt.Errorf("%w: %s is disabled, and the server takes no other index then", errNeedsIt, label(k))
			}
		}
	}
	if s := a.Pairs[e]; s != nil {
		if !a.complete(s, fates) {
			return errNeedsIt
		}
		return nil
	}
	for _, x := range a.rests[e] {
		if fates[x] == goes || e.Type == "SqlPermissionStatement" && a.altered[x].Source != nil && !isTrue(a.altered[x].Source, "IsWithGrantOption") {
			return errNeedsIt
		}
	}
	if a.losesColumn(e) {
		return errNeedsIt
	}
	return nil
}

// losesColumn reports whether e, which only the target has, refers to a column that is dropped for good.
func (a *around) losesColumn(e *model.Element) (loses bool) {
	if len(a.tables) == 0 {
		return false
	}
	a.Target.references(e, func(relationship string, n model.Entry) {
		for _, t := range a.Target.targets(relationship, n) {
			c, ok := a.tables[t]
			name, err := model.SplitName(n.Name())
			if !ok || err != nil || len(name) != 3 || c.Columns[a.Target.columnKey(n.Name())] != Gone {
				continue
			}
			loses = loses || !slices.ContainsFunc(columnsOf(c.Source), func(s *model.Element) bool { return a.Target.columnKey(s.Name) == a.Target.columnKey(n.Name()) })
		}
	})
	return loses
}

// unsupported is why e cannot be dropped or created again at all.
func (a *around) unsupported(e *model.Element) error {
	if !restorable[e.Type] {
		return errNeedsIt
	}
	if v := a.Target.circle(e); v != nil {
		return fmt.Errorf("%w: it and %s read each other", errNeedsIt, label(v))
	}
	b := a.Target.buildDrop(e)
	if s := a.Pairs[e]; s != nil {
		return errors.Join(append(b.problems, a.Source.build(s).problems...)...)
	}
	return errors.Join(append(b.problems, a.Target.build(e).problems...)...)
}

// circle is a view or an inline function that e reads and that reads e, if need be through others; e can be
// one itself. The server binds it at once, so that once e is gone it is an error to read it, and e cannot be created.
func (g *Generator) circle(e *model.Element) *model.Element {
	if !isRefreshed(e) {
		return nil
	}
	reach := func(from *model.Element) map[*model.Element]bool {
		seen := map[*model.Element]bool{}
		next := []*model.Element{from}
		for len(next) > 0 {
			x := next[0]
			next = next[1:]
			for _, y := range g.reads(x) {
				if isRefreshed(y) && !seen[y] && y != x { // a function reads its own parameters
					seen[y] = true
					next = append(next, y)
				}
			}
		}
		return seen
	}
	all := reach(e)
	if !all[e] {
		return nil
	}
	for _, x := range g.elements {
		if all[x] && (x.Type == "SqlView" || x.Type == "SqlInlineTableValuedFunction") && reach(x)[e] {
			return x
		}
	}
	return nil
}

// complete reports whether the database will have what s, an element of the source, needs.
func (a *around) complete(s *model.Element, fates map[*model.Element]fate) bool {
	all := true
	a.Source.references(s, func(relationship string, n model.Entry) {
		found := a.Source.targets(relationship, n)
		for _, x := range found {
			all = all && !(a.Absent[x] && isBound(s, relationship, x))
		}
		if len(found) > 0 {
			return
		}
		for _, x := range a.Target.targets(relationship, n) { // the source is without it
			all = all && !(fates[x] == goes && isBound(s, relationship, x))
		}
	})
	// What the file does not say.
	if s.Type == "SqlForeignKeyConstraint" {
		for _, t := range a.Source.related(s, "ForeignTable") {
			all = all && slices.ContainsFunc(a.Source.keysOf[t], func(k *model.Element) bool { return !a.Absent[k] && sameColumns(s, k) })
		}
	}
	if a.Source.needsClustered(s) {
		all = all && slices.ContainsFunc(a.Source.clustered[a.Source.indexed(s)], func(k *model.Element) bool { return !a.Absent[k] && k != s })
	}
	return all
}
