package ddl

import (
	"slices"
	"strings"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// rebuiltName is the table that the rows are copied to. There is one at a time: it has its name only as long as a batch takes, or,
// for a memory-optimized table, until that has its rows.
const rebuiltName = "gosqlpackage_rebuild"

// beginAll and commitAll are around statements of a batch that are all done or none. The session goes on with the setting that it had.
const (
	beginAll  = "DECLARE @abort bit = IIF(@@OPTIONS & 16384 = 0, 0, 1);\nSET XACT_ABORT ON;\nBEGIN TRANSACTION;\n"
	commitAll = "COMMIT TRANSACTION;\nIF @abort = 0 SET XACT_ABORT OFF;"
)

// rebuildTable gives the batches that make a table anew: one that is as s is filled with the rows of the old one and takes its name.
// What is on it, or refers to it, is not there meanwhile. It is as Microsoft's Publish does it, but that counts no rows.
func (b *builder) rebuildTable(target *Generator, c Change, s, t model.Table, a *alteration, defaults map[string]*model.Element, isDropped func(*model.Element) bool) (out tableParts, err error) {
	table := b.name(t.Name, 2)
	alter := "ALTER TABLE " + table + " "
	part := func(to *[]Statement) {
		for _, x := range b.out {
			x.Action = Alter
			*to = append(*to, x)
		}
		b.out = nil
	}
	b.refuse(isGraph(c.Source) || isGraph(c.Target), "to make a graph table anew: its rows would get other identities, and the edges would lose them")
	for _, k := range target.clustered[c.Target] {
		if isTrue(k, "IsDisabled") && !isDropped(k) {
			b.unsupported("to make the table anew as long as the clustered index %s is disabled: its rows cannot be read", k.Name)
		}
	}

	if isVersioned(c.Target) {
		b.add(alter + "SET (SYSTEM_VERSIONING = OFF);")
	}
	if t.IsChangeTrackingOn {
		b.add(alter + "DISABLE CHANGE_TRACKING;")
	}
	part(&out.off)

	out.released = map[string]bool{}
	var computed []string
	for _, e := range columnsOf(c.Target) {
		// Or it reads a column that has another type meanwhile.
		if k := target.columnKey(e.Name); e.Type == "SqlComputedColumn" && (c.free[k] || len(c.free) > 0 && a.touch[k] == Gone) {
			computed, out.released[k] = append(computed, b.quotedLast(e.Name)), true
		}
	}
	if len(computed) > 0 {
		b.add(alter + "DROP COLUMN " + strings.Join(computed, ", ") + ";")
	}
	if c.freeScheme {
		// It cannot have another name as long as the new one is made, so the rows are copied twice.
		b.offScheme(target, c, t, out.released)
	} else {
		b.unbind(target, c, a, isDropped, func(k string) bool { return c.free[k] })
		b.free(target, c, out.released)
	}
	part(&out.release)

	b.defaults, b.smart = defaults, c.smart
	values := b.valuesOf(target, c, s, a, out.released)
	if inMemory(c.Source) || inMemory(c.Target) {
		b.rebuildInMemory(s, t, values)
	} else {
		b.swap(s, t, target, values)
	}
	part(&out.main)

	// The period, versioning and change tracking are as those of a new table.
	late := &builder{Generator: b.Generator, element: b.element} // whose problems b has already
	late.table(s)
	for _, x := range late.out {
		if x.AfterRows {
			b.out = append(b.out, x)
		}
	}
	part(&out.last)
	_, err = b.result("alter")
	return out, err
}

// copied is a column of the new table, and what it gets.
type copied struct {
	*model.Element
	value string
}

// valuesOf is the columns of the new table that get a value, from the old one if that has it. A rowversion cannot, and a new column
// gets its default as with Microsoft's Publish, also if it takes NULL.
func (b *builder) valuesOf(target *Generator, c Change, s model.Table, a *alteration, released map[string]bool) (out []copied) {
	there := map[*model.Element]columnPair{}
	for _, p := range a.pairs {
		there[p.source] = p
	}
	kept := false
	for _, e := range s.Columns {
		x, ok := model.Column{}, e.Type == "SqlSimpleColumn"
		if ok {
			x, ok = view[model.Column](b, e)
		}
		if !ok || isRowVersion(e) || x.GraphType != model.GraphNone {
			continue
		}
		const end = ", '9999-12-31T23:59:59.9999999')"
		p, isThere := there[e]
		if k := target.columnKey(e.Name); isThere && !(p.target.Type == "SqlComputedColumn" && released[k]) {
			value := b.quotedLast(p.target.Name)
			switch {
			case x.GeneratedAlwaysType == model.RowEnd && p.differs["TypeSpecifier"] && !p.differs["GeneratedAlwaysType"]:
				value = "CONVERT(" + b.dataType(x.TypeSpecifier) + end // the last moment of this type
			case x.TypeSpecifier.XmlSchemaCollection != nil || len(e.Relationship("TypeSpecifier")) == 1 && typeOf(p.target).XmlSchemaCollection != nil && typeName(x.TypeSpecifier.Type) == "xml":
				value = "CONVERT(" + b.dataType(x.TypeSpecifier) + ", " + value + ")"
			}
			if smart := b.fill(p); smart != "" {
				if p.differs["TypeSpecifier"] || p.free { // ISNULL gives the type of the old one
					t := typeOf(b.plain(e))
					from, _ := serverType(typeOf((&builder{Generator: target}).plain(p.target)))
					if name, _ := serverType(t); isOneOf(name, textTypes) && isOneOf(from, textTypes) {
						value += b.collate(x.Collation)
					}
					value = "CONVERT(" + b.dataType(t) + ", " + value + ")"
				}
				value = "ISNULL(" + value + ", " + smart + ")"
			}
			out, kept = append(out, copied{e, value}), true
			continue
		}
		switch x.GeneratedAlwaysType {
		case model.RowStart: // see addColumns
			out = append(out, copied{e, "DATEADD(second, -1, SYSUTCDATETIME())"})
		case model.RowEnd:
			out = append(out, copied{e, "CONVERT(" + b.dataType(x.TypeSpecifier) + end})
		default:
			if value := b.smartDefault(e); b.smart && value != "" && !x.IsNullable && b.defaults[b.columnKey(e.Name)] == nil {
				out = append(out, copied{e, value})
			}
		}
	}
	if !kept {
		b.unsupported("to make the table anew without a column whose values it can take over")
	}
	return out
}

func (b *builder) temporaryName(like string) string {
	p, err := model.SplitName(like)
	if err != nil || len(p) != 2 {
		return "" // which name reports
	}
	return model.JoinName(p[0], rebuiltName)
}

// swap adds the batch that makes a table s beside the old one t, copies the rows and gives it the name. It is one transaction,
// in which nobody else can change the old table, and which ends with an error if not all rows are there.
func (b *builder) swap(s, t model.Table, target *Generator, values []copied) {
	table, name := b.name(t.Name, 2), b.temporaryName(s.Name)
	made := &builder{Generator: b.Generator, element: b.element, defaults: b.defaults}
	as, element := s, *s.Element // the name is that of the element
	as.Element, element.Name = &element, name
	made.table(as)
	b.problems = append(b.problems, made.problems...)
	if len(made.out) == 0 {
		return
	}
	var sql strings.Builder
	sql.WriteString(beginAll)
	for _, x := range made.out {
		if !x.AfterRows {
			sql.WriteString(x.SQL + "\n")
		}
	}
	for _, e := range s.Columns {
		if typ := typeOf(e).Type; typ.External == "" && typ.Name != "" && target.hasRule(typ.Name) {
			// Of its type: the rows that are there need not keep to it.
			sql.WriteString(b.unbindIfBound("SqlRule", name, e) + "\n")
		}
	}
	sql.WriteString(b.unmasked(t) + locked(table) + b.copyRows(name, table, " WITH (TABLOCK)", values))
	sql.WriteString(b.counted(table, table, name))
	if slices.ContainsFunc(values, func(x copied) bool { return isTrue(x.Element, "IsIdentity") }) {
		sql.WriteString(goOn(table, name))
	}
	sql.WriteString("DROP TABLE " + table + ";\nEXEC sys.sp_rename " + tsql.QuoteLiteral(name) + ", " + tsql.QuoteLiteral(b.lastName(s.Name)) + ", N'OBJECT';\n" + commitAll)
	b.add(sql.String()).Settings = made.out[0].Settings
}

// locked keeps others out of a table until the transaction ends. It is not a hint of the INSERT: that runs in parallel for many rows, and
// SQL Server 2016, 2017 and 2025 then end it each time as a deadlock with itself (1205).
func locked(table string) string {
	return "DECLARE @locked int = (SELECT TOP (1) 1 FROM " + table + " WITH (TABLOCKX, HOLDLOCK));\n"
}

// copyRows fills the table to. An IDENTITY keeps its values.
func (b *builder) copyRows(to, from, hintTo string, values []copied) string {
	var columns, selected []string
	identity := false
	for _, x := range values {
		columns, selected = append(columns, b.quotedLast(x.Name)), append(selected, x.value)
		identity = identity || isTrue(x.Element, "IsIdentity")
	}
	insert := "INSERT INTO " + to + hintTo + " (" + strings.Join(columns, ", ") + ")\nSELECT " + strings.Join(selected, ", ") + " FROM " + from + ";\n"
	if identity {
		insert = "SET IDENTITY_INSERT " + to + " ON;\n" + insert + "SET IDENTITY_INSERT " + to + " OFF;\n"
	}
	return insert
}

// unmasked ends the transaction with an error if the session would read masks in place of the values of t.
func (b *builder) unmasked(t model.Table) string {
	if slices.ContainsFunc(t.Columns, func(e *model.Element) bool { return e.Property("MaskingFunction") != nil }) {
		return "IF ISNULL(HAS_PERMS_BY_NAME(DB_NAME(), N'DATABASE', N'UNMASK'), 0) = 0 THROW 50000, " +
			tsql.QuoteLiteral("The masked columns of "+b.name(t.Name, 2)+" cannot be copied without the permission UNMASK.") + ", 1;\n"
	}
	return ""
}

// counted ends the transaction with an error when two tables do not have as many rows.
func (b *builder) counted(table, from, to string) string {
	return "IF (SELECT COUNT_BIG(*) FROM " + from + ") <> (SELECT COUNT_BIG(*) FROM " + to + ") THROW 50000, " +
		tsql.QuoteLiteral("Not all rows of "+table+" were copied.") + ", 1;\n"
}

// goOn has the identity of the new table go on after the last value of the old one, which can be one of a row that was deleted. A table that
// never had a row gives the value that it is set to, any other the next one.
func goOn(table, name string) string {
	return "DECLARE @last decimal(38, 0) = (SELECT CONVERT(decimal(38, 0), last_value) FROM sys.identity_columns WHERE object_id = OBJECT_ID(" + tsql.QuoteLiteral(table) + `));
DECLARE @now decimal(38, 0), @seed decimal(38, 0), @step decimal(38, 0);
SELECT @now = CONVERT(decimal(38, 0), last_value), @seed = CONVERT(decimal(38, 0), seed_value), @step = CONVERT(decimal(38, 0), increment_value)
FROM sys.identity_columns WHERE object_id = OBJECT_ID(` + tsql.QuoteLiteral(name) + `);
IF @now IS NULL SET @last += @step;
IF (@last - ISNULL(@now, @seed)) * SIGN(@step) > 0 DBCC CHECKIDENT (` + tsql.QuoteLiteral(name) + `, RESEED, @last) WITH NO_INFOMSGS;
`
}

// rebuildInMemory adds the batches for a table that is memory-optimized, or was. Such a one can neither be made in a transaction nor, on
// SQL Server 2016, be renamed, so that the rows wait in another table, where they stay if something fails.
func (b *builder) rebuildInMemory(s, t model.Table, values []copied) {
	table, name := b.name(t.Name, 2), b.temporaryName(s.Name)
	// The rows wait as they will be, but for the conversions that an INSERT does by itself.
	var wait []string
	back := slices.Clone(values)
	for i, x := range values {
		back[i].value = b.quotedLast(x.Name)
		wait = append(wait, x.value+" AS "+back[i].value)
	}
	// One in memory cannot go in the transaction, so that what others write until it does is lost.
	const snapshot = " WITH (SNAPSHOT)"
	from, lock, drop := table+snapshot, "", ""
	if !t.IsMemoryOptimized {
		from, lock, drop = table, locked(table), "DROP TABLE "+table+";\n"
	}
	b.add(beginAll + b.unmasked(t) + lock + "SELECT " + strings.Join(wait, ", ") + " INTO " + name + " FROM " + from + ";\n" +
		b.counted(table, from, name) + drop + commitAll)
	if drop == "" {
		b.add("DROP TABLE " + table + ";")
	}
	made := &builder{Generator: b.Generator, element: b.element, defaults: b.defaults}
	made.table(s)
	b.problems = append(b.problems, made.problems...)
	for _, x := range made.out {
		if !x.AfterRows {
			b.out = append(b.out, x)
		}
	}
	to, hint, count := b.name(s.Name, 2), " WITH (TABLOCK)", ""
	if s.IsMemoryOptimized {
		hint, count = snapshot, snapshot
	}
	b.add(beginAll + b.copyRows(to, name, hint, back) +
		b.counted(table, name, to+count) + "DROP TABLE " + name + ";\n" + commitAll)
}

// free gives the columns whose type is replaced the one that is under it, as long as that takes, and has the server read the views
// again that have these columns: they hold the type too.
func (b *builder) free(target *Generator, c Change, released map[string]bool) {
	g := &builder{Generator: target, element: b.element}
	alter := "ALTER TABLE " + g.name(c.Target.Name, 2) + " ALTER COLUMN "
	some := false
	for _, e := range columnsOf(c.Target) {
		k := target.columnKey(e.Name)
		if !c.free[k] || released[k] || e.Type != "SqlSimpleColumn" {
			continue
		}
		x, ok := view[model.Column](g, g.plain(e))
		if !ok {
			continue
		}
		released[k], some = true, true
		if x.IsRowGuidColumn {
			g.add(alter + g.quotedLast(x.Name) + " DROP ROWGUIDCOL;")
		}
		x.IsIdentity, x.IsRowGuidColumn, x.IsHidden = false, false, false // as in alterColumns
		g.add(alter + g.column(x) + ";")
	}
	if some {
		for _, v := range target.viewsOn(c.Target) {
			name := tsql.QuoteLiteral(g.name(v.Name, 2))
			// One that cannot be read does not matter, or the type cannot go, and the server says why.
			g.add("IF OBJECT_ID(" + name + ") IS NOT NULL\nBEGIN TRY\n\tEXEC sys.sp_refreshsqlmodule " + name + ";\nEND TRY\nBEGIN CATCH\n\tPRINT ERROR_MESSAGE();\nEND CATCH;")
		}
	}
	b.out, b.problems = append(b.out, g.out...), append(b.problems, g.problems...)
}

// plain is a column with the type of the server that its own is made of.
func (b *builder) plain(column *model.Element) *model.Element {
	n := column.Relationship("TypeSpecifier")
	if len(n) != 1 || n[0].Element == nil {
		return column // which whoever writes it reports
	}
	typ := *n[0].Element
	t := typeOf(column)
	switch {
	case t.XmlSchemaCollection != nil:
		typ.Properties = nil
		typ.Relationships = slices.DeleteFunc(slices.Clone(typ.Relationships), func(r model.Relationship) bool { return r.Name != "Type" })
	case t.Type.External == "":
		under := b.find(t.Type, "SqlUserDefinedDataType")
		if under == nil {
			b.invalid("the type %s is not there", t.Type)
			return column
		}
		typ.Properties = slices.DeleteFunc(slices.Clone(under.Properties), func(p model.Property) bool { return p.Name == "IsNullable" })
		typ.Relationships = slices.DeleteFunc(slices.Clone(under.Relationships), func(r model.Relationship) bool { return r.Name != "Type" })
	}
	out := *column
	out.Relationships = slices.Clone(column.Relationships)
	for i, r := range out.Relationships {
		if r.Name == "TypeSpecifier" {
			out.Relationships[i].Entries = []model.Entry{{Element: &typ}}
		}
	}
	return &out
}

// offScheme makes the table anew as it is, but without what is replaced: its partitions, the types of columns, and the computed columns
// of released, which are gone.
func (b *builder) offScheme(target *Generator, c Change, t model.Table, released map[string]bool) {
	g := &builder{Generator: target, element: b.element}
	t.PartitionScheme, t.PartitionColumn, t.Filegroup, t.DataCompressionOptions, t.XmlCompressionOptions = nil, nil, nil, nil, nil
	old := t
	t.Columns = nil
	var values []copied
	for _, e := range old.Columns {
		k := target.columnKey(e.Name)
		if released[k] {
			continue
		}
		x := e
		if c.free[k] {
			x, released[k] = g.plain(e), true
		}
		t.Columns = append(t.Columns, x)
		if e.Type == "SqlSimpleColumn" && !isRowVersion(e) {
			value := g.quotedLast(e.Name)
			if typeOf(e).XmlSchemaCollection != nil {
				value = "CONVERT(" + g.dataType(typeOf(x)) + ", " + value + ")"
			}
			values = append(values, copied{x, value})
		}
	}
	g.swap(t, old, target, values)
	b.out, b.problems = append(b.out, g.out...), append(b.problems, g.problems...)
}

// viewsOn is the views and inline functions that read a table and are not bound to it, those before others that these read. Only
// these take the types of their columns over.
func (g *Generator) viewsOn(table *model.Element) (out []*model.Element) {
	on := map[*model.Element]bool{table: true}
	for again := true; again; {
		again = false
		for _, e := range g.elements {
			if on[e] || e.Type != "SqlView" && e.Type != "SqlInlineTableValuedFunction" || isTrue(e, "IsSchemaBound") {
				continue
			}
			if slices.ContainsFunc(g.reads(e), func(x *model.Element) bool { return on[x] }) {
				on[e], again = true, true
				out = append(out, e)
			}
		}
	}
	return out
}

// hasRule reports whether a rule of the model is bound to a type.
func (g *Generator) hasRule(typ string) bool {
	return slices.ContainsFunc(g.elements, func(e *model.Element) bool { return e.Type == "SqlRule" && g.isBoundTo(e, typ) })
}

// isBoundTo reports whether a rule or default is bound to a type or a column.
func (g *Generator) isBoundTo(e *model.Element, name string) bool {
	return slices.ContainsFunc(e.Relationship("BoundTargets"), func(n model.Entry) bool { return g.lexicon.key(n.Name()) == g.lexicon.key(name) })
}

// unbindIfBound takes what a column has by its type off it.
func (b *builder) unbindIfBound(kind, table string, column *model.Element) string {
	p := legacyProcedures[kind]
	name := b.lastName(column.Name)
	return "IF EXISTS (SELECT 1 FROM sys.columns WHERE object_id = OBJECT_ID(" + tsql.QuoteLiteral(table) + ") AND name = " + tsql.QuoteLiteral(name) + " AND " + p.column + " <> 0) EXEC " +
		p.unbind + " " + tsql.QuoteLiteral(table+"."+tsql.QuoteName(name)) + ";"
}

// boundToRebuilt binds the rules and the old kind of defaults that stay to the columns of the tables that are made anew. One that is created
// binds itself.
func boundToRebuilt(source, target *Generator, changes []Change, isDropped func(*model.Element) bool) (out []Statement, err error) {
	for _, c := range changes {
		if !c.Rebuild {
			continue
		}
		table, err := model.SplitName(c.Target.Name)
		if err != nil {
			return nil, err
		}
		columns := map[string]bool{}
		for _, e := range columnsOf(c.Source) {
			columns[target.columnKey(e.Name)] = true
		}
		for _, d := range target.elements {
			if legacyProcedures[d.Type].bind == "" || isDropped(d) {
				continue
			}
			is := d
			if s := source.like(d); s != nil && !c.isOwn() {
				is = s
			}
			b := &builder{Generator: target, element: d, afterRows: true}
			for _, n := range is.Relationship("BoundTargets") {
				p, err := model.SplitName(n.Name())
				if err == nil && len(p) == 3 && target.lexicon.key(p[:2]...) == target.lexicon.key(table...) && columns[target.columnKey(n.Name())] {
					b.add(b.bind(d, n.Name())).Action = Alter
				}
			}
			all, err := b.result("alter")
			if err != nil {
				return nil, err
			}
			out = append(out, all...)
		}
	}
	return out, nil
}

// PoliciesOn is the security policies that are on and filter or block the rows of a table.
func (g *Generator) PoliciesOn(table *model.Element) (out []*model.Element) {
	for _, e := range g.elements {
		if e.Type != "SqlSecurityPolicy" {
			continue
		}
		p, err := model.View[model.SecurityPolicy](e)
		if err == nil && p.Enabled && slices.ContainsFunc(p.Predicates, func(x model.SecurityPredicate) bool { return slices.Contains(g.top(x.TargetObject), table) }) {
			out = append(out, e)
		}
	}
	return out
}
