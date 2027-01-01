package catalog

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// ErrNotKnown is something of the database that a package of ours cannot have.
var ErrNotKnown = errors.New("not supported")

// Refused is an object that a package of ours cannot have, or cannot have all of, and why.
type Refused struct {
	Type string // of the element that a package of Microsoft's has for it, if there is one
	Name string // empty for the database
	Err  error  // it wraps ErrNotKnown, ErrEncrypted or module.ErrSyntax
	// Lost is that Microsoft's Extract loses it too, without a word. It is an attribute, the
	// object is there, and it is no reason to refuse the database: a warning.
	Lost bool
}

func (r Refused) String() string {
	if r.Name == "" {
		return r.Type + ": " + r.Err.Error()
	}
	return r.Type + " " + r.Name + ": " + r.Err.Error()
}

// RefusedError is that Read was not allowed to leave out what it cannot carry.
type RefusedError struct{ Refused []Refused }

func (e *RefusedError) Error() string {
	const most = 3
	var names []string
	for _, r := range e.Refused[:min(len(e.Refused), most)] {
		names = append(names, r.String())
	}
	if n := len(e.Refused) - most; n > 0 {
		names = append(names, fmt.Sprintf("and %d more", n))
	}
	return fmt.Sprintf("%d things of the database cannot be in the package: %s", len(e.Refused), strings.Join(names, "; "))
}

// Unwrap gives the reasons.
func (e *RefusedError) Unwrap() []error {
	var out []error
	for _, r := range e.Refused {
		out = append(out, r.Err)
	}
	return out
}

// thing is what a reference can be to: a folded name, and its kind as in [kindOf].
type thing struct{ name, kind string }

// goneKinds are the kinds of what the model has under another type or not at all, for the
// references to it. Nothing that Read writes refers to the rest, such as a certificate, and one
// can have the name of a user.
var goneKinds = map[string]string{
	"SqlTable": "", "SqlFileTable": "", "SqlExternalTable": "", "SqlView": "", "SqlProcedure": "", "SqlScalarFunction": "", "SqlInlineTableValuedFunction": "",
	"SqlMultiStatementTableValuedFunction": "", "SqlAggregate": "", "SqlQueue": "", "SqlDmlTrigger": "", "SqlUser": "",
	"SqlUserDefinedType": "SqlType", "SqlPartitionFunction": "SqlPartitionFunction", "SqlDatabaseDdlTrigger": "SqlDatabaseDdlTrigger",
	"SqlJsonIndex": "SqlIndexBase", "SqlSelectiveXmlIndex": "SqlIndexBase", "SqlVectorIndex": "SqlIndexBase",
	// Export refuses these.
	"SqlSearchPropertyList": "SqlSearchPropertyList", "SqlFullTextIndex": "SqlFullTextIndex",
}

// refuse leaves an object out of the model, with all that needs it.
func (r *reader) refuse(typ, name string, err error) {
	r.refused = append(r.refused, Refused{Type: typ, Name: name, Err: err})
	if kind, ok := goneKinds[typ]; ok {
		r.gone[thing{r.fold(name), kind}] = typ
	}
}

// lose leaves out an attribute of an object, which stays, unless the object is refused itself.
func (r *reader) lose(typ, name, problem string, kind finding) {
	if parts, err := model.SplitName(name); err == nil && len(parts) > 1 {
		if _, ok := r.gone[thing{r.fold(model.JoinName(parts[:2]...)), kindOf(typ)}]; ok {
			return
		}
	}
	r.refused = append(r.refused, Refused{typ, name, notKnown(problem), kind >= lost})
}

func notKnown(problem string) error {
	if problem == "" {
		return ErrNotKnown
	}
	return fmt.Errorf("%w: %s", ErrNotKnown, problem)
}

// leaveOutMore refuses the elements of problems, and takes them out of the model: not each has a name that leaveOut
// goes by.
func (r *reader) leaveOutMore(problems []model.Problem) {
	out := map[*model.Element]bool{}
	for _, p := range problems {
		if !out[p.Element] {
			out[p.Element] = true
			r.refuse(p.Element.Type, p.Element.Name, notKnown(p.Text))
		}
	}
	r.m.Elements = slices.DeleteFunc(r.m.Elements, func(e *model.Element) bool { return out[e] })
}

// leaveOut takes what is refused out of the model, and what cannot be without it. A part of an
// object, such as an index, a trigger or a permission, goes with it and is not listed.
func (r *reader) leaveOut() {
	if len(r.gone) == 0 {
		return
	}
	for again := true; again; {
		again = false
		r.m.Elements = slices.DeleteFunc(r.m.Elements, func(e *model.Element) bool {
			self := thing{r.fold(e.Name), kindOf(e.Type)}
			if _, ok := r.gone[self]; ok && e.Name != "" {
				return true
			}
			needed, isPart := r.needsGone(e, e)
			if needed == "" && !isPart {
				r.cutGone(e, e)
				return false
			}
			if !isPart {
				name := e.Name
				for _, a := range e.Annotations {
					if name == "" && a.Type == annInlineConstraint {
						name = a.Name
					}
				}
				r.refused = append(r.refused, Refused{Type: e.Type, Name: name, Err: notKnown("it needs " + needed + ", which is refused")})
			}
			if e.Name != "" {
				r.gone[self] = e.Type
				again = true
			}
			return true
		})
	}
	r.untie()
}

// goneBehind finds what is left out behind a reference of e: its type and name, which is not
// that of the reference when this is to a part of it, such as a column.
func (r *reader) goneBehind(e *model.Element, relationship string, n model.Entry) (typ, name string, ok bool) {
	if n.Reference == nil || n.Reference.External != "" || n.Reference.Name == "" {
		return "", "", false
	}
	kinds := []string{kindMeant(e, relationship, n.Reference.Name)}
	if kinds[0] == "" && (isDependency(relationship) || relationship == "ForObject") {
		kinds = append(kinds, "SqlType")
	}
	for _, kind := range kinds {
		if typ, ok := r.gone[thing{r.fold(n.Reference.Name), kind}]; ok {
			return typ, n.Reference.Name, true
		}
	}
	if parts, err := model.SplitName(n.Reference.Name); err == nil && len(parts) > 2 {
		name = model.JoinName(parts[:2]...)
		typ, ok = r.gone[thing{r.fold(name), ""}]
		return typ, name, ok
	}
	return "", "", false
}

func isDependency(relationship string) bool { return strings.HasSuffix(relationship, "Dependencies") }

// needsGone tells what top cannot be without, of what is left out, or that top is a part of it.
func (r *reader) needsGone(top, e *model.Element) (needed string, isPart bool) {
	for _, x := range e.Relationships {
		for _, n := range x.Entries {
			if n.Element != nil {
				if s, part := r.needsGone(top, n.Element); part {
					return "", true
				} else if s != "" {
					needed = s
				}
				continue
			}
			typ, name, ok := r.goneBehind(e, x.Name, n)
			if !ok {
				if isDependency(x.Name) && n.Reference != nil {
					if name, ok := r.searchesGone(top, n.Reference.Name); ok {
						needed = "SqlFullTextIndex " + name
					}
				}
				continue
			}
			switch x.Name {
			case "DefiningTable", "IndexedObject", "Subject", "Parent", "ParentProc", "SecuredObject", "Grantee", "Host", "Member", "Role":
				return "", true
			case "SearchPropertyList":
				if e.Type == "SqlSearchProperty" {
					return "", true
				}
			case "Authorizer", "BoundTargets", "ForObject":
				continue
			}
			if isDependency(x.Name) && isLate(top, typ) {
				continue
			}
			needed = typ + " " + name
		}
	}
	return needed, false
}

// isLate tells that the server creates e before what its body refers to.
func isLate(e *model.Element, typ string) bool {
	if typ == "SqlUserDefinedType" || kindOf(typ) == "SqlType" {
		return false
	}
	switch e.Type {
	case "SqlProcedure", "SqlScalarFunction", "SqlMultiStatementTableValuedFunction", "SqlDmlTrigger", "SqlDatabaseDdlTrigger":
		return e.Property("IsSchemaBound") == nil
	}
	return false
}

// cutGone takes the references to what is left out from an element that stays. A body and a
// synonym name it still.
func (r *reader) cutGone(top, e *model.Element) {
	for i, x := range e.Relationships {
		var kept []model.Entry
		for _, n := range x.Entries {
			if n.Element != nil {
				r.cutGone(top, n.Element)
			}
			typ, name, ok := r.goneBehind(e, x.Name, n)
			switch {
			case !ok:
				kept = append(kept, n)
			case x.Name == "Authorizer":
				r.lose(top.Type, top.Name, "its owner "+n.Reference.Name+", which is refused", held)
			case x.Name == "ForObject":
				if parts, err := model.SplitName(n.Reference.Name); err == nil && len(parts) == 2 {
					kept = append(kept, noTarget("", "", parts[0], parts[1], parts[0]))
				}
			case isDependency(x.Name) && name == n.Reference.Name:
				kept = append(kept, missing(name, soughtAs(typ)))
			}
		}
		e.Relationships[i].Entries = kept
	}
	e.Relationships = slices.DeleteFunc(e.Relationships, func(x model.Relationship) bool { return len(x.Entries) == 0 })
}

// soughtAs is what the name of an object in a body is taken for when there is none.
func soughtAs(typ string) string {
	switch typ {
	case "SqlProcedure":
		return "SqlSubroutine"
	case "SqlScalarFunction", "SqlAggregate":
		return "ISqlScalarModule"
	case "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction":
		return "SqlTableValuedFunction"
	}
	return "ISqlColumnSource"
}

// untie takes away the ties to the notes of elements that are no longer there.
func (r *reader) untie() {
	there := map[int]bool{}
	for _, top := range r.m.Elements {
		walk(top, func(e *model.Element) {
			for _, a := range e.Annotations {
				there[a.ID] = true
			}
		})
	}
	for _, top := range r.m.Elements {
		walk(top, func(e *model.Element) {
			e.Attached = slices.DeleteFunc(e.Attached, func(id int) bool { return !there[id] })
		})
	}
}
