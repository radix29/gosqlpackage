package ddl

import (
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// graph is the AS clause of a node or edge table, and checks that its pseudocolumns
// are those that the server makes for it.
func (b *builder) graph(t model.Table, pseudo []model.Column) string {
	clause := ""
	var want []string
	switch {
	case t.IsNode && t.IsEdge:
		b.invalid("a table that is both a node and an edge")
	case t.IsNode:
		clause = " AS NODE"
		want = []string{"2 [$node_id] nvarchar(1000) NOT NULL"}
	case t.IsEdge:
		clause = " AS EDGE"
		want = []string{"2 [$edge_id] nvarchar(1000) NOT NULL", "5 [$from_id] nvarchar(1000) NULL", "8 [$to_id] nvarchar(1000) NULL"}
	}
	var got []string
	for _, c := range pseudo {
		got = append(got, fmt.Sprintf("%d %s", int(c.GraphType), b.column(c)))
	}
	if !slices.Equal(got, want) {
		b.invalid("the graph columns %q", got)
	}
	if clause != "" {
		b.since(14, "2017", "a graph table")
	}
	return clause
}

// columnName is the name of a column of an index, a constraint or a statistic. A
// pseudocolumn of a graph table is not quoted: SQL Server 2017 would look for a
// column that has this name.
func (b *builder) columnName(r model.Reference) string {
	if !b.isPseudo(r) {
		return b.quotedLast(r.Name)
	}
	name := b.lastName(r.Name)
	if !slices.Contains([]string{"$node_id", "$edge_id", "$from_id", "$to_id"}, name) {
		b.invalid("the graph column %q", name)
	}
	return name
}

func (b *builder) isPseudo(column model.Reference) bool {
	e := b.find(column, "SqlSimpleColumn")
	return e != nil && e.Property("GraphType") != nil
}

const graphIndexPrefix = "GRAPH_UNIQUE_INDEX_"

// graphIndexes is the names of the indexes in m that the server made with a graph
// table, by table.
func graphIndexes(m *model.Model) map[string][]string {
	out := map[string][]string{}
	for _, e := range m.Elements {
		if e.Type != "SqlIndex" {
			continue
		}
		p, err := model.SplitName(e.Name)
		if err == nil && len(p) == 3 && strings.HasPrefix(p[2], graphIndexPrefix) {
			table := model.JoinName(p[:2]...)
			out[table] = append(out[table], p[2])
		}
	}
	return out
}

// replaceGraphIndex drops the unique index that the server made with a node or edge
// table, as x takes its place: x is that index of the source, with the name and
// options it had there, or one that the author made in its stead. It comes after x,
// since SQL Server 2017 does not let go of the last one.
func (b *builder) replaceGraphIndex(x model.TableIndex, table string) {
	if !x.IsUnique || len(x.ColumnSpecifications) != 1 || !b.isPseudo(x.ColumnSpecifications[0].Column) {
		return
	}
	switch b.lastName(x.ColumnSpecifications[0].Column.Name) {
	case "$node_id", "$edge_id":
	default:
		return
	}
	keep := ""
	for _, n := range b.graphIndexes[table] {
		keep += " AND name <> " + tsql.QuoteLiteral(n)
	}
	b.add("DECLARE @sql nvarchar(max) = (SELECT N'DROP INDEX ' + QUOTENAME(name) + " + tsql.QuoteLiteral(" ON "+table+";") +
		" FROM sys.indexes\n\tWHERE object_id = OBJECT_ID(" + tsql.QuoteLiteral(table) + ") AND name LIKE N'GRAPH[_]UNIQUE[_]INDEX[_]%'" + keep + ");\n" +
		"IF @sql IS NOT NULL EXEC (@sql);")
}

func (b *builder) edgeConstraint(c model.EdgeConstraint) {
	table, ok := b.owner(c.DefiningTable)
	if !ok {
		return
	}
	b.since(15, "2019", "an edge constraint")
	var clauses []string
	for _, x := range c.Clauses {
		clauses = append(clauses, b.name(x.FromTable.Name, 2)+" TO "+b.name(x.ToTable.Name, 2))
	}
	sql := b.constraintName(c.Element) + "CONNECTION (" + strings.Join(clauses, ", ") + ")"
	if c.OnDeleteAction != model.NoAction {
		sql += " ON DELETE " + keyword(b, "edge constraint action", c.OnDeleteAction, map[model.ForeignKeyAction]string{model.Cascade: "CASCADE"})
	}
	b.checked(table, sql, c.IsDisabled)
}
