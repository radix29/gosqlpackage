package ddl

import (
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// permissionNames is PermissionType of Microsoft.SqlServer.Dac.Model, for the
// permissions of a database and what is in it. All but three were seen in packages;
// 1098, 1114 and 1116 cannot be granted on SQL Server and are from the documentation.
var permissionNames = map[int]string{
	1: "INSERT", 2: "SELECT", 3: "UPDATE", 4: "DELETE", 5: "REFERENCES", 7: "CREATE DEFAULT", 8: "CREATE FUNCTION", 9: "CREATE PROCEDURE",
	10: "CREATE RULE", 11: "CREATE TABLE", 12: "CREATE VIEW", 13: "BACKUP DATABASE", 14: "BACKUP LOG", 1001: "ALTER", 1002: "ALTER ANY APPLICATION ROLE",
	1003: "ALTER ANY ASSEMBLY", 1004: "ALTER ANY ASYMMETRIC KEY", 1005: "ALTER ANY CERTIFICATE", 1007: "ALTER ANY CONTRACT",
	1010: "ALTER ANY DATABASE DDL TRIGGER", 1011: "ALTER ANY DATABASE EVENT NOTIFICATION", 1012: "ALTER ANY DATASPACE",
	1015: "ALTER ANY FULLTEXT CATALOG", 1018: "ALTER ANY MESSAGE TYPE", 1019: "ALTER ANY REMOTE SERVICE BINDING", 1020: "ALTER ANY ROLE",
	1021: "ALTER ANY ROUTE", 1022: "ALTER ANY SCHEMA", 1023: "ALTER ANY SERVICE", 1024: "ALTER ANY SYMMETRIC KEY", 1025: "ALTER ANY USER",
	1030: "AUTHENTICATE", 1034: "CHECKPOINT", 1035: "CONNECT", 1036: "CONNECT REPLICATION", 1038: "CONTROL", 1040: "CREATE AGGREGATE",
	1042: "CREATE ASSEMBLY", 1043: "CREATE ASYMMETRIC KEY", 1044: "CREATE CERTIFICATE", 1045: "CREATE CONTRACT",
	1047: "CREATE DATABASE DDL EVENT NOTIFICATION", 1051: "CREATE FULLTEXT CATALOG", 1053: "CREATE MESSAGE TYPE", 1055: "CREATE QUEUE",
	1056: "CREATE REMOTE SERVICE BINDING", 1057: "CREATE ROLE", 1058: "CREATE ROUTE", 1060: "CREATE SCHEMA", 1061: "CREATE SERVICE",
	1062: "CREATE SYMMETRIC KEY", 1063: "CREATE SYNONYM", 1066: "CREATE TYPE", 1068: "CREATE XML SCHEMA COLLECTION", 1070: "EXECUTE",
	1072: "IMPERSONATE", 1074: "RECEIVE", 1077: "SEND", 1078: "SHOWPLAN", 1080: "SUBSCRIBE QUERY NOTIFICATIONS", 1081: "TAKE OWNERSHIP",
	1086: "VIEW CHANGE TRACKING", 1087: "VIEW DATABASE STATE", 1088: "VIEW DEFINITION", 1091: "ALTER ANY DATABASE AUDIT", 1093: "CREATE SEQUENCE",
	1098: "ALTER ANY DATABASE EVENT SESSION", 1102: "ALTER ANY SECURITY POLICY", 1103: "ALTER ANY COLUMN ENCRYPTION KEY",
	1104: "ALTER ANY COLUMN MASTER KEY", 1105: "UNMASK", 1106: "ALTER ANY MASK", 1107: "VIEW ANY COLUMN MASTER KEY DEFINITION",
	1108: "VIEW ANY COLUMN ENCRYPTION KEY DEFINITION", 1109: "ALTER ANY EXTERNAL DATA SOURCE", 1110: "ALTER ANY EXTERNAL FILE FORMAT",
	1111: "ALTER ANY DATABASE SCOPED CONFIGURATION", 1112: "ALTER ANY SENSITIVITY CLASSIFICATION", 1113: "VIEW ANY SENSITIVITY CLASSIFICATION",
	1114: "KILL DATABASE CONNECTION", 1115: "EXECUTE ANY EXTERNAL SCRIPT", 1116: "ADMINISTER DATABASE BULK OPERATIONS",
	1118: "ALTER ANY EXTERNAL LANGUAGE", 1119: "ALTER ANY EXTERNAL LIBRARY", 1120: "ALTER ANY EXTERNAL STREAM", 1121: "ALTER ANY EXTERNAL JOB",
	1122: "CREATE USER", 1123: "VIEW DATABASE SECURITY STATE", 1124: "VIEW DATABASE PERFORMANCE STATE", 1125: "VIEW SECURITY DEFINITION",
	1126: "VIEW CRYPTOGRAPHICALLY SECURED DEFINITION", 1127: "ENABLE LEDGER", 1128: "ALTER LEDGER", 1129: "VIEW LEDGER CONTENT",
	1130: "EXECUTE ANY EXTERNAL ENDPOINT", 1137: "CREATE EXTERNAL LANGUAGE", 1138: "CREATE EXTERNAL LIBRARY",
	1139: "ALTER ANY DATABASE EVENT SESSION ADD EVENT", 1140: "ALTER ANY DATABASE EVENT SESSION ADD TARGET",
	1141: "ALTER ANY DATABASE EVENT SESSION DISABLE", 1142: "ALTER ANY DATABASE EVENT SESSION DROP EVENT",
	1143: "ALTER ANY DATABASE EVENT SESSION DROP TARGET", 1144: "ALTER ANY DATABASE EVENT SESSION ENABLE",
	1145: "ALTER ANY DATABASE EVENT SESSION OPTION", 1153: "CREATE ANY DATABASE EVENT SESSION", 1155: "DROP ANY DATABASE EVENT SESSION",
	1158: "VIEW DATABASE SECURITY AUDIT", 1160: "ALTER LEDGER CONFIGURATION", 1162: "VIEW PERFORMANCE DEFINITION", 1164: "ALTER ANY EXTERNAL MIRROR",
	1165: "CREATE EXTERNAL MODEL", 1166: "ALTER ANY EXTERNAL MODEL", 1167: "ALTER ANY INFORMATION PROTECTION",
}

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
	// [Grant.Select.Object].[grantee].[grantor].[dbo].[Customer]: only the name tells
	// what kind of object it is on, and the grantor of one that is not on an object.
	parts, err := model.SplitName(p.Name)
	if err != nil || len(parts) < 3 {
		b.invalid("the name %q of a permission", p.Name)
		return
	}
	class := strings.Split(parts[0], ".")
	if len(class) != 3 {
		b.invalid("the name %q of a permission", p.Name)
		return
	}
	name, ok := permissionNames[p.Permission]
	if !ok {
		b.unsupported("permission %d", p.Permission)
	}
	if major := permissionSince[p.Permission]; major != 0 {
		b.since(major, years[major], "the permission "+name)
	}
	if p.Permission == permissionUnmask && class[2] != "Database" {
		b.since(16, "2022", "UNMASK on less than the database")
	}
	sql := keyword(b, "permission action", p.PermissionAction, map[model.PermissionAction]string{model.Grant: "GRANT ", model.Deny: "DENY "}) +
		name + b.securable(class[2], p.SecuredObject) + " TO " + b.name(p.Grantee.Name, 1)
	switch {
	case p.PermissionAction == model.Deny && p.IsWithGrantOption:
		b.invalid("DENY with the grant option")
	case p.PermissionAction == model.Deny:
		sql += " CASCADE" // refused without it when the grantee has granted it
	case p.IsWithGrantOption:
		sql += " WITH GRANT OPTION"
	}
	switch {
	case p.Grantor != nil:
		sql += " AS " + b.name(p.Grantor.Name, 1)
	case parts[2] != "dbo":
		// Microsoft leaves this one out, and the owner becomes the grantor.
		sql += " AS " + model.JoinName(parts[2])
	}
	b.add(sql + ";")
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
	}
	b.unsupported("a permission on an object of class %s", class)
	return ""
}

// defaults is what the server grants by itself, and the model does not have.
type defaults struct {
	connect map[*model.Element]bool // users that have, or are denied, CONNECT
	public  []int                   // permissions that public has in each new database
}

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
