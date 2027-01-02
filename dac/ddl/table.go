package ddl

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// table writes the columns only; constraints and indexes are elements of their
// own, but for the keys and indexes of a memory-optimized table.
func (b *builder) table(t model.Table) {
	b.refuse(!t.IsMemoryOptimized && t.Durability != model.SchemaAndData, "DURABILITY of a table that is not memory-optimized")
	b.refuse(t.PartitionScheme != nil && t.FilegroupForTextImage != nil, "a filegroup for the texts of a partitioned table")
	var cols []string
	var scripts []model.Script
	var simple, pseudo []model.Column
	hasLOB := false
	for _, e := range t.Columns {
		switch e.Type {
		case "SqlSimpleColumn":
			if c, ok := view[model.Column](b, e); ok {
				if c.GraphType != model.GraphNone {
					pseudo = append(pseudo, c)
					continue
				}
				simple = append(simple, c)
				def, script := b.inlineDefault(e)
				cols, scripts = append(cols, b.column(c)+def), append(scripts, script...)
				hasLOB = hasLOB || b.isLOB(c.TypeSpecifier)
			}
		case "SqlComputedColumn":
			if c, ok := view[model.ComputedColumn](b, e); ok {
				cols = append(cols, b.computed(c.Name, c.ExpressionScript, c.IsPersisted, c.IsPersistedNullable))
				scripts = append(scripts, c.ExpressionScript)
			}
		case "SqlColumnSet":
			if c, ok := view[model.ColumnSet](b, e); ok {
				cols = append(cols, b.columnSet(c))
				hasLOB = true
			}
		default:
			b.unsupported("a part of type %s", e.Type)
		}
	}
	for _, e := range b.inline[t.Element] {
		cols = append(cols, b.inlinePart(e))
	}
	name := b.name(t.Name, 2)
	sql := "CREATE TABLE " + name
	if len(cols) > 0 || !t.IsEdge {
		sql += " (\n\t" + strings.Join(cols, ",\n\t") + "\n)"
	}
	sql += b.graph(t, pseudo) + b.on(placement{t.Filegroup, t.PartitionScheme, t.PartitionColumn})
	options := b.compression(t.DataCompressionOptions, t.XmlCompressionOptions, t.PartitionScheme != nil)
	switch {
	case t.IsMemoryOptimized: // Extract gives the filegroup of all such tables as that of its texts
		b.refuse(len(options) > 0, "compression of a memory-optimized table")
		b.refuse(t.Filegroup != nil || t.PartitionScheme != nil, "a place for a memory-optimized table")
		options = []string{"MEMORY_OPTIMIZED = ON", "DURABILITY = " + keyword(b, "durability", t.Durability,
			map[model.Durability]string{model.SchemaAndData: "SCHEMA_AND_DATA", model.SchemaOnly: "SCHEMA_ONLY"})}
	case t.FilegroupForTextImage != nil:
		b.checkFilegroup(t.FilegroupForTextImage.Name)
		sql += " TEXTIMAGE_ON " + b.name(t.FilegroupForTextImage.Name, 1)
	case hasLOB && t.Filegroup != nil:
		// The file says nothing: they are in the default filegroup. The server
		// would put them with the table.
		sql += " TEXTIMAGE_ON [default]"
	}
	b.add(sql+with(options)+";", scripts...).Settings.AnsiNulls = t.IsAnsiNullsOn

	option := func(option string, value int) *Statement {
		return b.add(fmt.Sprintf("EXEC sys.sp_tableoption %s, N'%s', %d;", tsql.QuoteLiteral(name), option, value))
	}
	if t.TextInRowSize != 0 {
		option("text in row", t.TextInRowSize)
	}
	if t.IsLargeValueTypesOutOfRow {
		option("large value types out of row", 1)
	}
	if t.IsTableLockOnBulkLoad { // our own load is not to wait for itself
		s := option("table lock on bulk load", 1)
		s.AfterRows, s.Alone = true, true
	}
	if t.LockEscalation != model.EscalateToTable {
		b.add("ALTER TABLE " + name + " SET (LOCK_ESCALATION = " +
			keyword(b, "lock escalation", t.LockEscalation, map[model.LockEscalation]string{model.EscalateNever: "DISABLE", model.EscalateAuto: "AUTO"}) + ");")
	}
	b.temporal(t, name, simple)
	switch {
	case t.IsChangeTrackingOn:
		// It needs the primary key. The rows of the package are not changes.
		b.add("ALTER TABLE " + name + " ENABLE CHANGE_TRACKING WITH (TRACK_COLUMNS_UPDATED = " + onOff(t.IsTrackColumnsUpdatedOn) + ");").AfterRows = true
	case t.IsTrackColumnsUpdatedOn:
		b.invalid("the changed columns tracked without change tracking")
	}
}

// inlineDefault is the default that comes with a column.
func (b *builder) inlineDefault(column *model.Element) (string, []model.Script) {
	d := b.defaults[b.columnKey(column.Name)]
	if d == nil {
		return "", nil
	}
	x, ok := view[model.DefaultConstraint](b, d)
	if !ok {
		return "", nil
	}
	return " " + b.constraintName(d) + "DEFAULT " + b.expression(x.DefaultExpressionScript), []model.Script{x.DefaultExpressionScript}
}

func with(options []string) string {
	if len(options) == 0 {
		return ""
	}
	return " WITH (" + strings.Join(options, ", ") + ")"
}

func (b *builder) column(c model.Column) string {
	name := b.quotedLast(c.Name)
	switch c.GeneratedAlwaysType {
	case model.NotGenerated:
		b.refuse(c.IsHidden, "the hidden column "+name)
	case model.RowStart, model.RowEnd: // temporal makes it one
	default:
		b.unsupported("the generated column %s", name)
	}
	b.refuse(c.SensitivityLabel+c.SensitivityLabelId+c.SensitivityInformationType+c.SensitivityInformationTypeId != "" || c.SensitivityRank != 0,
		"the sensitivity classification of "+name)
	s := name + " " + b.dataType(c.TypeSpecifier) + b.collate(c.Collation)
	if c.IsSparse {
		s += " SPARSE"
	}
	s += b.mask(c)
	if c.IsIdentity {
		s += fmt.Sprintf(" IDENTITY(%s, %s)", c.IdentitySeed, c.IdentityIncrement)
		if c.IdentityIsNotForReplication {
			s += " NOT FOR REPLICATION"
		}
	}
	if c.IsRowGuidColumn {
		s += " ROWGUIDCOL"
	}
	// Always written: what a column without it is depends on the session.
	return s + " " + nullable(c.IsNullable)
}

func (b *builder) mask(c model.Column) string {
	if c.MaskingFunction == "" {
		return ""
	}
	// The file has the text as in a literal, a quote in it doubled.
	return " MASKED WITH (FUNCTION = " + tsql.QuoteLiteral(strings.ReplaceAll(c.MaskingFunction, "''", "'")) + ")"
}

func (b *builder) columnSet(c model.ColumnSet) string {
	return b.quotedLast(c.Name) + " " + b.dataType(c.TypeSpecifier) + " COLUMN_SET FOR ALL_SPARSE_COLUMNS"
}

func (b *builder) computed(name string, expression model.Script, persisted bool, isNullable *bool) string {
	s := b.quotedLast(name) + " AS " + b.expression(expression)
	if persisted {
		s += " PERSISTED"
		if isNullable != nil && !*isNullable {
			s += " NOT NULL"
		}
	}
	return s
}

var collationName = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

func (b *builder) collate(name string) string {
	switch {
	case name == "":
		return ""
	case !collationName.MatchString(name):
		b.invalid("the collation %q", name)
	case strings.HasSuffix(strings.ToUpper(name), "_UTF8"):
		b.since(15, "2019", "the collation "+name)
	}
	return " COLLATE " + name
}
