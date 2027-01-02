package ddl

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// AlertKind is what an [Alert] is about. All but the last are names of Microsoft's DeployReport.
type AlertKind string

const (
	DataIssue            AlertKind = "DataIssue"  // rows can lose something, or make a statement fail
	DataMotion           AlertKind = "DataMotion" // a table is made anew, with its rows copied
	CreateClusteredIndex AlertKind = "CreateClusteredIndex"
	DropClusteredIndex   AlertKind = "DropClusteredIndex"
	// DroppedPart is a constraint, index, statistic, trigger or extended property that only the target has: Microsoft's, and so the
	// defaults of ours, drops them without being asked.
	DroppedPart AlertKind = "DroppedPart"
)

// Alert is something to know about changes before they are made.
type Alert struct {
	Kind AlertKind
	// Element is of the target, but for an index that is created or a column that is added.
	Element *model.Element
	Message string
	// Blocks is a [DataIssue] for which Microsoft's stops if the table has any row. What it is silent about is in the others.
	Blocks bool
	// Table is that of the target whose rows a DataIssue is about; nil if it is about conversations of Service Broker.
	Table *model.Element
}

// Alerts is what there is to know about changes, which are all that [Work.Settle] gives.
func (w Work) Alerts(changes []Change) []Alert {
	var out []Alert
	gone, rebuilt, clustered := map[*model.Element]bool{}, map[*model.Element]bool{}, map[*model.Element]bool{}
	for _, c := range changes {
		switch {
		case c.Rebuild:
			rebuilt[c.Target] = true
		case c.action() == Drop:
			gone[c.Target] = true
		}
	}
	// The table or view of the target that a clustered index is made on, or is taken off.
	holder := func(g *Generator, e *model.Element) *model.Element {
		t := g.indexed(e)
		if t == nil || !isClustered(e) || inMemory(t) {
			return nil
		}
		if g != w.Target {
			if t = w.Target.like(t); t == nil {
				return nil
			}
		}
		if gone[t] || rebuilt[t] {
			return nil
		}
		return t
	}
	for _, c := range changes {
		if c.Target != nil && c.Target.Type == "SqlTable" {
			out = append(out, w.issues(c)...)
			if c.Rebuild {
				out = append(out, Alert{Kind: DataMotion, Element: c.Target, Message: "The table " + c.Target.Name + " is made anew, and its rows are copied."})
			}
			continue
		}
		if c.Source != nil && c.Target != nil && c.Source.Type == "SqlContract" && c.differing()["Messages"] {
			out = append(out, Alert{Kind: DataIssue, Element: c.Target, Message: "The contract " + c.Target.Name + " is made anew for other messages, and its conversations end, with the messages that wait."})
		}
		if c.Source != nil && !c.Refresh && (c.Target == nil || c.Replace) {
			if t := holder(c.maker(w.Source, w.Target), c.Source); t != nil {
				clustered[t] = true
				out = append(out, Alert{Kind: CreateClusteredIndex, Element: c.Source, Message: fmt.Sprintf("The clustered index %s is created, which moves all rows of %s.", indexName(c.Source), t.Name)})
			}
		}
	}
	for _, c := range changes {
		if c.Target == nil || c.action() != Drop && !c.Replace {
			continue
		}
		if what := conversations[c.Target.Type]; what != "" {
			out = append(out, Alert{Kind: DataIssue, Element: c.Target, Message: fmt.Sprintf("The %s %s is dropped, and its conversations end, with the messages that wait.", what, c.Target.Name)})
			continue
		}
		on := w.Target.On(c.Target)
		if t := holder(w.Target, c.Target); t != nil && !clustered[t] {
			out = append(out, Alert{Kind: DropClusteredIndex, Element: c.Target, Message: fmt.Sprintf("The clustered index %s is dropped, which moves all rows of %s.", indexName(c.Target), t.Name)})
			continue
		}
		if c.action() == Drop && isPart(c.Target) && !slices.ContainsFunc(on, func(t *model.Element) bool { return gone[t] }) {
			message := label(c.Target) + " is dropped, which only the target has"
			if constraintNameIn(c.Target) != "" && c.Target.Name == "" {
				message += ": " + constraintNameIn(c.Target)
			}
			out = append(out, Alert{Kind: DroppedPart, Element: c.Target, Message: message + "."})
		}
	}
	return out
}

// conversations are the types that take their conversations along when they go, without a word of the server.
var conversations = map[string]string{"SqlContract": "contract", "SqlService": "service", "SqlQueue": "queue"}

func indexName(e *model.Element) string {
	if name := constraintNameIn(e); name != "" {
		return name
	}
	return "on " + nameIn(e, "DefiningTable")
}

// isPart reports whether e is of what the defaults drop.
func isPart(e *model.Element) bool {
	switch e.Type {
	case "SqlPermissionStatement", "SqlRoleMembership", "SqlSearchProperty":
		return false
	}
	return on[e.Type] != "" || strings.HasSuffix(e.Type, "Index")
}

// issues is what c, the change of a table, can do to its rows.
func (w Work) issues(c Change) (out []Alert) {
	add := func(blocks bool, e *model.Element, format string, args ...any) {
		out = append(out, Alert{Kind: DataIssue, Element: e, Message: fmt.Sprintf(format, args...), Blocks: blocks, Table: c.Target})
	}
	if c.Source == nil {
		add(true, c.Target, "The table %s is dropped, and its rows are lost.", c.Target.Name)
		return out
	}
	from := c.maker(w.Source, w.Target)
	a := alterationOf(from, w.Target, c)
	dropped := func(e *model.Element) {
		if e.Type == "SqlSimpleColumn" {
			add(true, e, "The column %s is dropped, and its values are lost.", e.Name)
		}
	}
	for _, e := range a.dropped {
		dropped(e)
	}
	for _, p := range a.pairs {
		s, t := p.source, p.target
		if s.Type != "SqlSimpleColumn" {
			if t.Type != s.Type {
				dropped(t)
			}
			continue
		}
		if t.Type != s.Type {
			if t.Type == "SqlComputedColumn" && isNotNull(s) && !w.fills(from, s) {
				add(true, t, "The computed column %s becomes one that is stored and takes no NULL: the plan fails if a value is NULL.", t.Name)
			}
			continue
		}
		// An alias type can be another one also for a table that only the target has.
		is, was := plainType(s, w.Source, w.Target), plainType(t, w.Target)
		if p.free || p.differs["TypeSpecifier"] {
			// Of an alias type it is not in the file of the table.
			blocks := p.differs["TypeSpecifier"] && blocksRows(was, is)
			if blocks || !keepsValues(was, is) {
				add(blocks, t, "The type of the column %s changes from %s to %s: values that do not fit make the plan fail or are changed.", t.Name, describe(was), describe(is))
			}
		}
		if p.differs["IsNullable"] && isNotNull(s) && !w.fills(from, s) {
			add(true, t, "The column %s is to take no NULL: the plan fails if a value is NULL.", t.Name)
		}
		if p.differs["Collation"] && isCodePaged(was) && isCodePaged(is) {
			x, y := w.collationOf(t), w.collationOf(s)
			if !strings.HasSuffix(strings.ToUpper(y), "_UTF8") && codePageOf(x) != codePageOf(y) {
				add(false, t, "The collation of the column %s changes from %s to %s: characters that its code page does not have are replaced.", t.Name, x, y)
			}
		}
	}
	for _, e := range a.added {
		if e.Type != "SqlSimpleColumn" || slices.ContainsFunc(a.pairs, func(p columnPair) bool { return p.source == e }) {
			continue
		}
		if isNotNull(e) && !isGenerated(e) && !from.hasDefault(e) && !w.fills(from, e) {
			add(true, e, "The column %s is added, which takes no NULL and has no default: the plan fails if the table has rows.", e.Name)
		}
	}
	return out
}

// fills reports whether a column gets a value of its type in place of NULL.
func (w Work) fills(from *Generator, column *model.Element) bool {
	return w.SmartDefaults && from.smartDefault(column) != ""
}

// isGenerated reports whether the server gives a new column its values, or Migrate does.
func isGenerated(column *model.Element) bool {
	return isTrue(column, "IsIdentity") || isRowVersion(column) || column.Property("GeneratedAlwaysType") != nil || column.Property("GraphType") != nil
}

// hasDefault reports whether a column that is added to a table comes with its default: one that calls what waits for the rows does not.
func (g *Generator) hasDefault(column *model.Element) bool {
	return slices.ContainsFunc(g.elements, func(d *model.Element) bool {
		return d.Type == "SqlDefaultConstraint" && !g.late[d] && g.lexicon.key(nameIn(d, "ForColumn")) == g.lexicon.key(column.Name)
	})
}

// plainType is the type of the server under that of a column, by the first of the models that has its alias type.
func plainType(column *model.Element, models ...*Generator) model.DataType {
	for _, g := range models {
		if t := typeOf((&builder{Generator: g}).plain(column)); t.Type.External != "" {
			return t
		}
	}
	return typeOf(column)
}

// collationOf is the collation of a column, which is that of the database if it does not say one.
func (w Work) collationOf(column *model.Element) string {
	if p := column.Property("Collation"); p != nil {
		return p.Value
	}
	for _, e := range w.Target.elements {
		if p := e.Property("Collation"); e.Type == "SqlDatabaseOptions" && p != nil {
			return p.Value
		}
	}
	return ""
}

// codePageOf is the same for two collations only if they have one code page, by what their names say.
func codePageOf(collation string) string {
	p := strings.Split(strings.ToUpper(collation), "_")
	if p[0] == "SQL" {
		for _, x := range p {
			if strings.HasPrefix(x, "CP") && x != "CP1" {
				return x
			}
		}
		p = p[1:]
	}
	if len(p) == 0 || p[len(p)-1] == "UTF8" {
		return "UTF8"
	}
	return p[0]
}

// Guards gives a batch for each table with an alert that blocks: it ends the plan with an error if the table has a row. Like
// Microsoft's they ask for any row, not for one that would lose something, and come before all else.
func (w Work) Guards(alerts []Alert) []Statement {
	var out []Statement
	done := map[*model.Element]bool{}
	for _, a := range alerts {
		if !a.Blocks || done[a.Table] {
			continue
		}
		done[a.Table] = true
		b := &builder{Generator: w.Target, element: a.Table}
		table := b.name(cmp.Or(w.Former[a.Table], a.Table.Name), 2)
		rows := "EXISTS (SELECT TOP (1) 1 FROM " + table + ")"
		if len(w.Target.PoliciesOn(a.Table)) > 0 { // which can hide them from us
			rows += " OR EXISTS (SELECT 1 FROM sys.partitions WHERE object_id = OBJECT_ID(" + tsql.QuoteLiteral(table) + ") AND index_id IN (0, 1) AND rows > 0)"
		}
		message := "Rows were detected in " + table + ". The schema update is terminating because data loss might occur."
		s := b.add("IF " + rows + "\n\tRAISERROR (" + tsql.QuoteLiteral(strings.ReplaceAll(message, "%", "%%")) + ", 16, 127) WITH NOWAIT;")
		s.Action, s.Guard = Alter, true
		out = append(out, b.out...)
	}
	return out
}
