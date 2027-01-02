package ddl

import (
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/internal/permission"
	"github.com/radix29/gosqlpackage/dac/model"
)

// permissionSince has the permissions that SQL Server 2016 does not know. Where only
// a range of versions is known it is the oldest: the server refuses the rest itself.
var permissionSince = map[int]int{
	1119: 14, 1138: 14,
	1112: 15, 1113: 15, 1118: 15, 1120: 15, 1121: 15, 1137: 15,
	1122: 16, 1123: 16, 1124: 16, 1125: 16, 1126: 16, 1127: 16, 1128: 16, 1129: 16, 1130: 16, 1158: 16, 1160: 16, 1162: 16,
	1139: 16, 1140: 16, 1141: 16, 1142: 16, 1143: 16, 1144: 16, 1145: 16, 1153: 16, 1155: 16,
	1164: 17, 1165: 17, 1166: 17, 1167: 17,
}

var years = map[int]string{14: "2017", 15: "2019", 16: "2022", 17: "2025"}

const (
	permissionConnect              = 1035
	permissionUnmask               = 1105
	permissionColumnMasterKeys     = 1107
	permissionColumnEncryptionKeys = 1108
)

// permission is for when all else is there: it can be on a module that waits for the
// rows. The order among permissions counts too, see [Generator.Create].
func (b *builder) permission(p model.Permission) {
	b.afterRows = true
	class, grantor, ok := b.permissionName(p)
	if !ok {
		return
	}
	name := permission.Name(p.Permission)
	if name == "" {
		b.unsupported("permission %d", p.Permission)
	}
	if major := permissionSince[p.Permission]; major != 0 {
		b.since(major, years[major], "the permission "+name)
	}
	if p.Permission == permissionUnmask && class != "Database" {
		b.since(16, "2022", "UNMASK on less than the database")
	}
	sql := keyword(b, "permission action", p.PermissionAction, map[model.PermissionAction]string{model.Grant: "GRANT ", model.Deny: "DENY "}) +
		name + b.securable(class, p.SecuredObject) + " TO " + b.name(p.Grantee.Name, 1)
	switch {
	case p.PermissionAction == model.Deny && p.IsWithGrantOption:
		b.invalid("DENY with the grant option")
	case p.PermissionAction == model.Deny:
		sql += " CASCADE" // refused without it when the grantee has granted it
	case p.IsWithGrantOption:
		sql += " WITH GRANT OPTION"
	}
	b.add(sql + grantor + ";")
}

// permissionName is what the name of a permission tells: the class of the object that it is
// on, and the AS clause with who granted it, empty for dbo.
func (b *builder) permissionName(p model.Permission) (class, grantor string, ok bool) {
	// [Grant.Select.Object].[grantee].[grantor].[dbo].[Customer]: only the name tells
	// what kind of object it is on, and the grantor of one that is not on an object.
	parts, err := model.SplitName(p.Name)
	if err != nil || len(parts) < 3 || strings.Count(parts[0], ".") != 2 {
		b.invalid("the name %q of a permission", p.Name)
		return "", "", false
	}
	switch {
	case p.Grantor != nil:
		grantor = " AS " + b.name(p.Grantor.Name, 1)
		if b.lexicon.key(p.Grantor.Name) == b.lexicon.key(b.formerOwner) {
			grantor = ""
		}
	case parts[2] != "dbo" && b.lexicon.key(model.JoinName(parts[2])) != b.lexicon.key(b.formerOwner):
		// Microsoft leaves this one out, and the owner becomes the grantor.
		grantor = " AS " + model.JoinName(parts[2])
	}
	return classOf(p.Element), grantor, true
}

func (b *builder) securable(class string, r model.Reference) string {
	switch class {
	case "Database":
		if b.find(r, "SqlDatabaseOptions") == nil {
			b.invalid("a permission on the database that is on %s", r)
		}
		return ""
	case "Object":
		if p, err := model.SplitName(r.Name); err == nil && len(p) == 3 {
			return " ON OBJECT::" + model.JoinName(p[:2]...) + " (" + model.JoinName(p[2]) + ")"
		}
		return " ON OBJECT::" + b.name(r.Name, 2)
	case "Schema":
		return " ON SCHEMA::" + b.name(r.Name, 1)
	case "User":
		return " ON USER::" + b.name(r.Name, 1)
	case "Role":
		return " ON ROLE::" + b.name(r.Name, 1)
	case "Type":
		return " ON TYPE::" + b.name(r.Name, 2)
	case "XmlSchemaCollection":
		return " ON XML SCHEMA COLLECTION::" + b.name(r.Name, 2)
	case "FullTextCatalog":
		return " ON FULLTEXT CATALOG::" + b.name(r.Name, 1)
	case "FullTextStopList":
		return " ON FULLTEXT STOPLIST::" + b.name(r.Name, 1)
	case "SearchPropertyList":
		return " ON SEARCH PROPERTY LIST::" + b.name(r.Name, 1)
	case "ApplicationRole":
		return " ON APPLICATION ROLE::" + b.name(r.Name, 1)
	case "MessageType":
		return " ON MESSAGE TYPE::" + b.name(r.Name, 1)
	case "Contract":
		return " ON CONTRACT::" + b.name(r.Name, 1)
	case "Service":
		return " ON SERVICE::" + b.name(r.Name, 1)
	case "RemoteServiceBinding":
		return " ON REMOTE SERVICE BINDING::" + b.name(r.Name, 1)
	case "Route":
		return " ON ROUTE::" + b.name(r.Name, 1)
	}
	b.unsupported("a permission on an object of class %s", class)
	return ""
}

// defaults is what the server grants by itself, and the model does not have.
type defaults struct {
	connect map[*model.Element]bool // users that have, or are denied, CONNECT
	public  []int                   // permissions that public has in each new database
	kept    bool                    // the model has no permissions, and that says nothing
}

// KeepGrants leaves what the server grants by itself as it is: for a package that was made
// without the permissions, where none of them only means that nobody looked. Otherwise what
// is not in the model is revoked. It is called before any Create.
func (g *Generator) KeepGrants() { g.granted = defaults{kept: true} }

func grantedByDefault(m *model.Model, index *model.Index) defaults {
	d := defaults{connect: map[*model.Element]bool{}}
	// A package from a project tells only what its author granted, and one from a
	// server before 2016 does not know these.
	if p, err := m.Platform(); err == nil && len(m.CustomData) == 0 && (p.Azure || p.Major >= 13) {
		d.public = []int{permissionColumnMasterKeys, permissionColumnEncryptionKeys}
	}
	for _, e := range m.Elements {
		if e.Type != "SqlPermissionStatement" {
			continue
		}
		p, err := model.View[model.Permission](e)
		switch {
		case err != nil: // Create says it
		case p.Permission == permissionConnect:
			if u := findIn(index, p.Grantee, "SqlUser"); u != nil {
				d.connect[u] = true
			}
		case p.Grantee.Name == "[public]":
			d.public = slices.DeleteFunc(d.public, func(n int) bool { return n == p.Permission })
		}
	}
	return d
}
