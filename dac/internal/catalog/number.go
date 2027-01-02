package catalog

import (
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// kindOf parts elements that can have the same name, such as a login and its user, or a table
// and a type. The empty kind has principals, objects and columns, never two of one name.
func kindOf(typ string) string {
	switch typ {
	case "SqlUserDefinedDataType", "SqlTableType":
		return "SqlType"
	case "SqlIndex", "SqlColumnStoreIndex", "SqlXmlIndex", "SqlSelectiveXmlIndex", "SqlSpatialIndex", "SqlStatistic":
		return "SqlIndexBase"
	case "SqlSchema", "SqlLogin", "SqlFilegroup", "SqlPartitionFunction", "SqlPartitionScheme", "SqlDatabaseDdlTrigger", "SqlXmlSchemaCollection",
		"SqlFullTextCatalog", "SqlFullTextStopList", "SqlFullTextIndex", "SqlSearchPropertyList", "SqlSearchProperty",
		"SqlMessageType", "SqlContract", "SqlService", "SqlRemoteServiceBinding", "SqlBrokerPriority", "SqlRoute":
		return typ
	}
	return ""
}

// kindMeant is the kind of what a relationship of e refers to by r.
func (r *reader) kindMeant(e *model.Element, relationship string, to *model.Reference) string {
	if kind := r.meant[to]; kind != "" {
		return kind
	}
	name := to.Name
	switch relationship {
	case "Schema", "DefaultSchema":
		return "SqlSchema"
	case "Login", "PartitionFunction", "PartitionScheme", "Type", "XmlSchemaCollection", "SearchPropertyList", "MessageType", "Contract":
		return "Sql" + relationship
	case "Filegroup", "DefaultFilegroup", "FilegroupForTextImage":
		return "SqlFilegroup"
	case "Contracts":
		return "SqlContract"
	case "LocalService":
		return "SqlService"
	case "UsingPrimaryXmlIndex", "UsingPrimarySelectiveXmlIndex":
		return "SqlIndexBase"
	case "Catalog", "StopList":
		return "SqlFullText" + relationship
	case "KeyName": // of a constraint, or of an index, whose name has that of its table
		if parts, err := model.SplitName(name); err == nil && len(parts) == 3 {
			return "SqlIndexBase"
		}
	case "BoundTargets":
		if parts, err := model.SplitName(name); err == nil && len(parts) == 2 {
			return "SqlType"
		}
	case "SecuredObject", "Host": // the name of e begins with the class
		parts, err := model.SplitName(e.Name)
		if err != nil {
			return ""
		}
		class := parts[0]
		if relationship == "SecuredObject" {
			class = "Sql" + class[strings.LastIndexByte(class, '.')+1:]
		}
		switch class {
		case "SqlSchema", "SqlType", "SqlXmlSchemaCollection", "SqlIndexBase", "SqlFilegroup", "SqlPartitionFunction", "SqlPartitionScheme", "SqlDatabaseDdlTrigger",
			"SqlFullTextCatalog", "SqlFullTextStopList", "SqlSearchPropertyList", "SqlMessageType", "SqlContract", "SqlService", "SqlRemoteServiceBinding", "SqlRoute":
			return class
		}
	default:
		if parts, err := model.SplitName(name); strings.HasSuffix(relationship, "Dependencies") && err == nil && len(parts) == 1 {
			return "SqlPartitionFunction"
		}
	}
	return ""
}

// walk calls f for e and all its parts.
func walk(e *model.Element, f func(e *model.Element)) {
	f(e)
	for _, x := range e.Relationships {
		for _, n := range x.Entries {
			if n.Element != nil {
				walk(n.Element, f)
			}
		}
	}
}

// number gives numbers to elements that share their name with one of another kind, and puts them
// into the references to these. One without a number is to the element that has none.
func (r *reader) number() {
	kinds := map[string]map[string]*model.Element{} // by folded name; nil for the empty kind
	for _, top := range r.m.Elements {
		walk(top, func(e *model.Element) {
			if e.Name == "" {
				return
			}
			name, kind := r.fold(e.Name), kindOf(e.Type)
			if kinds[name] == nil {
				kinds[name] = map[string]*model.Element{}
			}
			if kind == "" {
				e = nil
			}
			kinds[name][kind] = e
		})
	}
	shared := map[string]map[string]*model.Element{}
	for name, of := range kinds {
		if len(of) > 1 {
			shared[name] = of
		}
	}
	if len(shared) == 0 {
		return
	}
	for _, top := range r.m.Elements { // in their order, so that the numbers are the same each time
		if e := shared[r.fold(top.Name)][kindOf(top.Type)]; e == top {
			r.id++
			top.ID = r.id
		}
	}
	for _, top := range r.m.Elements {
		walk(top, func(e *model.Element) {
			for _, x := range e.Relationships {
				for _, n := range x.Entries {
					if n.Reference == nil || n.Reference.External != "" || n.Reference.Name == "" {
						continue
					}
					if of := shared[r.fold(n.Reference.Name)]; of != nil {
						if to := of[r.kindMeant(e, x.Name, n.Reference)]; to != nil {
							n.Reference.ID = to.ID
						}
					}
				}
			}
		})
	}
}
