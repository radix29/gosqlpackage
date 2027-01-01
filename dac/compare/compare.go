// Package compare finds the differences between two models, each of a package or of a
// database. It knows nothing of deployment: what becomes of a difference is for its caller
// to decide. It needs no server, but can tell more with one: [Options.Normalize].
//
// Objects are the same by type and name, as the collation compares names; constraints that
// the server named, by their table and contents. What differs is then listed property by
// property, with the defaults that a file leaves out filled in. An element, property or
// relationship that is not known to package model is compared like the others.
package compare

import (
	"context"
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// Diff is what differs between two models.
type Diff struct {
	// Changes are in the order of the source, and after those the objects that only the
	// target has, in its order.
	Changes []Change
	// Pairs is the element of the source for each of the target that both have, whether or
	// not they differ.
	Pairs map[*model.Element]*model.Element
}

// ChangeKind is what has to be done to the target to make it like the source.
type ChangeKind uint8

const (
	Create ChangeKind = iota + 1
	Drop
	Alter
)

func (k ChangeKind) String() string {
	switch k {
	case Create:
		return "Create"
	case Drop:
		return "Drop"
	case Alter:
		return "Alter"
	}
	return ""
}

// Change is an object that differs. One that has another type under the same name is two
// of them, a Create and a Drop.
type Change struct {
	Kind           ChangeKind
	Source, Target *model.Element   // nil on the side that does not have it
	Properties     []PropertyChange // of an Alter
	// Uncertain is why the two may in fact be equal; empty when one of Properties is certain.
	Uncertain string
}

// PropertyChange is a property, a relationship or a part that differs.
type PropertyChange struct {
	// Path is where it is, such as "IsNullable", or "Columns.[dbo].[T].[a].TypeSpecifier.Length".
	Path string
	// Source and Target are the elements that have it: the object or a part of it. One of
	// them is nil for a part that only the other side has.
	Source, Target *model.Element
	// SourceValue and TargetValue are as in the file, with the default where that says
	// nothing. They are empty for a part that is on one side only.
	SourceValue, TargetValue string
	// Uncertain is why the two values, texts of T-SQL, may in fact be the same to the
	// server; empty when they are not.
	Uncertain string
}

const uncertain = "only the text of an expression differs, and the server may take both for the same"

// Compare lists what would have to change in target to make it like source. Its errors are
// those of ctx and of the connection of [Options.Normalize].
func Compare(ctx context.Context, source, target *model.Model, o Options) (*Diff, error) {
	c := newComparer(source, target, o)
	if o.Normalize != nil {
		if err := c.normalize(ctx, o.Normalize); err != nil {
			return nil, err
		}
	}
	pairs, gone := c.match()
	d := &Diff{Pairs: make(map[*model.Element]*model.Element, len(pairs))}
	for i, p := range pairs {
		if i%256 == 0 && ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		if p.target == nil {
			d.Changes = append(d.Changes, Change{Kind: Create, Source: p.source})
			continue
		}
		d.Pairs[p.target] = p.source
		ps := c.element("", p.source, p.target)
		if len(ps) == 0 {
			continue
		}
		x := Change{Kind: Alter, Source: p.source, Target: p.target, Properties: ps}
		if !slices.ContainsFunc(ps, func(p PropertyChange) bool { return p.Uncertain == "" }) {
			x.Uncertain = ps[0].Uncertain
		}
		d.Changes = append(d.Changes, x)
	}
	for _, e := range gone {
		d.Changes = append(d.Changes, Change{Kind: Drop, Target: e})
	}
	return d, nil
}

// side is one of the two models.
type side struct {
	*model.Model
	index    *model.Index
	platform model.Platform
	options  *model.Element // SqlDatabaseOptions, or nil
	// names turns a name that the server made up into that of the constraint it is paired with.
	names map[string]string
}

func newSide(m *model.Model) *side {
	s := &side{Model: m, index: m.Index(), names: map[string]string{}}
	s.platform, _ = m.Platform() // the zero one has no defaults of its own
	for _, e := range m.Elements {
		if e.Type == "SqlDatabaseOptions" {
			s.options = e
		}
	}
	return s
}

// option is a property or the name in a relationship of the database options.
func (s *side) option(name string) string {
	if s.options == nil {
		return ""
	}
	if r := s.options.Relationship(name); len(r) > 0 {
		return r[0].Name()
	}
	if p := s.options.Property(name); p != nil {
		return p.Value
	}
	return ""
}

type comparer struct {
	Options
	source, target *side
	fold           bool // names ignore case
	hide           map[what]bool
	normal         map[property]normalForm // what the server was asked about
	scripts        scriptForm
}

func newComparer(source, target *model.Model, o Options) *comparer {
	c := &comparer{Options: o, source: newSide(source), target: newSide(target), hide: o.hidden()}
	c.fold = !source.CaseSensitive
	if o.CompareUsingTargetCollation {
		c.fold = !target.CaseSensitive
	}
	return c
}

// name is a name in the form that is compared.
func (c *comparer) name(s *side, name string) string {
	if as, ok := s.names[name]; ok {
		name = as
	}
	if strings.Contains(name, "_") {
		name = internalName.ReplaceAllString(name, "$1")
	}
	if c.fold {
		name = strings.ToLower(name)
	}
	return name
}

// ignored reports whether a property or relationship does not count. Name "" is the whole element.
func (c *comparer) ignored(typ, name string) bool {
	for _, w := range []what{{typ, name}, {everywhere, name}} {
		if derived[w] || c.hide[w] {
			return true
		}
	}
	return false
}
