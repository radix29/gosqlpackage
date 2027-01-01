package ddl

import (
	"errors"
	"fmt"
	"slices"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/internal/permission"
	"github.com/radix29/gosqlpackage/dac/model"
)

// Drop gives the batches that drop an element, in their order. There is none for a part of
// another element's text, such as a default in the table that a function returns.
//
// A table that versions its rows is made to stop first: its history stays. A rule or default
// is taken off the columns and types that have it.
//
// Filegroups, logins and the options of the database are not dropped, nor is a type that is
// not known: these are an [ErrUnsupported]. [Generator.Drops] tells what else has to go, and
// what cannot, and [Migrate] the order.
func (g *Generator) Drop(e *model.Element) ([]Statement, error) { return g.buildDrop(e).result("drop") }

func (g *Generator) buildDrop(e *model.Element) *builder {
	b := &builder{Generator: g, element: e}
	b.drop()
	for i := range b.out {
		b.out[i].Action, b.out[i].AfterRows = Drop, false
	}
	return b
}

// dropped are the words of what has nothing but a name of so many parts.
var dropped = map[string]struct {
	words string
	parts int
}{
	"SqlSchema": {"SCHEMA", 1}, "SqlUser": {"USER", 1}, "SqlRole": {"ROLE", 1},
	"SqlPartitionFunction": {"PARTITION FUNCTION", 1}, "SqlPartitionScheme": {"PARTITION SCHEME", 1},
	"SqlUserDefinedDataType": {"TYPE", 2}, "SqlTableType": {"TYPE", 2}, "SqlXmlSchemaCollection": {"XML SCHEMA COLLECTION", 2},
	"SqlView": {"VIEW", 2}, "SqlProcedure": {"PROCEDURE", 2}, "SqlScalarFunction": {"FUNCTION", 2}, "SqlInlineTableValuedFunction": {"FUNCTION", 2},
	"SqlMultiStatementTableValuedFunction": {"FUNCTION", 2}, "SqlDmlTrigger": {"TRIGGER", 2}, "SqlSequence": {"SEQUENCE", 2}, "SqlSynonym": {"SYNONYM", 2},
	"SqlSecurityPolicy": {"SECURITY POLICY", 2}, "SqlStatistic": {"STATISTICS", 3},
	"SqlFullTextCatalog": {"FULLTEXT CATALOG", 1}, "SqlFullTextStopList": {"FULLTEXT STOPLIST", 1}, "SqlSearchPropertyList": {"SEARCH PROPERTY LIST", 1},
}

func (b *builder) drop() {
	e := b.element
	if d, ok := dropped[e.Type]; ok {
		b.add("DROP " + d.words + " " + b.name(e.Name, d.parts) + ";")
		return
	}
	switch e.Type {
	case "SqlTable":
		name := b.name(e.Name, 2)
		if isVersioned(e) {
			b.add("ALTER TABLE " + name + " SET (SYSTEM_VERSIONING = OFF);")
		}
		b.add("DROP TABLE " + name + ";")
	case "SqlPrimaryKeyConstraint", "SqlUniqueConstraint", "SqlForeignKeyConstraint", "SqlCheckConstraint", "SqlDefaultConstraint", "SqlEdgeConstraint":
		b.dropConstraint()
	case "SqlIndex", "SqlColumnStoreIndex", "SqlXmlIndex", "SqlSpatialIndex":
		table, ok := b.dropOn("IndexedObject")
		index := b.quotedLast(b.name(e.Name, 3))
		switch {
		case !ok:
		case b.inlineIn(e) != nil:
			b.add("ALTER TABLE " + table + " DROP INDEX " + index + ";")
		default:
			b.add("DROP INDEX " + index + " ON " + table + ";")
		}
	case "SqlFullTextIndex":
		if table, ok := b.dropOn("IndexedObject"); ok {
			b.add("DROP FULLTEXT INDEX ON " + table + ";")
		}
	case "SqlSearchProperty":
		if p, err := model.SplitName(b.name(e.Name, 2)); err == nil {
			b.add("ALTER SEARCH PROPERTY LIST " + tsql.QuoteName(p[0]) + " DROP " + tsql.QuoteLiteral(p[1]) + ";")
		}
	case "SqlDatabaseDdlTrigger":
		b.add("DROP TRIGGER " + b.name(e.Name, 1) + " ON DATABASE;")
	case "SqlRule":
		create(b, func(r model.Rule) { b.dropLegacy("RULE", "sys.sp_unbindrule", r.Name, r.BoundTargets) })
	case "SqlDefault":
		create(b, func(d model.Default) { b.dropLegacy("DEFAULT", "sys.sp_unbindefault", d.Name, d.BoundTargets) })
	case "SqlRoleMembership":
		create(b, func(m model.RoleMembership) {
			b.add("ALTER ROLE " + b.name(m.Role.Name, 1) + " DROP MEMBER " + b.name(m.Member.Name, 1) + ";")
		})
	case "SqlPermissionStatement":
		create(b, b.revoke)
	case "SqlExtendedProperty":
		create(b, b.dropProperty)
	default:
		b.unsupported("to drop an object of this type")
	}
}

// dropOn is the full name of the table or view that e is on. It is false for what is on
// something else.
func (b *builder) dropOn(relationship string) (string, bool) {
	n := b.element.Relationship(relationship)
	if len(n) != 1 || n[0].Reference == nil {
		b.invalid("no %s", relationship)
		return "", false
	}
	return b.owner(*n[0].Reference)
}

// constraintNameIn is the full name of a constraint in the database that the model is of, also
// one that the server made up; empty when the file does not have it.
func constraintNameIn(e *model.Element) string {
	if name, inline := e.InlineName(); inline {
		return name
	}
	return e.Name
}

func (b *builder) dropConstraint() {
	table, ok := b.dropOn("DefiningTable")
	if !ok {
		return
	}
	name := constraintNameIn(b.element)
	if name == "" {
		b.unsupported("to drop a constraint without a name, which the package does not tell")
		return
	}
	b.add("ALTER TABLE " + table + " DROP CONSTRAINT " + b.quotedLast(b.name(name, 2)) + ";")
}

// dropLegacy takes a rule or default off the columns first: taken off a type it would go from
// the columns of that type too, and the server refuses to take it off twice.
func (b *builder) dropLegacy(kind, unbind, name string, targets []model.Reference) {
	for _, parts := range []int{3, 2} {
		for _, r := range targets {
			p, err := model.SplitName(r.Name)
			if err != nil || len(p) != 2 && len(p) != 3 {
				b.invalid("the name %q", r.Name)
				return
			}
			if len(p) != parts {
				continue
			}
			sql := "EXEC " + unbind + " " + tsql.QuoteLiteral(model.JoinName(p...))
			if parts == 2 {
				sql += ", N'futureonly'"
			}
			b.add(sql + ";")
		}
	}
	b.add("DROP " + kind + " " + b.name(name, 2) + ";")
}

// revoke takes away a permission that is granted or denied. CASCADE: the server wants it for
// one with the grant option.
func (b *builder) revoke(p model.Permission) {
	class, grantor, ok := b.permissionName(p)
	if !ok {
		return
	}
	name := permission.Name(p.Permission)
	if name == "" {
		b.unsupported("permission %d", p.Permission)
	}
	b.add("REVOKE " + name + b.securable(class, p.SecuredObject) + " FROM " + b.name(p.Grantee.Name, 1) + " CASCADE" + grantor + ";")
}

func (b *builder) dropProperty(p model.ExtendedProperty) {
	if name, levels, ok := b.property(p); ok {
		b.add("EXEC sys.sp_dropextendedproperty @name = " + name + levels + ";")
	}
}

func isVersioned(table *model.Element) bool {
	return len(table.Relationship("TemporalSystemVersioningHistoryTable")) > 0
}

// on is the relationship with what an element is a part of. It goes with that, and it is not
// there without it.
var on = map[string]string{
	"SqlPrimaryKeyConstraint": "DefiningTable", "SqlUniqueConstraint": "DefiningTable", "SqlForeignKeyConstraint": "DefiningTable", "SqlCheckConstraint": "DefiningTable",
	"SqlDefaultConstraint": "DefiningTable", "SqlEdgeConstraint": "DefiningTable", "SqlStatistic": "Subject", "SqlDmlTrigger": "Parent",
	"SqlSearchProperty": "SearchPropertyList", "SqlRoleMembership": "Role", "SqlPermissionStatement": "SecuredObject", "SqlExtendedProperty": "Host",
}

// On is what e is a part of: the table of a constraint, the role of a membership, or the object
// that a permission or an extended property is on. It is empty for what stands by itself.
func (g *Generator) On(e *model.Element) []*model.Element {
	relationship, ok := on[e.Type]
	if !ok {
		relationship = "IndexedObject" // also of an index that is not known
	}
	return g.related(e, relationship)
}

// related is the elements that a relationship of e is with. Where names are not enough, that
// of a permission or an extended property has the kind.
func (g *Generator) related(e *model.Element, relationship string) []*model.Element {
	var out []*model.Element
	for _, n := range e.Relationship(relationship) {
		out = append(out, g.targets(relationship, n)...)
	}
	if relationship != "SecuredObject" && relationship != "Host" {
		return out
	}
	return slices.DeleteFunc(out, func(to *model.Element) bool { return !isOfClass(classOf(e), to.Type) })
}

// classOf is the first part of the name of a permission or an extended property, as Object of
// [Grant.Select.Object] and SqlSchema.
func classOf(e *model.Element) string {
	p, err := model.SplitName(e.Name)
	if err != nil {
		return ""
	}
	return p[0][lastDot(p[0])+1:]
}

func lastDot(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '.' {
			return i
		}
	}
	return -1
}

var (
	typesOfClass = map[string][]string{
		"Database": {"SqlDatabaseOptions"}, "SqlDatabaseOptions": {"SqlDatabaseOptions"}, "Schema": {"SqlSchema"}, "SqlSchema": {"SqlSchema"},
		"User": {"SqlUser"}, "Role": {"SqlRole"}, "ApplicationRole": {"SqlApplicationRole"}, "SqlDatabaseSecurityPrincipal": principals,
		"Type": {"SqlUserDefinedDataType", "SqlTableType"}, "SqlType": {"SqlUserDefinedDataType", "SqlTableType"},
		"XmlSchemaCollection": {"SqlXmlSchemaCollection"}, "SqlXmlSchemaCollection": {"SqlXmlSchemaCollection"},
		"SqlDatabaseDdlTrigger": {"SqlDatabaseDdlTrigger"}, "SqlFilegroup": {"SqlFilegroup"},
		"SqlPartitionFunction": {"SqlPartitionFunction"}, "SqlPartitionScheme": {"SqlPartitionScheme"},
		"FullTextCatalog": {"SqlFullTextCatalog"}, "FullTextStopList": {"SqlFullTextStopList"}, "SearchPropertyList": {"SqlSearchPropertyList"},
	}
	typesWithClass = func() map[string]bool {
		m := map[string]bool{}
		for _, types := range typesOfClass {
			for _, t := range types {
				m[t] = true
			}
		}
		return m
	}()
)

func isOfClass(class, typ string) bool {
	if types := typesOfClass[class]; types != nil {
		return slices.Contains(types, typ)
	}
	return !typesWithClass[typ] // an object of a schema, or a part of one
}

// holds reports whether the server refuses to drop what e refers to as long as e is there.
// That is less than it wants for creating e: a module that is not bound to the schema can
// lose what it reads, and the types of its variables, if not of its parameters.
func holds(e *model.Element, relationship string, to *model.Element) bool {
	switch {
	case relationship == "BoundTargets":
		return false
	case !isDependency(relationship):
		return isBound(e, relationship, to)
	}
	switch e.Type {
	case "SqlView", "SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction", "SqlDmlTrigger", "SqlDatabaseDdlTrigger":
		return isTrue(e, "IsSchemaBound")
	}
	return true
}

// restsOn is the elements that e cannot be there without, other than those that it is on.
func (g *Generator) restsOn(e *model.Element) []*model.Element {
	switch e.Type {
	case "SqlExtendedProperty", "SqlRoleMembership":
		return nil
	case "SqlPermissionStatement":
		return g.options(e)
	}
	var out []*model.Element
	g.references(e, func(relationship string, n model.Entry) {
		for _, to := range g.targets(relationship, n) {
			if holds(e, relationship, to) {
				out = append(out, to)
			}
		}
	})
	switch {
	case e.Type == "SqlForeignKeyConstraint":
		for _, t := range g.related(e, "ForeignTable") {
			for _, k := range g.keysOf[t] {
				if sameColumns(e, k) {
					out = append(out, k)
				}
			}
		}
	case e.Type == "SqlTable" && (isVersioned(e) || isTrue(e, "IsChangeTrackingOn") || inMemory(e)):
		for _, k := range g.keysOf[e] {
			if k.Type == "SqlPrimaryKeyConstraint" {
				out = append(out, k)
			}
		}
	}
	if t := g.indexed(e); t != nil && (e.Type == "SqlXmlIndex" || e.Type == "SqlSpatialIndex" || t.Type == "SqlView" && e.Type != "SqlStatistic") {
		out = append(out, g.clustered[t]...)
	}
	self := g.On(e)
	return slices.DeleteFunc(out, func(x *model.Element) bool { return x == e || slices.Contains(self, x) })
}

// lastIndex is an index that the table e cannot be without, when all that would do are taken: one of
// any kind for a memory-optimized table, a unique one on $node_id or $edge_id for a graph table.
func (g *Generator) lastIndex(e *model.Element, taken map[*model.Element]bool) *model.Element {
	if e.Type != "SqlTable" {
		return nil
	}
	var onPseudo []*model.Element
	for _, k := range g.keysOf[e] {
		c := k.Relationship("ColumnSpecifications")
		if k.Type != "SqlIndex" || len(c) != 1 || c[0].Element == nil {
			continue
		}
		if p, err := model.SplitName(nameIn(c[0].Element, "Column")); err == nil && (p[len(p)-1] == "$node_id" || p[len(p)-1] == "$edge_id") {
			onPseudo = append(onPseudo, k)
		}
	}
	for _, all := range [][]*model.Element{g.inline[e], onPseudo} {
		if len(all) > 0 && !slices.ContainsFunc(all, func(x *model.Element) bool { return !taken[x] }) {
			return all[0]
		}
	}
	return nil
}

// sameColumns reports whether a foreign key can rest on a key: the server does not tell on
// which of two it does.
func sameColumns(foreign, key *model.Element) bool {
	var a, b []string
	for _, n := range foreign.Relationship("ForeignColumns") {
		a = append(a, n.Name())
	}
	for _, n := range key.Relationship("ColumnSpecifications") {
		if n.Element != nil {
			for _, c := range n.Element.Relationship("Column") {
				b = append(b, c.Name())
			}
		}
	}
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// Drops tells what is dropped of gone, the elements of the model of g that are to go. Only what
// is in gone and wanted is asked for. An element on another of gone is dropped only with that.
//
// With an element goes what is on it. Of that, drop has only what needs a statement of its own:
// the foreign keys, checks and defaults of a table, which can be in the way of something else,
// its full-text index, the members of a role, and what a user or role granted or others have on it.
//
// What the server would not let go stays, since something that stays needs it, which is not
// in gone, not wanted, or in the way itself: kept has each of these, and why. The elements of
// altered are taken to need nothing of gone when their turn comes. An element in refused
// stays, for the reason given there, and so does what it is on, which would take it along.
func (g *Generator) Drops(gone []*model.Element, wanted func(*model.Element) bool, altered []*model.Element, refused map[*model.Element]error) (drop []*model.Element, kept []Refused) {
	isGone, isAltered := setOf(gone), setOf(altered)
	why := map[*model.Element]error{}
	var block func(e *model.Element, err error)
	block = func(e *model.Element, err error) {
		if why[e] != nil {
			return
		}
		why[e] = err
		for _, x := range g.On(e) {
			block(x, fmt.Errorf("%s is on it, which is not known: %w", label(e), err))
		}
	}
	for _, e := range g.elements {
		if err := refused[e]; err != nil {
			block(e, err)
		}
	}
	for _, e := range gone {
		if why[e] == nil && wanted(e) {
			if err := errors.Join(g.buildDrop(e).problems...); err != nil {
				why[e] = err
			}
		}
	}

	var taken map[*model.Element]bool
	// What takes it along stays too.
	var keep func(e *model.Element, err error)
	keep = func(e *model.Element, err error) {
		if !taken[e] || why[e] != nil {
			return
		}
		why[e] = err
		for _, x := range g.goesWith(e) {
			keep(x, fmt.Errorf("%s would go with it: %w", label(e), err))
		}
	}
	for again := true; again; {
		again = false
		taken = g.takenWith(gone, func(e *model.Element) bool { return why[e] == nil && wanted(e) }, isGone)
		for _, e := range g.elements {
			if taken[e] || isAltered[e] {
				continue
			}
			for _, x := range g.restsOn(e) {
				if taken[x] && why[x] == nil {
					keep(x, fmt.Errorf("%s stays, which needs it", label(e)))
					again = true
				}
			}
			if x := g.lastIndex(e, taken); x != nil {
				keep(x, fmt.Errorf("%s stays, which needs an index such as this", label(e)))
				again = true
			}
		}
	}
	for _, e := range g.elements {
		switch {
		case taken[e] && g.ownDrop(e, taken):
			drop = append(drop, e)
		case !taken[e] && isGone[e] && why[e] != nil && wanted(e):
			kept = append(kept, Refused{e, why[e]})
		}
	}
	return drop, kept
}

func setOf(elements []*model.Element) map[*model.Element]bool {
	m := make(map[*model.Element]bool, len(elements))
	for _, e := range elements {
		m[e] = true
	}
	return m
}

// takenWith is what goes when those of gone that may go do.
func (g *Generator) takenWith(gone []*model.Element, may func(*model.Element) bool, isGone map[*model.Element]bool) map[*model.Element]bool {
	taken := map[*model.Element]bool{}
	for _, e := range gone {
		if may(e) {
			taken[e] = true
		}
	}
	for again := true; again; { // on something on something
		again = false
		for _, e := range gone {
			if taken[e] && slices.ContainsFunc(g.On(e), func(x *model.Element) bool { return isGone[x] && !taken[x] }) {
				delete(taken, e)
				again = true
			}
		}
	}
	for again := true; again; {
		again = false
		for _, e := range g.elements {
			if !taken[e] && slices.ContainsFunc(g.goesWith(e), func(x *model.Element) bool { return taken[x] }) {
				taken[e], again = true, true
			}
		}
	}
	return taken
}

// goesWith is the elements that take e along when they are dropped, or that cannot be dropped
// before it.
func (g *Generator) goesWith(e *model.Element) []*model.Element {
	out := g.On(e)
	switch e.Type {
	case "SqlRoleMembership":
		out = append(out, g.related(e, "Member")...)
	case "SqlPermissionStatement":
		out = append(append(out, g.related(e, "Grantee")...), g.grantor(e)...)
	}
	return out
}

// grantor is the user or role that granted a permission. Only the name has it for one that is
// not on an object.
func (g *Generator) grantor(e *model.Element) []*model.Element {
	p, err := model.SplitName(e.Name)
	if err != nil || len(p) < 3 {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(g.index.Named(model.JoinName(p[2]))), func(x *model.Element) bool { return !slices.Contains(principals, x.Type) })
}

// options is the permissions WITH GRANT OPTION that one granted by another than the owner can rest
// on: revoked with CASCADE, these take it along without a word.
func (g *Generator) options(e *model.Element) []*model.Element {
	by := g.grantor(e)
	if len(by) == 0 {
		return nil
	}
	var out []*model.Element
	for _, x := range g.withOption {
		if x != e && sameValue(x, e, "Permission") && classOf(x) == classOf(e) && nameIn(x, "SecuredObject") == nameIn(e, "SecuredObject") && slices.ContainsFunc(g.related(x, "Grantee"), func(u *model.Element) bool { return slices.Contains(by, u) }) {
			out = append(out, x)
		}
	}
	return out
}

func sameValue(a, b *model.Element, property string) bool {
	p, q := a.Property(property), b.Property(property)
	return p != nil && q != nil && p.Value == q.Value
}

func nameIn(e *model.Element, relationship string) string {
	if n := e.Relationship(relationship); len(n) == 1 {
		return n[0].Name()
	}
	return ""
}

// ownDrop reports whether e, which goes, needs a statement of its own.
func (g *Generator) ownDrop(e *model.Element, taken map[*model.Element]bool) bool {
	is := func(all []*model.Element) bool {
		return slices.ContainsFunc(all, func(x *model.Element) bool { return taken[x] })
	}
	if b := g.buildDrop(e); len(b.out) == 0 && len(b.problems) == 0 {
		return false // in the text of a function
	}
	switch e.Type {
	case "SqlForeignKeyConstraint", "SqlCheckConstraint", "SqlDefaultConstraint", "SqlEdgeConstraint":
		// Of a table that goes, one without a name that is known goes with it.
		return !is(g.On(e)) || constraintNameIn(e) != ""
	case "SqlFullTextIndex":
		return true
	case "SqlRoleMembership":
		return is(g.On(e)) || !is(g.related(e, "Member"))
	case "SqlPermissionStatement":
		on := g.On(e)
		if is(on) {
			return slices.ContainsFunc(on, func(x *model.Element) bool { return slices.Contains(principals, x.Type) })
		}
		return is(g.grantor(e)) || !is(g.related(e, "Grantee"))
	}
	return !is(g.On(e))
}
