package catalog

import (
	"github.com/radix29/gosqlpackage/dac/internal/permission"
	"github.com/radix29/gosqlpackage/dac/model"
)

// Classes of what a permission is on or an extended property belongs to.
const (
	onDatabase          = 0
	onObject            = 1 // or a column
	onParameter         = 2
	onSchema            = 3
	onPrincipal         = 4
	onType              = 6
	onIndex             = 7
	onTableTypeColumn   = 8
	onXMLSchemas        = 10
	onMessageType       = 15
	onContract          = 16
	onService           = 17
	onServiceBinding    = 18
	onRoute             = 19
	onDataSpace         = 20
	onPartitionFunction = 21
	onFullTextCatalog   = 23
	onFullTextStopList  = 29
	onPropertyList      = 31
)

// permissions reads those on what the model has. That is not all of them: the ones on objects in
// sys, which Extract leaves out as well, and on what is not read are passed over.
func (r *reader) permissions() error {
	if r.o.IgnorePermissions {
		return nil
	}
	type key struct {
		class, id, grantee, grantor int
		name                        string
	}
	of := map[key]*model.Element{} // those on whole objects
	return r.query("permissions", `
SELECT p.class, p.major_id, p.minor_id, p.grantee_principal_id, p.grantor_principal_id, p.permission_name, RTRIM(p.state),
	ISNULL(COALESCE(o.schema_id, t.schema_id, x.schema_id), 0), ISNULL(COALESCE(o.name, t.name, x.name, fc.name, fl.name, pl.name, mt.name COLLATE DATABASE_DEFAULT, sc.name COLLATE DATABASE_DEFAULT, sv.name COLLATE DATABASE_DEFAULT, rb.name COLLATE DATABASE_DEFAULT, rt.name COLLATE DATABASE_DEFAULT), N''), ISNULL(c.name, N'')
FROM sys.database_permissions p
LEFT JOIN sys.objects o ON p.class = 1 AND o.object_id = p.major_id AND o.is_ms_shipped = 0 AND `+objectRead+`
LEFT JOIN sys.columns c ON c.object_id = o.object_id AND c.column_id = p.minor_id
LEFT JOIN sys.types t ON p.class = 6 AND t.user_type_id = p.major_id AND t.is_user_defined = 1 AND t.is_assembly_type = 0
LEFT JOIN sys.xml_schema_collections x ON p.class = 10 AND x.xml_collection_id = p.major_id
LEFT JOIN sys.fulltext_catalogs fc ON p.class = 23 AND fc.fulltext_catalog_id = p.major_id
LEFT JOIN sys.fulltext_stoplists fl ON p.class = 29 AND fl.stoplist_id = p.major_id
LEFT JOIN sys.registered_search_property_lists pl ON p.class = 31 AND pl.property_list_id = p.major_id
LEFT JOIN sys.service_message_types mt ON p.class = 15 AND mt.message_type_id = p.major_id AND mt.message_type_id >= 65536
LEFT JOIN sys.service_contracts sc ON p.class = 16 AND sc.service_contract_id = p.major_id AND sc.service_contract_id >= 65536
LEFT JOIN sys.services sv ON p.class = 17 AND sv.service_id = p.major_id AND sv.service_id >= 65536
LEFT JOIN sys.remote_service_bindings rb ON p.class = 18 AND rb.remote_service_binding_id = p.major_id
LEFT JOIN sys.routes rt ON p.class = 19 AND rt.route_id = p.major_id
WHERE p.class IN (0, 1, 3, 4, 6, 10, 15, 16, 17, 18, 19, 23, 29, 31) AND p.major_id >= 0 AND NOT (p.class = 0 AND p.grantee_principal_id = 1)
ORDER BY p.class, p.major_id, p.minor_id, p.grantee_principal_id, p.grantor_principal_id, p.type`, func(scan func(...any) error) error {
		var k key
		var minor, schema int
		var state, name, column string
		if err := scan(&k.class, &k.id, &minor, &k.grantee, &k.grantor, &k.name, &state, &schema, &name, &column); err != nil {
			return err
		}
		if k.class == onRoute && !r.o.Routes { // which is listed
			return nil
		}
		if k.class != onDatabase && k.class != onSchema && k.class != onPrincipal && name == "" {
			return nil
		}
		grantee, err := r.principal(k.grantee)
		if err != nil {
			return err
		}
		grantor, err := r.principal(k.grantor)
		if err != nil {
			return err
		}
		// The columns of a graph table have other names in the package.
		var parts []string
		if minor != 0 {
			if o := r.objects[k.id]; o != nil && o.columns[minor] != nil {
				column = o.columns[minor].name
			}
			if column == "" {
				return changed("column", minor)
			}
			parts = []string{column}
		}
		on := func(names ...string) (model.Entry, []string) {
			all := append(names, parts...)
			return refer(model.JoinName(all...)), all
		}
		var class string
		var to model.Entry
		var names []string
		withGrantor := false
		switch k.class {
		case onDatabase:
			class, to = "Database", r.ofDatabase()
		case onObject:
			class, withGrantor = "Object", true
			to, names = on(r.schemaNames[schema], name)
		case onSchema:
			class, names = "Schema", []string{r.schemaNames[k.id]}
			if to = r.schema(k.id); to.Reference.External != "" {
				to.Reference.Type = "SqlSchema"
			}
		case onPrincipal:
			p, err := r.principal(k.id)
			if err != nil {
				return err
			}
			names = []string{p.name}
			switch to = p.entry(); p.kind {
			case "R":
				class = "Role"
			case "A":
				class, withGrantor = "ApplicationRole", true
			default:
				class, withGrantor = "User", true
				if to.Reference.External != "" {
					to.Reference.Type = "SqlUser"
				}
			}
		case onType:
			class = "Type"
			to, names = on(r.schemaNames[schema], name)
		case onXMLSchemas:
			class = "XmlSchemaCollection"
			to, names = on(r.schemaNames[schema], name)
		case onFullTextCatalog:
			class = "FullTextCatalog"
			to, names = on(name)
		case onFullTextStopList:
			class = "FullTextStopList"
			to, names = on(name)
		case onPropertyList:
			class = "SearchPropertyList"
			to, names = on(name)
		case onMessageType, onContract, onService, onServiceBinding, onRoute:
			class = map[int]string{onMessageType: "MessageType", onContract: "Contract", onService: "Service", onServiceBinding: "RemoteServiceBinding", onRoute: "Route"}[k.class]
			to, names = on(name)
		}
		if state == "R" { // of one column, when the permission is on the table
			e := of[k]
			if e == nil {
				return changed("permission with a revoked column on object", k.id)
			}
			for i := range e.Relationships {
				if x := &e.Relationships[i]; x.Name == "ExcludedColumns" {
					x.Entries = append(x.Entries, to)
					return nil
				}
			}
			relate(e, "ExcludedColumns", to)
			return nil
		}
		number := permission.Number(k.name)
		if number == 0 {
			r.lose("SqlPermissionStatement", model.JoinName(append([]string{k.name, grantee.name}, names...)...), "a permission that is new", held)
			return nil
		}
		action := "Grant"
		if state == "D" {
			action = "Deny"
		}
		e := r.add("SqlPermissionStatement", model.JoinName(append([]string{action + "." + permission.Word(k.name) + "." + class, grantee.name, grantor.name}, names...)...))
		if minor == 0 {
			of[k] = e
		}
		setBool(e, "IsWithGrantOption", state == "W", false)
		if state == "D" {
			setInt(e, "PermissionAction", int(model.Deny), 0)
		}
		setInt(e, "Permission", number, 0)
		relate(e, "Grantee", grantee.entry())
		if withGrantor {
			relate(e, "Grantor", grantor.entry())
		}
		relate(e, "SecuredObject", to)
		return nil
	})
}

// ofDatabase refers to the database, which has no name in a package.
func (r *reader) ofDatabase() model.Entry {
	return model.Entry{Reference: &model.Reference{ID: r.options.ID}}
}

// objectRead is the condition that the model has the object o of sys.objects.
const objectRead = `o.type IN ('U', 'V', 'P', 'RF', 'FN', 'IF', 'TF', 'TR', 'R', 'D', 'C', 'F', 'PK', 'UQ', 'EC', 'SO', 'SN', 'SP', 'SQ')
	AND NOT EXISTS (SELECT 1 FROM sys.extended_properties w
	WHERE w.class = 1 AND w.major_id IN (o.object_id, o.parent_object_id) AND w.minor_id = 0 AND w.name = N'microsoft_database_tools_support')`
