package catalog

import (
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/model"
)

// dependent is what has an expression, by its numbers in the catalog.
type dependent struct{ class, id, minor int }

// Classes in sys.sql_expression_dependencies, of what depends and of what it depends on.
const (
	ofObject            = 1 // or a column of one
	ofType              = 6
	ofIndex             = 7
	ofStatistic         = 9
	ofXMLSchemas        = 10
	ofTriggerOfDatabase = 12
	ofPartitionFunction = 21
)

type dependency struct {
	class                  int
	server, database       string
	schema, name           string // as the text has them
	path                   string // of what the name stands for; empty if there is no such thing
	id, column             int
	schemaBound, ambiguous bool
}

// dependencies reads what the catalog knows of them: every object that a text names, and the
// columns too where the text is bound to its schema, as every expression of a table is.
func (r *reader) dependencies() error {
	r.needs = map[dependent][]dependency{}
	return r.query("dependencies", `
SELECT d.referencing_class, d.referencing_id, d.referencing_minor_id, d.referenced_class, ISNULL(d.referenced_server_name, N''), ISNULL(d.referenced_database_name, N''),
	ISNULL(d.referenced_schema_name, N''), d.referenced_entity_name, ISNULL(o.object_id, 0), ISNULL(d.referenced_minor_id, 0), d.is_schema_bound_reference, d.is_ambiguous,
	ISNULL(COALESCE(o.schema_id, t.schema_id, x.schema_id), 0), ISNULL(COALESCE(o.name, t.name, x.name, f.name), N'')
FROM sys.sql_expression_dependencies d
LEFT JOIN sys.objects m ON m.object_id = d.referencing_id AND d.referencing_class = 1
LEFT JOIN sys.objects o ON d.referenced_class = 1 AND o.object_id = COALESCE(d.referenced_id, IIF(d.referenced_schema_name IS NULL AND d.referenced_database_name IS NULL,
	COALESCE(OBJECT_ID(QUOTENAME(SCHEMA_NAME(m.schema_id)) + N'.' + QUOTENAME(d.referenced_entity_name)), OBJECT_ID(N'dbo.' + QUOTENAME(d.referenced_entity_name))), NULL))
LEFT JOIN sys.types t ON d.referenced_class = 6 AND t.user_type_id = d.referenced_id
LEFT JOIN sys.xml_schema_collections x ON d.referenced_class = 10 AND x.xml_collection_id = d.referenced_id
LEFT JOIN sys.partition_functions f ON d.referenced_class = 21 AND f.function_id = d.referenced_id
ORDER BY d.referencing_class, d.referencing_id, d.referencing_minor_id, d.referenced_class, d.referenced_id, d.referenced_minor_id, d.referenced_schema_name, d.referenced_entity_name`,
		func(scan func(...any) error) error {
			var of dependent
			var d dependency
			var schema int
			var name string
			if err := scan(&of.class, &of.id, &of.minor, &d.class, &d.server, &d.database, &d.schema, &d.name, &d.id, &d.column, &d.schemaBound, &d.ambiguous,
				&schema, &name); err != nil {
				return err
			}
			switch {
			case name == "" || d.database != "": // Export refuses a name with a database, even this one
			case d.class == ofPartitionFunction:
				d.path = model.JoinName(name)
			default:
				d.path = model.JoinName(r.schemaNames[schema], name)
			}
			r.needs[of] = append(r.needs[of], d)
			return nil
		})
}

// entries collects references, each once.
type entries struct {
	all  []model.Entry
	seen map[string]bool
}

func (s *entries) add(n model.Entry) { s.addAs("", n) }

// addAs adds a reference to something of a kind whose names others can have too.
func (s *entries) addAs(kind string, n model.Entry) {
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if name := kind + n.Name(); !s.seen[name] {
		s.seen[name] = true
		s.all = append(s.all, n)
	}
}

// addBound adds what the catalog has of a dependency on the columns of an object, or on it.
func (r *reader) addBound(to *entries, d dependency) error {
	if d.column == 0 {
		to.add(refer(d.path))
		return nil
	}
	o := r.objects[d.id]
	if o == nil {
		return nil // left out, or no table
	}
	c := o.columns[d.column]
	if c == nil {
		return changed("column", d.column)
	}
	to.add(refer(c.path))
	return nil
}

// dependOn writes, once all is read, what the expression of a table depends on.
func (r *reader) dependOn(e *model.Element, relationship string, of dependent) {
	r.later = append(r.later, func() error {
		var to entries
		for _, d := range r.needs[of] {
			if d.path == "" && d.column == 0 {
				continue
			}
			if err := r.addBound(&to, d); err != nil {
				return err
			}
		}
		relate(e, relationship, to.all...)
		return nil
	})
}

// dependOnColumns does so for an expression in a returned table, which can only name the
// columns of that.
func (r *reader) dependOnColumns(e *model.Element, relationship, text string, m *sqlModule) {
	var to entries
	for _, n := range module.Names(text, m.settings.QuotedIdentifiers) {
		for _, c := range r.columnsNamed(r.objects[m.id], n.Parts[0]) {
			if !n.Call {
				to.add(refer(c.path))
			}
		}
	}
	relate(e, relationship, to.all...)
}

func (r *reader) columnsNamed(o *object, name string) []*column {
	if o.named == nil {
		o.named = map[string][]*column{}
		for _, c := range o.columns {
			o.named[r.fold(c.name)] = append(o.named[r.fold(c.name)], c)
		}
	}
	return o.named[r.fold(name)]
}

// source is an object that the text of a module reads or writes, and its names there.
type source struct {
	*object
	schema, name string
	aliases      []string // folded
}

// scope finds the columns that the text of a module names. Without a parser that can only be
// a guess, as the catalog does not have the columns: a name counts for every object of the
// module that has such a column, unless it says of which. One too many does no harm, since the
// module needs the object anyway.
type scope struct {
	*reader
	sources []*source
}

// means tells whether parts, the last of them of an object, stand for x.
func (s *scope) means(parts []string, x *source) bool {
	n := len(parts)
	if n == 1 && slices.Contains(x.aliases, s.fold(parts[0])) {
		return true
	}
	return x.name != "" && n <= 2 && s.same(parts[n-1], x.name) && (n == 1 || s.same(parts[0], x.schema))
}

func (s *scope) columns(parts []string, call bool) []*column {
	for i := min(len(parts)-1, 2); i > 0; i-- {
		var out []*column
		found := false
		for _, x := range s.sources {
			if s.means(parts[:i], x) {
				found = true
				out = append(out, s.columnsNamed(x.object, parts[i])...)
			}
		}
		if found {
			return out
		}
	}
	if call && len(parts) == 1 {
		return nil
	}
	var out []*column // the first part can be a column too, with a method or a property behind it
	for _, x := range s.sources {
		out = append(out, s.columnsNamed(x.object, parts[0])...)
	}
	return out
}

// bodyDependencies writes what the body of a module depends on.
func (r *reader) bodyDependencies(m *sqlModule) error {
	_, body, _ := m.head.Parts()
	names := module.Names(body, m.settings.QuotedIdentifiers)
	of := dependent{class: ofObject, id: m.id}
	if m.head.Kind == module.DatabaseTrigger {
		of.class = ofTriggerOfDatabase
	}
	var to entries
	s := scope{reader: r}
	bound := m.head.Options.SchemaBinding
	for _, d := range r.needs[of] {
		if d.path == "" {
			if n, ok := r.unresolved(m, d, names); ok {
				to.add(n)
			}
			continue
		}
		if d.class != ofObject && !r.isNamed(d.name, names) {
			continue // in the head: the type of a parameter
		}
		if d.id == m.parentID && m.parentID != 0 && d.column == 0 && !r.isNamed(d.name, names) {
			continue // the table of a native trigger, which is bound to its schema
		}
		if err := r.addBound(&to, d); err != nil {
			return err
		}
		id := d.id
		if base := r.synonymOf[id]; base != 0 {
			id = base
		}
		if o := r.objects[id]; o != nil && d.column == 0 && !(bound && d.schemaBound) && !(o.kind == queue && r.isOnlyReceived(names, d.name)) {
			s.sources = append(s.sources, &source{object: o, schema: d.schema, name: d.name})
		}
	}
	for _, n := range names {
		if d, ok := r.ofOtherDatabase(n); ok {
			if n, ok := r.unresolved(m, d, names); ok {
				to.add(n)
			}
		}
	}
	if m.parentID != 0 {
		if o := r.objects[m.parentID]; o != nil {
			s.sources = append(s.sources, &source{object: o, aliases: []string{"inserted", "deleted"}})
		}
	}
	if o := r.objects[m.id]; m.head.Kind == module.TableFunction {
		s.sources = append(s.sources, &source{object: o, aliases: []string{r.fold(m.head.Variable)}})
	}
	for _, n := range names {
		if n.Alias == "" || len(n.Parts) > 2 {
			continue
		}
		for _, x := range s.sources {
			if s.means(n.Parts, x) {
				x.aliases = append(x.aliases, r.fold(n.Alias))
			}
		}
	}
	for _, n := range notReceived(names) {
		if p, ok := m.parameters[r.fold(n.Parts[0])]; ok {
			to.add(refer(p))
			continue
		}
		if n.Before == "AS" && len(n.Parts) == 1 {
			continue // an alias
		}
		for _, c := range s.columns(n.Parts, n.Call) {
			to.add(refer(c.path))
		}
	}
	r.brokerNamed(names, func(n model.Entry, kind string) {
		r.meant[n.Reference] = kind
		to.addAs(kind, n)
	})
	relationship := "BodyDependencies"
	if m.head.Kind == module.View {
		relationship = "QueryDependencies"
	}
	relate(m.Element, relationship, to.all...)
	return nil
}

func (r *reader) isNamed(name string, names []module.NameUse) bool {
	return slices.ContainsFunc(names, func(n module.NameUse) bool { return r.same(n.Parts[len(n.Parts)-1], name) })
}

// ofOtherDatabase tells whether a text names an object of the server with a database, this one
// included, such as master..xp_cmdshell or msdb.sys.objects: sys.sql_expression_dependencies leaves these out. Their schemas
// tell them from a column with its table.
func (r *reader) ofOtherDatabase(n module.NameUse) (dependency, bool) {
	count := len(n.Parts)
	if count != 3 && count != 4 || strings.HasPrefix(n.Parts[count-1], "#") { // in tempdb..#t the database is ignored
		return dependency{}, false
	}
	schema := n.Parts[count-2]
	if schema != "" && !slices.ContainsFunc([]string{"dbo", "sys", "INFORMATION_SCHEMA"}, func(s string) bool { return r.same(s, schema) }) {
		return dependency{}, false
	}
	d := dependency{database: n.Parts[count-3], schema: schema, name: n.Parts[count-1]}
	if count == 4 {
		d.server = n.Parts[0]
	}
	return d, true
}

// unresolved is an entry for a name that nothing here has: a missing object, or one of
// another database.
func (r *reader) unresolved(m *sqlModule, d dependency, names []module.NameUse) (model.Entry, bool) {
	if d.schema == "" && d.database == "" && m.parentID != 0 && (r.same(d.name, "inserted") || r.same(d.name, "deleted")) {
		return model.Entry{}, false
	}
	if d.ambiguous && !r.isSchema(d.schema) {
		return model.Entry{}, false // x.value(…): a method of a column, which looks like a function in a schema
	}
	var prefix string
	switch {
	case d.server != "":
		prefix = model.JoinName(d.server, d.database) + "|"
	case d.database != "":
		prefix = model.JoinName(d.database) + "|"
	}
	kind := "ISqlColumnSource"
	for _, n := range names {
		if !r.same(n.Parts[len(n.Parts)-1], d.name) || len(n.Parts) > 1 && n.Parts[len(n.Parts)-2] != "" && !r.same(n.Parts[len(n.Parts)-2], d.schema) {
			continue
		}
		switch {
		case n.Before == "EXEC":
			kind = "SqlSubroutine"
		case n.Before == "NEXT VALUE FOR":
			kind = "SqlSequence"
		case n.Before == "INTO" || n.Before == "INSERT" || !n.Call:
		case n.Before == "FROM" || n.Before == "JOIN" || n.Before == "APPLY":
			kind = "SqlTableValuedFunction"
		default:
			kind = "ISqlScalarModule"
		}
		break
	}
	schemas := []string{d.schema}
	switch {
	case d.schema != "":
	case d.database != "":
		if kind != "SqlSubroutine" { // EXEC db..x has the schema [], as Extract writes it
			schemas = []string{"dbo"}
		}
	default:
		schemas = []string{"dbo"}
		if m.schema != "" && m.schema != "dbo" {
			schemas = append(schemas, m.schema)
		}
	}
	var n model.Entry
	for _, s := range schemas {
		n.Unresolved = append(n.Unresolved, unresolvedName(prefix+model.JoinName(s, d.name), kind))
	}
	return n, true
}

func (r *reader) isSchema(name string) bool {
	for _, s := range r.schemaNames {
		if r.same(s, name) {
			return true
		}
	}
	return false
}
