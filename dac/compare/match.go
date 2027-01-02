package compare

import (
	"regexp"
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// internalName is a name that the server makes for a graph table, new in each database.
var internalName = regexp.MustCompile(`\b((?i:GRAPH_UNIQUE_INDEX|graph_id|from_obj_id|from_id|to_obj_id|to_id))_[0-9A-Fa-f]{32}\b`)

type pair struct{ source, target *model.Element }

// madeUp reports whether the server named a constraint. It has that name also as its own if
// it is disabled or something refers to it.
func madeUp(e *model.Element) bool {
	if !slices.Contains(constraint, e.Type) {
		return false
	}
	return e.Name == "" || slices.ContainsFunc(e.Annotations, func(a *model.Annotation) bool {
		return a.Type == "SqlInlineConstraintAnnotation" && a.Name == e.Name
	})
}

type objectKey struct{ typ, name string }

// match pairs the objects: each of the source, with nil where the target has none, and what
// only the target has.
func (c *comparer) match() (pairs []pair, gone []*model.Element) {
	matched := map[*model.Element]*model.Element{} // both ways
	join := func(a, b *model.Element) { matched[a], matched[b] = b, a }

	// The constraints without a name first: what refers to one by its made-up name can then
	// be compared.
	c.matchUnnamed(func(a, b *model.Element) {
		join(a, b)
		if a.Name != b.Name && a.Name != "" && b.Name != "" {
			c.target.names[b.Name] = a.Name
		}
	})

	there := map[objectKey][]*model.Element{}
	for _, e := range c.target.Elements {
		if !madeUp(e) && matched[e] == nil {
			k := c.key(c.target, e)
			there[k] = append(there[k], e)
		}
	}
	for _, e := range c.source.Elements {
		if madeUp(e) || matched[e] != nil {
			continue
		}
		if k := c.key(c.source, e); len(there[k]) > 0 {
			join(e, there[k][0])
			there[k] = there[k][1:]
		}
	}

	for _, e := range c.source.Elements {
		if !c.skipped(e.Type) && (matched[e] != nil || !serverMade(e)) {
			pairs = append(pairs, pair{e, matched[e]})
		}
	}
	for _, e := range c.target.Elements {
		if !c.skipped(e.Type) && matched[e] == nil && !serverMade(e) && !onRoute(e) {
			gone = append(gone, e)
		}
	}
	return pairs, gone
}

// serverMade is the index of a graph table, which a package built from a project does not have.
func serverMade(e *model.Element) bool {
	return e.Type == "SqlIndex" && strings.Contains(e.Name, "[GRAPH_UNIQUE_INDEX_") && internalName.MatchString(e.Name)
}

// onRoute is a route of Service Broker, or something on one. The package of a database has none, so one that only the
// target has says nothing (docs/decisions.md).
func onRoute(e *model.Element) bool {
	switch e.Type {
	case "SqlRoute":
		return true
	case "SqlPermissionStatement":
		what, _, _ := strings.Cut(e.Name, "]") // [Grant.Alter.Route
		return strings.HasSuffix(what, ".Route")
	case "SqlExtendedProperty":
		return strings.HasPrefix(e.Name, "[SqlRoute].")
	}
	return false
}

func (c *comparer) key(s *side, e *model.Element) objectKey {
	name := e.Name
	if r := e.Relationship("Host"); len(r) == 1 && e.Type == "SqlExtendedProperty" {
		// Its name has that of its host in it, without the first and the last part.
		if as, ok := s.names[r[0].Name()]; ok {
			name = strings.Replace(name, r[0].Name(), as, 1)
		}
	}
	if e.Type == "SqlRoleMembership" { // it has no name
		name = c.entries(s, e, "Role") + " " + c.entries(s, e, "Member")
	}
	return objectKey{e.Type, c.name(s, name)}
}

// matchUnnamed pairs the constraints that the server named. One that is created with that name, as a disabled one is,
// has it as its own from then on: so first those where only one side has it as made up. Then those of one table with
// each other, the equal ones before those on the same columns.
func (c *comparer) matchUnnamed(join func(a, b *model.Element)) {
	type nameOn struct {
		objectKey
		table string
	}
	on := func(s *side, e *model.Element) nameOn {
		return nameOn{c.key(s, e), c.entries(s, e, "DefiningTable")}
	}
	there, taken := map[nameOn]*model.Element{}, map[*model.Element]bool{}
	for _, e := range c.target.Elements {
		if e.Name != "" && slices.Contains(constraint, e.Type) {
			there[on(c.target, e)] = e
		}
	}
	for _, e := range c.source.Elements {
		if e.Name == "" || !slices.Contains(constraint, e.Type) {
			continue
		}
		if x := there[on(c.source, e)]; x != nil && madeUp(e) != madeUp(x) {
			join(e, x)
			taken[e], taken[x] = true, true
		}
	}

	group := func(s *side) (out map[objectKey][]*model.Element, order []objectKey) {
		out = map[objectKey][]*model.Element{}
		for _, e := range s.Elements {
			if !madeUp(e) || taken[e] {
				continue
			}
			k := objectKey{e.Type, c.entries(s, e, "DefiningTable")}
			if out[k] == nil {
				order = append(order, k)
			}
			out[k] = append(out[k], e)
		}
		return out, order
	}
	source, order := group(c.source)
	target, _ := group(c.target)
	for _, k := range order {
		from, to := source[k], target[k]
		take := func(same func(a, b *model.Element) bool) {
			from = slices.DeleteFunc(from, func(a *model.Element) bool {
				i := slices.IndexFunc(to, func(b *model.Element) bool { return same(a, b) })
				if i < 0 {
					return false
				}
				join(a, to[i])
				to = slices.Delete(to, i, i+1)
				return true
			})
		}
		take(func(a, b *model.Element) bool { return len(c.element("", a, b)) == 0 })
		take(func(a, b *model.Element) bool { return c.on(c.source, a) == c.on(c.target, b) })
	}
}

// on is what a constraint is about. A table has one primary key.
func (c *comparer) on(s *side, e *model.Element) string {
	switch e.Type {
	case "SqlUniqueConstraint":
		return c.entries(s, e, "ColumnSpecifications")
	case "SqlForeignKeyConstraint":
		return c.entries(s, e, "Columns") + " " + c.entries(s, e, "ForeignTable")
	case "SqlDefaultConstraint":
		return c.entries(s, e, "ForColumn")
	case "SqlCheckConstraint":
		// As a set: the server may have written the expression in another order.
		var names []string
		for _, n := range e.Relationship("CheckExpressionDependencies") {
			names = append(names, c.name(s, n.Name()))
		}
		slices.Sort(names)
		return strings.Join(slices.Compact(names), " ")
	}
	return ""
}
