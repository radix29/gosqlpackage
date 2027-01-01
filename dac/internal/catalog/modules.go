package catalog

import (
	"database/sql"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/model"
)

// sqlModule is a view, procedure, function or trigger.
type sqlModule struct {
	*model.Element
	id           int
	schema, name string // a trigger of the database has no schema
	head         *module.Head
	settings     model.ScriptSettings
	parameters   map[string]string // the names of the elements, by what a text has
	parentID     int               // the table or view of a trigger
	number       int               // of a numbered procedure, from 2 on
}

// path is the full name of the module, or of a part of it.
func (m *sqlModule) path(parts ...string) string {
	name := []string{m.name}
	if m.schema != "" {
		name = []string{m.schema, m.name}
	}
	if m.number > 0 {
		name = append(name, fmt.Sprint(m.number))
	}
	return model.JoinName(append(name, parts...)...)
}

var moduleTypes = map[module.Kind]string{
	module.View: "SqlView", module.Procedure: "SqlProcedure", module.ScalarFunction: "SqlScalarFunction",
	module.InlineFunction: "SqlInlineTableValuedFunction", module.TableFunction: "SqlMultiStatementTableValuedFunction",
	module.Trigger: "SqlDmlTrigger", module.DatabaseTrigger: "SqlDatabaseDdlTrigger", module.Rule: "SqlRule", module.Default: "SqlDefault",
}

// notOfTools leaves out what Management Studio makes for its diagrams, as Extract does.
const notOfTools = `NOT EXISTS (SELECT 1 FROM sys.extended_properties p
	WHERE p.class = 1 AND p.major_id = o.object_id AND p.minor_id = 0 AND p.name = N'microsoft_database_tools_support')`

func (r *reader) modules() error {
	r.moduleByID = map[int]*sqlModule{}
	add := func(m *sqlModule, code string, schema int, text sql.NullString, encrypted, disabled bool, user sql.NullString, userID, parentSchema int, parent sql.NullString) error {
		if encrypted {
			r.refuse(objectTypes[code], m.path(), ErrEncrypted)
			return nil
		}
		definition, err := definition(text, m.path())
		if err != nil {
			return err
		}
		if m.head, err = module.Parse(definition); err != nil {
			r.refuse(objectTypes[code], m.path(), err)
			return nil
		}
		h := m.head
		m.Element = r.add(moduleTypes[h.Kind], m.path())
		if h.Kind == module.Rule || h.Kind == module.Default {
			setScript(m.Element, "ExpressionScript", h.Expression)
			relate(m.Element, "Schema", r.schema(schema))
			r.bound[m.id] = m.Element
			return nil
		}
		r.modulesRead = append(r.modulesRead, m)
		m.parameters = map[string]string{}
		r.moduleSettings(m, user, userID)
		if h.Kind == module.Trigger || h.Kind == module.DatabaseTrigger {
			setInt(m.Element, "SqlTriggerType", int(h.Timing), 0)
			setBool(m.Element, "IsDisabled", disabled, false)
			setBool(m.Element, "IsNotForReplication", h.NotForReplication, false)
		} else {
			relate(m.Element, "Schema", r.schema(schema))
		}
		parentPath := [2]string{r.schemaNames[parentSchema], parent.String}
		if h.Kind == module.Trigger {
			relate(m.Element, "Parent", refer(model.JoinName(parentPath[:]...)))
		}
		r.moduleText(m, parentPath)
		if m.number > 0 {
			relate(m.Element, "ParentProc", refer(model.JoinName(m.schema, m.name)))
			return nil
		}
		r.moduleByID[m.id] = m
		kind := view
		switch h.Kind {
		case module.InlineFunction:
			kind = inlineFunction
		case module.TableFunction:
			kind = tableFunction
			set(m.Element, "ReturnTableVariable", h.Variable)
		case module.View:
		default:
			return nil
		}
		o := &object{Element: m.Element, kind: kind, schema: m.schema, name: m.name, columns: map[int]*column{}, module: m}
		r.objects[m.id] = o
		r.order = append(r.order, o)
		return nil
	}
	err := r.query("modules", `
SELECT o.object_id, RTRIM(o.type), ISNULL(o.schema_id, 0), o.name, m.definition, CONVERT(bit, ISNULL(OBJECTPROPERTY(o.object_id, 'IsEncrypted'), 0)), m.uses_ansi_nulls, m.uses_quoted_identifier,
	ISNULL(m.execute_as_principal_id, 0), u.name, CONVERT(bit, ISNULL(t.is_disabled, 0)), ISNULL(t.parent_id, 0), ISNULL(po.schema_id, 0), po.name
FROM (SELECT object_id, schema_id, name, type FROM sys.objects WHERE is_ms_shipped = 0
	UNION ALL SELECT object_id, NULL, name, 'DT' FROM sys.triggers WHERE parent_class = 0 AND is_ms_shipped = 0) o
JOIN sys.sql_modules m ON m.object_id = o.object_id
LEFT JOIN sys.database_principals u ON u.principal_id = m.execute_as_principal_id
LEFT JOIN sys.triggers t ON t.object_id = o.object_id
LEFT JOIN sys.objects po ON po.object_id = t.parent_id AND t.parent_class = 1
WHERE `+notOfTools+` ORDER BY o.object_id`, func(scan func(...any) error) error {
		m := &sqlModule{}
		var schema, userID, parentID, parentSchema int
		var kind string
		var text, user, parent sql.NullString
		var encrypted, disabled bool
		if err := scan(&m.id, &kind, &schema, &m.name, &text, &encrypted, &m.settings.AnsiNulls, &m.settings.QuotedIdentifiers,
			&userID, &user, &disabled, &parentID, &parentSchema, &parent); err != nil {
			return err
		}
		if schema != 0 {
			m.schema = r.schemaNames[schema]
			if m.schema == "" {
				return changed("schema", schema)
			}
		}
		if parentID != 0 && !parent.Valid {
			return changed("table of the trigger", m.id)
		}
		m.parentID = parentID
		return add(m, kind, schema, text, encrypted, disabled, user, userID, parentSchema, parent)
	})
	if err != nil {
		return err
	}
	err = r.query("numbered procedures", `
SELECT n.object_id, n.procedure_number, o.schema_id, o.name, n.definition, CONVERT(bit, ISNULL(OBJECTPROPERTY(o.object_id, 'IsEncrypted'), 0)), m.uses_ansi_nulls, m.uses_quoted_identifier
FROM sys.numbered_procedures n JOIN sys.objects o ON o.object_id = n.object_id JOIN sys.sql_modules m ON m.object_id = n.object_id
WHERE o.is_ms_shipped = 0 AND `+notOfTools+` ORDER BY n.object_id, n.procedure_number`, func(scan func(...any) error) error {
		m := &sqlModule{}
		var schema int
		var text sql.NullString
		var encrypted bool
		if err := scan(&m.id, &m.number, &schema, &m.name, &text, &encrypted, &m.settings.AnsiNulls, &m.settings.QuotedIdentifiers); err != nil {
			return err
		}
		m.schema = r.schemaNames[schema]
		return add(m, "P", schema, text, encrypted, false, sql.NullString{}, 0, 0, sql.NullString{})
	})
	if err != nil {
		return err
	}
	return nil
}

// moduleSettings writes the options of a module. The catalog does not have all of them, the
// head has.
func (r *reader) moduleSettings(m *sqlModule, user sql.NullString, userID int) {
	e, h, o := m.Element, m.head, m.head.Options
	setBool(e, "IsAnsiNullsOn", m.settings.AnsiNulls, false)
	setBool(e, "IsQuotedIdentifierOn", m.settings.QuotedIdentifiers, true)
	setBool(e, "IsSchemaBound", o.SchemaBinding, false)
	setBool(e, "IsNativeCompiled", o.NativeCompilation, false)
	setBool(e, "IsRecompiled", o.Recompile, false)
	setBool(e, "IsForReplication", h.ForReplication, false)
	setBool(e, "IsMetadataReported", o.ViewMetadata, false)
	setBool(e, "IsWithCheckOption", h.CheckOption, false)
	setBool(e, "IsColumnExplicitlyDefined", h.Columns != nil, false)
	setBool(e, "DoReturnNullForNullInput", o.ReturnsNullOnNullInput, false)
	setBool(e, "IsInline", o.Inline != nil, false) // also for OFF
	setBool(e, "IsCaller", o.ExecuteAs <= module.ExecuteAsCaller, true)
	setBool(e, "IsOwner", o.ExecuteAs == module.ExecuteAsOwner, false)
	setBool(e, "IsSelf", o.ExecuteAs == module.ExecuteAsSelf, false)
	if o.ExecuteAs == module.ExecuteAsUser {
		name := o.User
		if user.Valid {
			name = user.String
		}
		if user.Valid {
			relate(e, "User", principal{id: userID, name: name}.entry())
		} else {
			relate(e, "User", refer(model.JoinName(name)))
		}
	}
}

// moduleText writes the text, with the present names in its head.
func (r *reader) moduleText(m *sqlModule, parent [2]string) {
	r.renameHead(m, parent)
	head, body, foot := m.head.Parts()
	to, property := m.Element, "BodyScript"
	switch m.head.Kind {
	case module.View:
		property = "QueryScript"
	case module.ScalarFunction, module.InlineFunction, module.TableFunction:
		to = &model.Element{Type: "SqlScriptFunctionImplementation"}
		relateParts(m.Element, "FunctionBody", []*model.Element{to})
	}
	r.setText(to, property, body, m)
	a := &model.Annotation{Type: annModuleText}
	add := func(name, value string, script bool) {
		a.Properties = append(a.Properties, model.Property{Name: name, Value: value, Script: script})
	}
	if n := units(head[:m.head.Create]); n > 0 {
		add("CreateOffset", fmt.Sprint(n), false)
	}
	add("Length", fmt.Sprint(units(m.head.Text)), false)
	add("StartLine", "1", false)
	add("StartColumn", "1", false)
	add("HeaderContents", head, false)
	if foot != "" {
		add("FooterContents", foot, false)
	}
	to.Annotations = append(to.Annotations, a)
}

// units is the length of s in UTF-16.
func units(s string) int {
	n := 0
	for _, c := range s {
		n += utf16.RuneLen(c)
	}
	return n
}

// setText sets a script of a module, which has the settings that it was made under.
func (r *reader) setText(e *model.Element, name, text string, m *sqlModule) {
	e.Properties = append(e.Properties, model.Property{Name: name, Value: text, Script: true, Settings: new(m.settings)})
}

// renameHead puts the present names of a module and of a trigger's table into the text, which
// the server leaves as it was when something is renamed or moved.
func (r *reader) renameHead(m *sqlModule, parent [2]string) {
	h := m.head
	type edit struct {
		start, end int
		with       string
	}
	var edits []edit
	if h.Name.Object.Text != m.name {
		edits = append(edits, edit{h.Name.Object.Start, h.Name.Object.End, model.JoinName(m.name)})
	}
	switch s := h.Name.Schema; {
	case m.schema == "":
	case s.Text == "" && m.schema != "dbo":
		edits = append([]edit{{h.Name.Object.Start, h.Name.Object.Start, model.JoinName(m.schema) + "."}}, edits...)
	case s.Text != "" && !r.same(s.Text, m.schema):
		edits = append([]edit{{s.Start, s.End, model.JoinName(m.schema)}}, edits...)
	}
	if on := h.On; h.Kind == module.Trigger {
		schema, start := on.Schema.Text, on.Object.Start
		if schema == "" {
			schema = "dbo"
		} else {
			start = on.Schema.Start
		}
		if !r.same(schema, parent[0]) || !r.same(on.Object.Text, parent[1]) {
			edits = append(edits, edit{start, on.Object.End, model.JoinName(parent[:]...)})
		}
	}
	if len(edits) == 0 {
		return
	}
	var b strings.Builder
	at := 0
	for _, x := range edits {
		b.WriteString(h.Text[at:x.start])
		b.WriteString(x.with)
		at = x.end
	}
	longer := b.Len() - at
	b.WriteString(h.Text[at:])
	h.Text, h.Body, h.Foot = b.String(), h.Body+longer, h.Foot+longer
}

// fold is a name as the database compares it, near enough: accents and width are not folded.
func (r *reader) fold(name string) string {
	if r.m.CaseSensitive {
		return name
	}
	return strings.ToLower(name)
}

func (r *reader) same(a, b string) bool { return r.fold(a) == r.fold(b) }

// parameters reads those of procedures and functions, and the type of a function's result.
func (r *reader) parameters() error {
	numbered := map[[2]int]*sqlModule{}
	for _, m := range r.modulesRead {
		numbered[[2]int{m.id, m.number}] = m
	}
	parts := map[*sqlModule][]*model.Element{}
	err := r.query("parameters", `
SELECT p.object_id, 0, p.parameter_id, p.name, p.user_type_id, p.max_length, p.precision, p.scale, `+r.since(17, "ISNULL(p.vector_dimensions, 0), ISNULL(p.vector_base_type, 0)", "0, 0")+`,
	p.is_xml_document, xs.name, x.name, p.is_cursor_ref, p.is_output
FROM sys.parameters p LEFT JOIN sys.xml_schema_collections x ON x.xml_collection_id = p.xml_collection_id AND p.xml_collection_id <> 0
LEFT JOIN sys.schemas xs ON xs.schema_id = x.schema_id
UNION ALL SELECT object_id, procedure_number, parameter_id, name, user_type_id, max_length, precision, scale, 0, 0, 0, NULL, NULL, is_cursor_ref, is_output
FROM sys.numbered_procedure_parameters ORDER BY 1, 2, 3`, func(scan func(...any) error) error {
		var key [2]int
		var id int
		var name string
		var u typeUse
		var xmlSchema, xmlName sql.NullString
		var cursor, output bool
		if err := scan(&key[0], &key[1], &id, &name, &u.id, &u.maxLength, &u.precision, &u.scale, &u.dimensions, &u.vectorBase, &u.xmlDocument, &xmlSchema, &xmlName, &cursor, &output); err != nil {
			return err
		}
		m := numbered[key]
		if m == nil {
			return nil // of a CLR module, or left out
		}
		if xmlName.Valid {
			u.xmlCollection = model.JoinName(xmlSchema.String, xmlName.String)
		}
		typ, err := r.typeSpecifier(u)
		if err != nil {
			return err
		}
		if id == 0 {
			relateParts(m.Element, "Type", []*model.Element{typ})
			return nil
		}
		if id > len(m.head.Parameters) || !r.same(m.head.Parameters[id-1].Name, name) {
			return changed("parameter "+name+" of module", m.id)
		}
		if cursor { // an int in the catalog
			typ = &model.Element{Type: "SqlTypeSpecifier"}
			relate(typ, "Type", builtIn("cursor"))
		}
		h := m.head.Parameters[id-1]
		e := &model.Element{Type: "SqlSubroutineParameter", Name: m.path(name)}
		if h.Default != "" {
			r.setText(e, "DefaultExpressionScript", h.Default, m)
		}
		setBool(e, "IsNullable", !h.NotNull, true)
		setBool(e, "IsOutput", output || h.Output, false)
		setBool(e, "IsReadOnly", h.ReadOnly, false)
		setBool(e, "IsVarying", h.Varying, false)
		relateParts(e, "Type", []*model.Element{typ})
		parts[m] = append(parts[m], e)
		m.parameters[r.fold(name)] = e.Name
		return nil
	})
	if err != nil {
		return err
	}
	for _, m := range r.modulesRead {
		if len(parts[m]) != len(m.head.Parameters) {
			return changed("a parameter of module", m.id)
		}
		relateParts(m.Element, "Parameters", parts[m])
	}
	return nil
}

func (r *reader) triggerEvents() error {
	types := map[*sqlModule][]*model.Element{}
	names := map[int]string{1: "Insert", 2: "Update", 3: "Delete"}
	err := r.query("events of triggers", `
SELECT object_id, type, is_first, is_last FROM sys.trigger_events ORDER BY object_id, type`, func(scan func(...any) error) error {
		var id, event int
		var first, last bool
		if err := scan(&id, &event, &first, &last); err != nil {
			return err
		}
		m := r.moduleByID[id]
		if m == nil {
			return nil
		}
		order := 0
		if first {
			order = 1
		} else if last {
			order = 2
		}
		if m.head.Kind == module.Trigger {
			set(m.Element, "Is"+names[event]+"Trigger", "True")
			setInt(m.Element, names[event]+"OrderRestriction", order, 0)
			return nil
		}
		// Extract leaves out the later events. The text has them.
		const firstUnknown = 297
		if event >= firstUnknown {
			return nil
		}
		e := &model.Element{Type: "SqlTriggerEventTypeSpecifier"}
		setInt(e, "Order", order, 0)
		setInt(e, "EventType", event, 0)
		types[m] = append(types[m], e)
		return nil
	})
	for m, events := range types {
		relateParts(m.Element, "EventType", events)
	}
	return err
}

// bindings says what rules and defaults are bound to: columns, then types.
func (r *reader) bindings() error {
	targets := map[int][]model.Entry{}
	bind := func(target string, ids ...int) {
		for _, id := range ids {
			if r.bound[id] != nil { // not the constraint of a column
				targets[id] = append(targets[id], refer(target))
			}
		}
	}
	err := r.query("bindings of columns", `
SELECT object_id, column_id, rule_object_id, default_object_id FROM sys.columns WHERE rule_object_id <> 0 OR default_object_id <> 0 ORDER BY object_id, column_id`,
		func(scan func(...any) error) error {
			var object, id, rule, def int
			if err := scan(&object, &id, &rule, &def); err != nil {
				return err
			}
			if o := r.objects[object]; o != nil && o.kind == table {
				c := o.columns[id]
				if c == nil {
					return changed("column", id)
				}
				bind(c.path, rule, def)
			}
			return nil
		})
	if err != nil {
		return err
	}
	err = r.query("bindings of types", `
SELECT user_type_id, rule_object_id, default_object_id FROM sys.types WHERE rule_object_id <> 0 OR default_object_id <> 0 ORDER BY user_type_id`,
		func(scan func(...any) error) error {
			var id, rule, def int
			if err := scan(&id, &rule, &def); err != nil {
				return err
			}
			t := r.typeNames[id]
			bind(model.JoinName(r.schemaNames[t.schema], t.name), rule, def)
			return nil
		})
	for id, to := range targets {
		relate(r.bound[id], "BoundTargets", to...)
	}
	return err
}

// returnedConstraints writes the checks and defaults of the tables that functions return, in
// the words of their author. The keys come with the indexes.
func (r *reader) returnedConstraints() {
	for _, m := range r.modulesRead {
		o := r.objects[m.id]
		for _, c := range m.head.Constraints {
			var e *model.Element
			switch c.Kind {
			case module.CheckConstraint:
				e = r.add("SqlCheckConstraint", "")
				r.setText(e, "CheckExpressionScript", c.Expression, m)
				r.dependOnColumns(e, "CheckExpressionDependencies", c.Expression, m)
			case module.DefaultConstraint: // of constants and built-in functions
				e = r.add("SqlDefaultConstraint", "")
				r.setText(e, "DefaultExpressionScript", c.Expression, m)
				relate(e, "ForColumn", refer(o.path(c.Column)))
			default:
				continue
			}
			relate(e, "DefiningTable", refer(o.path()))
			r.annotate(e, annInlineConstraint, "", r.constrained(o, c.Column))
		}
	}
}

// constrained is what the note of a constraint in a returned table is tied to: the column that
// it is written behind, or the function.
func (r *reader) constrained(o *object, name string) *model.Element {
	for _, c := range o.columns {
		if name != "" && c.Element != nil && c.name == name {
			return c.Element
		}
	}
	return o.Element
}

// returnedKey is the column that a key of a returned table is written behind, or empty.
func (o *object) returnedKey(x *index) string {
	kind := module.Unique
	if x.constraint == "PK" {
		kind = module.PrimaryKey
	}
	if len(x.keys) != 1 {
		return ""
	}
	for _, c := range o.module.head.Constraints {
		if c.Kind == kind && c.Column == x.keys[0].name {
			return c.Column
		}
	}
	return ""
}
