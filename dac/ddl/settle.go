package ddl

import (
	"slices"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// Settle gives changes, which is all that is done, with what the tables have to do for it: one whose
// primary key goes, or whose history changes, has its versioning and change tracking off for that
// time. One that loses its clustered index would keep the compression of that.
func (w Work) Settle(changes []Change) []Change {
	g := w.Target
	gone := map[*model.Element]bool{}
	altered := map[*model.Element]int{}
	changes = slices.Clone(changes)
	for i, c := range changes {
		switch {
		case c.Target == nil:
		case c.Source == nil || c.Replace:
			gone[c.Target] = true
		case c.Target.Type == "SqlTable":
			altered[c.Target] = i
		}
	}
	structural := func(t *model.Element) bool {
		i, ok := altered[t]
		if !ok {
			return false
		}
		from := w.Source
		if changes[i].isOwn() {
			from = g
		}
		a := alterationOf(from, g, changes[i])
		return len(a.touch)+len(a.added) > 0
	}
	goes := func(all []*model.Element) bool {
		return slices.ContainsFunc(all, func(e *model.Element) bool { return gone[e] })
	}
	for _, t := range g.elements {
		if t.Type != "SqlTable" || gone[t] {
			continue
		}
		c := Change{Source: w.Pairs[t], Target: t}
		if c.Source == nil {
			c.Source = t
		}
		i, isAltered := altered[t]
		if isAltered {
			c = changes[i]
		}
		c.anyOrder = w.AnyOrder
		key := goes(slices.DeleteFunc(slices.Clone(g.keysOf[t]), func(k *model.Element) bool { return k.Type != "SqlPrimaryKeyConstraint" }))
		c.untrack = key && isTrue(t, "IsChangeTrackingOn")
		if isVersioned(t) {
			c.suspend = key
			for _, h := range g.related(t, "TemporalSystemVersioningHistoryTable") {
				c.suspend = c.suspend || structural(h) || t.Property("RetentionValue") != nil && goes(g.clustered[h])
			}
		}
		if goes(g.clustered[t]) {
			data, xml := g.compressionOf(t)
			c.heap, c.heapXML = data || xml, xml
		}
		switch {
		case isAltered:
			changes[i] = c
		case c.untrack || c.suspend || c.heap:
			changes = append(changes, c)
		}
	}
	return changes
}

// inherited takes the rules and the old kind of defaults off new columns that have them only by their type: one that is
// bound to that without its columns still goes to those that come later.
func inherited(source, target *Generator, changes []Change, isDropped func(*model.Element) bool) (out []Statement) {
	binds := func(e *model.Element, name string) bool {
		return slices.ContainsFunc(e.Relationship("BoundTargets"), func(n model.Entry) bool { return target.lexicon.key(n.Name()) == target.lexicon.key(name) })
	}
	procedures := map[string]string{"SqlRule": "sys.sp_unbindrule", "SqlDefault": "sys.sp_unbindefault"}
	for _, c := range changes {
		if c.Source == nil || c.Source.Type != "SqlTable" || c.isOwn() {
			continue
		}
		columns := columnsOf(c.Source)
		if c.action() == Alter {
			columns = alterationOf(source, target, c).added
		}
		for _, e := range columns {
			typ := typeOf(e).Type
			if e.Type != "SqlSimpleColumn" || typ.External != "" {
				continue
			}
			for _, d := range target.elements {
				procedure, ok := procedures[d.Type]
				if !ok || isDropped(d) || !binds(d, typ.Name) {
					continue
				}
				for _, s := range source.index.Named(d.Name) {
					if s.Type == d.Type && !binds(s, e.Name) {
						b := &builder{Generator: source, element: c.Source}
						b.add("EXEC " + procedure + " " + tsql.QuoteLiteral(b.name(e.Name, 3)) + ";").Action = Alter
						out = append(out, b.out...)
					}
				}
			}
		}
	}
	return out
}
