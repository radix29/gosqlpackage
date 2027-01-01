package ddl

import (
	"errors"
	"fmt"
	"slices"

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
}

// Around is what [Work.Around] gives.
type Around struct {
	Drop []*model.Element // of Gone, and what goes with it but needs a statement of its own
	// Replace is what has to be dropped and created again: what is in the way of a change, and
	// what goes along with that. Each has Change.Replace, and is in Work.Changes too if it
	// differs. Of one that only the target has, both sides are that element.
	Replace []Change
	// Kept is what should go but stays, and why. An element of Work.Changes here cannot be
	// altered as that asks.
	Kept []Refused
}

// restorable are the types of what can be dropped and created again without losing anything but
// time. All else has rows, a value or an identity, or can only be in the way of something that does.
var restorable = map[string]bool{
	"SqlPrimaryKeyConstraint": true, "SqlUniqueConstraint": true, "SqlForeignKeyConstraint": true, "SqlCheckConstraint": true, "SqlDefaultConstraint": true, "SqlEdgeConstraint": true,
	"SqlIndex": true, "SqlColumnStoreIndex": true, "SqlXmlIndex": true, "SqlSpatialIndex": true, "SqlStatistic": true, "SqlFullTextIndex": true,
	"SqlView": true, "SqlProcedure": true, "SqlScalarFunction": true, "SqlInlineTableValuedFunction": true, "SqlMultiStatementTableValuedFunction": true,
	"SqlDmlTrigger": true, "SqlSecurityPolicy": true, "SqlTableType": true, "SqlPermissionStatement": true, "SqlExtendedProperty": true,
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
	freed   map[*model.Element][]*model.Element // what is on the columns that an altered table wants free
	why     map[*model.Element]error            // it cannot go
	cannot  map[*model.Element]error            // it cannot be created again, whatever becomes of the rest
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
// A table is never one of these, nor anything else that would lose what it holds, nor what could not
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
		case fates[e] == stays && a.why[e] != nil && (a.isGone[e] && w.Wanted(e) || isAltered && a.asks(e)):
			out.Kept = append(out.Kept, Refused{e, a.why[e]})
		}
	}
	return out
}

func newAround(w Work) *around {
	g := w.Target
	a := &around{Work: w, isGone: map[*model.Element]bool{}, altered: map[*model.Element]Change{}, rests: map[*model.Element][]*model.Element{}, resting: map[*model.Element][]*model.Element{},
		along: map[*model.Element][]*model.Element{}, freed: map[*model.Element][]*model.Element{}, why: map[*model.Element]error{}, cannot: map[*model.Element]error{}}
	for _, e := range w.Gone {
		a.isGone[e] = true
	}
	for _, c := range w.Changes {
		if c.Source != nil && c.Target != nil {
			a.altered[c.Target] = c
		}
	}
	for _, e := range g.elements {
		a.rests[e] = g.restsOn(e)
		for _, x := range a.rests[e] {
			a.resting[x] = append(a.resting[x], e)
		}
		for _, x := range g.goesWith(e) {
			a.along[x] = append(a.along[x], e)
		}
		for t := range g.onColumns(e, a.altered) {
			a.freed[t] = append(a.freed[t], e)
		}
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
	for _, e := range w.Gone {
		if a.why[e] == nil && w.Wanted(e) {
			a.why[e] = errors.Join(g.buildDrop(e).problems...)
		}
	}
	return a
}

// onColumns is the altered tables that want a column free which e refers to, other than as what is on it.
func (g *Generator) onColumns(e *model.Element, altered map[*model.Element]Change) map[*model.Element]bool {
	if len(altered) == 0 || e.Type == "SqlTable" || e.Type == "SqlPermissionStatement" || e.Type == "SqlExtendedProperty" {
		return nil
	}
	var out map[*model.Element]bool
	g.references(e, func(relationship string, n model.Entry) {
		for _, t := range g.targets(relationship, n) {
			c := altered[t]
			if len(c.Columns) == 0 || !holds(e, relationship, t) {
				continue
			}
			p, err := model.SplitName(n.Name())
			if err != nil || len(p) != 3 {
				continue
			}
			if slices.ContainsFunc(c.Columns, func(name string) bool { return g.lexicon.key(name) == g.lexicon.key(p[2]) }) {
				if out == nil {
					out = map[*model.Element]bool{}
				}
				out[t] = true
			}
		}
	})
	return out
}

// asks reports whether the alteration of e has something else make way.
func (a *around) asks(e *model.Element) bool {
	c := a.altered[e]
	return c.Replace || len(c.Columns) > 0
}

// follow is what becomes of each element when all goes that may, and what has to go for it.
func (a *around) follow() map[*model.Element]fate {
	fates := map[*model.Element]fate{}
	var next []*model.Element
	take := func(e *model.Element, f fate) {
		if fates[e] < f {
			fates[e] = f
			next = append(next, e)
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
		for _, e := range a.freed[c.Target] {
			take(e, returns)
		}
	}
	for len(next) > 0 {
		x := next[0]
		next = next[1:]
		for _, e := range a.along[x] {
			if fates[x] == goes && a.Pairs[e] == nil {
				take(e, goes)
			} else {
				take(e, returns)
			}
		}
		for _, e := range a.resting[x] {
			if a.follows(e, x) {
				take(e, returns)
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
			if x := a.Target.lastIndex(e, taken); x != nil {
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
		for t, c := range a.altered {
			if slices.Contains(a.freed[t], e) && a.why[t] == nil {
				a.why[t], found = fmt.Errorf("its columns %q cannot change: %w", c.Columns, inNeed(e, err)), true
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
		if fates[x] == goes {
			return errNeedsIt
		}
	}
	return nil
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
				if isRefreshed(y) && !seen[y] {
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
