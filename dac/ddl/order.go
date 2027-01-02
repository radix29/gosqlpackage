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

// stage is a part of the order that no dependency tells. All of one is done before the
// next begins.
type stage int

const (
	stageNone stage = iota // of a Statement that did not come from CreateAll
	stageRenames
	stageFilegroups
	stageOptions
	stageObjects

	// After the rows.
	stageTables   // periods, versioning and change tracking
	stageBindings // rules and defaults
	stageModules  // that read those tables, and what is on them; full-text indexes, and the modules that search them
	stageTriggers // and security policies, and the procedures that queues run
	stageDisable  // indexes: without its clustered index a table or view takes no other
	stagePermissions
	stageProperties
	stageLast
)

func (s Statement) stageOf() stage {
	switch {
	case s.Action == Drop:
		return stageObjects
	case s.Last:
		return stageLast
	case s.disables:
		return stageDisable
	}
	switch s.Element.Type {
	case "SqlFilegroup":
		return stageFilegroups
	case "SqlDatabaseOptions", "SqlGenericDatabaseScopedConfigurationOptions":
		return stageOptions
	case "SqlPermissionStatement":
		return stagePermissions
	case "SqlExtendedProperty":
		return stageProperties
	}
	if !s.AfterRows {
		return stageObjects
	}
	switch s.Element.Type {
	case "SqlTable":
		return stageTables
	case "SqlRule", "SqlDefault":
		return stageBindings
	case "SqlDmlTrigger", "SqlDatabaseDdlTrigger", "SqlSecurityPolicy", "SqlQueue":
		return stageTriggers
	}
	return stageModules
}

// ranks is the order of what does not depend on each other. An index comes before the
// modules, as one can name it in a hint, which the file does not tell.
var ranks = func() map[string]int {
	out := map[string]int{}
	for i, t := range []string{
		"SqlFilegroup", "SqlDatabaseOptions", "SqlGenericDatabaseScopedConfigurationOptions", "SqlLogin", "SqlUser", "SqlRole", "SqlApplicationRole", "SqlRoleMembership", "SqlSchema", "SqlPartitionFunction", "SqlPartitionScheme",
		"SqlFullTextCatalog", "SqlFullTextStopList", "SqlSearchPropertyList", "SqlSearchProperty", "SqlXmlSchemaCollection", "SqlUserDefinedDataType", "SqlRule", "SqlDefault", "SqlSequence", "SqlTable", "SqlPrimaryKeyConstraint", "SqlIndex",
		"SqlColumnStoreIndex", "SqlUniqueConstraint", "SqlXmlIndex", "SqlSelectiveXmlIndex", "SqlSpatialIndex", "SqlStatistic", "SqlFullTextIndex", "SqlDefaultConstraint", "SqlCheckConstraint",
		"SqlForeignKeyConstraint", "SqlEdgeConstraint", "SqlTableType", "SqlMessageType", "SqlContract", "SqlQueue", "SqlService", "SqlRemoteServiceBinding", "SqlBrokerPriority", "SqlRoute",
		"SqlSynonym", "SqlScalarFunction", "SqlInlineTableValuedFunction",
		"SqlMultiStatementTableValuedFunction", "SqlView", "SqlProcedure",
	} {
		out[t] = i + 1
	}
	return out
}()

func rank(e *model.Element) int {
	if r := ranks[e.Type]; r != 0 {
		return r
	}
	return len(ranks) + 1
}

// CreateAll gives the batches that create elements, all of them of the model of g, in
// the order in which [Run] runs them: first those for before the rows, then those
// that are AfterRows, and of these the ones marked Last at the end. What an element
// needs has to be among elements, or be there already.
//
// The order is that of the dependencies in the file. Where an element has none, the
// names in its text stand in for them, which can be wrong or not enough: Run tries
// again what failed.
//
// When something cannot be written there is no batch at all, and the error names every
// element in the way.
func (g *Generator) CreateAll(elements []*model.Element) ([]Statement, error) {
	batches := make([][]Statement, len(elements))
	var problems []error
	for i, e := range elements {
		var err error
		if batches[i], err = g.Create(e); err != nil {
			problems = append(problems, err)
		}
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	order, err := g.order(elements, batches)
	if err != nil {
		return nil, err
	}
	return inStages(order, batches, nil), nil
}

// inStages puts the batches, of elements in an order, one stage after the other. Those of
// an element with a stage in from come no earlier than that.
func inStages(order []int, batches [][]Statement, from []stage) []Statement {
	stages := make([][]Statement, stageLast+1)
	for _, i := range order {
		for _, s := range batches[i] {
			s.stage = s.stageOf()
			if from != nil {
				s.stage = max(s.stage, from[i])
			}
			stages[s.stage] = append(stages[s.stage], s)
		}
	}
	// What only waits for something in one of these two stages goes behind them.
	disable, rest := part(stages[stageDisable], func(s Statement) bool { return s.disables })
	slices.Reverse(disable) // the clustered index last: it disables the others
	stages[stageDisable] = append(disable, rest...)
	permissions, rest := part(stages[stagePermissions], func(s Statement) bool { return s.stageOf() == stagePermissions })
	stages[stagePermissions] = append(orderPermissions(permissions), rest...)
	return slices.Concat(stages...)
}

func part(all []Statement, is func(Statement) bool) (those, rest []Statement) {
	for _, s := range all {
		if is(s) {
			those = append(those, s)
		} else {
			rest = append(rest, s)
		}
	}
	return those, rest
}

// needs is what the elements need of each other, by their indexes: edges as the file
// tells it, guessed by the names in the texts. bound reports whether a reference cannot be
// put off: isBound or holds.
func (g *Generator) needs(elements []*model.Element, bound func(e *model.Element, relationship string, to *model.Element) bool) (edges, guessed []deporder.Edge[int]) {
	at := make(map[*model.Element]int, len(elements))
	for i, e := range elements {
		at[e] = i
	}
	need := func(from int, to *model.Element, isBound bool) {
		if i, ok := at[to]; ok {
			edges = append(edges, deporder.Edge[int]{From: from, To: i, Bound: isBound})
		}
	}

	for i, e := range elements {
		switch e.Type {
		case "SqlPermissionStatement", "SqlExtendedProperty":
			continue // their stages come after all that they are on
		}
		g.references(e, func(relationship string, n model.Entry) {
			for _, to := range g.targets(relationship, n) {
				need(i, to, bound(e, relationship, to))
			}
		})
		if on := g.indexed(e); on != nil {
			// An index of a view, and one on xml or spatial data, is refused before it.
			for _, c := range g.clustered[on] {
				need(i, c, true)
			}
		}
		if e.Type == "SqlForeignKeyConstraint" {
			// The file does not say which key it rests on.
			for _, n := range e.Relationship("ForeignTable") {
				for _, t := range g.targets("ForeignTable", n) {
					for _, k := range g.keysOf[t] {
						need(i, k, true)
					}
				}
			}
		}
		for _, to := range g.searched(e) {
			need(i, to, true)
		}
		for _, to := range g.named(e) {
			if j, ok := at[to]; ok {
				guessed = append(guessed, deporder.Edge[int]{From: i, To: j, Bound: bound(e, "Dependencies", to)})
			}
		}
	}
	return edges, guessed
}

// tooEarly reports whether the first of an edge has to be there before the rows, and what
// it needs only comes after them. A queue is given its procedure later.
func tooEarly(x deporder.Edge[int], elements []*model.Element, batches [][]Statement) bool {
	if elements[x.From].Type == "SqlQueue" && elements[x.To].Type == "SqlProcedure" {
		return false
	}
	late := func(i int) bool { return len(batches[i]) > 0 && batches[i][0].AfterRows }
	return x.Bound && late(x.To) && len(batches[x.From]) > 0 && !late(x.From)
}

// checkEarly refuses each element that has to be there before the rows, while what it needs
// only comes after them.
func checkEarly(edges []deporder.Edge[int], elements []*model.Element, batches [][]Statement) error {
	var problems []error
	for _, x := range edges {
		if tooEarly(x, elements, batches) {
			err := fmt.Errorf("ddl: create %s: %w: %s", label(elements[x.From]), ErrUnsupported, needsLate(elements[x.To]))
			if n := len(problems); n == 0 || problems[n-1].Error() != err.Error() { // each column that calls it
				problems = append(problems, err)
			}
		}
	}
	return errors.Join(problems...)
}

// order sorts the indexes of elements by what they need.
func (g *Generator) order(elements []*model.Element, batches [][]Statement) ([]int, error) {
	edges, guessed := g.needs(elements, isBound)
	if err := checkEarly(edges, elements, batches); err != nil {
		return nil, err
	}
	compare := func(a, b int) int {
		return cmp.Or(cmp.Compare(rank(elements[a]), rank(elements[b])), cmp.Compare(a, b))
	}
	order, cycle, err := sortByNeeds(len(elements), compare, edges, guessed)
	if cycle != nil {
		return nil, fmt.Errorf("ddl: %w: elements that need each other: %s", model.ErrFormat, labels(elements, cycle))
	}
	return order, err
}

func labels(elements []*model.Element, which []int) string {
	var names []string
	for _, i := range which {
		names = append(names, label(elements[i]))
	}
	return strings.Join(names, ", ")
}

// sortByNeeds sorts the numbers below n. It gives those of a cycle that cannot be broken.
func sortByNeeds(n int, compare func(a, b int) int, edges, guessed []deporder.Edge[int]) (order, cycle []int, err error) {
	nodes := make([]int, n)
	for i := range nodes {
		nodes[i] = i
	}
	order, _, err = deporder.Sort(nodes, compare, slices.Concat(edges, guessed))
	if err != nil && len(guessed) > 0 {
		// A name in a text can be that of something else, and close a cycle.
		for i := range guessed {
			guessed[i].Bound = false
		}
		order, _, err = deporder.Sort(nodes, compare, slices.Concat(edges, guessed))
	}
	if c, ok := errors.AsType[*deporder.CycleError[int]](err); ok {
		return nil, c.Nodes, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("ddl: %w", err)
	}
	return order, nil, nil
}

// findKeys fills clustered, keysOf and withOption.
func (g *Generator) findKeys() {
	g.clustered, g.keysOf = map[*model.Element][]*model.Element{}, map[*model.Element][]*model.Element{}
	for _, e := range g.elements {
		if e.Type == "SqlPermissionStatement" && isTrue(e, "IsWithGrantOption") {
			g.withOption = append(g.withOption, e)
		}
		if on := g.indexed(e); on != nil {
			if isClustered(e) {
				g.clustered[on] = append(g.clustered[on], e)
			}
			if e.Type == "SqlPrimaryKeyConstraint" || e.Type == "SqlUniqueConstraint" || isTrue(e, "IsUnique") {
				g.keysOf[on] = append(g.keysOf[on], e)
			}
		}
	}
}

// indexed is the table or view that an index, a statistic or a key is on; nil for all
// else.
func (g *Generator) indexed(e *model.Element) *model.Element {
	relationship := ""
	switch e.Type {
	case "SqlPrimaryKeyConstraint", "SqlUniqueConstraint":
		relationship = "DefiningTable"
	case "SqlIndex", "SqlColumnStoreIndex", "SqlXmlIndex", "SqlSelectiveXmlIndex", "SqlSpatialIndex":
		relationship = "IndexedObject"
	case "SqlStatistic":
		relationship = "Subject"
	}
	if n := e.Relationship(relationship); len(n) == 1 && n[0].Reference != nil {
		return findIn(g.index, *n[0].Reference, "SqlTable", "SqlView")
	}
	return nil
}

// isClustered reads the property, whose default is not the same for each type.
func isClustered(e *model.Element) bool {
	if p := e.Property("IsClustered"); p != nil {
		return strings.EqualFold(p.Value, "true")
	}
	return e.Type == "SqlPrimaryKeyConstraint"
}

// references calls f for each entry of e and its parts that refers to something.
func (g *Generator) references(e *model.Element, f func(relationship string, n model.Entry)) {
	for _, r := range e.Relationships {
		for _, n := range r.Entries {
			if n.Element != nil {
				g.references(n.Element, f)
			}
			if n.Reference != nil {
				f(r.Name, n)
			}
		}
	}
}

func isDependency(relationship string) bool { return strings.HasSuffix(relationship, "Dependencies") }

var principals = []string{"SqlUser", "SqlRole", "SqlApplicationRole"}

// targetTypes is what the references of a relationship are to, where the name alone does
// not tell: a user and its schema often have the same.
var targetTypes = map[string][]string{
	"Authorizer": principals, "User": principals, "Member": principals, "Role": principals, "WithUser": principals, "Grantee": principals, "Grantor": principals,
	"Login": {"SqlLogin"}, "Schema": {"SqlSchema"}, "DefaultSchema": {"SqlSchema"},
	"Filegroup": {"SqlFilegroup"}, "FilegroupForTextImage": {"SqlFilegroup"}, "DefaultFilegroup": {"SqlFilegroup"},
	"GenericDatabaseScopedConfigurationOptions": {"SqlGenericDatabaseScopedConfigurationOptions"},
	"PartitionFunction":                         {"SqlPartitionFunction"}, "PartitionScheme": {"SqlPartitionScheme"},
	"Type": {"SqlUserDefinedDataType", "SqlTableType"}, "XmlSchemaCollection": {"SqlXmlSchemaCollection"},
	"Catalog": {"SqlFullTextCatalog"}, "StopList": {"SqlFullTextStopList"}, "SearchPropertyList": {"SqlSearchPropertyList"}, "KeyName": fullTextKeys,
	"MessageType": {"SqlMessageType"}, "Contract": {"SqlContract"}, "Contracts": {"SqlContract"}, "Queue": {"SqlQueue"}, "LocalService": {"SqlService"}, "ActivationProcedure": {"SqlProcedure"},
	"UsingPrimarySelectiveXmlIndex": {"SqlSelectiveXmlIndex"},
}

// targets is the elements of the model, not parts of one, that an entry refers to. A
// reference to a column is one to its table. What a dependency reaches through a
// synonym is there beside the synonym.
func (g *Generator) targets(relationship string, n model.Entry) []*model.Element {
	if n.Reference == nil || n.Reference.External != "" {
		return nil
	}
	// A full-text index has the name of its table, and nothing refers to one.
	found := slices.DeleteFunc(g.top(*n.Reference), func(e *model.Element) bool { return e.Type == "SqlFullTextIndex" })
	if types := targetTypes[relationship]; types != nil {
		return slices.DeleteFunc(found, func(e *model.Element) bool { return !slices.Contains(types, e.Type) })
	}
	if isDependency(relationship) {
		found = g.throughSynonyms(found)
	}
	return found
}

func (g *Generator) top(r model.Reference) []*model.Element {
	var out []*model.Element
	for _, e := range g.index.Find(r) {
		if g.isTop[e] {
			out = append(out, e)
		}
	}
	if p, err := model.SplitName(r.Name); len(out) == 0 && err == nil && len(p) > 2 {
		for _, e := range g.index.Named(model.JoinName(p[:2]...)) {
			if g.isTop[e] {
				out = append(out, e)
			}
		}
	}
	return out
}

func (g *Generator) throughSynonyms(found []*model.Element) []*model.Element {
	for _, e := range found { // a synonym of a synonym is not allowed
		if e.Type != "SqlSynonym" {
			continue
		}
		for _, n := range e.Relationship("ForObject") {
			if n.Reference != nil {
				found = append(found, g.top(*n.Reference)...)
			}
		}
	}
	return found
}

// isBound reports whether the server refuses to create e before what it refers to.
func isBound(e *model.Element, relationship string, to *model.Element) bool {
	switch {
	case relationship == "DefaultSchema" || relationship == "ForObject":
		return false // a user, or a synonym, of what is not there is allowed
	case relationship == "GenericDatabaseScopedConfigurationOptions":
		return false // each has a statement of its own
	case !isDependency(relationship):
		return true
	}
	switch to.Type {
	case "SqlUserDefinedDataType", "SqlTableType", "SqlXmlSchemaCollection":
		return true
	}
	switch e.Type {
	case "SqlProcedure", "SqlScalarFunction", "SqlMultiStatementTableValuedFunction", "SqlDmlTrigger", "SqlDatabaseDdlTrigger":
		return isTrue(e, "IsSchemaBound")
	}
	return true
}

// orderPermissions puts those on a column behind the others, one on the table would take
// them away, and in each part a grant behind the grant option that it rests on. That is
// one of the same permission on the same object, or on the table of the column: the server
// does not take CONTROL for it, nor the permission on the schema or the database.
func orderPermissions(all []Statement) []Statement {
	type right struct {
		permission int
		object     model.Reference
		who        string
	}
	type grant struct {
		Statement
		needs, gives right
	}
	var groups [2][]grant
	for _, s := range all {
		p, err := model.View[model.Permission](s.Element)
		parts, err2 := model.SplitName(p.Name)
		if err != nil || err2 != nil || len(parts) < 3 {
			continue // Create refused it
		}
		i := 0
		if n, _ := model.SplitName(p.SecuredObject.Name); len(n) == 3 {
			i = 1
		}
		x := grant{Statement: s, needs: right{p.Permission, p.SecuredObject, model.JoinName(parts[2])}}
		if p.IsWithGrantOption {
			x.gives = right{p.Permission, p.SecuredObject, p.Grantee.Name}
		}
		groups[i] = append(groups[i], x)
	}
	var out []Statement
	for _, left := range groups {
		given := map[right]bool{}
		for len(left) > 0 {
			// Any one who gave the option will do: two can have it from each other, and
			// one of them from the owner.
			toCome := map[right]bool{}
			for _, x := range left {
				toCome[x.gives] = true
			}
			var wait []grant
			for _, x := range left {
				if toCome[x.needs] && !given[x.needs] {
					wait = append(wait, x)
					continue
				}
				given[x.gives] = true
				out = append(out, x.Statement)
			}
			if len(wait) == len(left) { // no owner: the server will say
				for _, x := range wait {
					out = append(out, x.Statement)
				}
				break
			}
			left = wait
		}
	}
	return out
}
