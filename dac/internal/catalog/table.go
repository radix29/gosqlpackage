package catalog

import (
	"database/sql"
	"strconv"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

func (r *reader) tables() error {
	type history struct {
		of *object
		id int
	}
	var histories []history
	// Extract leaves out what the diagrams of Management Studio put into a database.
	err := r.query("tables", `
SELECT t.object_id, t.schema_id, t.name, t.uses_ansi_nulls, t.lock_escalation, t.lob_data_space_id, t.is_memory_optimized, ISNULL(t.durability, 0),
	t.temporal_type, ISNULL(t.history_table_id, 0), `+r.since(14, "ISNULL(t.history_retention_period, 0), ISNULL(t.history_retention_period_unit, 0), t.is_node, t.is_edge", "0, 0, CONVERT(bit, 0), CONVERT(bit, 0)")+`,
	CONVERT(bit, IIF(ct.object_id IS NULL, 0, 1)), ISNULL(ct.is_track_columns_updated_on, 0), ISNULL(t.text_in_row_limit, 0), ISNULL(t.large_value_types_out_of_row, 0), t.lock_on_bulk_load
FROM sys.tables t LEFT JOIN sys.change_tracking_tables ct ON ct.object_id = t.object_id
WHERE t.is_ms_shipped = 0 AND `+strings.ReplaceAll(notOfTools, "o.object_id", "t.object_id")+`
ORDER BY t.object_id`, func(scan func(...any) error) error {
		var id, schema, escalation, lobSpace, durability, temporal, historyID, retention, retentionUnit, textInRow int
		var name string
		var ansiNulls, inMemory, node, edge, tracked, tracksColumns, outOfRow, bulkLock bool
		if err := scan(&id, &schema, &name, &ansiNulls, &escalation, &lobSpace, &inMemory, &durability,
			&temporal, &historyID, &retention, &retentionUnit, &node, &edge, &tracked, &tracksColumns, &textInRow, &outOfRow, &bulkLock); err != nil {
			return err
		}
		t, err := r.object(id, schema, name, table)
		if err != nil {
			return err
		}
		t.inMemory, t.node, t.tracked = inMemory, node, tracked
		setBool(t.Element, "IsAnsiNullsOn", ansiNulls, false)
		setInt(t.Element, "LockEscalation", escalation, 0)
		setInt(t.Element, "TextInRowSize", textInRow, 0)
		setBool(t.Element, "IsLargeValueTypesOutOfRow", outOfRow, false)
		setBool(t.Element, "IsTableLockOnBulkLoad", bulkLock, false)
		setBool(t.Element, "IsChangeTrackingOn", tracked, false)
		setBool(t.Element, "IsTrackColumnsUpdatedOn", tracksColumns, false)
		setBool(t.Element, "IsMemoryOptimized", inMemory, false)
		if inMemory {
			setInt(t.Element, "Durability", durability, 0)
		}
		setBool(t.Element, "IsNode", node, false)
		setBool(t.Element, "IsEdge", edge, false)
		const systemVersioned, infinite = 2, -1
		if temporal == systemVersioned {
			if retentionUnit != infinite {
				setInt(t.Element, "RetentionValue", retention, 0)
			}
			setInt(t.Element, "RetentionUnit", retentionUnit, 0)
			histories = append(histories, history{t, historyID})
		}
		// The scheme of a partitioned table is not a place for its texts alone.
		if s := r.spaces[lobSpace]; !s.scheme && s.name != "" && lobSpace != r.defaultFilegroup {
			relate(t.Element, "FilegroupForTextImage", r.filegroup(lobSpace))
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, h := range histories {
		t := r.objects[h.id]
		if t == nil {
			return changed("history table", h.id)
		}
		relate(h.of.Element, "TemporalSystemVersioningHistoryTable", refer(t.path()))
	}
	return nil
}

func (r *reader) tableTypes() error {
	return r.query("table types", `
SELECT type_table_object_id, schema_id, name, is_memory_optimized FROM sys.table_types WHERE is_user_defined = 1 ORDER BY user_type_id`,
		func(scan func(...any) error) error {
			var id, schema int
			var name string
			var inMemory bool
			if err := scan(&id, &schema, &name, &inMemory); err != nil {
				return err
			}
			t, err := r.object(id, schema, name, tableType)
			if err != nil {
				return err
			}
			t.inMemory = inMemory
			setBool(t.Element, "IsMemoryOptimized", inMemory, false)
			return nil
		})
}

// graphNames are the pseudocolumns by graph_type, behind the first of which is $node_id or
// $edge_id. What the server keeps behind each is hidden.
var graphNames = map[int]string{1: "", 2: "", 3: "$from_id", 4: "$from_id", 5: "$from_id", 6: "$to_id", 7: "$to_id", 8: "$to_id"}

// isPseudo tells the column that the package has.
func isPseudo(graphType int) bool { return graphType == 2 || graphType == 5 || graphType == 8 }

func (r *reader) columns() error {
	parts := map[*object][]*model.Element{}
	err := r.query("columns", `
SELECT c.object_id, c.column_id, c.name, c.user_type_id, c.max_length, c.precision, c.scale, `+r.since(17, "ISNULL(c.vector_dimensions, 0), ISNULL(c.vector_base_type, 0)", "0, 0")+`,
	c.collation_name, c.is_nullable, c.is_rowguidcol, c.is_identity, c.is_computed, c.is_xml_document, c.xml_collection_id, xs.schema_id, x.name,
	c.is_sparse, c.is_column_set, c.generated_always_type, c.is_hidden, `+r.since(14, "ISNULL(c.graph_type, 0)", "0")+`,
	cc.definition, ISNULL(cc.is_persisted, 0), m.masking_function,
	CONVERT(varchar(50), i.seed_value), CONVERT(varchar(50), i.increment_value), CONVERT(varchar(50), i.last_value), ISNULL(i.is_not_for_replication, 0)
FROM sys.columns c
LEFT JOIN sys.computed_columns cc ON cc.object_id = c.object_id AND cc.column_id = c.column_id
LEFT JOIN sys.identity_columns i ON i.object_id = c.object_id AND i.column_id = c.column_id
LEFT JOIN sys.masked_columns m ON m.object_id = c.object_id AND m.column_id = c.column_id
LEFT JOIN sys.xml_schema_collections x ON x.xml_collection_id = c.xml_collection_id AND c.xml_collection_id <> 0
LEFT JOIN sys.schemas xs ON xs.schema_id = x.schema_id
WHERE c.object_id IN (SELECT object_id FROM sys.objects WHERE is_ms_shipped = 0 AND type IN ('U', 'V', 'IF', 'TF') UNION ALL SELECT type_table_object_id FROM sys.table_types)
ORDER BY c.object_id, c.column_id`, func(scan func(...any) error) error {
		var c struct {
			object, id                                                                                     int
			name                                                                                           string
			typ                                                                                            typeUse
			collation, definition, mask, seed, increment, last, xmlName                                    sql.NullString
			xmlSchema                                                                                      sql.NullInt64
			nullable, rowGUID, identity, computed, sparse, columnSet, hidden, persisted, notForReplication bool
			xmlCollection, generated, graph                                                                int
		}
		if err := scan(&c.object, &c.id, &c.name, &c.typ.id, &c.typ.maxLength, &c.typ.precision, &c.typ.scale, &c.typ.dimensions, &c.typ.vectorBase,
			&c.collation, &c.nullable, &c.rowGUID, &c.identity, &c.computed, &c.typ.xmlDocument, &c.xmlCollection, &c.xmlSchema, &c.xmlName,
			&c.sparse, &c.columnSet, &c.generated, &c.hidden, &c.graph,
			&c.definition, &c.persisted, &c.mask, &c.seed, &c.increment, &c.last, &c.notForReplication); err != nil {
			return err
		}
		o := r.objects[c.object]
		if o == nil {
			return nil // left out
		}
		if c.graph != 0 {
			if c.name = graphNames[c.graph]; c.name == "" && o.node {
				c.name = "$node_id"
			} else if c.name == "" {
				c.name = "$edge_id"
			}
		}
		col := &column{name: c.name, path: o.path(c.name), graphType: c.graph}
		o.columns[c.id] = col
		if o.kind == view || o.kind == inlineFunction {
			col.Element = &model.Element{Type: "SqlComputedColumn", Name: col.path}
			parts[o] = append(parts[o], col.Element)
			return nil
		}
		if c.graph != 0 && !isPseudo(c.graph) {
			return nil
		}
		typ := "SqlSimpleColumn"
		switch {
		case o.kind == tableType && c.computed:
			typ = "SqlTableTypeComputedColumn"
		case o.kind == tableType:
			typ = "SqlTableTypeSimpleColumn"
		case c.columnSet:
			typ = "SqlColumnSet"
		case c.computed && c.graph == 0:
			typ = "SqlComputedColumn"
		}
		e := &model.Element{Type: typ, Name: col.path}
		col.Element = e
		parts[o] = append(parts[o], e)

		if c.computed && o.kind == tableFunction {
			return o.returnedColumn(r, col, c.id, c.persisted, c.nullable)
		}
		if c.computed && c.graph == 0 {
			text, err := definition(c.definition, col.path)
			if err != nil {
				return err
			}
			setScript(e, "ExpressionScript", text)
			setBool(e, "IsPersisted", c.persisted, false)
			if c.persisted || o.kind == tableType {
				setBool(e, "IsPersistedNullable", c.nullable, !c.nullable)
			}
			r.dependOn(e, "ExpressionDependencies", dependent{ofObject, c.object, c.id})
			return nil
		}
		if c.xmlName.Valid {
			c.typ.xmlCollection = model.JoinName(r.schemaNames[int(c.xmlSchema.Int64)], c.xmlName.String)
		} else if c.xmlCollection != 0 {
			return changed("XML schema collection", c.xmlCollection)
		}
		specifier, err := r.typeSpecifier(c.typ)
		if err != nil {
			return err
		}
		if o.kind != tableFunction || specifier.Type != "SqlVectorTypeSpecifier" { // Extract says nothing of it there; the text does
			relateParts(e, "TypeSpecifier", []*model.Element{specifier})
		}
		if c.columnSet {
			return nil
		}
		// The collation of a pseudocolumn is the server's choice, that of a column of an alias
		// type that of the type.
		if c.collation.Valid && c.collation.String != r.collation && c.graph == 0 && !r.typeNames[c.typ.id].alias {
			set(e, "Collation", c.collation.String)
		}
		setBool(e, "IsNullable", c.nullable, o.kind != tableType)
		setBool(e, "IsRowGuidColumn", c.rowGUID, false)
		setBool(e, "IsSparse", c.sparse, false)
		setInt(e, "GeneratedAlwaysType", c.generated, 0)
		setInt(e, "GraphType", c.graph, 0)
		setBool(e, "IsHidden", c.hidden && c.graph == 0, false)
		if c.mask.Valid { // the server keeps its quotes doubled
			set(e, "MaskingFunction", c.mask.String)
		}
		if c.identity {
			set(e, "IsIdentity", "True")
			if c.seed.String != "1" {
				set(e, "IdentitySeed", c.seed.String)
			}
			if c.increment.String != "1" {
				set(e, "IdentityIncrement", c.increment.String)
			}
			setBool(e, "IdentityIsNotForReplication", c.notForReplication, false)
			// As Extract has it: 0 for a column that gave no value, nothing for the seed.
			last := "0"
			if c.last.Valid {
				last = c.last.String
			}
			if o.kind == table && last != c.seed.String {
				e.Annotations = append(e.Annotations, &model.Annotation{Type: annOnline, Name: "[LastValue]",
					Properties: []model.Property{{Name: "Value", Value: last}}})
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for o, columns := range parts {
		relateParts(o.Element, "Columns", columns)
	}
	return nil
}

// sensitivity reads the classifications of columns, which computed ones and those of views cannot have.
func (r *reader) sensitivity() error {
	const since = 15 // SQL Server 2019
	if r.major < since {
		return nil
	}
	return r.query("sensitivity classifications", `
SELECT major_id, minor_id, CONVERT(nvarchar(max), label), CONVERT(nvarchar(max), label_id), CONVERT(nvarchar(max), information_type), CONVERT(nvarchar(max), information_type_id), rank
FROM sys.sensitivity_classifications WHERE class = 1 ORDER BY major_id, minor_id`, func(scan func(...any) error) error {
		var id, minor int
		var texts [4]sql.NullString
		var rank sql.NullInt64
		if err := scan(&id, &minor, &texts[0], &texts[1], &texts[2], &texts[3], &rank); err != nil {
			return err
		}
		o := r.objects[id]
		if o == nil {
			return nil // left out
		}
		c := o.columns[minor]
		if c == nil || c.Element == nil {
			return changed("column", minor)
		}
		for i, name := range []string{"SensitivityLabel", "SensitivityLabelId", "SensitivityInformationType", "SensitivityInformationTypeId"} {
			if texts[i].String != "" {
				set(c.Element, name, texts[i].String)
			}
		}
		if rank.Valid { // 0 is NONE
			set(c.Element, "SensitivityRank", strconv.FormatInt(rank.Int64, 10))
		}
		return nil
	})
}

// returnedColumn writes a computed column of a returned table, whose expression is only in the
// text.
func (o *object) returnedColumn(r *reader, c *column, id int, persisted, nullable bool) error {
	for _, x := range o.module.head.Table {
		if x.Name != c.name || x.Expression == "" {
			continue
		}
		r.setText(c.Element, "ExpressionScript", x.Expression, o.module)
		setBool(c.Element, "IsPersisted", persisted, false)
		if persisted {
			setBool(c.Element, "IsPersistedNullable", nullable, true)
		}
		r.later = append(r.later, func() error {
			r.dependOnColumns(c.Element, "ExpressionDependencies", x.Expression, o.module)
			return nil
		})
		return nil
	}
	return changed("computed column", id)
}

// changeTable adds the columns of CHANGETABLE, which modules can name.
func (o *object) changeTable() {
	path := func(parts ...string) string { return o.path(append([]string{"CT", "CT"}, parts...)...) }
	names := []string{"SYS_CHANGE_VERSION", "SYS_CHANGE_CREATION_VERSION", "SYS_CHANGE_OPERATION", "SYS_CHANGE_COLUMNS", "SYS_CHANGE_CONTEXT"}
	for _, c := range o.primaryKey {
		names = append(names, c.name)
	}
	var columns []*model.Element
	for _, n := range names {
		columns = append(columns, &model.Element{Type: "SqlComputedColumn", Name: path(n)})
	}
	source := &model.Element{Type: "SqlDynamicColumnSource", Name: path()}
	relateParts(source, "Columns", columns)
	relateParts(o.Element, "DynamicObjectForChangeTable", []*model.Element{source})
}
