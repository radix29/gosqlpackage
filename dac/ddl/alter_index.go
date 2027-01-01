package ddl

import (
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// indexChange is how an index, or the one of a key, becomes another.
type indexChange struct {
	replace bool // dropped and created again, with all that rests on it
	anew    bool // created in place of itself, which nothing has to make way for
	// Otherwise what ALTER INDEX does, by the names of the properties.
	set, rebuild []string
	state        bool // it is disabled, or no longer
}

// indexOptionWords are the options that ALTER INDEX … SET takes.
var indexOptionWords = map[string]string{
	"DoAllowRowLocks": "ALLOW_ROW_LOCKS", "DoAllowPageLocks": "ALLOW_PAGE_LOCKS", "DoIgnoreDuplicateKey": "IGNORE_DUP_KEY",
	"DoRecomputeStatistics": "STATISTICS_NORECOMPUTE", "DoOptimizeForSequentialKey": "OPTIMIZE_FOR_SEQUENTIAL_KEY", "CompressionDelay": "COMPRESSION_DELAY",
}

func indexChangeOf(source, target *Generator, c Change) (x indexChange) {
	from := c.maker(source, target)
	isKey := c.Target.Type == "SqlPrimaryKeyConstraint" || c.Target.Type == "SqlUniqueConstraint"
	structure := false
	for _, path := range c.Differs {
		name, _, _ := strings.Cut(path, ".")
		switch name {
		case "DoIgnoreDuplicateKey":
			if isKey || isTrue(c.Source, "IsUnique") != isTrue(c.Target, "IsUnique") { // refused for a key (1979)
				structure = true
			}
			x.set = append(x.set, name)
		case "DoAllowRowLocks", "DoAllowPageLocks", "DoRecomputeStatistics", "DoOptimizeForSequentialKey", "CompressionDelay":
			x.set = append(x.set, name)
		case "FillFactor":
			structure = structure || c.Source.Property(name) == nil // there is no way back to the server's own
			x.rebuild = append(x.rebuild, name)
		case "IsPadded", "DataCompressionOptions", "XmlCompressionOptions", "DoIncrementalStatistics":
			x.rebuild = append(x.rebuild, name)
		case "IsDisabled":
			x.state = true
		case "BucketCount":
			if isTrue(c.Source, "IsHash") && isTrue(c.Target, "IsHash") {
				x.rebuild = append(x.rebuild, name)
			} else {
				structure = true
			}
		default:
			structure = true
		}
	}
	if isTrue(c.Target, "IsDisabled") && len(x.set)+len(x.rebuild) > 0 { // which takes no option
		structure = true
	}
	if target.inlineIn(c.Target) != nil {
		buckets := len(x.rebuild) == 1 && x.rebuild[0] == "BucketCount"
		x.replace = structure || x.state || len(x.set) > 0 || !buckets
		return x
	}
	if !structure {
		return x
	}
	pseudo := func(g *Generator, e *model.Element) bool {
		b := &builder{Generator: g}
		for _, n := range e.Relationship("ColumnSpecifications") {
			if n.Element == nil {
				continue
			}
			for _, k := range n.Element.Relationship("Column") {
				if k.Reference != nil && b.isPseudo(*k.Reference) {
					return true
				}
			}
		}
		return false
	}
	if isKey || isClustered(c.Source) != isClustered(c.Target) || target.isReferred(c.Target) || pseudo(from, c.Source) || pseudo(target, c.Target) {
		return indexChange{replace: true}
	}
	return indexChange{anew: true}
}

// isReferred reports whether a foreign key can rest on an index.
func (g *Generator) isReferred(index *model.Element) bool {
	t := g.indexed(index)
	return slices.ContainsFunc(g.elements, func(e *model.Element) bool {
		return e.Type == "SqlForeignKeyConstraint" && slices.Contains(g.related(e, "ForeignTable"), t) && sameColumns(e, index)
	})
}

func alterIndex(source, target *Generator, c Change) ([]Statement, error) {
	from := c.maker(source, target)
	x := indexChangeOf(source, target, c)
	b := &builder{Generator: from, element: c.Source, afterRows: from.late[c.Source]}
	if x.anew {
		b.dropExisting = true
		b.spell(len(c.Target.Relationship("XmlCompressionOptions")) > 0)
		b.create()
		return b.altered()
	}
	relationship := "IndexedObject"
	if len(c.Target.Relationship(relationship)) == 0 {
		relationship = "DefiningTable"
	}
	table, ok := b.owner(model.Reference{Name: nameIn(c.Source, relationship)})
	if !ok {
		return b.altered()
	}
	index := b.quotedLast(constraintNameIn(c.Target))
	value := func(name string) string {
		if p := c.Source.Property(name); p != nil {
			return p.Value
		}
		v, _ := model.DefaultValue(c.Source.Type, name)
		return v
	}
	isOn := func(name string) bool { return strings.EqualFold(value(name), "true") }
	if target.inlineIn(c.Target) != nil {
		b.add("ALTER TABLE " + table + " ALTER INDEX " + index + " REBUILD WITH (BUCKET_COUNT = " + value("BucketCount") + ");")
		return b.altered()
	}
	on := "ALTER INDEX " + index + " ON " + table + " "

	var options []string
	for _, name := range x.set {
		word := indexOptionWords[name]
		switch name {
		case "CompressionDelay":
			options = append(options, word+" = "+orZero(value(name)))
		case "DoRecomputeStatistics":
			options = append(options, word+" = "+onOff(!isOn(name)))
		default:
			if name == "DoOptimizeForSequentialKey" {
				b.since(15, "2019", word)
			}
			options = append(options, word+" = "+onOff(isOn(name)))
		}
	}
	if len(options) > 0 {
		b.add(on + "SET (" + strings.Join(options, ", ") + ");")
	}

	options = nil
	isPartitioned := len(c.Source.Relationship("PartitionScheme")) > 0
	compresses := false
	for _, name := range x.rebuild {
		switch name {
		case "FillFactor":
			options = append(options, "FILLFACTOR = "+value(name))
		case "IsPadded":
			options = append(options, "PAD_INDEX = "+onOff(isOn(name)))
		case "DoIncrementalStatistics":
			options = append(options, "STATISTICS_INCREMENTAL = "+onOff(isOn(name)))
		default:
			compresses = true
		}
	}
	if compresses {
		b.spell(slices.Contains(x.rebuild, "XmlCompressionOptions"))
		options = append(options, b.compression(entriesOf[model.DataCompression](b, "DataCompressionOptions"), entriesOf[model.XMLCompression](b, "XmlCompressionOptions"), isPartitioned)...)
	}
	disabled := isTrue(c.Source, "IsDisabled")
	if len(options) > 0 || x.state && !disabled {
		sql := on + "REBUILD"
		if isPartitioned && len(options) > 0 {
			sql += " PARTITION = ALL"
		}
		b.add(sql + with(options) + ";")
	}
	b.disable(table, constraintNameIn(c.Target), x.state && disabled)
	return b.altered()
}

func orZero(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

// entriesOf is the parts of b's element in a relationship.
func entriesOf[T any](b *builder, relationship string) (out []T) {
	for _, n := range b.element.Relationship(relationship) {
		if n.Element == nil {
			continue
		}
		if v, ok := view[T](b, n.Element); ok {
			out = append(out, v)
		}
	}
	return out
}

// altered is what b has, of an alteration.
func (b *builder) altered() ([]Statement, error) {
	for i := range b.out {
		b.out[i].Action = Alter
	}
	return b.result("alter")
}

// alterConstraint enables or disables a constraint, or has the server trust it or not.
func alterConstraint(source, target *Generator, c Change) ([]Statement, error) {
	b := &builder{Generator: c.maker(source, target), element: c.Source}
	table, ok := b.owner(model.Reference{Name: nameIn(c.Source, "DefiningTable")})
	name := constraintNameIn(c.Target)
	switch {
	case !ok:
		return b.altered()
	case name == "":
		b.unsupported("to alter a constraint without a name, which the package does not tell")
		return b.altered()
	}
	on := "CHECK CONSTRAINT " + b.quotedLast(name) + ";"
	alter := "ALTER TABLE " + table + " "
	switch {
	case isTrue(c.Source, "IsDisabled"):
		b.add(alter + "NO" + on)
	case c.Source.IsNotTrusted():
		if !isTrue(c.Target, "IsDisabled") && !c.Target.IsNotTrusted() {
			b.add(alter + "NO" + on)
		}
		b.add(alter + "WITH NOCHECK " + on)
	default:
		b.add(alter + "WITH CHECK " + on)
	}
	return b.altered()
}

// spell has b write the compression of every partition, also where there is none: an index that is
// created in place of another, or on a heap, takes that over without a word. That of XML is only
// written if it was there, as older versions do not know it.
func (b *builder) spell(xml bool) { b.spells, b.spellsXML = true, xml }

// spelled adds the partitions that have no compression of their own.
func (b *builder) spelled(data []model.DataCompression, xml []model.XMLCompression) ([]model.DataCompression, []model.XMLCompression) {
	n := 1
	for _, s := range b.related(b.element, "PartitionScheme") {
		for _, f := range b.related(s, "PartitionFunction") {
			n = len(f.Relationship("BoundaryValues")) + 1
		}
	}
	level := model.CompressNone
	if b.element.Type == "SqlColumnStoreIndex" {
		level = model.CompressColumnStore
	}
	data, xml = slices.Clone(data), slices.Clone(xml)
	for i := 1; i <= n; i++ {
		if !slices.ContainsFunc(data, func(x model.DataCompression) bool { return x.PartitionNumber == i }) {
			data = append(data, model.DataCompression{PartitionNumber: i, CompressionLevel: level})
		}
		if b.spellsXML && !slices.ContainsFunc(xml, func(x model.XMLCompression) bool { return x.PartitionNumber == i }) {
			xml = append(xml, model.XMLCompression{PartitionNumber: i})
		}
	}
	return data, xml
}

// compressionOf tells whether rows of a table, or the index that holds them, are compressed, and XML.
func (g *Generator) compressionOf(table *model.Element) (data, xml bool) {
	for _, e := range append([]*model.Element{table}, g.clustered[table]...) {
		data = data || len(e.Relationship("DataCompressionOptions")) > 0
		xml = xml || len(e.Relationship("XmlCompressionOptions")) > 0
	}
	return data, xml
}
