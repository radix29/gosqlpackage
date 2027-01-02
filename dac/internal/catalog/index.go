package catalog

import (
	"database/sql"
	"maps"
	"slices"

	"github.com/radix29/gosqlpackage/dac/model"
)

// compression reads the partitions that are compressed otherwise than by default. Those of a
// spatial index are in a table of the server's own.
func (r *reader) compression() error {
	r.compressed = map[indexKey][]*model.Element{}
	return r.query("compression", `
SELECT ISNULL(t.parent_id, p.object_id), IIF(t.parent_id IS NULL, p.index_id, t.parent_minor_id), p.partition_number, p.data_compression
FROM sys.partitions p LEFT JOIN sys.internal_tables t ON t.object_id = p.object_id AND t.internal_type_desc = N'EXTENDED_INDEXES'
WHERE p.data_compression NOT IN (0, 3) ORDER BY 1, 2, 3`, func(scan func(...any) error) error {
		var key indexKey
		var partition, level int
		if err := scan(&key.object, &key.index, &partition, &level); err != nil {
			return err
		}
		e := &model.Element{Type: "SqlDataCompressionOption"}
		setInt(e, "CompressionLevel", level, 0)
		setInt(e, "PartitionNumber", partition, 0)
		r.compressed[key] = append(r.compressed[key], e)
		return nil
	})
}

// xmlCompression reads the partitions that are compressed so. Those of an XML index are in a
// table of the server's own, where its index has the same name.
func (r *reader) xmlCompression() error {
	r.xmlCompressed = map[indexKey][]*model.Element{}
	if r.major < 16 {
		return nil
	}
	return r.query("XML compression", `
SELECT ISNULL(y.object_id, p.object_id), ISNULL(y.index_id, p.index_id), p.partition_number
FROM sys.partitions p JOIN sys.indexes i ON i.object_id = p.object_id AND i.index_id = p.index_id
LEFT JOIN sys.internal_tables t ON t.object_id = p.object_id AND t.internal_type_desc = N'XML_INDEX_NODES'
LEFT JOIN sys.indexes y ON y.object_id = t.parent_id AND y.name = i.name
WHERE p.xml_compression = 1 ORDER BY 1, 2, 3`, func(scan func(...any) error) error {
		var key indexKey
		var partition int
		if err := scan(&key.object, &key.index, &partition); err != nil {
			return err
		}
		e := &model.Element{Type: "SqlXmlCompressionOption"}
		set(e, "IsCompressed", "True")
		setInt(e, "PartitionNumber", partition, 0)
		r.xmlCompressed[key] = append(r.xmlCompressed[key], e)
		return nil
	})
}

// Kinds of indexes, as type in sys.indexes.
const (
	heap                 = 0
	clustered            = 1
	nonclustered         = 2
	xmlIndex             = 3
	spatial              = 4
	clusteredColumnstore = 5
	columnstore          = 6
	hash                 = 7
	vectorIndex          = 8
	jsonIndex            = 9
)

type indexColumns struct {
	keys, included []*column
	ordered        []*column // of a columnstore index, as in ORDER
	descending     []bool
	partition      *column
}

func (r *reader) indexColumns() (map[indexKey]*indexColumns, error) {
	all := map[indexKey]*indexColumns{}
	err := r.query("columns of indexes", `
SELECT object_id, index_id, column_id, key_ordinal, partition_ordinal, is_descending_key, is_included_column, `+r.since(16, "ISNULL(column_store_order_ordinal, 0)", "0")+`
FROM sys.index_columns ORDER BY object_id, index_id, key_ordinal, index_column_id`, func(scan func(...any) error) error {
		var key indexKey
		var id, ordinal, partition, order int
		var descending, included bool
		if err := scan(&key.object, &key.index, &id, &ordinal, &partition, &descending, &included, &order); err != nil {
			return err
		}
		o := r.objects[key.object]
		if o == nil {
			return nil
		}
		c := o.columns[id]
		if c == nil {
			return changed("column", id)
		}
		x := all[key]
		if x == nil {
			x = &indexColumns{}
			all[key] = x
		}
		if order > 0 {
			for len(x.ordered) < order {
				x.ordered = append(x.ordered, nil)
			}
			x.ordered[order-1] = c
		}
		if partition == 1 {
			x.partition = c
		}
		switch {
		case included:
			x.included = appendColumn(x.included, c)
		case ordinal > 0:
			if n := len(x.keys); len(appendColumn(x.keys, c)) == n {
				break
			}
			x.keys, x.descending = append(x.keys, c), append(x.descending, descending)
		case r.isSpecial(key):
			x.keys = append(x.keys, c)
		}
		return nil
	})
	return all, err
}

// isSpecial tells an XML or a spatial index, whose column has no place in a key. That of a
// rowstore or columnstore index is there for the partition scheme alone, then.
func (r *reader) isSpecial(key indexKey) bool { return key.index >= 256000 }

// appendColumn leaves out the second of two internal columns behind one pseudocolumn.
func appendColumn(to []*column, c *column) []*column {
	if n := len(to); n > 0 && c.graphType != 0 && to[n-1].path == c.path {
		return to
	}
	return append(to, c)
}

type index struct {
	key                                                             indexKey
	kind, space, fillFactor, delay, buckets                         int
	name, constraint, kindName                                      string // constraint is PK, UQ or empty
	unique, ignoreDuplicates, padded, disabled, rowLocks, pageLocks bool
	noRecompute, incremental, sequential, systemNamed               bool
	filter                                                          sql.NullString
	xmlType, xmlPrimary, xmlUsage, xmlPath                          int
	cells                                                           sql.NullInt64
	xMin, yMin, xMax, yMax                                          sql.NullFloat64
	level                                                           [4]int
	schemeName                                                      string
	indexColumns
}

func (r *reader) indexes() error {
	columns, err := r.indexColumns()
	if err != nil {
		return err
	}
	paths, namespaces, err := r.promotedPaths()
	if err != nil {
		return err
	}
	var all []*index
	names := map[indexKey]string{}
	err = r.query("indexes", `
SELECT i.object_id, i.index_id, i.type, i.type_desc, ISNULL(i.name, N''), ISNULL(i.data_space_id, 0), RTRIM(ISNULL(k.type, '')), ISNULL(k.is_system_named, 0),
	i.is_unique, i.fill_factor, i.ignore_dup_key, i.is_padded, i.is_disabled, i.allow_row_locks, i.allow_page_locks,
	CONVERT(bit, ISNULL(ISNULL(s.no_recompute, es.no_recompute), 0)), ISNULL(s.is_incremental, 0), `+r.since(15, "ISNULL(i.optimize_for_sequential_key, 0)", "CONVERT(bit, 0)")+`,
	i.filter_definition, ISNULL(i.compression_delay, 0), ISNULL(CONVERT(int, h.bucket_count), 0),
	ISNULL(x.xml_index_type, 0), ISNULL(x.using_xml_index_id, 0), ISNULL(ASCII(x.secondary_type), 0), ISNULL(x.path_id, 0),
	g.tessellation_scheme, g.bounding_box_xmin, g.bounding_box_ymin, g.bounding_box_xmax, g.bounding_box_ymax,
	ISNULL(g.level_1_grid, 0), ISNULL(g.level_2_grid, 0), ISNULL(g.level_3_grid, 0), ISNULL(g.level_4_grid, 0), g.cells_per_object
FROM sys.indexes i
LEFT JOIN sys.key_constraints k ON k.parent_object_id = i.object_id AND k.unique_index_id = i.index_id AND (i.is_primary_key = 1 OR i.is_unique_constraint = 1)
LEFT JOIN sys.stats s ON s.object_id = i.object_id AND s.stats_id = i.index_id
LEFT JOIN sys.hash_indexes h ON h.object_id = i.object_id AND h.index_id = i.index_id
LEFT JOIN sys.xml_indexes x ON x.object_id = i.object_id AND x.index_id = i.index_id
LEFT JOIN sys.spatial_index_tessellations g ON g.object_id = i.object_id AND g.index_id = i.index_id
LEFT JOIN sys.internal_tables t ON t.parent_id = i.object_id AND t.parent_minor_id = i.index_id AND t.internal_type_desc = N'EXTENDED_INDEXES'
LEFT JOIN sys.stats es ON es.object_id = t.object_id AND es.stats_id = 1
WHERE i.is_hypothetical = 0 ORDER BY i.object_id, i.index_id`, func(scan func(...any) error) error {
		x := &index{}
		var scheme sql.NullString
		if err := scan(&x.key.object, &x.key.index, &x.kind, &x.kindName, &x.name, &x.space, &x.constraint, &x.systemNamed,
			&x.unique, &x.fillFactor, &x.ignoreDuplicates, &x.padded, &x.disabled, &x.rowLocks, &x.pageLocks,
			&x.noRecompute, &x.incremental, &x.sequential, &x.filter, &x.delay, &x.buckets, &x.xmlType, &x.xmlPrimary, &x.xmlUsage, &x.xmlPath,
			&scheme, &x.xMin, &x.yMin, &x.xMax, &x.yMax, &x.level[0], &x.level[1], &x.level[2], &x.level[3], &x.cells); err != nil {
			return err
		}
		o := r.objects[x.key.object]
		if o == nil {
			return nil
		}
		x.schemeName = scheme.String
		if c := columns[x.key]; c != nil {
			x.indexColumns = *c
		}
		if x.key.index <= 1 { // the heap or the clustered index
			o.space = x.space
			if o.kind == table {
				if err := r.place(o.Element, o, x.space, x.partition); err != nil {
					return err
				}
			}
			if x.kind == heap {
				if o.kind == table {
					relateParts(o.Element, "DataCompressionOptions", r.compressed[x.key])
					relateParts(o.Element, "XmlCompressionOptions", r.xmlCompressed[x.key])
				}
				return nil
			}
		}
		names[x.key] = o.path(x.name)
		all = append(all, x)
		return nil
	})
	if err != nil {
		return err
	}
	for _, x := range all {
		o := r.objects[x.key.object]
		switch {
		case o.kind == tableType:
			x.ofTableType(r, o)
			continue
		case x.kind == clustered, x.kind == nonclustered, x.kind == hash:
			err = x.rowstore(r, o)
		case x.kind == clusteredColumnstore, x.kind == columnstore:
			err = x.columnstore(r, o)
		case x.kind == xmlIndex && x.xmlType < selectiveXML:
			err = x.xml(r, o, names)
		case x.kind == xmlIndex:
			err = x.selective(r, o, names, paths, namespaces)
		case x.kind == spatial:
			err = x.spatial(r, o)
		default:
			typ := map[int]string{vectorIndex: "SqlVectorIndex", jsonIndex: "SqlJsonIndex"}[x.kind]
			if typ == "" {
				typ = "SqlIndex"
			}
			r.refuse(typ, o.path(x.name), notKnown("an index of the type "+x.kindName))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// keyColumns is the key of an index, each column of the element type part.
func (x *index) keyColumns(e *model.Element, part string, columns []*column) {
	var parts []*model.Element
	for i, c := range columns {
		p := &model.Element{Type: part}
		if i < len(x.descending) {
			setBool(p, "IsAscending", !x.descending[i], true)
		}
		relateColumns(p, "Column", []*column{c})
		parts = append(parts, p)
	}
	relateParts(e, "ColumnSpecifications", parts)
}

// options are those that all but a columnstore index have.
func (x *index) options(e *model.Element) {
	x.lockOptions(e)
	setBool(e, "DoRecomputeStatistics", !x.noRecompute, true)
}

func (x *index) lockOptions(e *model.Element) {
	setInt(e, "FillFactor", x.fillFactor, 0)
	setBool(e, "IsPadded", x.padded, false)
	setBool(e, "DoAllowRowLocks", x.rowLocks, true)
	setBool(e, "DoAllowPageLocks", x.pageLocks, true)
}

// rowstore writes an index on rows, or the constraint that it is of.
func (x *index) rowstore(r *reader, o *object) error {
	var e *model.Element
	switch x.constraint {
	case "PK", "UQ":
		typ := "SqlUniqueConstraint"
		if x.constraint == "PK" {
			typ, o.primaryKey = "SqlPrimaryKeyConstraint", x.keys
		}
		e = r.add(typ, "")
		// Extract does not say that a constraint is disabled, nor names it then.
		if o.kind == tableFunction {
			r.annotate(e, annInlineConstraint, "", r.constrained(o, o.returnedKey(x)))
		} else {
			r.nameConstraint(e, o, x.name, x.systemNamed, false, o.Element)
		}
		if o.inMemory && !x.systemNamed {
			r.noteInline(e, o.Element)
		}
		relate(e, "DefiningTable", refer(o.path()))
		setBool(e, "IsClustered", x.kind == clustered, x.constraint == "PK")
	default:
		e = r.add("SqlIndex", o.path(x.name))
		relate(e, "IndexedObject", refer(o.path()))
		setBool(e, "IsUnique", x.unique, false)
		setBool(e, "IsClustered", x.kind == clustered, false)
		setBool(e, "IsDisabled", x.disabled, false)
		if x.filter.Valid {
			setScript(e, "FilterPredicate", x.filter.String)
			r.dependOn(e, "BodyDependencies", dependent{ofIndex, x.key.object, x.key.index})
		}
		relateColumns(e, "IncludedColumns", x.included)
		// The index that the server makes for a graph table, or that takes its place.
		ofGraph := !o.graphIndex && x.unique && len(x.keys) == 1 && x.keys[0].graphType == 1
		if ofGraph {
			o.graphIndex = true
		}
		if ofGraph || o.inMemory {
			r.annotate(o.Element, annInlineIndex, e.Name, e)
		}
		if o.kind == tableFunction {
			r.annotate(o.Element, annInlineIndex, "", e)
		}
	}
	x.keyColumns(e, "SqlIndexedColumnSpecification", x.keys)
	x.options(e)
	setBool(e, "DoIgnoreDuplicateKey", x.ignoreDuplicates, false)
	setBool(e, "DoOptimizeForSequentialKey", x.sequential, false)
	setBool(e, "IsHash", x.kind == hash, false)
	if x.constraint != "UQ" { // Extract does not say it of one, which the inventory lists
		setBool(e, "DoIncrementalStatistics", x.incremental, false)
	}
	setInt(e, "BucketCount", x.buckets, 0)
	relateParts(e, "DataCompressionOptions", r.compressed[x.key])
	relateParts(e, "XmlCompressionOptions", r.xmlCompressed[x.key])
	return r.place(e, o, x.space, x.partition)
}

func (x *index) columnstore(r *reader, o *object) error {
	e := r.add("SqlColumnStoreIndex", o.path(x.name))
	relate(e, "IndexedObject", refer(o.path()))
	setBool(e, "IsClustered", x.kind == clusteredColumnstore, false)
	setBool(e, "IsDisabled", x.disabled, false)
	setInt(e, "CompressionDelay", x.delay, 0)
	if x.filter.Valid {
		setScript(e, "FilterPredicate", x.filter.String)
		r.dependOn(e, "BodyDependencies", dependent{ofIndex, x.key.object, x.key.index})
	}
	x.keyColumns(e, "SqlIndexedColumnSpecification", x.included)
	relateColumns(e, "OrderedColumns", x.ordered) // in the order that counts; Extract has that of the table
	relateParts(e, "DataCompressionOptions", r.compressed[x.key])
	if o.inMemory {
		r.annotate(o.Element, annInlineIndex, e.Name, e)
	}
	return r.place(e, o, x.space, x.partition)
}

// xml writes a primary or a secondary XML index, which is where its table is.
func (x *index) xml(r *reader, o *object, names map[indexKey]string) error {
	e := r.add("SqlXmlIndex", o.path(x.name))
	relate(e, "IndexedObject", refer(o.path()))
	relateColumns(e, "Column", x.keys)
	if x.xmlPrimary == 0 {
		set(e, "IsPrimary", "True")
	} else {
		name, ok := names[indexKey{x.key.object, x.xmlPrimary}]
		if !ok {
			return changed("primary XML index", x.xmlPrimary)
		}
		relate(e, "UsingPrimaryXmlIndex", refer(name))
		usage := map[int]model.SecondaryXMLIndex{'P': model.XMLForPath, 'R': model.XMLForProperty, 'V': model.XMLForValue}[x.xmlUsage]
		setInt(e, "PrimaryXmlIndexUsage", int(usage), 0)
	}
	setBool(e, "IsDisabled", x.disabled, false)
	x.options(e)
	relateParts(e, "XmlCompressionOptions", r.xmlCompressed[x.key])
	return nil
}

// selectiveXML is the first xml_index_type of a selective XML index.
const selectiveXML = 2

// promotedPaths reads the paths of selective XML indexes, by path_id, and their namespaces. The names of the paths are
// those of the elements without the last part yet.
func (r *reader) promotedPaths() (paths map[indexKey]map[int]*model.Element, namespaces map[indexKey][]*model.Element, err error) {
	paths, namespaces = map[indexKey]map[int]*model.Element{}, map[indexKey][]*model.Element{}
	err = r.query("namespaces of XML indexes", "SELECT object_id, index_id, is_default_uri, uri, prefix FROM sys.selective_xml_index_namespaces ORDER BY object_id, index_id, is_default_uri DESC, prefix", func(scan func(...any) error) error {
		var key indexKey
		var isDefault bool
		var uri, prefix sql.NullString
		if err := scan(&key.object, &key.index, &isDefault, &uri, &prefix); err != nil {
			return err
		}
		e := &model.Element{Type: "SqlXmlNamespace"}
		set(e, "NamespaceUri", uri.String)
		if !isDefault {
			set(e, "Prefix", prefix.String)
		}
		namespaces[key] = append(namespaces[key], e)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	err = r.query("paths of XML indexes", `
SELECT object_id, index_id, path_id, name, path, path_type_desc, ISNULL(xquery_type_description, N''), ISNULL(xquery_max_length, 0), is_node, is_singleton, ISNULL(user_type_id, 0), ISNULL(max_length, 0), ISNULL(precision, 0), ISNULL(scale, 0)
FROM sys.selective_xml_index_paths ORDER BY object_id, index_id, path_id`, func(scan func(...any) error) error {
		var key indexKey
		var id, maxLength int
		var name, path, kind, xquery string
		var node, singleton bool
		var typ typeUse
		if err := scan(&key.object, &key.index, &id, &name, &path, &kind, &xquery, &maxLength, &node, &singleton, &typ.id, &typ.maxLength, &typ.precision, &typ.scale); err != nil {
			return err
		}
		e := &model.Element{Type: "SqlPromotedNodePathForXQueryType", Name: name}
		if kind == "SQL" {
			e.Type = "SqlPromotedNodePathForSqlType"
			specifier, err := r.typeSpecifier(typ)
			if err != nil {
				return err
			}
			relateParts(e, "Type", []*model.Element{specifier})
		} else {
			if node {
				xquery = "node()"
			}
			if xquery != "" {
				set(e, "Type", xquery)
			}
			if maxLength > 0 {
				setInt(e, "MaxLength", maxLength, 0)
			}
		}
		set(e, "NodePath", path)
		setBool(e, "IsSingleton", singleton, false)
		if paths[key] == nil {
			paths[key] = map[int]*model.Element{}
		}
		paths[key][id] = e
		return nil
	})
	return paths, namespaces, err
}

// selective writes a selective XML index, or a secondary one on a path of that.
func (x *index) selective(r *reader, o *object, names map[indexKey]string, paths map[indexKey]map[int]*model.Element, namespaces map[indexKey][]*model.Element) error {
	e := r.add("SqlSelectiveXmlIndex", o.path(x.name))
	relate(e, "IndexedObject", refer(o.path()))
	relateColumns(e, "Column", x.keys)
	if x.xmlType == selectiveXML {
		set(e, "IsPrimary", "True")
		relateParts(e, "XmlNamespaces", namespaces[x.key])
		var parts []*model.Element
		for _, id := range slices.Sorted(maps.Keys(paths[x.key])) {
			p := paths[x.key][id]
			p.Name = o.path(x.name, p.Name)
			parts = append(parts, p)
		}
		relateParts(e, "PromotedPaths", parts)
	} else {
		primary := indexKey{x.key.object, x.xmlPrimary}
		name, path := names[primary], paths[primary][x.xmlPath]
		if name == "" || path == nil {
			return changed("primary XML index", x.xmlPrimary)
		}
		relate(e, "UsingPrimarySelectiveXmlIndex", refer(name))
		relate(e, "ForPrimaryPromotedPath", refer(path.Name)) // it has its full name by now: the primary one comes first
	}
	setBool(e, "IsDisabled", x.disabled, false)
	x.lockOptions(e)
	return nil
}

func (x *index) spatial(r *reader, o *object) error {
	e := r.add("SqlSpatialIndex", o.path(x.name))
	relate(e, "IndexedObject", refer(o.path()))
	relateColumns(e, "Column", x.keys)
	// The cells per object that the server takes when none are given.
	cells := map[string]int{"GEOMETRY_AUTO_GRID": 8, "GEOGRAPHY_AUTO_GRID": 12}[x.schemeName]
	automatic := cells != 0
	if !automatic {
		cells = 16
		grid := map[string]model.Tessellation{"GEOMETRY_GRID": model.GeometryGrid, "GEOGRAPHY_GRID": model.GeographyGrid}[x.schemeName]
		setInt(e, "Tessellation", int(grid), 0)
	}
	for i, name := range []string{"XMin", "YMin", "XMax", "YMax"} {
		if v := []sql.NullFloat64{x.xMin, x.yMin, x.xMax, x.yMax}[i]; v.Valid {
			set(e, name, formatFloat(v.Float64, 64))
		}
	}
	for i, name := range []string{"GridDensityLevel1", "GridDensityLevel2", "GridDensityLevel3", "GridDensityLevel4"} {
		// The catalog has the number of cells.
		density := map[int]model.GridDensity{16: model.GridLow, 64: model.GridMedium, 256: model.GridHigh}[x.level[i]]
		setInt(e, name, int(density), int(model.GridMedium))
	}
	if x.cells.Valid {
		setInt(e, "CellsPerObject", int(x.cells.Int64), cells)
	}
	setBool(e, "IsDisabled", x.disabled, false)
	x.options(e)
	if c := r.compressed[x.key]; len(c) > 0 { // not by partition, unlike that of other indexes
		set(e, "DataCompression", c[0].Property("CompressionLevel").Value)
	}
	return r.place(e, o, x.space, x.partition)
}

// ofTableType writes a constraint or an index inside a table type. Extract does not say that
// an index there is clustered.
func (x *index) ofTableType(r *reader, o *object) {
	if x.kind == heap {
		return
	}
	var e *model.Element
	switch x.constraint {
	case "PK", "UQ":
		e = &model.Element{Type: "SqlTableTypeUniqueConstraint"}
		if x.constraint == "PK" {
			e.Type = "SqlTableTypePrimaryKeyConstraint"
			o.primary = append(o.primary, e)
		} else {
			o.unique = append(o.unique, e)
		}
		e.Annotations = append(e.Annotations, &model.Annotation{Type: annInlineConstraint, Name: model.JoinName(o.schema, x.name)})
		setBool(e, "IsClustered", x.kind == clustered, false)
		setBool(e, "DoIgnoreDuplicateKey", x.ignoreDuplicates, false)
	default:
		e = &model.Element{Type: "SqlTableTypeIndex", Name: o.path(x.name)}
		o.indexes = append(o.indexes, e)
		r.annotate(e, annInlineIndex, e.Name, o.Element)
		setBool(e, "IsUnique", x.unique, false)
	}
	setBool(e, "IsHash", x.kind == hash, false)
	setInt(e, "BucketCount", x.buckets, 0)
	x.keyColumns(e, "SqlTableTypeIndexedColumnSpecification", x.keys)
}

func (r *reader) statistics() error {
	const made = "s.user_created = 1 AND s.auto_created = 0 AND s.is_temporary = 0"
	columns := map[indexKey][]*column{}
	err := r.query("columns of statistics", `
SELECT c.object_id, c.stats_id, c.column_id FROM sys.stats_columns c JOIN sys.stats s ON s.object_id = c.object_id AND s.stats_id = c.stats_id
WHERE `+made+` ORDER BY c.object_id, c.stats_id, c.stats_column_id`, func(scan func(...any) error) error {
		var key indexKey
		var id int
		if err := scan(&key.object, &key.index, &id); err != nil {
			return err
		}
		o := r.objects[key.object]
		if o == nil {
			return nil
		}
		c := o.columns[id]
		if c == nil {
			return changed("column", id)
		}
		columns[key] = appendColumn(columns[key], c)
		return nil
	})
	if err != nil {
		return err
	}
	return r.query("statistics", `
SELECT s.object_id, s.stats_id, s.name, s.no_recompute, s.is_incremental, `+r.since(16, "ISNULL(s.auto_drop, 0)", "CONVERT(bit, 0)")+`, s.filter_definition FROM sys.stats s WHERE `+made+` ORDER BY s.object_id, s.stats_id`,
		func(scan func(...any) error) error {
			var key indexKey
			var name string
			var noRecompute, incremental, autoDrop bool
			var filter sql.NullString
			if err := scan(&key.object, &key.index, &name, &noRecompute, &incremental, &autoDrop, &filter); err != nil {
				return err
			}
			o := r.objects[key.object]
			if o == nil {
				return nil
			}
			e := r.add("SqlStatistic", o.path(name))
			setBool(e, "NoRecompute", noRecompute, false)
			setBool(e, "Incremental", incremental, false)
			setBool(e, "AutoDrop", autoDrop, false)
			if filter.Valid {
				setScript(e, "FilterPredicate", filter.String)
				r.dependOn(e, "ExpressionDependencies", dependent{ofStatistic, key.object, key.index})
			}
			relateColumns(e, "Columns", columns[key])
			relate(e, "Subject", refer(o.path()))
			return nil
		})
}
