package model

import (
	"fmt"
	"slices"
)

// Clone is a copy of m that shares nothing that can change. The elements are in the same order.
func (m *Model) Clone() *Model {
	out := *m
	out.CustomData = slices.Clone(m.CustomData)
	out.Elements = make([]*Element, len(m.Elements))
	for i, e := range m.Elements {
		out.Elements[i] = e.clone()
	}
	return &out
}

func (e *Element) clone() *Element {
	out := *e
	out.Properties = cloneProperties(e.Properties)
	out.Annotations = cloneAnnotations(e.Annotations)
	out.Attached = slices.Clone(e.Attached)
	out.Relationships = slices.Clone(e.Relationships)
	for i, r := range out.Relationships {
		entries := slices.Clone(r.Entries)
		for j, n := range entries {
			if n.Element != nil {
				entries[j].Element = n.Element.clone()
			}
			if n.Reference != nil {
				entries[j].Reference = new(*n.Reference)
			}
			entries[j].Unresolved = cloneAnnotations(n.Unresolved)
		}
		out.Relationships[i].Entries = entries
	}
	return &out
}

func cloneProperties(ps []Property) []Property {
	out := slices.Clone(ps)
	for i, p := range out {
		if p.Settings != nil {
			out[i].Settings = new(*p.Settings)
		}
	}
	return out
}

func cloneAnnotations(as []*Annotation) []*Annotation {
	out := slices.Clone(as)
	for i, a := range out {
		c := *a
		c.Properties = cloneProperties(a.Properties)
		out[i] = &c
	}
	return out
}

// kindOf tells names apart that can be spelled the same: [s].[t].[x] is a column as well as an index, and [s].[x]
// an object as well as a type.
type kindOfName uint8

const (
	nameOfObject kindOfName = iota
	nameOfType
	nameOfColumn
	nameOfIndex
)

func kindOf(e *Element) kindOfName {
	switch e.Type {
	case "SqlUserDefinedDataType", "SqlTableType", "SqlUserDefinedType", "SqlXmlSchemaCollection":
		return nameOfType
	case "SqlIndex", "SqlColumnStoreIndex", "SqlXmlIndex", "SqlSpatialIndex", "SqlSelectiveXmlIndex", "SqlStatistic",
		"SqlPromotedNodePathForSqlType", "SqlPromotedNodePathForXQueryType": // [s].[t].[index].[path]
		return nameOfIndex
	case "SqlSimpleColumn", "SqlComputedColumn", "SqlColumnSet":
		return nameOfColumn
	}
	return nameOfObject
}

// Rename gives e, an element of m or a column of one, the full name to, as the server does for sp_rename and ALTER SCHEMA … TRANSFER: whatever
// is named after it, or refers to it, follows, and with a table in another schema its constraints and triggers.
// Texts of T-SQL stay as they are. It is an error, and nothing is changed, if the name could be that of something else too.
func (m *Model) Rename(e *Element, to string) error {
	from, err := SplitName(e.Name)
	if err != nil {
		return err
	}
	name, err := SplitName(to)
	if err != nil {
		return err
	}
	if len(name) != len(from) || len(from) < 2 {
		return fmt.Errorf("model: %w: %s cannot become %s", ErrFormat, e.Name, to)
	}
	kind := kindOf(e)
	if kind == nameOfObject || kind == nameOfType {
		for _, x := range m.Elements {
			if k := kindOf(x); x != e && x.Name == e.Name && x.Type != "SqlFullTextIndex" && k != kind && (k == nameOfObject || k == nameOfType) {
				return fmt.Errorf("model: %s is both a %s and a %s", e.Name, e.Type, x.Type)
			}
		}
	}
	old := e.Name
	var parts []*Element // that move to another schema with it
	if len(name) == 2 && name[0] != from[0] {
		for _, x := range m.Elements {
			for _, r := range []string{"DefiningTable", "Parent"} {
				if n := x.Relationship(r); len(n) == 1 && n[0].Reference != nil && n[0].Reference.Name == old {
					parts = append(parts, x)
				}
			}
		}
	}
	x := renaming{kind: kind, from: from, to: name}
	for _, top := range m.Elements {
		x.element(top, top)
	}
	if name[0] == from[0] {
		return nil
	}
	e.moveTo(name[0])
	for _, p := range parts {
		p.moveTo(name[0])
		if inline, ok := p.InlineName(); ok && inline != "" {
			if n, err := SplitName(inline); err == nil && len(n) == 2 {
				p.Annotation(annInlineConstraint).Name = JoinName(name[0], n[1])
			}
		}
		if n, err := SplitName(p.Name); err == nil && len(n) == 2 && n[0] == from[0] {
			if err := m.Rename(p, JoinName(name[0], n[1])); err != nil {
				return err
			}
		}
	}
	return nil
}

// moveTo has e refer to another schema as its own.
func (e *Element) moveTo(schema string) {
	for _, n := range e.Relationship("Schema") {
		if n.Reference != nil {
			*n.Reference = Reference{Name: JoinName(schema)}
			if schema == "dbo" || schema == "sys" || schema == "guest" {
				n.Reference.External = "BuiltIns"
			}
		}
	}
}

type renaming struct {
	kind     kindOfName
	from, to []string
}

// element renames what e and its parts have of the name.
func (x renaming) element(top, e *Element) {
	skip := 0 // parts of a name before that of the object
	switch e.Type {
	case "SqlPermissionStatement":
		skip = 3
	case "SqlExtendedProperty":
		skip = 1
	case "SqlSearchProperty": // [list].[property]
		return
	}
	named := kindOf(e)
	if skip > 0 {
		named = x.onWhat(e)
	}
	if x.isOf(named) {
		e.Name = x.name(e.Name, skip)
	}
	for _, a := range e.Annotations {
		if a.Type == annInlineConstraint && x.kind == nameOfObject {
			a.Name = x.name(a.Name, 0)
		}
	}
	for _, r := range e.Relationships {
		refers := x.kind
		switch r.Name {
		case "KeyName", "UsingPrimaryXmlIndex", "UsingPrimarySelectiveXmlIndex", "ForPrimaryPromotedPath":
			refers = nameOfIndex
		case "SecuredObject", "Host":
			refers = x.onWhat(e)
		case "IndexedObject", "Column", "Columns", "ColumnSpecifications", "IncludedColumns":
			if x.kind == nameOfIndex {
				refers = nameOfColumn
			}
		}
		for _, n := range r.Entries {
			if n.Element != nil {
				x.element(top, n.Element)
			}
			if n.Reference != nil && n.Reference.External == "" && x.isOf(refers) {
				n.Reference.Name = x.name(n.Reference.Name, 0)
			}
		}
	}
}

// isOf reports whether the name can be in one of kind: [s].[t] is also in those of its columns and indexes.
func (x renaming) isOf(kind kindOfName) bool {
	switch x.kind {
	case nameOfColumn, nameOfIndex:
		return kind == x.kind
	}
	return true
}

// onWhat is the kind of what a permission or an extended property is on. A permission is never on an index.
func (x renaming) onWhat(e *Element) kindOfName {
	p, err := SplitName(e.Name)
	if err != nil || e.Type == "SqlPermissionStatement" {
		return nameOfColumn
	}
	if p[0] == "SqlColumn" {
		return nameOfColumn
	}
	if len(p) == 5 {
		return nameOfIndex
	}
	return nameOfObject
}

func (x renaming) name(name string, skip int) string {
	p, err := SplitName(name)
	if err != nil || len(p) < skip+len(x.from) || !slices.Equal(p[skip:skip+len(x.from)], x.from) {
		return name
	}
	copy(p[skip:], x.to)
	return JoinName(p...)
}
