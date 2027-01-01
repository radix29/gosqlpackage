package catalog

import (
	"database/sql"

	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/model"
)

// fullText reads the objects of full-text search. They are there without the component, but
// for the indexes.
func (r *reader) fullText() error {
	for _, read := range []func() error{r.fullTextCatalogs, r.stopLists, r.propertyLists, r.searchProperties, r.fullTextIndexes} {
		if err := read(); err != nil {
			return err
		}
	}
	return nil
}

// owned adds an element with its owner, a principal by its number.
func (r *reader) owned(typ, name string, owner int) (*model.Element, error) {
	p, err := r.principal(owner)
	if err != nil {
		return nil, err
	}
	e := r.add(typ, model.JoinName(name))
	relate(e, "Authorizer", p.entry())
	return e, nil
}

func (r *reader) fullTextCatalogs() error {
	return r.query("full-text catalogs", `
SELECT name, principal_id, is_default, is_accent_sensitivity_on FROM sys.fulltext_catalogs ORDER BY fulltext_catalog_id`, func(scan func(...any) error) error {
		var name string
		var owner int
		var isDefault, accents bool
		if err := scan(&name, &owner, &isDefault, &accents); err != nil {
			return err
		}
		e, err := r.owned("SqlFullTextCatalog", name, owner)
		if err != nil {
			return err
		}
		set(e, "IsAccentSensitive", map[bool]string{true: "True", false: "False"}[accents]) // always there
		setBool(e, "IsDefault", isDefault, false)
		return nil
	})
}

// stopLists reads them without their words, which a package does not have: the inventory says so.
func (r *reader) stopLists() error {
	return r.query("full-text stoplists", "SELECT name, principal_id FROM sys.fulltext_stoplists ORDER BY stoplist_id", func(scan func(...any) error) error {
		var name string
		var owner int
		if err := scan(&name, &owner); err != nil {
			return err
		}
		_, err := r.owned("SqlFullTextStopList", name, owner)
		return err
	})
}

func (r *reader) propertyLists() error {
	return r.query("search property lists", "SELECT name, principal_id FROM sys.registered_search_property_lists ORDER BY property_list_id", func(scan func(...any) error) error {
		var name string
		var owner int
		if err := scan(&name, &owner); err != nil {
			return err
		}
		_, err := r.owned("SqlSearchPropertyList", name, owner)
		return err
	})
}

func (r *reader) searchProperties() error {
	return r.query("search properties", `
SELECT l.name, p.property_name, LOWER(CONVERT(char(36), p.property_set_guid)), p.property_int_id, ISNULL(p.property_description, N'')
FROM sys.registered_search_properties p JOIN sys.registered_search_property_lists l ON l.property_list_id = p.property_list_id
ORDER BY p.property_list_id, p.property_id`, func(scan func(...any) error) error {
		var list, name, guid, description string
		var number int
		if err := scan(&list, &name, &guid, &number, &description); err != nil {
			return err
		}
		e := r.add("SqlSearchProperty", model.JoinName(list, name))
		set(e, "PropertySetGuid", guid)
		setInt(e, "Identifier", number, -1)
		if description != "" {
			set(e, "Description", description)
		}
		relate(e, "SearchPropertyList", refer(model.JoinName(list)))
		return nil
	})
}

func (r *reader) fullTextColumns() (map[int][]*model.Element, error) {
	all := map[int][]*model.Element{}
	err := r.query("columns of full-text indexes", `
SELECT object_id, column_id, ISNULL(type_column_id, 0), language_id, statistical_semantics FROM sys.fulltext_index_columns ORDER BY object_id, column_id`, func(scan func(...any) error) error {
		var id, indexed, typeColumn, language int
		var semantics bool
		if err := scan(&id, &indexed, &typeColumn, &language, &semantics); err != nil {
			return err
		}
		o := r.objects[id]
		if o == nil {
			return nil
		}
		e := &model.Element{Type: "SqlFullTextIndexColumnSpecifier"}
		setInt(e, "LanguageId", language, -1) // 0 is the neutral one
		setBool(e, "IsPartOfStatisticalSemanticAnalysis", semantics, false)
		for _, x := range []struct {
			relationship string
			id           int
		}{{"Column", indexed}, {"TypeColumn", typeColumn}} {
			if x.id == 0 {
				continue
			}
			c := o.columns[x.id]
			if c == nil {
				return changed("column", x.id)
			}
			relateColumns(e, x.relationship, []*column{c})
		}
		all[id] = append(all[id], e)
		return nil
	})
	return all, err
}

func (r *reader) fullTextIndexes() error {
	columns, err := r.fullTextColumns()
	if err != nil {
		return err
	}
	return r.query("full-text indexes", `
SELECT f.object_id, c.name, i.name, CONVERT(bit, IIF(i.is_primary_key = 1 OR i.is_unique_constraint = 1, 1, 0)), f.is_enabled, RTRIM(f.change_tracking_state), f.stoplist_id, ISNULL(l.name, N''), ISNULL(p.name, N''), f.data_space_id
FROM sys.fulltext_indexes f JOIN sys.fulltext_catalogs c ON c.fulltext_catalog_id = f.fulltext_catalog_id JOIN sys.indexes i ON i.object_id = f.object_id AND i.index_id = f.unique_index_id
LEFT JOIN sys.fulltext_stoplists l ON l.stoplist_id = f.stoplist_id LEFT JOIN sys.registered_search_property_lists p ON p.property_list_id = f.property_list_id
ORDER BY f.object_id`, func(scan func(...any) error) error {
		var id, space int
		var catalog, key, tracking, stopList, propertyList string
		var isConstraint, enabled bool
		var stopListID sql.NullInt64
		if err := scan(&id, &catalog, &key, &isConstraint, &enabled, &tracking, &stopListID, &stopList, &propertyList, &space); err != nil {
			return err
		}
		o := r.objects[id]
		if o == nil {
			return nil
		}
		e := r.add("SqlFullTextIndex", o.path())
		setBool(e, "IsDisabled", !enabled, false)
		// Whether an index without tracking was made WITH NO POPULATION is not in the catalog.
		switch tracking {
		case "A":
		case "M":
			setInt(e, "ChangeTrackingOption", int(model.TrackManual), 0)
		default:
			setInt(e, "ChangeTrackingOption", int(model.TrackOff), 0)
		}
		const ofSystem = 0
		setBool(e, "IsStopListOff", !stopListID.Valid, false)
		setBool(e, "DoUseSystemStopList", stopListID.Valid && stopListID.Int64 == ofSystem, true)
		relate(e, "Catalog", refer(model.JoinName(catalog)))
		relateParts(e, "Columns", columns[id])
		if space != r.defaultFilegroup { // wherever the table is
			relate(e, "Filegroup", r.filegroup(space))
		}
		relate(e, "IndexedObject", refer(o.path()))
		name := o.path(key)
		if isConstraint {
			name = model.JoinName(o.schema, key)
			// One that the server named gets its name, so that there is something to refer to.
			if k := r.unnamed[name]; k != nil {
				k.Name = name
				r.turnNote(k, o.Element)
			}
		}
		relate(e, "KeyName", refer(name))
		if propertyList != "" {
			relate(e, "SearchPropertyList", refer(model.JoinName(propertyList)))
		}
		if stopList != "" {
			relate(e, "StopList", refer(model.JoinName(stopList)))
		}
		return nil
	})
}

// searchesGone finds a full-text index that is left out and that the module e searches: the server does not create
// one without it. The name is that of a table, or of a column of it.
func (r *reader) searchesGone(e *model.Element, name string) (string, bool) {
	parts, err := model.SplitName(name)
	if err != nil || len(parts) < 2 {
		return "", false
	}
	table := model.JoinName(parts[:2]...)
	if _, ok := r.gone[thing{r.fold(table), "SqlFullTextIndex"}]; !ok {
		return "", false
	}
	text, ok := e.ModuleText()
	return table, ok && module.SearchesFullText(text)
}
