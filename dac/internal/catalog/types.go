package catalog

import (
	"database/sql"

	"github.com/radix29/gosqlpackage/dac/model"
)

type typeName struct {
	schema int
	name   string
	base   string // of the system type, for an alias type
	alias  bool   // or any other type of a user
}

func (r *reader) types() error {
	r.typeNames = map[int]typeName{}
	return r.query("types", `
SELECT t.user_type_id, t.schema_id, t.name, t.is_user_defined, CONVERT(bit, IIF(t.is_user_defined = 1 AND t.is_table_type = 0 AND t.is_assembly_type = 0, 1, 0)),
	ISNULL(b.name, t.name), t.max_length, t.precision, t.scale, t.is_nullable
FROM sys.types t LEFT JOIN sys.types b ON b.user_type_id = t.system_type_id AND t.is_user_defined = 1
ORDER BY t.user_type_id`, func(scan func(...any) error) error {
		var id int
		var t typeName
		var isAlias, nullable bool
		var use typeUse
		if err := scan(&id, &t.schema, &t.name, &t.alias, &isAlias, &t.base, &use.maxLength, &use.precision, &use.scale, &nullable); err != nil {
			return err
		}
		if t.base == "timestamp" {
			t.base = "rowversion"
		}
		r.typeNames[id] = t
		if !isAlias {
			return nil
		}
		e := r.add("SqlUserDefinedDataType", model.JoinName(r.schemaNames[t.schema], t.name))
		setBool(e, "IsNullable", nullable, true)
		facets(e, t.base, use)
		relate(e, "Schema", r.schema(t.schema))
		relate(e, "Type", builtIn(t.base))
		return nil
	})
}

// typeUse is a type as a column has it.
type typeUse struct {
	id, maxLength, precision, scale, dimensions, vectorBase int
	xmlDocument                                             bool
	xmlCollection                                           string // its full name
}

func (r *reader) typeSpecifier(u typeUse) (*model.Element, error) {
	t, ok := r.typeNames[u.id]
	if !ok {
		return nil, changed("type", u.id)
	}
	e := &model.Element{Type: "SqlTypeSpecifier"}
	const sysname, hierarchyid, geography = 256, 128, 130
	switch {
	case t.alias:
		relate(e, "Type", refer(model.JoinName(r.schemaNames[t.schema], t.name)))
		return e, nil
	case u.id == sysname, u.id >= hierarchyid && u.id <= geography:
		relate(e, "Type", builtIn("sys", t.name))
		return e, nil
	case t.base == "xml":
		e.Type = "SqlXmlTypeSpecifier"
		if u.xmlDocument {
			setInt(e, "XmlStyle", int(model.XMLDocument), 0)
		}
		if u.xmlCollection != "" {
			relate(e, "XmlSchemaCollection", refer(u.xmlCollection))
		}
	case t.base == "vector":
		e.Type = "SqlVectorTypeSpecifier"
	}
	facets(e, t.base, u)
	relate(e, "Type", builtIn(t.base))
	return e, nil
}

// facets sets what a type has in parentheses, 0 left out: datetime2(0) says nothing.
func facets(e *model.Element, base string, u typeUse) {
	length := u.maxLength
	switch base {
	case "nchar", "nvarchar":
		if length > 0 {
			length /= 2
		}
		fallthrough
	case "char", "varchar", "binary", "varbinary":
		if length < 0 {
			set(e, "IsMax", "True")
		} else {
			setInt(e, "Length", length, 0)
		}
	case "decimal", "numeric":
		setInt(e, "Scale", u.scale, 0)
		setInt(e, "Precision", u.precision, 0)
	case "float":
		setInt(e, "Precision", u.precision, 0)
	case "time", "datetime2", "datetimeoffset":
		setInt(e, "Scale", u.scale, 0)
	case "vector":
		setInt(e, "Dimension", u.dimensions, 0)
		setInt(e, "BaseType", u.vectorBase, int(model.VectorFloat32))
	}
}

func (r *reader) xmlSchemas() error {
	return r.query("XML schema collections", `
SELECT c.schema_id, c.name, CONVERT(nvarchar(max), xml_schema_namespace(s.name, c.name))
FROM sys.xml_schema_collections c JOIN sys.schemas s ON s.schema_id = c.schema_id WHERE s.name <> N'sys' ORDER BY c.xml_collection_id`,
		func(scan func(...any) error) error {
			var schema int
			var name string
			var text sql.NullString
			if err := scan(&schema, &name, &text); err != nil {
				return err
			}
			path := model.JoinName(r.schemaNames[schema], name)
			xsd, err := definition(text, path)
			if err != nil {
				return err
			}
			if xsd, err = indentXML(xsd); err != nil {
				return err
			}
			e := r.add("SqlXmlSchemaCollection", path)
			setScript(e, "SchemaExpression", literal(xsd, true))
			relate(e, "Schema", r.schema(schema))
			return nil
		})
}
