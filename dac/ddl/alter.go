package ddl

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// Touch is what the alteration of a table does to a column, in the order of how much of what refers
// to the column has to make way.
type Touch uint8

const (
	Renamed  Touch = iota + 1 // see [Generator.MakeWay]
	Masked                    // gets another mask, or none
	Nullable                  // takes NULL from now on
	Wider                     // the same type of varying length, but longer
	NotNull
	Retyped // another type, collation or storage
	Gone    // dropped, and maybe created again
)

// lets reports whether the server alters a column as t says while e refers to it, where it would not
// drop it. Seen on 2016, 2017 and 2025, which are all the same (docs/format.md § What ALTER takes).
func (t Touch) lets(e *model.Element, relationship string) bool {
	if t >= Retyped {
		return false
	}
	if t == Renamed {
		if e.Type == "SqlSecurityPolicy" {
			return isFalse(e, "IsSchemaBound")
		}
		return !isDependency(relationship)
	}
	switch e.Type {
	case "SqlCheckConstraint", "SqlDefaultConstraint":
		return true
	case "SqlForeignKeyConstraint":
		return t <= Nullable || t == NotNull && relationship == "Columns"
	}
	switch {
	case isDependency(relationship): // a filter, or a module that is bound to the table
		return false
	case t == Nullable && e.Type == "SqlPrimaryKeyConstraint":
		return false
	}
	return t < NotNull
}

// Alteration is the change that makes target, of the model of w.Target, like source. differs is the
// paths of what differs, as those of package compare. It tells by Replace and Columns what has
// to make way; whether it can be done at all only [Migrate] says.
func (w *Work) Alteration(source, target *model.Element, differs []string) Change {
	c := Change{Source: source, Target: target, Differs: differs, anyOrder: w.AnyOrder}
	switch source.Type {
	case "SqlTable":
		a := alterationOf(w.Source, w.Target, c)
		c.Columns, c.Rebuild = a.touch, len(a.reasons(w.AnyOrder)) > 0
	case "SqlPrimaryKeyConstraint", "SqlUniqueConstraint", "SqlIndex", "SqlColumnStoreIndex":
		c.Replace = indexChangeOf(w.Source, w.Target, c).replace
	case "SqlForeignKeyConstraint", "SqlCheckConstraint", "SqlEdgeConstraint":
		c.Replace = slices.ContainsFunc(differs, func(p string) bool { return p != "IsDisabled" && p != "IsNotTrusted" })
	case "SqlDefaultConstraint", "SqlXmlIndex", "SqlSelectiveXmlIndex", "SqlSpatialIndex", "SqlStatistic", "SqlFullTextIndex":
		c.Replace = true
	default:
		c.Replace = replacesObject(w.Source, w.Target, c)
	}
	return c
}

// columnPair is a column that both tables have.
type columnPair struct {
	source, target *model.Element
	differs        map[string]bool // by name of property or relationship
	again          bool            // dropped and created again
	free           bool            // has another type meanwhile, for its own to be replaced
}

// isRewritten reports whether the column as a whole is written once more.
func (p columnPair) isRewritten() bool {
	return p.free || p.differs["TypeSpecifier"] || p.differs["IsNullable"] || p.differs["Collation"] || p.differs["IsSparse"]
}

// alteration is what has to be done to a table.
type alteration struct {
	differs map[string]bool // but for the columns
	touch   map[string]Touch
	pairs   []columnPair
	dropped []*model.Element // in the target alone
	added   []*model.Element // to be created, in the order of the source
	late    []string         // dropped only when those are there, by quoted name

	problems  []string // why it cannot be done in place
	misplaced []string // the same, if the order of the columns counts
}

// reasons is why the table has to be made anew, if it has to.
func (a *alteration) reasons(anyOrder bool) []string {
	if anyOrder {
		return a.problems
	}
	return slices.Concat(a.problems, a.misplaced)
}

func columnsOf(table *model.Element) []*model.Element {
	var out []*model.Element
	for _, n := range table.Relationship("Columns") {
		if n.Element != nil {
			out = append(out, n.Element)
		}
	}
	return out
}

// columnKey is the name of a column without its table, in the form that is compared.
func (g *Generator) columnKey(name string) string {
	p, err := model.SplitName(name)
	if err != nil {
		return name
	}
	return g.lexicon.key(p[len(p)-1])
}

func alterationOf(from, to *Generator, c Change) *alteration {
	a := &alteration{differs: map[string]bool{}, touch: map[string]Touch{}}
	there := map[string]*model.Element{}
	for _, e := range columnsOf(c.Source) {
		there[to.columnKey(e.Name)] = e
	}
	differs := map[string]map[string]bool{} // by column
	moved := false
	for _, path := range c.Differs {
		rest, isColumn := strings.CutPrefix(path, "Columns.")
		if !isColumn {
			if path == "Columns" {
				moved = true
				continue
			}
			name, _, _ := strings.Cut(path, ".")
			a.differs[name] = true
			continue
		}
		for _, e := range slices.Concat(columnsOf(c.Source), columnsOf(c.Target)) {
			if what, ok := strings.CutPrefix(rest, e.Name+"."); ok {
				k := to.columnKey(e.Name)
				if differs[k] == nil {
					differs[k] = map[string]bool{}
				}
				name, _, _ := strings.Cut(what, ".")
				differs[k][name] = true
				break
			}
		}
	}

	for _, d := range slices.Sorted(maps.Keys(a.differs)) {
		switch d {
		case "LockEscalation", "TextInRowSize", "IsLargeValueTypesOutOfRow", "IsTableLockOnBulkLoad", "IsChangeTrackingOn", "IsTrackColumnsUpdatedOn",
			"TemporalSystemVersioningHistoryTable", "RetentionValue", "RetentionUnit", "DataCompressionOptions", "XmlCompressionOptions":
		case "Filegroup", "PartitionScheme", "PartitionColumn":
			if len(from.clustered[c.Source]) == 0 { // or that takes the table along
				a.problems = append(a.problems, d)
			}
		default:
			a.problems = append(a.problems, d)
		}
	}

	both := map[string]bool{}
	for _, t := range columnsOf(c.Target) {
		k := to.columnKey(t.Name)
		s := there[k]
		if s == nil {
			a.dropped, a.touch[k] = append(a.dropped, t), Gone
			continue
		}
		both[k] = true
		p := columnPair{source: s, target: t, differs: differs[k], free: c.free[k]}
		x := max(c.Columns[k], a.touched(p, k, inMemory(c.Target)))
		if x > 0 {
			a.touch[k] = x
		}
		a.pairs = append(a.pairs, p)
	}
	// What a computed column reads cannot change as long as that is there.
	for i, p := range a.pairs {
		k := to.columnKey(p.target.Name)
		if p.target.Type == "SqlComputedColumn" && a.touch[k] != Gone {
			to.references(p.target, func(_ string, n model.Entry) {
				if name, err := model.SplitName(n.Name()); err == nil && len(name) == 3 && a.touch[to.columnKey(n.Name())] > 0 &&
					slices.Contains(to.top(*n.Reference), c.Target) {
					a.touch[k] = Gone
				}
			})
		}
		a.pairs[i].again = a.touch[k] == Gone
	}
	if scheme := c.Target.Relationship("PartitionColumn"); len(scheme) == 1 && a.touch[to.columnKey(scheme[0].Name())] > Masked {
		a.problems = append(a.problems, "another type for the column that it is partitioned by")
	}
	start, end := period(c.Source, to)
	if wasStart, wasEnd := period(c.Target, to); start != "" && start == wasStart && end == wasEnd && (a.touch[start] > Masked || a.touch[end] > Masked) {
		a.problems = append(a.problems, "another type for the columns of its period")
	}

	var order []string
	for _, p := range a.pairs {
		if !p.again {
			order = append(order, to.columnKey(p.source.Name))
		}
	}
	var want []string
	for _, s := range columnsOf(c.Source) {
		k := to.columnKey(s.Name)
		want = append(want, k)
		if !both[k] || a.touch[k] == Gone {
			a.added, order = append(a.added, s), append(order, k)
		}
	}
	if a.losesAll(c.Target) {
		a.problems = append(a.problems, "no column that stays")
	}
	isSparse := func(p columnPair) bool { return !p.again && isTrue(p.target, "IsSparse") }
	if slices.ContainsFunc(a.added, func(e *model.Element) bool { return e.Type == "SqlColumnSet" }) && slices.ContainsFunc(a.pairs, isSparse) {
		a.problems = append(a.problems, "a column set over sparse columns that are there")
	}
	if moved || (len(a.added) > 0 || len(a.dropped) > 0) && !slices.Equal(order, want) {
		a.misplaced = append(a.misplaced, "the columns in another order than they would have")
	}
	return a
}

// losesAll reports whether a table would be without a column that holds data, of which it needs one, before another can come: if
// none of those has the name of one that comes, they can go after that.
func (a *alteration) losesAll(table *model.Element) bool {
	if isGraph(table) || slices.ContainsFunc(a.pairs, func(p columnPair) bool { return !p.again && p.target.Type == "SqlSimpleColumn" }) {
		return false
	}
	return slices.ContainsFunc(a.pairs, func(p columnPair) bool { return p.again && p.target.Type != "SqlComputedColumn" })
}

func isGraph(table *model.Element) bool { return isTrue(table, "IsNode") || isTrue(table, "IsEdge") }

// touched is what becomes of a column that both have. What cannot be done is among the problems of a.
func (a *alteration) touched(p columnPair, name string, inMemory bool) Touch {
	if p.source.Type != p.target.Type {
		if p.source.Type == "SqlSimpleColumn" && p.target.Type == "SqlComputedColumn" {
			a.problems = append(a.problems, "the values of the computed column "+name+", which are to be stored")
		}
		return Gone
	}
	out := Touch(0)
	if p.source.Type != "SqlSimpleColumn" {
		for d := range p.differs {
			if d != "IsPersisted" || inMemory {
				out = Gone
			}
			out = max(out, Retyped) // an index on it is in the way too
		}
		return out
	}
	for _, d := range slices.Sorted(maps.Keys(p.differs)) {
		x := Touch(0)
		switch d {
		case "TypeSpecifier":
			x = Retyped
			if isLonger(p.source, p.target) {
				x = Wider
			}
			if isRowVersion(p.source) || isRowVersion(p.target) {
				a.problems = append(a.problems, "column "+name+" from or to a rowversion")
			}
		case "Collation", "IsSparse":
			x = Retyped
		case "IsNullable":
			if x = Nullable; isNotNull(p.source) {
				x = NotNull
			}
		case "MaskingFunction":
			x = Masked
		case "IsRowGuidColumn", "IdentityIsNotForReplication", "IsHidden", "GeneratedAlwaysType",
			"SensitivityLabel", "SensitivityLabelId", "SensitivityInformationType", "SensitivityInformationTypeId", "SensitivityRank":
		default: // IsIdentity, its seed and increment, and what is not known
			a.problems = append(a.problems, d+" of column "+name)
		}
		if x == NotNull && out == Wider || x == Wider && out == NotNull {
			x = Retyped
		}
		out = max(out, x)
	}
	if out > Masked && inMemory {
		return Retyped
	}
	return out
}

func isNotNull(column *model.Element) bool {
	p := column.Property("IsNullable")
	return p != nil && strings.EqualFold(p.Value, "false")
}

func typeOf(column *model.Element) (t model.DataType) {
	if n := column.Relationship("TypeSpecifier"); len(n) == 1 && n[0].Element != nil {
		t, _ = model.View[model.DataType](n[0].Element) // whoever writes it reports the error
	}
	return t
}

func isRowVersion(column *model.Element) bool {
	t := typeName(typeOf(column).Type)
	return t == "rowversion" || t == "timestamp"
}

// isLonger reports whether only the length of a column grows. An index can stay then.
func isLonger(source, target *model.Element) bool {
	s, t := typeOf(source), typeOf(target)
	switch typeName(s.Type) {
	case "varchar", "nvarchar", "varbinary":
	default:
		return false
	}
	collation := func(e *model.Element) string {
		if p := e.Property("Collation"); p != nil {
			return p.Value
		}
		return ""
	}
	return typeName(s.Type) == typeName(t.Type) && !s.IsMax && !t.IsMax && s.Length >= t.Length && collation(source) == collation(target)
}

// tableParts is the batches that alter a table, and when.
type tableParts struct {
	off     []Statement // versioning and change tracking, once nothing is bound to the table
	release []Statement // once nothing refers to the columns any more
	main    []Statement
	last    []Statement // when its keys are there again: period, versioning and change tracking
	rebuilt bool        // a heap, which enables its indexes
	// released is the columns that refer to nothing any more after release, by quoted name.
	released map[string]bool
}

// period is the columns of a table's period.
func period(table *model.Element, g *Generator) (start, end string) {
	for _, e := range columnsOf(table) {
		if p := e.Property("GeneratedAlwaysType"); p != nil {
			switch p.Value {
			case fmt.Sprint(int(model.RowStart)):
				start = g.columnKey(e.Name)
			case fmt.Sprint(int(model.RowEnd)):
				end = g.columnKey(e.Name)
			}
		}
	}
	return start, end
}

// isStructural reports whether the columns themselves change.
func (a *alteration) isStructural() bool {
	return len(a.added) > 0 || slices.ContainsFunc(slices.Collect(maps.Values(a.touch)), func(t Touch) bool { return t > Masked })
}

// sameHistory reports whether the versions of a table are kept in one table, before and after.
func (g *Generator) sameHistory(c Change) bool {
	const r = "TemporalSystemVersioningHistoryTable"
	return isVersioned(c.Source) && isVersioned(c.Target) && g.lexicon.key(nameIn(c.Source, r)) == g.lexicon.key(nameIn(c.Target, r))
}

// stopsVersions reports whether an alteration by itself has the versioning of its table off for a while, or for good.
func stopsVersions(from, to *Generator, c Change) bool {
	if !isVersioned(c.Target) {
		return false
	}
	start, end := period(c.Source, to)
	wasStart, wasEnd := period(c.Target, to)
	return c.Rebuild || start != wasStart || end != wasEnd || !to.sameHistory(c) || alterationOf(from, to, c).isStructural()
}

// alterTable gives the batches for a table that both have. defaults is the new constraints of columns that are
// added, by column; isDropped tells which elements of the target go.
func alterTable(source, target *Generator, c Change, defaults map[string]*model.Element, isDropped func(*model.Element) bool) (out tableParts, err error) {
	from := c.maker(source, target)
	b := &builder{Generator: from, element: c.Source}
	s, ok := view[model.Table](b, c.Source)
	t, ok2 := view[model.Table](b, c.Target)
	if !ok || !ok2 {
		_, err = b.result("alter")
		return out, err
	}
	a := alterationOf(from, target, c)
	if c.Rebuild {
		return b.rebuildTable(target, c, s, t, a, defaults, isDropped)
	}
	table := b.name(c.Target.Name, 2)
	alter := "ALTER TABLE " + table + " "
	part := func(to *[]Statement) {
		for _, x := range b.out {
			x.Action = Alter
			*to = append(*to, x)
		}
		b.out = nil
	}
	if why := a.reasons(c.anyOrder); len(why) > 0 { // whoever asks for it has to see to what is on the table
		b.unsupported("the table would have to be made anew, for %s", strings.Join(why, ", "))
	}

	// What is only as long as the alteration takes.
	start, end := period(c.Source, target)
	wasStart, wasEnd := period(c.Target, target)
	samePeriod := start == wasStart && end == wasEnd
	for _, k := range target.clustered[c.Target] {
		if isTrue(k, "IsDisabled") && a.isStructural() && !isDropped(k) { // 1974
			b.unsupported("to change columns as long as the clustered index %s is disabled", k.Name)
		}
	}
	sameHistory := target.sameHistory(c)
	off := isVersioned(c.Target) && (c.suspend || a.isStructural() || !sameHistory || !samePeriod)
	if off {
		b.add(alter + "SET (SYSTEM_VERSIONING = OFF);")
	}
	untrack := t.IsChangeTrackingOn && (c.untrack || !s.IsChangeTrackingOn || a.differs["IsTrackColumnsUpdatedOn"])
	if untrack {
		b.add(alter + "DISABLE CHANGE_TRACKING;")
	}
	part(&out.off)

	rebind := b.unbind(target, c, a, isDropped, func(k string) bool { return a.touch[k] >= Retyped })
	if wasStart != "" && !samePeriod {
		b.add(alter + "DROP PERIOD FOR SYSTEM_TIME;")
	}
	option := func(name string, value int) *Statement {
		return b.add(fmt.Sprintf("EXEC sys.sp_tableoption %s, N'%s', %d;", tsql.QuoteLiteral(table), name, value))
	}
	if a.differs["TextInRowSize"] && s.TextInRowSize == 0 { // refused once the last such column is gone
		option("text in row", 0)
	}
	if a.differs["IsLargeValueTypesOutOfRow"] && !s.IsLargeValueTypesOutOfRow {
		option("large value types out of row", 0)
	}
	out.released = b.dropColumns(alter, t, a, func(released map[string]bool) {
		b.free(target, c, released)
		part(&out.release)
	})

	b.smart = c.smart
	b.alterColumns(table, a, samePeriod)
	b.addColumns(alter, a, defaults)
	b.classifyAll(table, a.added)
	for _, sql := range rebind {
		b.add(sql)
	}
	if a.differs["TextInRowSize"] && s.TextInRowSize != 0 {
		option("text in row", s.TextInRowSize)
	}
	if a.differs["IsLargeValueTypesOutOfRow"] && s.IsLargeValueTypesOutOfRow {
		option("large value types out of row", 1)
	}
	if a.differs["IsTableLockOnBulkLoad"] {
		option("table lock on bulk load", map[bool]int{true: 1}[s.IsTableLockOnBulkLoad]).Alone = true // the others can be in a transaction
	}
	if a.differs["LockEscalation"] {
		b.add(alter + "SET (LOCK_ESCALATION = " + keyword(b, "lock escalation", s.LockEscalation,
			map[model.LockEscalation]string{model.EscalateToTable: "TABLE", model.EscalateNever: "DISABLE", model.EscalateAuto: "AUTO"}) + ");")
	}
	if (c.heap || a.differs["DataCompressionOptions"] || a.differs["XmlCompressionOptions"]) && len(from.clustered[c.Source]) == 0 {
		b.spell(len(s.XmlCompressionOptions) > 0 || a.differs["XmlCompressionOptions"] || c.heapXML)
		all := ""
		if s.PartitionScheme != nil {
			all = "PARTITION = ALL "
		}
		b.add(alter + "REBUILD " + all + strings.TrimPrefix(with(b.compression(s.DataCompressionOptions, s.XmlCompressionOptions, s.PartitionScheme != nil)), " ") + ";")
		out.rebuilt = true
	}
	part(&out.main)

	b.resume(alter, s, a, !samePeriod, off, sameHistory)
	if s.IsChangeTrackingOn && (untrack || !t.IsChangeTrackingOn) {
		b.add(alter + "ENABLE CHANGE_TRACKING WITH (TRACK_COLUMNS_UPDATED = " + onOff(s.IsTrackColumnsUpdatedOn) + ");")
	}
	for i := range b.out {
		b.out[i].AfterRows = true // in the stage of a new table's
	}
	part(&out.last)
	_, err = b.result("alter")
	return out, err
}

// unbind takes the old kind of defaults off the columns, which they hold, and gives the batches that bind them again.
func (b *builder) unbind(target *Generator, c Change, a *alteration, isDropped func(*model.Element) bool, isTouched func(column string) bool) (again []string) {
	binds := func(d *model.Element, column string) bool {
		return slices.ContainsFunc(d.Relationship("BoundTargets"), func(n model.Entry) bool { return target.lexicon.key(n.Name()) == target.lexicon.key(column) })
	}
	for _, d := range target.elements {
		if d.Type != "SqlDefault" || isDropped(d) { // which takes it off all
			continue
		}
		for _, t := range columnsOf(c.Target) {
			k := target.columnKey(t.Name)
			if !isTouched(k) || !binds(d, t.Name) {
				continue
			}
			name := tsql.QuoteLiteral(b.name(t.Name, 3))
			b.add("EXEC sys.sp_unbindefault " + name + ";")
			if a.touch[k] == Gone {
				continue
			}
			for _, s := range b.index.Named(d.Name) {
				if s.Type == d.Type && binds(s, t.Name) {
					again = append(again, b.bind(d, t.Name))
				}
			}
		}
	}
	return again
}

// dropColumns drops the columns that go, before others come. done ends the batches that do so. A table
// needs one that holds data: if none of those stays they go after the new ones. The others are returned, with those that are free.
func (b *builder) dropColumns(alter string, t model.Table, a *alteration, done func(released map[string]bool)) (released map[string]bool) {
	var computed, stored []string
	stays := t.IsNode || t.IsEdge
	released = map[string]bool{}
	drop := func(e *model.Element) {
		name := b.quotedLast(e.Name)
		if e.Type == "SqlComputedColumn" {
			computed = append(computed, name)
			released[b.columnKey(e.Name)] = true
			return
		}
		stored = append(stored, name)
	}
	for _, e := range a.dropped {
		drop(e)
	}
	for _, p := range a.pairs {
		if p.again {
			drop(p.target)
			continue
		}
		stays = stays || p.target.Type == "SqlSimpleColumn"
	}
	write := func(names []string) {
		if len(names) > 0 {
			b.add(alter + "DROP COLUMN " + strings.Join(names, ", ") + ";")
		}
	}
	write(computed)
	if stays {
		write(stored)
		for k, x := range a.touch {
			released[k] = released[k] || x == Gone
		}
	} else {
		a.late = stored
	}
	done(released)
	return released
}

// alterColumns alters those that stay.
func (b *builder) alterColumns(table string, a *alteration, samePeriod bool) {
	alter := "ALTER TABLE " + table + " "
	on := func(e *model.Element) string { return alter + "ALTER COLUMN " + b.quotedLast(e.Name) + " " }
	for _, p := range a.pairs {
		if !p.again && !p.free && isTrue(p.target, "IsRowGuidColumn") && (p.differs["IsRowGuidColumn"] || p.isRewritten()) { // it cannot be altered as one, and a table has one
			b.add(on(p.target) + "DROP ROWGUIDCOL;")
		}
	}
	for _, p := range a.pairs {
		if p.again {
			continue
		}
		if p.target.Type != "SqlSimpleColumn" {
			if p.differs["IsPersisted"] {
				b.add(on(p.target) + map[bool]string{true: "ADD", false: "DROP"}[isTrue(p.source, "IsPersisted")] + " PERSISTED;")
			}
			continue
		}
		c, ok := view[model.Column](b, p.source)
		if !ok {
			continue
		}
		switch {
		case p.isRewritten():
			// What it does not say is lost: the collation, SPARSE and the mask, but not IDENTITY.
			x := c
			x.IsIdentity, x.IsRowGuidColumn, x.IsHidden = false, false, false
			b.rewrite(table, x, p, inMemory(b.element))
		case p.differs["MaskingFunction"] && c.MaskingFunction == "":
			b.add(on(p.target) + "DROP MASKED;")
		case p.differs["MaskingFunction"]:
			b.add(on(p.target) + "ADD" + b.mask(c) + ";")
		}
		if p.differs["IdentityIsNotForReplication"] {
			b.add(on(p.target) + map[bool]string{true: "ADD", false: "DROP"}[c.IdentityIsNotForReplication] + " NOT FOR REPLICATION;")
		}
		if p.differs["IsHidden"] && samePeriod {
			b.add(on(p.target) + map[bool]string{true: "ADD", false: "DROP"}[c.IsHidden] + " HIDDEN;")
		}
		if c.IsRowGuidColumn && (p.differs["IsRowGuidColumn"] || p.isRewritten()) {
			b.add(on(p.target) + "ADD ROWGUIDCOL;")
		}
		if slices.ContainsFunc(sensitivity, func(s string) bool { return p.differs[s] }) { // another ALTER leaves it
			b.classify(table, c)
		}
	}
}

// rewrite writes a column as a whole once more. If it is to take no NULL from now on, the rows that have one can get a value before.
func (b *builder) rewrite(table string, x model.Column, p columnPair, inMemory bool) {
	alter := "ALTER TABLE " + table + " ALTER COLUMN "
	value := b.fill(p)
	if value == "" {
		b.add(alter + b.column(x) + ";")
		return
	}
	var all []string
	if p.free || p.differs["TypeSpecifier"] { // the value is of the new type
		nullable := x
		nullable.IsNullable = true
		all = append(all, alter+b.column(nullable)+";")
	}
	name := b.quotedLast(x.Name)
	all = append(all, "UPDATE "+table+" SET "+name+" = "+value+" WHERE "+name+" IS NULL;", alter+b.column(x)+";")
	if inMemory { // whose ALTER cannot be in a transaction
		for _, sql := range all {
			b.add(sql)
		}
		return
	}
	b.add(beginAll + strings.Join(all, "\n") + "\n" + commitAll)
}

// fill is the value that the rows get that have a NULL in a column that is to take none, if they are to get one.
func (b *builder) fill(p columnPair) string {
	if !b.smart || !isNotNull(p.source) || isNotNull(p.target) {
		return ""
	}
	return b.smartDefault(p.source)
}

// endsSession reports whether the server cannot add a column with its default: seen on 2016, where the function
// is WITH SCHEMABINDING.
func (b *builder) endsSession(column *model.Element) bool {
	return b.target.Major == 13 && !b.target.Azure && slices.ContainsFunc(b.elements, func(d *model.Element) bool {
		return d.Type == "SqlDefaultConstraint" && nameIn(d, "ForColumn") == column.Name && b.callsBound(d)
	})
}

func (g *Generator) callsBound(e *model.Element) bool {
	return slices.ContainsFunc(g.reads(e), func(f *model.Element) bool { return f.Type == "SqlScalarFunction" && isTrue(f, "IsSchemaBound") })
}

// addColumns adds the new ones, each with its default: one that takes no NULL needs it for the
// rows that are there.
func (b *builder) addColumns(alter string, a *alteration, defaults map[string]*model.Element) {
	var cols, temporary []string
	var scripts []model.Script
	for _, e := range a.added {
		switch e.Type {
		case "SqlSimpleColumn":
			c, ok := view[model.Column](b, e)
			if !ok {
				continue
			}
			b.refuse(c.GraphType != model.GraphNone, "a graph column for a table that is there")
			s := b.column(c)
			if b.defaults = defaults; defaults[b.columnKey(e.Name)] == nil && !c.IsNullable && b.endsSession(e) {
				b.unsupported("the column %s, which takes no NULL and has a default that calls a function bound to its schema: SQL Server 2016 ends the session", b.quotedLast(e.Name))
			}
			def, script := b.inlineDefault(e)
			s, scripts = s+def, append(scripts, script...)
			switch {
			case def != "":
			case c.GeneratedAlwaysType == model.RowStart:
				// The rows are valid from now on. Rounding must not make that the future.
				s += " CONSTRAINT [gosqlpackage_row_start] DEFAULT DATEADD(second, -1, SYSUTCDATETIME())"
				temporary = append(temporary, "[gosqlpackage_row_start]")
			case c.GeneratedAlwaysType == model.RowEnd:
				s += " CONSTRAINT [gosqlpackage_row_end] DEFAULT CONVERT(" + b.dataType(c.TypeSpecifier) + ", '9999-12-31T23:59:59.9999999')"
				temporary = append(temporary, "[gosqlpackage_row_end]")
			case b.smart && !c.IsNullable && b.smartDefault(e) != "":
				name := fmt.Sprintf("[gosqlpackage_smart_%d]", len(temporary)+1)
				s += " CONSTRAINT " + name + " DEFAULT " + b.smartDefault(e)
				temporary = append(temporary, name)
			}
			cols = append(cols, s)
		case "SqlComputedColumn":
			if c, ok := view[model.ComputedColumn](b, e); ok {
				cols = append(cols, b.computed(c.Name, c.ExpressionScript, c.IsPersisted, c.IsPersistedNullable))
				scripts = append(scripts, c.ExpressionScript)
			}
		case "SqlColumnSet":
			if c, ok := view[model.ColumnSet](b, e); ok {
				cols = append(cols, b.columnSet(c))
			}
		default:
			b.unsupported("a part of type %s", e.Type)
		}
	}
	if len(cols) > 0 {
		sql := alter + "ADD " + strings.Join(cols, ",\n\t") + ";"
		if len(temporary) > 0 {
			sql += "\n" + alter + "DROP CONSTRAINT " + strings.Join(temporary, ", ") + ";"
		}
		b.add(sql, scripts...)
	}
	if len(a.late) > 0 {
		b.add(alter + "DROP COLUMN " + strings.Join(a.late, ", ") + ";")
	}
}

// resume gives a table its period and its versions back, or for the first time.
func (b *builder) resume(alter string, s model.Table, a *alteration, newPeriod, off, sameHistory bool) {
	if newPeriod {
		var start, end string
		var hidden []string
		for _, e := range columnsOf(s.Element) {
			c, ok := view[model.Column](b, e)
			if e.Type != "SqlSimpleColumn" || !ok {
				continue
			}
			switch c.GeneratedAlwaysType {
			case model.RowStart:
				start = b.quotedLast(c.Name)
			case model.RowEnd:
				end = b.quotedLast(c.Name)
			}
			if c.IsHidden {
				hidden = append(hidden, b.quotedLast(c.Name))
			}
		}
		if (start == "") != (end == "") {
			b.invalid("a period without its start or its end")
		}
		if start != "" {
			b.add(alter + "ADD PERIOD FOR SYSTEM_TIME (" + start + ", " + end + ");")
		}
		for _, c := range hidden {
			b.add(alter + "ALTER COLUMN " + c + " ADD HIDDEN;")
		}
	}
	if s.TemporalSystemVersioningHistoryTable == nil {
		return
	}
	retention := b.retention(s)
	if retention == "" && (a.differs["RetentionValue"] || a.differs["RetentionUnit"]) {
		retention = ", HISTORY_RETENTION_PERIOD = INFINITE"
	}
	if b.target.Major == 13 && !b.target.Azure {
		retention = "" // it has none, and b.retention refused any other
	}
	switch {
	case off || !sameHistory:
		// What was together is so still.
		check := onOff(newPeriod || !sameHistory)
		b.add(alter + "SET (SYSTEM_VERSIONING = ON (HISTORY_TABLE = " + b.name(s.TemporalSystemVersioningHistoryTable.Name, 2) + ", DATA_CONSISTENCY_CHECK = " + check + retention + "));")
	case retention != "" && (a.differs["RetentionValue"] || a.differs["RetentionUnit"]):
		b.add(alter + "SET (SYSTEM_VERSIONING = ON (" + strings.TrimPrefix(retention, ", ") + "));")
	}
}
