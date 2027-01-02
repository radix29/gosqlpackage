package catalog

import (
	"database/sql"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// propertyClasses are the names of the kinds of objects in the name of a property's element.
var propertyClasses = map[string]string{
	"U": "SqlTableBase", "V": "SqlView", "P": "SqlProcedure", "RF": "SqlProcedure", "FN": "SqlFunction", "IF": "SqlFunction", "TF": "SqlFunction", "TR": "SqlDmlTrigger",
	"R": "SqlRule", "D": "SqlConstraint", "C": "SqlConstraint", "F": "SqlConstraint", "PK": "SqlConstraint", "UQ": "SqlConstraint", "EC": "SqlConstraint",
	"SO": "SqlSequence", "SN": "SqlSynonym", "SP": "SqlSecurityPolicy", "SQ": "SqlQueue",
}

// extendedProperties reads those of what the model has. Extract leaves out one on the index of
// a key, but for a key without a name of its own. When they are not wanted they are read all
// the same: a constraint without a name of its own gets one by having a property, as in Extract.
func (r *reader) extendedProperties() error {
	return r.query("extended properties", `
SELECT p.class, p.major_id, p.minor_id, p.name, CONVERT(sysname, SQL_VARIANT_PROPERTY(p.value, 'BaseType')), `+constantText("p.value")+`,
	ISNULL(RTRIM(o.type), ''), ISNULL(o.parent_object_id, 0), ISNULL(COALESCE(o.schema_id, t.schema_id, x.schema_id), 0), ISNULL(COALESCE(o.name, t.name, x.name, f.name, g.name, mt.name COLLATE DATABASE_DEFAULT, sc.name COLLATE DATABASE_DEFAULT, sv.name COLLATE DATABASE_DEFAULT, rb.name COLLATE DATABASE_DEFAULT, rt.name COLLATE DATABASE_DEFAULT), N''),
	ISNULL(COALESCE(c.name, a.name, i.name, tc.name), N''), CONVERT(bit, IIF(i.is_primary_key = 1 OR i.is_unique_constraint = 1, 1, 0)), ISNULL(k.is_system_named, 0)
FROM sys.extended_properties p
LEFT JOIN sys.objects o ON p.class IN (1, 2, 7) AND o.object_id = p.major_id AND o.is_ms_shipped = 0 AND `+objectRead+`
LEFT JOIN sys.columns c ON p.class = 1 AND c.object_id = p.major_id AND c.column_id = p.minor_id
LEFT JOIN sys.parameters a ON p.class = 2 AND a.object_id = p.major_id AND a.parameter_id = p.minor_id
LEFT JOIN sys.indexes i ON p.class = 7 AND i.object_id = p.major_id AND i.index_id = p.minor_id
LEFT JOIN sys.key_constraints k ON k.parent_object_id = i.object_id AND k.unique_index_id = i.index_id
LEFT JOIN sys.types t ON p.class IN (6, 8) AND t.user_type_id = p.major_id AND t.is_user_defined = 1 AND t.is_assembly_type = 0
LEFT JOIN sys.table_types tt ON p.class = 8 AND tt.user_type_id = p.major_id
LEFT JOIN sys.columns tc ON tc.object_id = tt.type_table_object_id AND tc.column_id = p.minor_id
LEFT JOIN sys.xml_schema_collections x ON p.class = 10 AND x.xml_collection_id = p.major_id
LEFT JOIN sys.partition_functions f ON p.class = 21 AND f.function_id = p.major_id
LEFT JOIN sys.triggers g ON p.class = 1 AND g.object_id = p.major_id AND g.parent_class = 0 AND g.is_ms_shipped = 0
LEFT JOIN sys.service_message_types mt ON p.class = 15 AND mt.message_type_id = p.major_id AND mt.message_type_id >= 65536
LEFT JOIN sys.service_contracts sc ON p.class = 16 AND sc.service_contract_id = p.major_id AND sc.service_contract_id >= 65536
LEFT JOIN sys.services sv ON p.class = 17 AND sv.service_id = p.major_id AND sv.service_id >= 65536
LEFT JOIN sys.remote_service_bindings rb ON p.class = 18 AND rb.remote_service_binding_id = p.major_id
LEFT JOIN sys.routes rt ON p.class = 19 AND rt.route_id = p.major_id
WHERE p.class IN (0, 1, 2, 3, 4, 6, 7, 8, 10, 15, 16, 17, 18, 19, 20, 21)
ORDER BY p.class, p.major_id, p.minor_id, p.name`, func(scan func(...any) error) error {
		var class, major, minor, parent, schema int
		var name, typ, object, part string
		var base, text sql.NullString
		var key, unnamed bool
		if err := scan(&class, &major, &minor, &name, &base, &text, &typ, &parent, &schema, &object, &part, &key, &unnamed); err != nil {
			return err
		}
		full := []string{r.schemaNames[schema], object}
		var kind string
		var host model.Entry
		switch class {
		case onDatabase:
			kind, full, host = "SqlDatabaseOptions", nil, r.ofDatabase()
		case onSchema:
			kind, full, host = "SqlSchema", []string{r.schemaNames[major]}, r.schema(major)
		case onPrincipal:
			p, err := r.principal(major)
			if err != nil {
				return err
			}
			kind, full, host = "SqlDatabaseSecurityPrincipal", []string{p.name}, p.entry()
		case onDataSpace:
			s, ok := r.spaces[major]
			switch {
			case !ok:
				return changed("data space", major)
			case s.scheme:
				kind, host = "SqlPartitionScheme", refer(model.JoinName(s.name))
			default:
				kind, host = "SqlFilegroup", r.filegroup(major)
			}
			full = []string{s.name}
		default:
			if object == "" || class == onRoute && !r.o.Routes {
				return nil // of something that is not read
			}
			switch class {
			case onObject:
				switch kind = propertyClasses[typ]; {
				case typ == "":
					kind, full = "SqlDatabaseDdlTrigger", []string{object}
				case minor != 0:
					kind = "SqlColumn"
				case typ == "D" && parent == 0:
					kind = "SqlDefault"
				}
			case onParameter:
				kind = "SqlSubroutineParameter"
			case onType:
				kind = "SqlType"
			case onIndex:
				kind = "SqlIndexBase"
				if key && !unnamed {
					return nil
				}
			case onTableTypeColumn:
				kind = "SqlTableTypeColumn"
			case onXMLSchemas:
				kind = "SqlXmlSchemaCollection"
			case onPartitionFunction:
				kind, full = "SqlPartitionFunction", []string{object}
			case onMessageType, onContract, onService, onServiceBinding, onRoute:
				kind = map[int]string{onMessageType: "SqlMessageType", onContract: "SqlContract", onService: "SqlService", onServiceBinding: "SqlRemoteServiceBinding", onRoute: "SqlRoute"}[class]
				full = []string{object}
			}
			if minor != 0 {
				if o := r.objects[major]; class == onObject && o != nil && o.columns[minor] != nil {
					part = o.columns[minor].name // that of a graph table is another
				}
				if part == "" {
					return changed("a part of object", major)
				}
				full = append(full, part)
			}
			host = refer(model.JoinName(full...))
			if e := r.unnamed[host.Name()]; e != nil && kind == "SqlConstraint" {
				e.Name = host.Name() // so that there is something to refer to
				if typ == "PK" || typ == "UQ" {
					r.turnNote(e, r.objects[parent].Element)
				}
			}
			if key {
				host = missing(model.JoinName(full...), "SqlIndex")
			}
		}
		if r.o.IgnoreExtendedProperties {
			return nil
		}
		value := "NULL"
		if text.Valid {
			var err error
			if value, err = constant(base.String, text.String); err != nil {
				return err
			}
		}
		e := r.add("SqlExtendedProperty", model.JoinName(append(append([]string{kind}, full...), name)...))
		setScript(e, "Value", value)
		relate(e, "Host", host)
		return nil
	})
}

// constantText is the SQL for the text of a sql_variant that [constant] reads.
func constantText(v string) string {
	// Style 3 gives each float and real back, 126 each date.
	return strings.ReplaceAll(`CASE CONVERT(sysname, SQL_VARIANT_PROPERTY(@v, 'BaseType'))
	WHEN N'float' THEN CONVERT(nvarchar(50), CONVERT(float, @v), 3) WHEN N'real' THEN CONVERT(nvarchar(50), CONVERT(real, @v), 3)
	WHEN N'money' THEN CONVERT(nvarchar(50), CONVERT(money, @v), 2) WHEN N'smallmoney' THEN CONVERT(nvarchar(50), CONVERT(money, @v), 2)
	WHEN N'binary' THEN CONVERT(nvarchar(max), CONVERT(varbinary(8000), @v), 1) WHEN N'varbinary' THEN CONVERT(nvarchar(max), CONVERT(varbinary(8000), @v), 1)
	WHEN N'date' THEN CONVERT(nvarchar(50), CONVERT(datetime2(0), @v), 126) WHEN N'smalldatetime' THEN CONVERT(nvarchar(50), CONVERT(datetime2(0), @v), 126)
	WHEN N'datetime' THEN CONVERT(nvarchar(50), CONVERT(datetime2(3), @v), 126) WHEN N'datetime2' THEN CONVERT(nvarchar(50), CONVERT(datetime2(7), @v), 126)
	WHEN N'datetimeoffset' THEN CONVERT(nvarchar(50), CONVERT(datetimeoffset(7), @v), 126) WHEN N'time' THEN CONVERT(nvarchar(50), CONVERT(time(7), @v), 126)
	ELSE CONVERT(nvarchar(max), @v) END`, "@v", v)
}
