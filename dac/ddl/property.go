package ddl

import (
	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// The names of the levels that sp_addextendedproperty wants. The keys of the first two
// are the classes in the name of the property's element, those of the third the types
// of the element that has the column, the index, the parameter, the constraint or the
// trigger.
var (
	ofDatabase = map[string]string{
		"SqlSchema": "SCHEMA", "SqlDatabaseSecurityPrincipal": "USER", "SqlDatabaseDdlTrigger": "TRIGGER",
		"SqlFilegroup": "FILEGROUP", "SqlPartitionFunction": "PARTITION FUNCTION", "SqlPartitionScheme": "PARTITION SCHEME",
		"SqlMessageType": "MESSAGE TYPE", "SqlContract": "CONTRACT", "SqlService": "SERVICE", "SqlRemoteServiceBinding": "REMOTE SERVICE BINDING", "SqlRoute": "ROUTE",
	}
	ofSchema = map[string]string{
		"SqlTableBase": "TABLE", "SqlView": "VIEW", "SqlProcedure": "PROCEDURE", "SqlFunction": "FUNCTION",
		"SqlType": "TYPE", "SqlXmlSchemaCollection": "XML SCHEMA COLLECTION", "SqlSequence": "SEQUENCE", "SqlSynonym": "SYNONYM",
		"SqlRule": "RULE", "SqlDefault": "DEFAULT", "SqlSecurityPolicy": "SECURITY POLICY", "SqlQueue": "QUEUE",
	}
	withParts = map[string]string{
		"SqlTable": "TABLE", "SqlView": "VIEW", "SqlProcedure": "PROCEDURE", "SqlScalarFunction": "FUNCTION",
		"SqlInlineTableValuedFunction": "FUNCTION", "SqlMultiStatementTableValuedFunction": "FUNCTION",
	}
	partOfObject = map[string]string{"SqlColumn": "COLUMN", "SqlIndexBase": "INDEX", "SqlSubroutineParameter": "PARAMETER"}
)

// extendedProperty is for when all else is there: it can be on a module or a trigger
// that waits for the rows.
func (b *builder) extendedProperty(p model.ExtendedProperty) {
	b.afterRows = true
	if name, levels, ok := b.property(p); ok {
		b.add("EXEC sys.sp_addextendedproperty @name = "+name+", @value = "+b.expression(p.Value)+levels+";", p.Value)
	}
}

// property is the name of an extended property, quoted, and the parameters that say what it is on.
func (b *builder) property(p model.ExtendedProperty) (name, levels string, ok bool) {
	// [SqlTableBase].[dbo].[Customer].[MS_Description]: only the name tells a schema from
	// a user of the same name.
	parts, err := model.SplitName(p.Name)
	if err != nil || len(parts) < 2 {
		b.invalid("the name %q of an extended property", p.Name)
		return "", "", false
	}
	for i, l := range b.levels(parts[0], p.Host) {
		n := string(rune('0' + i))
		levels += ", @level" + n + "type = N'" + l.kind + "', @level" + n + "name = " + tsql.QuoteLiteral(l.name)
	}
	return tsql.QuoteLiteral(parts[len(parts)-1]), levels, true
}

type level struct{ kind, name string }

// levels is the way to the object that has a property; none for the database.
func (b *builder) levels(class string, host model.Reference) []level {
	if class == "SqlDatabaseOptions" {
		if b.find(host, class) == nil {
			b.invalid("a property of the database that is on %s", host)
		}
		return nil
	}
	name, err := model.SplitName(host.Name)
	if err != nil {
		b.invalid("the name %q", host.Name)
		return nil
	}
	switch {
	case ofDatabase[class] != "" && len(name) == 1:
		return []level{{ofDatabase[class], name[0]}}
	case ofSchema[class] != "" && len(name) == 2:
		return []level{{"SCHEMA", name[0]}, {ofSchema[class], name[1]}}
	case partOfObject[class] != "" && len(name) == 3:
		return append(b.withParts(model.Reference{Name: model.JoinName(name[:2]...)}), level{partOfObject[class], name[2]})
	case class == "SqlConstraint" && len(name) == 2:
		// One without a name of its own gets another from the server than the file says.
		for _, e := range b.index.Named(host.Name) {
			if r := e.Relationship("DefiningTable"); len(r) == 1 && r[0].Reference != nil {
				return append(b.withParts(*r[0].Reference), level{"CONSTRAINT", name[1]})
			}
		}
		b.unsupported("a property of the constraint %s, which has no name of its own", host)
	case class == "SqlDmlTrigger" && len(name) == 2:
		if e := b.find(host, class); e != nil {
			if r := e.Relationship("Parent"); len(r) == 1 && r[0].Reference != nil {
				return append(b.withParts(*r[0].Reference), level{"TRIGGER", name[1]})
			}
		}
		b.invalid("a property of the trigger %s, which is not there", host)
	default:
		b.unsupported("an extended property of %s, a %s", host, class)
	}
	return nil
}

// withParts is the way to an object that has parts.
func (b *builder) withParts(r model.Reference) []level {
	for _, e := range b.index.Find(r) {
		if kind := withParts[e.Type]; kind != "" {
			if p, err := model.SplitName(e.Name); err == nil && len(p) == 2 {
				return []level{{"SCHEMA", p[0]}, {kind, p[1]}}
			}
		}
	}
	b.invalid("a property of a part of %s, which is not there", r)
	return nil
}
