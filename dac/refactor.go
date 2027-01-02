package dac

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// Refactoring is an operation of the rename log of a project: an object or a column has another name, or an object another schema. Without
// it a column with another name is one that is dropped and one that is new.
type Refactoring struct {
	Key         string // that dbo.__RefactorLog of a database has once it is done there
	ElementType string // such as SqlSimpleColumn
	ElementName string // the full name that it had then
	NewName     string // the last part of the new one, without brackets; empty if the schema is another
	NewSchema   string // without brackets
}

func (f Refactoring) String() string {
	if f.NewSchema != "" {
		return fmt.Sprintf("%s %s to the schema %s", f.ElementType, f.ElementName, model.JoinName(f.NewSchema))
	}
	return fmt.Sprintf("%s %s to %s", f.ElementType, f.ElementName, model.JoinName(f.NewName))
}

// RefactorLog is the rename log of a package, in its order; nil if it has none.
func RefactorLog(p *dacpac.Package) ([]Refactoring, error) {
	b, err := p.Read(dacpac.KindRefactorLog)
	if err != nil || b == nil {
		return nil, err
	}
	out, err := readRefactorLog(b)
	if err != nil {
		return nil, fmt.Errorf("dac: refactor.xml: %w: %w", dacpac.ErrFormat, err)
	}
	return out, nil
}

func readRefactorLog(b []byte) ([]Refactoring, error) {
	var log struct {
		XMLName    xml.Name `xml:"Operations"`
		Operations []struct {
			Name       string `xml:"Name,attr"`
			Key        string `xml:"Key,attr"`
			Properties []struct {
				Name  string `xml:"Name,attr"`
				Value string `xml:"Value,attr"`
			} `xml:"Property"`
		} `xml:"Operation"`
	}
	if err := xml.Unmarshal(bytes.TrimPrefix(b, []byte("\ufeff")), &log); err != nil {
		return nil, err
	}
	var out []Refactoring
	for _, x := range log.Operations {
		f := Refactoring{Key: strings.ToLower(strings.Trim(x.Key, "{}"))}
		last := func(s string) string {
			if p, err := model.SplitName(s); err == nil && len(p) == 1 {
				return p[0]
			}
			return s
		}
		for _, p := range x.Properties {
			switch p.Name {
			case "ElementName":
				f.ElementName = p.Value
			case "ElementType":
				f.ElementType = p.Value
			case "NewName":
				f.NewName = last(p.Value)
			case "NewSchema":
				f.NewSchema = last(p.Value)
			}
		}
		switch {
		case x.Name == "Rename Refactor":
			f.NewSchema = ""
		case x.Name == "Move Schema":
			f.NewName = ""
		default:
			return nil, fmt.Errorf("the operation %q is not known", x.Name)
		}
		if !isGUID(f.Key) {
			return nil, fmt.Errorf("the key %q is no GUID", x.Key)
		}
		if _, err := model.SplitName(f.ElementName); err != nil || f.NewName == "" && f.NewSchema == "" {
			return nil, fmt.Errorf("the operation %s has no names", f.Key)
		}
		out = append(out, f)
	}
	return out, nil
}

// isGUID keeps anything else out of the script, which has the key in a literal.
func isGUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range []byte(s) {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !strings.ContainsRune("0123456789abcdef", rune(c)) {
			return false
		}
	}
	return true
}

// Renamed is a [Refactoring] that a plan carries out, with the full names before and after it.
type Renamed struct {
	Refactoring
	From, To string
	Type     string // of the element
}

// SkippedRefactoring is one that it does not, and why. It counts as done all the same.
type SkippedRefactoring struct {
	Refactoring
	Why string
}

const refactorLogTable = "[dbo].[__RefactorLog]"

// withoutRefactorLog is the target without the table of the tools' own, which no source has and which is not to go.
func withoutRefactorLog(source, target *model.Model) *model.Model {
	is := func(e *model.Element) bool {
		return e.Type == "SqlTable" && strings.EqualFold(e.Name, refactorLogTable)
	}
	if slices.ContainsFunc(source.Elements, is) || !slices.ContainsFunc(target.Elements, is) {
		return target
	}
	out := *target
	out.Elements = slices.DeleteFunc(slices.Clone(target.Elements), func(e *model.Element) bool {
		for _, r := range []string{"DefiningTable", "IndexedObject", "Subject", "Parent", "Host", "SecuredObject"} {
			for _, n := range e.Relationship(r) {
				if p, err := model.SplitName(n.Name()); err == nil && len(p) >= 2 && strings.EqualFold(model.JoinName(p[:2]...), refactorLogTable) {
					return true
				}
			}
		}
		return is(e)
	})
	return &out
}

// renames is what the rename log comes to for a target.
type renames struct {
	done    []Renamed
	skipped []SkippedRefactoring
	// The rest is only there if something is done.
	target *model.Model // as it is once the statements have run, but for what they drop, until settle
	now    map[*model.Element]*model.Element
	former map[*model.Element]string
	way    *ddl.Way

	again   []*model.Element                    // of the source, or added to it: what has to be created for it was dropped
	dropped map[*model.Element]bool             // of target
	gone    map[*model.Element]bool             // those of dropped that stay so
	columns map[*model.Element][]*model.Element // the computed ones that were dropped, by table of target
}

// rename finds out what the log does. refused is what of the target cannot go.
func (o *PublishOptions) rename(source, target *model.Model, platform model.Platform, excluded map[string]bool, refused map[*model.Element]error) (*renames, error) {
	deployed := map[string]bool{}
	for _, k := range o.Deployed {
		deployed[strings.ToLower(strings.Trim(k, "{}"))] = true
	}
	var log []Refactoring
	for _, f := range o.Refactorings {
		if !deployed[f.Key] {
			log = append(log, f)
		}
	}
	r := &renames{}
	if len(log) == 0 {
		return r, nil
	}
	type step struct {
		at       int // in log
		e, table *model.Element
		from, to string
	}
	var steps []step
	before := ddl.New(target, platform)
	isOut := map[string]bool{} // the excluded elements, by type and name
	for _, e := range target.Elements {
		if isIn(before, e, excluded) {
			isOut[e.Type+e.Name] = true
		}
	}
	why := map[int]string{}
	for again := true; again; {
		again, steps = false, nil
		r.target = target.Clone()
		for i, f := range log {
			if why[i] != "" {
				continue
			}
			x := finder{r.target}
			e, table := x.find(f)
			to := ""
			switch {
			case e == nil:
				why[i] = "it is not there"
			case isOut[e.Type+e.Name] || table != nil && isOut[table.Type+table.Name]:
				why[i] = "ExcludeObjectTypes leaves it alone"
			case !ddl.CanRename(e.Type, f.NewSchema != ""):
				why[i] = "the server has no other name for a " + e.Type
			default:
				p, err := model.SplitName(e.Name)
				if err != nil {
					return nil, err
				}
				if f.NewSchema != "" {
					p[0] = f.NewSchema
				} else {
					p[len(p)-1] = f.NewName
				}
				if to = model.JoinName(p...); to == e.Name {
					why[i] = "it has that name"
				} else if x.taken(e, table, to) {
					why[i] = "there is something of that name"
				}
			}
			if why[i] != "" {
				continue
			}
			s := step{at: i, e: e, table: table, from: e.Name, to: to}
			if err := r.target.Rename(e, to); err != nil {
				why[i] = err.Error()
				continue
			}
			steps = append(steps, s)
			if table == nil {
				continue
			}
			// The server gives the column of the history the same name.
			for _, n := range table.Relationship("TemporalSystemVersioningHistoryTable") {
				was, _ := model.SplitName(s.from)
				if h := x.top("SqlTable", n.Name()); h != nil {
					if c := columnNamed(h, was[2], x.fold()); c != nil {
						p, _ := model.SplitName(c.Name)
						if err := r.target.Rename(c, model.JoinName(p[0], p[1], f.NewName)); err != nil {
							return nil, err
						}
					}
				}
			}
		}
		// What the source does not have under the last name would be lost to it: its rows would stay under a name that nobody knows.
		y := finder{source}
		for _, s := range steps {
			found := false
			if s.table != nil {
				p, _ := model.SplitName(s.e.Name)
				t := y.top("SqlTable", s.table.Name)
				found = t != nil && columnNamed(t, p[2], y.fold()) != nil
			} else {
				found = y.top(s.e.Type, s.e.Name) != nil
			}
			if !found && why[s.at] == "" {
				why[s.at], again = "the source has nothing of the new name", true
			}
		}
	}
	for i, f := range log {
		if why[i] != "" {
			r.skipped = append(r.skipped, SkippedRefactoring{f, why[i]})
		}
	}
	if len(steps) == 0 {
		r.target = nil
		return r, nil
	}

	r.now, r.former = map[*model.Element]*model.Element{}, map[*model.Element]string{}
	old := map[*model.Element]*model.Element{}
	for i, e := range target.Elements {
		n := r.target.Elements[i]
		r.now[e], old[n] = n, e
		if e.Name != n.Name {
			r.former[n] = e.Name
		}
		columns := n.Relationship("Columns")
		for j, c := range e.Relationship("Columns") {
			if c.Element != nil {
				r.now[c.Element], old[columns[j].Element] = columns[j].Element, c.Element
			}
		}
	}
	var all []ddl.Rename
	for _, s := range steps {
		x := ddl.Rename{Element: old[s.e], From: s.from, To: s.to}
		if s.table != nil {
			x.Table = old[s.table]
		}
		all = append(all, x)
		r.done = append(r.done, Renamed{log[s.at], s.from, s.to, s.e.Type})
	}
	var err error
	r.way, err = before.MakeWay(all, refused)
	return r, err
}

// settle takes what makes way for the renames out of the target, and gives the source with what has to come back though it does not have it.
// diff is of the source and r.target.
func (r *renames) settle(o *PublishOptions, diff *compare.Diff, source *model.Model, g *ddl.Generator, kept, excluded map[string]bool) (*model.Model, error) {
	only := map[*model.Element]bool{}
	for _, c := range diff.Changes {
		if c.Kind == compare.Drop {
			only[c.Target] = true
		}
	}
	r.dropped, r.gone, r.columns = map[*model.Element]bool{}, map[*model.Element]bool{}, map[*model.Element][]*model.Element{}
	for _, e := range r.way.Drop {
		r.dropped[r.now[e]] = true
	}
	for again := true; again; { // on something on something
		again = false
		for e := range r.dropped {
			if only[e] && !r.gone[e] && o.drops(e.Type) && !kept[e.Type] && !isIn(g, e, excluded) &&
				!slices.ContainsFunc(g.On(e), func(x *model.Element) bool { return only[x] && !r.gone[x] }) {
				r.gone[e], again = true, true
			}
		}
	}
	out := *source
	out.Elements = slices.Clone(source.Elements)
	var problems []error
	for _, e := range r.way.Drop {
		n := r.now[e]
		switch y := diff.Pairs[n]; {
		case r.gone[n]:
		case y != nil && (!r.way.Named[e] || !isIn(g, n, excluded)):
			r.again = append(r.again, y)
		case r.way.Named[e]:
			problems = append(problems, fmt.Errorf("%s: %w: a rename needs it out of the way, and it cannot be created again with the new name in its text", e.Type+" "+e.Name, ddl.ErrUnsupported))
		default:
			out.Elements = append(out.Elements, n)
			r.again = append(r.again, n)
		}
	}
	for t, columns := range r.way.Columns {
		n := r.now[t]
		if diff.Pairs[n] == nil || isIn(g, n, excluded) {
			problems = append(problems, fmt.Errorf("%s: %w: a rename needs its computed column %s out of the way, and only the target has it", t.Name, ddl.ErrUnsupported, columns[0].Name))
			continue
		}
		for _, c := range columns {
			r.columns[n] = append(r.columns[n], r.now[c])
		}
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	r.target.Elements = slices.DeleteFunc(r.target.Elements, func(e *model.Element) bool { return r.dropped[e] })
	for t, columns := range r.columns {
		for i, x := range t.Relationships {
			if x.Name == "Columns" {
				t.Relationships[i].Entries = slices.DeleteFunc(x.Entries, func(n model.Entry) bool { return slices.Contains(columns, n.Element) })
			}
		}
	}
	return &out, nil
}

// tables is those that lost a computed column, in the order of the target.
func (r *renames) tables() []*model.Element {
	if r == nil {
		return nil
	}
	return slices.SortedFunc(maps.Keys(r.columns), func(a, b *model.Element) int { return strings.Compare(a.Name, b.Name) })
}

// finder finds elements by names that are not spelled as in the file.
type finder struct{ *model.Model }

func (x finder) fold() bool { return !x.CaseSensitive }

func (x finder) same(a, b string) bool { return a == b || x.fold() && strings.EqualFold(a, b) }

// top is the element of a type and a name.
func (x finder) top(typ, name string) *model.Element {
	for _, e := range x.Elements {
		if e.Type == typ && x.same(e.Name, name) {
			return e
		}
	}
	return nil
}

func columnNamed(table *model.Element, name string, fold bool) *model.Element {
	for _, n := range table.Relationship("Columns") {
		if n.Element == nil {
			continue
		}
		if p, err := model.SplitName(n.Element.Name); err == nil && (p[len(p)-1] == name || fold && strings.EqualFold(p[len(p)-1], name)) {
			return n.Element
		}
	}
	return nil
}

// find is what a refactoring is about: of a column, with its table. As with Microsoft's, an object is found also if it is of another type than the log has.
func (x finder) find(f Refactoring) (e, table *model.Element) {
	switch f.ElementType {
	case "SqlSimpleColumn", "SqlComputedColumn", "SqlColumnSet":
		p, err := model.SplitName(f.ElementName)
		if err != nil || len(p) != 3 {
			return nil, nil
		}
		t := x.top("SqlTable", model.JoinName(p[:2]...))
		if t == nil {
			return nil, nil
		}
		if e = columnNamed(t, p[2], x.fold()); e == nil {
			return nil, nil
		}
		return e, t
	}
	if e := x.top(f.ElementType, f.ElementName); e != nil {
		return e, nil
	}
	for _, e := range x.Elements {
		if x.same(e.Name, f.ElementName) && ddl.CanRename(e.Type, f.NewSchema != "") {
			return e, nil
		}
	}
	return nil, nil
}

// taken reports whether something else has the name that e is to have.
func (x finder) taken(e, table *model.Element, to string) bool {
	if table != nil {
		p, _ := model.SplitName(to)
		c := columnNamed(table, p[2], x.fold())
		return c != nil && c != e
	}
	return slices.ContainsFunc(x.Elements, func(y *model.Element) bool { return y != e && x.same(y.Name, to) })
}
