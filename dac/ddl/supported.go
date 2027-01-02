package ddl

import (
	"errors"
	"fmt"

	"github.com/radix29/gosqlpackage/dac/model"
)

// Refused is an element that cannot be created, and why. The element is nil for what is
// wrong with the model as a whole.
type Refused struct {
	Element *model.Element
	Err     error
}

func (r Refused) String() string {
	if r.Element == nil {
		return r.Err.Error()
	}
	return label(r.Element) + ": " + r.Err.Error()
}

func needsLate(to *model.Element) string {
	return "it needs " + label(to) + ", which can only be made after the rows"
}

// Supported parts elements into those that [Generator.CreateAll] takes, and those that it
// refuses, already refused by the caller for the reasons in refused, or that need one of
// these: an index of a table that is refused, or a permission on it. A module that only
// reads one is kept where the server lets it name what is not there.
//
// All are of the model of g; the order stays.
func (g *Generator) Supported(elements []*model.Element, refused map[*model.Element]error) (kept []*model.Element, out []Refused) {
	why := make([]error, len(elements))
	at := make(map[*model.Element]int, len(elements))
	batches := make([][]Statement, len(elements))
	for i, e := range elements {
		at[e] = i
		b := g.build(e)
		batches[i], why[i] = b.out, errors.Join(append([]error{refused[e]}, b.problems...)...)
	}
	type need struct{ from, to int }
	var needs []need
	edges, _ := g.needs(elements, isBound)
	for _, x := range edges {
		if x.Bound {
			needs = append(needs, need{x.From, x.To})
		}
		if why[x.From] == nil && tooEarly(x, elements, batches) {
			why[x.From] = fmt.Errorf("%w: %s", ErrUnsupported, needsLate(elements[x.To]))
		}
	}
	for i, e := range elements {
		for _, part := range g.inline[e] { // in its statement
			if j, ok := at[part]; ok {
				needs = append(needs, need{i, j})
			}
		}
		switch e.Type { // needs leaves out what has a stage of its own
		case "SqlPermissionStatement", "SqlExtendedProperty":
			g.references(e, func(relationship string, n model.Entry) {
				for _, to := range g.targets(relationship, n) {
					if j, ok := at[to]; ok {
						needs = append(needs, need{i, j})
					}
				}
			})
		}
	}
	for again := true; again; {
		again = false
		for _, n := range needs {
			if why[n.from] == nil && why[n.to] != nil {
				why[n.from] = fmt.Errorf("%w: it needs %s, which is refused", ErrUnsupported, label(elements[n.to]))
				again = true
			}
		}
	}
	for i, e := range elements {
		if why[i] == nil {
			kept = append(kept, e)
		} else {
			out = append(out, Refused{e, why[i]})
		}
	}
	return kept, out
}
