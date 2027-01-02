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
			if e := elements[x.From]; changes[refers].Target != e && g.changesOwner(changes[to]) && (e.Type == "SqlRoleMembership" || e.Type == "SqlPermissionStatement") {
				continue // it goes with a user, who may be the former owner, and is not in the way of another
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
	case "SqlSelectiveXmlIndex":
		if isTrue(e, "IsPrimary") {
			add("the selective XML index", nameIn(e, "Column"))
		}
	case "SqlRemoteServiceBinding":
		if p := e.Property("Service"); p != nil {
			add("the remote service binding", p.Value)
		}
	case "SqlBrokerPriority":
		remote := ""
		if p := e.Property("RemoteService"); p != nil {
			remote = p.Value
		}
		add("the broker priority", model.JoinName(nameIn(e, "Contract"), nameIn(e, "LocalService"), remote))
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
