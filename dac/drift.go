package dac

import (
	"cmp"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// Drift is how a database differs from what was registered of it.
type Drift struct {
	// Additions are only in the database, Removals only in the registration, and Modifications are in both.
	Additions, Removals, Modifications []DriftItem
	// Others are differences that are no drift to Microsoft's, such as an option of the database or a trigger on it: source is the registration.
	Others []compare.Change
}

// IsDrifted reports whether there is any drift. Others is none.
func (d *Drift) IsDrifted() bool {
	return len(d.Additions)+len(d.Removals)+len(d.Modifications) > 0
}

// DriftKind is what a [DriftItem] is: an object or a part of it, or all permissions or extended properties of one.
type DriftKind string

const (
	DriftObject     DriftKind = "Object"
	DriftPermission DriftKind = "Permission"
	DriftProperty   DriftKind = "ExtendedProperty"
)

// DriftItem is an entry of a DriftReport.
type DriftItem struct {
	Kind DriftKind
	// Name, Parent and Type are of the object, or of the one that the permissions or extended properties are on. Name is empty for
	// a constraint that the server named and for a member of a role; Parent is the schema, the table or the role.
	Name, Parent, Type string
	// Count is the number of permissions or extended properties, and 0 for an object.
	Count int
}

// drifts is the types of objects that count as drift to Microsoft's DriftReport, as observed (docs/format.md § Registration and drift), and those
// whose permissions and extended properties do, but for onlyWhole.
var drifts = func() map[string]bool {
	m := map[string]bool{}
	for _, t := range []string{"SqlTable", "SqlSimpleColumn", "SqlComputedColumn", "SqlColumnSet", "SqlView", "SqlIndex", "SqlColumnStoreIndex", "SqlSpatialIndex", "SqlFullTextIndex", "SqlStatistic",
		"SqlPrimaryKeyConstraint", "SqlUniqueConstraint", "SqlForeignKeyConstraint", "SqlCheckConstraint", "SqlDefaultConstraint", "SqlDmlTrigger",
		"SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction", "SqlSubroutineParameter",
		"SqlSchema", "SqlSequence", "SqlSynonym", "SqlTableType", "SqlUserDefinedDataType", "SqlQueue", "SqlFullTextStopList",
		"SqlUser", "SqlRole", "SqlApplicationRole", "SqlRoleMembership"} {
		m[t] = true
	}
	return m
}()

// onlyWhole is the types of which only a new or a missing one counts: the report has their columns then, and not that their options changed.
var onlyWhole = map[string]bool{"SqlQueue": true, "SqlColumnStoreIndex": true}

// FindDrift compares a database with what was registered of it. The server, unless nil, is asked about expressions, as in [compare.Options].
func FindDrift(ctx context.Context, registered, now *model.Model, server compare.Normalizer) (*Drift, error) {
	o := compare.DefaultOptions()
	o.Normalize = server
	diff, err := compare.Compare(ctx, registered, now, o)
	if err != nil {
		return nil, fmt.Errorf("dac: drift: %w", err)
	}
	return driftOf(diff, registered, now), nil
}

// notRegistered reports whether a property differs only because a registration does not have it, unlike a package of Extract: see [asRegistered].
func notRegistered(c compare.Change, path string) bool {
	switch path {
	case "IsInlineable", "IsInline": // whether the server would inline the function, and not whether it says so
		return c.Source.Property("IsInlineable") != nil
	case "IsSelf", "User":
		return valueOr(c.Target, "IsSelf", "") == "True" && hasName(c.Source, "User")
	case "SqlTriggerType": // AFTER, for FOR too
		return c.Source.Type == "SqlDmlTrigger" && valueOr(c.Source, path, "1") == "2" && valueOr(c.Target, path, "1") == "1"
	case "Login":
		return !hasName(c.Source, path)
	case "DefaultSchema": // one that is not there
		to := c.Target.Relationship(path)
		return !hasName(c.Source, path) && len(to) == 1 && len(to[0].Unresolved) > 0
	}
	return false
}

// asRegistered is m in the form of what Microsoft's Publish registers, without which its tools see drift: a user without the name of its login
// or of a default schema that is not there, and EXECUTE AS SELF as the user that it was, taken for dbo.
func asRegistered(m *model.Model) *model.Model {
	out := *m
	out.Elements = slices.Clone(m.Elements)
	for i, e := range out.Elements {
		x := *e
		x.Relationships = slices.Clone(e.Relationships)
		for j, r := range x.Relationships {
			if r.Name == "Login" && e.Type == "SqlUser" || r.Name == "DefaultSchema" && len(r.Entries) == 1 && len(r.Entries[0].Unresolved) > 0 {
				x.Relationships[j].Entries = []model.Entry{{}}
			}
		}
		if e.Type != "SqlQueue" && valueOr(e, "IsSelf", "") == "True" && !hasName(e, "User") {
			x.Properties = slices.DeleteFunc(slices.Clone(e.Properties), func(p model.Property) bool { return p.Name == "IsSelf" })
			x.Relationships = append(x.Relationships, model.Relationship{Name: "User", Entries: []model.Entry{{Reference: &model.Reference{Name: "[dbo]", External: "BuiltIns"}}}})
		}
		out.Elements[i] = &x
	}
	return &out
}

func hasName(e *model.Element, relationship string) bool {
	return slices.ContainsFunc(e.Relationship(relationship), func(n model.Entry) bool { return n.Name() != "" })
}

func valueOr(e *model.Element, name, otherwise string) string {
	if p := e.Property(name); p != nil {
		return p.Value
	}
	return otherwise
}

// driftOf sorts the differences.
func driftOf(diff *compare.Diff, registered, now *model.Model) *Drift {
	d := &Drift{}
	// What is on a new object, or was on one that is gone, goes without saying.
	whole := map[compare.ChangeKind]map[string]bool{compare.Create: {}, compare.Drop: {}}
	for _, c := range diff.Changes {
		if e := cmpElement(c); c.Kind != compare.Alter && e.Name != "" && parentOf(e) == "" {
			whole[c.Kind][e.Name] = true
		}
	}
	index := map[compare.ChangeKind]*model.Index{compare.Create: registered.Index(), compare.Drop: now.Index(), compare.Alter: now.Index()}
	var changes []compare.Change
	for _, c := range diff.Changes {
		if c.Kind == compare.Alter && parentOf(c.Source) != parentOf(c.Target) { // such as a trigger that is on another table now
			changes = append(changes, compare.Change{Kind: compare.Create, Source: c.Source}, compare.Change{Kind: compare.Drop, Target: c.Target})
		} else {
			changes = append(changes, c)
		}
	}
	for _, c := range changes {
		to := map[compare.ChangeKind]*[]DriftItem{compare.Create: &d.Removals, compare.Drop: &d.Additions, compare.Alter: &d.Modifications}[c.Kind]
		e := cmpElement(c)
		if c.Kind == compare.Alter {
			c.Properties = slices.DeleteFunc(c.Properties, func(p compare.PropertyChange) bool {
				return p.Path == "IsNotTrusted" || notRegistered(c, p.Path)
			})
			if len(c.Properties) == 0 {
				continue
			}
		}
		if kind, on := onWhat(e); kind != "" {
			item, ok := hostItem(index[c.Kind], kind, on)
			if !ok {
				d.other(c)
				continue
			}
			if i := slices.IndexFunc(*to, func(x DriftItem) bool { x.Count = 1; return x == item }); i >= 0 {
				(*to)[i].Count++
				continue
			}
			*to = append(*to, item)
			continue
		}
		switch {
		case !drifts[e.Type], onlyWhole[e.Type] && c.Kind == compare.Alter:
			d.other(c)
			continue
		case c.Kind != compare.Alter && whole[c.Kind][parentOf(e)]:
			continue
		}
		*to = append(*to, objectItem(e))
		if c.Kind == compare.Alter {
			d.parts(c)
		}
	}
	for _, items := range [][]DriftItem{d.Additions, d.Removals, d.Modifications} {
		rank := map[DriftKind]int{DriftObject: 0, DriftPermission: 1, DriftProperty: 2}
		slices.SortStableFunc(items, func(a, b DriftItem) int {
			return cmp.Or(rank[a.Kind]-rank[b.Kind], strings.Compare(a.Type, b.Type), strings.Compare(a.Parent, b.Parent), strings.Compare(a.Name, b.Name))
		})
	}
	return d
}

// other notes a difference that is no drift, but for what only Microsoft's registration has: the files, and two grants of every new database.
func (d *Drift) other(c compare.Change) {
	e := cmpElement(c)
	if e.Type != "SqlFile" && !(e.Type == "SqlPermissionStatement" && strings.Contains(e.Name, ".Database].[public].")) {
		d.Others = append(d.Others, c)
	}
}

// parts adds the columns and parameters that differ in an object.
func (d *Drift) parts(c compare.Change) {
	seen := map[string]bool{}
	for _, p := range c.Properties {
		for _, list := range []string{"Columns", "Parameters"} {
			if !strings.HasPrefix(p.Path, list+".") {
				continue
			}
			part := partOf(c, list, p.Path)
			if part == nil || seen[part.Name] || !drifts[part.Type] {
				continue
			}
			seen[part.Name] = true
			if p.Path != list+"."+part.Name {
				d.Modifications = append(d.Modifications, objectItem(part))
				continue
			}
			if p.Source != nil { // and the target too, if it is a computed column on one side only
				d.Removals = append(d.Removals, objectItem(p.Source))
			}
			if p.Target != nil {
				d.Additions = append(d.Additions, objectItem(p.Target))
			}
		}
	}
}

// partOf is the column or parameter that the path of a property begins with. One name can begin another.
func partOf(c compare.Change, list, path string) (part *model.Element) {
	for _, e := range []*model.Element{c.Target, c.Source} {
		for _, n := range e.Relationship(list) {
			x := n.Element
			if x != nil && x.Name != "" && (part == nil || len(x.Name) > len(part.Name)) && (path == list+"."+x.Name || strings.HasPrefix(path, list+"."+x.Name+".")) {
				part = x
			}
		}
	}
	return part
}

// onWhat is what a permission or an extended property is on. The kind is empty for anything else.
func onWhat(e *model.Element) (DriftKind, *model.Reference) {
	kind, relationship := DriftPermission, "SecuredObject"
	switch e.Type {
	case "SqlPermissionStatement":
	case "SqlExtendedProperty":
		kind, relationship = DriftProperty, "Host"
	default:
		return "", nil
	}
	if r := e.Relationship(relationship); len(r) == 1 {
		return kind, r[0].Reference
	}
	return kind, nil
}

// hostItem is an item for one permission or extended property; false if it is on something that does not count.
func hostItem(index *model.Index, kind DriftKind, on *model.Reference) (DriftItem, bool) {
	if on == nil {
		return DriftItem{}, false
	}
	found := index.Find(*on)
	if i := slices.IndexFunc(found, func(e *model.Element) bool {
		return drifts[e.Type] && !onlyWhole[e.Type] && e.Type != "SqlFullTextIndex"
	}); i >= 0 {
		item := objectItem(found[i])
		item.Kind, item.Count = kind, 1
		return item, true
	}
	if parts, err := model.SplitName(on.Name); len(found) == 0 && err == nil && len(parts) == 1 { // a schema of every database, such as dbo
		return DriftItem{Kind: kind, Name: on.Name, Type: "SqlSchema", Count: 1}, true
	}
	return DriftItem{}, false
}

// parentOf is the table or view that something is on, or empty.
func parentOf(e *model.Element) string {
	for _, r := range []string{"DefiningTable", "IndexedObject", "Subject", "Parent"} {
		if n := e.Relationship(r); len(n) == 1 {
			return n[0].Name()
		}
	}
	return ""
}

// objectItem names an object as Microsoft's does.
func objectItem(e *model.Element) DriftItem {
	item := DriftItem{Kind: DriftObject, Type: e.Type, Parent: parentOf(e)}
	parts, err := model.SplitName(e.Name)
	switch {
	case e.Type == "SqlRoleMembership":
		if r := e.Relationship("Role"); len(r) == 1 {
			item.Parent = r[0].Name()
		}
		return item
	case e.Type == "SqlFullTextIndex":
		if on, err := model.SplitName(item.Parent); err == nil {
			item.Name = "Full-text Index on " + model.JoinName(on[len(on)-1])
		}
		return item
	case err != nil || len(parts) == 0:
		item.Name = e.Name
		return item
	}
	item.Name = model.JoinName(parts[len(parts)-1])
	if item.Parent == "" && len(parts) > 1 {
		item.Parent = model.JoinName(parts[:len(parts)-1]...)
	}
	return item
}

const driftNamespace = "http://schemas.microsoft.com/sqlserver/dac/DriftReport/2012/02"

// MarshalXML writes an item as Microsoft's report has it.
func (x DriftItem) MarshalXML(to *xml.Encoder, _ xml.StartElement) error {
	prefix := map[DriftKind]string{DriftPermission: "Securable", DriftProperty: "Host"}[x.Kind]
	start := xml.StartElement{Name: xml.Name{Local: string(x.Kind)}}
	for _, a := range [][2]string{{"Name", x.Name}, {"Parent", x.Parent}, {"Type", x.Type}} {
		start.Attr = append(start.Attr, xml.Attr{Name: xml.Name{Local: prefix + a[0]}, Value: a[1]})
	}
	if x.Kind != DriftObject {
		start.Attr = append(start.Attr, xml.Attr{Name: xml.Name{Local: "Count"}, Value: fmt.Sprint(x.Count)})
	}
	return to.EncodeElement(struct{}{}, start)
}

// Report writes the drift as a DriftReport, in the form of Microsoft's.
func (d *Drift) Report(w io.Writer) error {
	type items struct{ Items []DriftItem }
	report := struct {
		XMLName                            xml.Name `xml:"DriftReport"`
		Namespace                          string   `xml:"xmlns,attr"`
		Additions, Removals, Modifications items
	}{Namespace: driftNamespace, Additions: items{d.Additions}, Removals: items{d.Removals}, Modifications: items{d.Modifications}}
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return fmt.Errorf("dac: report: %w", err)
	}
	x := xml.NewEncoder(w)
	x.Indent("", "  ")
	if err := x.Encode(report); err != nil {
		return fmt.Errorf("dac: report: %w", err)
	}
	return nil
}

// leftOutNames is for a message.
func leftOutNames(all []ddl.Refused) string {
	var out []string
	for _, r := range all {
		if r.Element != nil {
			out = append(out, strings.TrimSpace(kindName(r.Element.Type)+" "+r.Element.Name))
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	const most = 10
	if n := len(out) - most; n > 0 {
		return strings.Join(out[:most], ", ") + fmt.Sprintf(" and %d more", n)
	}
	return strings.Join(out, ", ")
}
