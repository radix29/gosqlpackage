package ddl

import (
	"fmt"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// indexOptions is what an index and the index of a constraint have in common.
type indexOptions struct {
	fillFactor               int
	padded, ignoreDuplicates bool
	rowLocks, pageLocks      bool
	recompute, sequential    bool
	incremental              bool
	compression              []model.DataCompression
	xmlCompression           []model.XMLCompression
	partitioned              bool
}

func (b *builder) indexOptions(o indexOptions) []string {
	var out []string
	if o.padded {
		out = append(out, "PAD_INDEX = ON")
	}
	if o.fillFactor != 0 {
		out = append(out, fmt.Sprintf("FILLFACTOR = %d", o.fillFactor))
	}
	if o.ignoreDuplicates {
		out = append(out, "IGNORE_DUP_KEY = ON")
	}
	if !o.recompute {
		out = append(out, "STATISTICS_NORECOMPUTE = ON")
	}
	if o.incremental {
		out = append(out, "STATISTICS_INCREMENTAL = ON")
	}
	if !o.rowLocks {
		out = append(out, "ALLOW_ROW_LOCKS = OFF")
	}
	if !o.pageLocks {
		out = append(out, "ALLOW_PAGE_LOCKS = OFF")
	}
	if o.sequential {
		b.since(15, "2019", "OPTIMIZE_FOR_SEQUENTIAL_KEY")
		out = append(out, "OPTIMIZE_FOR_SEQUENTIAL_KEY = ON")
	}
	if b.dropExisting {
		out = append(out, "DROP_EXISTING = ON")
	}
	return append(out, b.compression(o.compression, o.xmlCompression, o.partitioned)...)
}

func (b *builder) where(s model.Script) string {
	if s.Text == "" {
		return ""
	}
	return " WHERE " + b.expression(s)
}

func (b *builder) tableIndex(x model.TableIndex) {
	table, ok := b.owner(x.IndexedObject)
	if !ok {
		return
	}
	if x.IsHash || x.BucketCount != 0 {
		b.unsupported("a hash index on a table that is not memory-optimized")
	}
	for _, c := range x.IncludedColumns {
		if b.isPseudo(c) {
			b.since(15, "2019", "an included graph column")
		}
	}
	unique, include := "", ""
	if x.IsUnique {
		unique = "UNIQUE "
	}
	if len(x.IncludedColumns) > 0 {
		include = " INCLUDE (" + b.columns(x.IncludedColumns) + ")"
	}
	options := b.indexOptions(indexOptions{
		fillFactor: x.FillFactor, padded: x.IsPadded, ignoreDuplicates: x.DoIgnoreDuplicateKey, rowLocks: x.DoAllowRowLocks, pageLocks: x.DoAllowPageLocks,
		recompute: x.DoRecomputeStatistics, sequential: x.DoOptimizeForSequentialKey, compression: b.historyCompression(x), partitioned: x.PartitionScheme != nil,
		incremental: x.DoIncrementalStatistics, xmlCompression: x.XmlCompressionOptions,
	})
	if b.online && b.find(x.IndexedObject, "SqlTable") != nil { // the first index of a view cannot be
		options = append(options, "ONLINE = ON")
	}
	b.add(fmt.Sprintf("CREATE %s%s INDEX %s ON %s (%s)%s%s%s%s;", unique, clustered(x.IsClustered), b.quotedLast(x.Name), table, b.keyColumns(x.ColumnSpecifications),
		include, b.where(x.FilterPredicate), with(options), b.on(placement{x.Filegroup, x.PartitionScheme, x.PartitionColumn})), x.FilterPredicate)
	b.replaceGraphIndex(x, table)
	b.disable(table, x.Name, x.IsDisabled)
}

func (b *builder) disable(table, index string, is bool) {
	if is {
		s := b.add("ALTER INDEX " + b.quotedLast(index) + " ON " + table + " DISABLE;")
		s.AfterRows, s.disables = true, true
	}
}

func (b *builder) columnStoreIndex(x model.ColumnStoreIndex) {
	table, ok := b.owner(x.IndexedObject)
	if !ok {
		return
	}
	columns := ""
	if !x.IsClustered { // a clustered one has all, and takes no list
		if len(x.ColumnSpecifications) == 0 {
			b.invalid("a nonclustered index without columns")
		}
		columns = " (" + b.keyColumns(x.ColumnSpecifications) + ")"
	}
	order := ""
	if len(x.OrderedColumns) > 0 {
		if x.IsClustered {
			b.since(16, "2022", "an ordered columnstore index")
		} else {
			b.since(17, "2025", "an ordered nonclustered columnstore index")
		}
		order = " ORDER (" + b.columns(x.OrderedColumns) + ")"
	}
	var options []string
	if x.CompressionDelay != 0 {
		options = append(options, fmt.Sprintf("COMPRESSION_DELAY = %d", x.CompressionDelay))
	}
	if b.dropExisting {
		options = append(options, "DROP_EXISTING = ON")
	}
	options = append(options, b.compression(x.DataCompressionOptions, nil, x.PartitionScheme != nil)...)
	b.add(fmt.Sprintf("CREATE %s COLUMNSTORE INDEX %s ON %s%s%s%s%s%s;", clustered(x.IsClustered), b.quotedLast(x.Name), table, columns, order,
		b.where(x.FilterPredicate), with(options), b.on(placement{x.Filegroup, x.PartitionScheme, x.PartitionColumn})), x.FilterPredicate)
	b.disable(table, x.Name, x.IsDisabled)
}

func (b *builder) xmlIndex(x model.XMLIndex) {
	table, ok := b.owner(x.IndexedObject)
	if !ok {
		return
	}
	on := b.quotedLast(x.Name) + " ON " + table + " (" + b.quotedLast(x.Column.Name) + ")"
	// It has the partitions of its table, and does not say so.
	e := b.find(x.IndexedObject, "SqlTable")
	options := with(b.compression(nil, x.XmlCompressionOptions, e != nil && len(e.Relationship("PartitionScheme")) > 0))
	switch {
	case x.IsPrimary:
		b.add("CREATE PRIMARY XML INDEX " + on + options + ";")
	case x.UsingPrimaryXmlIndex == nil:
		b.invalid("a secondary XML index without its primary one")
	default:
		b.add("CREATE XML INDEX " + on + " USING XML INDEX " + b.quotedLast(x.UsingPrimaryXmlIndex.Name) + " FOR " +
			keyword(b, "secondary XML index", x.PrimaryXmlIndexUsage, map[model.SecondaryXMLIndex]string{
				model.XMLForPath: "PATH", model.XMLForProperty: "PROPERTY", model.XMLForValue: "VALUE"}) + options + ";")
	}
}

func (b *builder) spatialIndex(x model.SpatialIndex) {
	table, ok := b.owner(x.IndexedObject)
	if !ok {
		return
	}
	column := ""
	if e := b.find(x.Column, "SqlSimpleColumn"); e != nil {
		if c, ok := view[model.Column](b, e); ok {
			column = typeName(c.TypeSpecifier.Type)
		}
	}
	if column != "geometry" && column != "geography" {
		b.invalid("a spatial index on %s", x.Column)
	}
	scheme := strings.ToUpper(column) + "_GRID"
	var options []string
	if x.Tessellation == model.AutoGrid {
		scheme = strings.ToUpper(column) + "_AUTO_GRID"
	} else if x.Tessellation == model.GeometryGrid != (column == "geometry") {
		b.unsupported("tessellation %d of a %s column", int(x.Tessellation), column)
	}
	if column == "geometry" {
		box := []string{}
		for _, n := range []model.Number{x.XMin, x.YMin, x.XMax, x.YMax} {
			if n == "" {
				n = "0"
			}
			box = append(box, string(n))
		}
		options = append(options, "BOUNDING_BOX = ("+strings.Join(box, ", ")+")")
	}
	if x.Tessellation != model.AutoGrid {
		words := map[model.GridDensity]string{model.GridLow: "LOW", model.GridMedium: "MEDIUM", model.GridHigh: "HIGH"}
		var levels []string
		for _, d := range []model.GridDensity{x.GridDensityLevel1, x.GridDensityLevel2, x.GridDensityLevel3, x.GridDensityLevel4} {
			levels = append(levels, keyword(b, "grid density", d, words))
		}
		options = append(options, "GRIDS = ("+strings.Join(levels, ", ")+")")
	}
	if x.CellsPerObject != 0 {
		options = append(options, fmt.Sprintf("CELLS_PER_OBJECT = %d", x.CellsPerObject))
	}
	b.add(fmt.Sprintf("CREATE SPATIAL INDEX %s ON %s (%s) USING %s%s;", b.quotedLast(x.Name), table, b.quotedLast(x.Column.Name), scheme, with(options)))
}

func (b *builder) statistic(s model.Statistic) {
	table, ok := b.owner(s.Subject)
	if !ok {
		return
	}
	sql := "CREATE STATISTICS " + b.quotedLast(s.Name) + " ON " + table + " (" + b.columns(s.Columns) + ")" + b.where(s.FilterPredicate)
	var options []string
	if s.NoRecompute {
		options = append(options, "NORECOMPUTE")
	}
	if s.Incremental {
		options = append(options, "INCREMENTAL = ON")
	}
	if s.AutoDrop {
		b.since(16, "2022", "AUTO_DROP of a statistic")
		options = append(options, "AUTO_DROP = ON")
	}
	if len(options) > 0 {
		sql += " WITH " + strings.Join(options, ", ")
	}
	b.add(sql+";", s.FilterPredicate)
}
