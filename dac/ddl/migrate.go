package ddl

import (
	"cmp"
	"errors"
	"fmt"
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
	// Columns is, of a table that is altered, the names of the columns in Target that nothing may
	// refer to meanwhile, as they are dropped or get another type.
	Columns []string
	// Refresh is to have the server read a module again, which does not differ itself.
	Refresh bool

	replaces *model.Element // of what Migrate makes of one with Replace: what was there before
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

func (c Change) String() string { return c.action().String() + " " + label(c.element()) }

// Migrate gives the batches that make changes to a database that is as the model of target, in
// the order in which [Run] runs them. Both generators are for the version of that database; the
// sources are of the model of source. What [Work.Around] gives is to be among changes.
//
// The stages are those of [Generator.CreateAll]. Something is dropped as early as it can be:
// after all that rests on it, or that does so no longer once it is altered. Something is created
// after what had its name or its place, and after what it needs.
//
// To alter is not supported yet, other than with Replace. Changes that wait for each other are a
// [CycleError]; one that is altered may do with Replace then.
func Migrate(source, target *Generator, changes []Change) ([]Statement, error) {
	changes = target.expand(changes)
	batches := make([][]Statement, len(changes))
	var problems, alterations []error
	for i, c := range changes {
		var err error
		switch c.action() {
		case Create:
			g := c.maker(source, target)
			if t := g.inlineIn(c.Source); t != nil && !slices.ContainsFunc(changes, func(x Change) bool { return x.Source == t && x.Target == nil }) {
				batches[i], err = g.addInline(t, c.Source)
				break
			}
			batches[i], err = g.Create(c.Source)
		case Drop:
			batches[i], err = target.Drop(c.Target)
		case Alter:
			if c.Refresh {
				batches[i], err = source.refresh(c.Source)
				break
			}
			alterations = append(alterations, fmt.Errorf("ddl: %s: %w", c, ErrUnsupported))
			batches[i], _ = source.Create(c.Source) // for its stage
		}
		if err != nil {
			problems = append(problems, err)
		}
	}
	if len(problems) > 0 {
		return nil, errors.Join(append(problems, alterations...)...)
	}
	order, from, err := orderChanges(source, target, changes, batches)
	if _, waits := errors.AsType[*CycleError](err); len(alterations) > 0 && !waits {
		return nil, errors.Join(append(alterations, err)...)
	}
	if err != nil {
		return nil, err
	}
	again, err := target.tablePermissions(changes)
	if err != nil {
		return nil, err
	}
	off, err := disabledAgain(source, target, changes)
	if err != nil {
		return nil, err
	}
	again = append(again, off...)
	return inStages(append(order, len(batches)), append(batches, again), append(from, stageNone)), nil
}

// maker is the generator for what c creates: that of target for what comes back as it was.
func (c Change) maker(source, target *Generator) *Generator {
	if c.Source != nil && c.Source == c.replaces {
		return target
	}
	return source
}

// expand makes a drop and a creation of each change with Replace. What goes along with
// something else has no drop of its own.
func (g *Generator) expand(changes []Change) []Change {
	if !slices.ContainsFunc(changes, func(c Change) bool { return c.Replace }) {
		return changes
	}
	taken := map[*model.Element]bool{}
	var next []*model.Element
	for _, c := range changes {
		if c.Target != nil && (c.Source == nil || c.Replace) && !taken[c.Target] {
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
	var out []Change
	for _, c := range changes {
		if !c.Replace {
			out = append(out, c)
			continue
		}
		if g.ownDrop(c.Target, taken) {
			out = append(out, Change{Target: c.Target})
		}
		out = append(out, Change{Source: c.Source, replaces: c.Target})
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
// its clustered index: the server makes the others anew then, and enables them.
func disabledAgain(source, target *Generator, changes []Change) ([]Statement, error) {
	tables := map[string]bool{}
	for _, c := range changes {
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
	edges, guessed = append(edges, e...), append(guessed, g...)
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
		if c.Source != c.replaces {
			after[c.Source] = i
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
	kept := func(i int) bool { return changes[i].Source != nil && changes[i].Source == changes[i].replaces }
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
	others := func(x deporder.Edge[int]) bool { return !who(at[x.From]) }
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
// with its table, whether or not it is among changes.
func (g *Generator) byTarget(changes []Change) map[*model.Element]int {
	at := map[*model.Element]int{}
	dropped := map[*model.Element]bool{}
	for i, c := range changes {
		if c.Target != nil {
			at[c.Target], dropped[c.Target] = i, c.Source == nil
		}
	}
	for again := true; again; {
		again = false
		for _, e := range g.elements {
			if _, ok := at[e]; ok {
				continue
			}
			for _, x := range g.goesWith(e) {
				if dropped[x] {
					at[e], dropped[e], again = at[x], true, true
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
			if changes[refers].action() == Alter && changes[to].action() == Alter {
				continue // in the order of the source
			}
			if changes[to].action() != Drop && changes[refers].action() != Drop {
				continue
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
	for i, c := range changes {
		if c.action() != Create {
			continue
		}
		if j, ok := at[c.replaces]; ok {
			edges = append(edges, deporder.Edge[int]{From: i, To: j, Bound: true})
		}
		maker := c.maker(source, target)
		if t := maker.indexed(c.Source); t != nil && c.Source.Type != "SqlStatistic" {
			for _, e := range target.index.Named(t.Name) {
				for _, k := range target.clustered[e] {
					if _, changes := at[k]; !changes && isTrue(k, "IsDisabled") {
						problems = append(problems, fmt.Errorf("ddl: %s: %w: %s is disabled, and the server takes no other then", c, ErrInTheWay, label(k)))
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
					problems = append(problems, fmt.Errorf("ddl: %s: %w: %s, which stays", c, ErrInTheWay, label(e)))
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
