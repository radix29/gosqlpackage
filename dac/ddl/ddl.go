package ddl

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// ErrUnsupported is an element, or an attribute of one, that the generator has no
// T-SQL for, or that the target version does not have.
var ErrUnsupported = errors.New("not supported")

// Action is what a statement does.
type Action uint8

const (
	Create Action = iota
	Alter
	Drop
)

func (a Action) String() string {
	switch a {
	case Create:
		return "create"
	case Alter:
		return "alter"
	case Drop:
		return "drop"
	}
	return fmt.Sprintf("Action(%d)", uint8(a))
}

// Statement is one batch.
type Statement struct {
	Element *model.Element // what it makes, or what Action does it to
	Action  Action
	SQL     string
	// Settings are the session's QUOTED_IDENTIFIER and ANSI_NULLS that the batch
	// has to run under: the server keeps them with what is created. The other
	// settings are those every driver starts with, ANSI_PADDING ON among them.
	Settings model.ScriptSettings
	// AfterRows marks a batch for when the tables have their rows. A table whose
	// clustered index is disabled takes none, a trigger would fire, and the server
	// takes no value for a column of a period. Those of a table come before those of
	// the modules, triggers and security policies that read it, and those before the
	// permissions and extended properties.
	AfterRows bool
	// Last marks a batch, also AfterRows, for when nothing else is left to do: it
	// switches on a trigger of the database, which later statements would fire, or sets
	// an option that they would run under.
	Last bool
	// Secret marks a batch with a password in it, which must not be shown or logged.
	Secret bool
	// Master marks a batch that has to run in the database master: Azure SQL Database
	// has its logins there.
	Master bool

	// Rename marks a batch of [Generator.MakeWay] that gives its element another name or schema.
	Rename bool
	// Alone marks a batch that the server does not run in a transaction.
	Alone bool

	// Guard marks a batch of [Work.Guards], which changes nothing. Its error is the answer: nothing else may run after it.
	Guard bool

	disables bool  // an index
	stage    stage // set by CreateAll and Migrate
}

// Generator writes the statements for the elements of one model.
type Generator struct {
	model          *model.Model
	elements       []*model.Element
	index          *model.Index
	isTop          map[*model.Element]bool // not a part of another
	lexicon        lexicon
	source, target model.Platform
	// late is the modules, and the constraints that call them, that have to wait for
	// the rows.
	late         map[*model.Element]bool
	graphIndexes map[string][]string
	granted      defaults
	// fullText is the full-text index of a table or a view.
	fullText        map[*model.Element]*model.Element
	unsaidFilegroup *model.Reference
	// clustered is the clustered index or key of each table or view, keysOf its unique ones.
	clustered, keysOf map[*model.Element][]*model.Element
	withOption        []*model.Element // the permissions WITH GRANT OPTION
	// rests is what each element rests on, resting the other way round: see relations.
	rests, resting map[*model.Element][]*model.Element
	// inline is the keys and indexes of each memory-optimized table.
	inline map[*model.Element][]*model.Element

	online, withoutFiles bool
}

// IndexesOnline has the indexes of tables created WITH (ONLINE = ON), which not every edition of the server takes.
func (g *Generator) IndexesOnline() { g.online = true }

// WithoutFiles leaves new filegroups without a file: whoever asks for it has to add one before anything is put there.
func (g *Generator) WithoutFiles() { g.withoutFiles = true }

// New makes a Generator of the elements of m, for a server of the version of
// target. A Major of 0 is taken for the newest version. The model must not change
// while the Generator is in use.
func New(m *model.Model, target model.Platform) *Generator {
	index := m.Index()
	source, _ := m.Platform() // the caller's model.Check tells one that is not known
	g := &Generator{model: m, elements: m.Elements, index: index, isTop: map[*model.Element]bool{}, lexicon: newLexicon(m), source: source, target: target, graphIndexes: graphIndexes(m), granted: grantedByDefault(m, index),
		fullText: fullTextIndexes(m, index), unsaidFilegroup: unsaidFilegroup(m)}
	for _, e := range m.Elements {
		g.isTop[e] = true
	}
	g.findKeys()
	g.inline = inlineParts(g, m)
	g.late = g.lateModules(m)
	return g
}

// Create gives the batches that create an element of [model.Model.Elements], in
// their order. There is none for a part of another element's text, such as a
// default in the table that a function returns or an index of a memory-optimized table. The current value of an identity
// column is left to whoever loads the rows, that of a sequence to
// [Generator.Advance].
//
// [Generator.CreateAll] orders the elements. Who does it otherwise has to keep to more
// than their dependencies tell:
//
//   - the filegroups, then the options of the database, then all else: a table that
//     does not say its filegroup goes to the one that is the default by then;
//   - a permission on a table before those on its columns, which it would take away;
//   - a permission WITH GRANT OPTION before those that its grantee granted.
//
// The collation of the database is up to whoever creates it.
//
// An element that cannot be written in full gives no batch, and an error that
// names everything in the way; what is not supported is an [ErrUnsupported].
func (g *Generator) Create(e *model.Element) ([]Statement, error) {
	return g.build(e).result("create")
}

func (g *Generator) build(e *model.Element) *builder {
	b := &builder{Generator: g, element: e, afterRows: g.late[e]}
	b.create()
	return b
}

// create writes what creates b's element.
func (b *builder) create() {
	e := b.element
	if b.inlineIn(e) != nil {
		b.inlinePart(e) // the table has it: only for what is wrong with it
		return
	}
	b.refuse(b.target.Azure && slices.Contains(brokerTypes, e.Type), "Service Broker in Azure SQL Database")
	switch e.Type {
	case "SqlSchema":
		create(b, b.schema)
	case "SqlDatabaseOptions":
		create(b, b.databaseOptions)
	case "SqlGenericDatabaseScopedConfigurationOptions":
		create(b, b.genericConfiguration)
	case "SqlLogin":
		create(b, b.login)
	case "SqlUser":
		create(b, b.user)
	case "SqlRole":
		create(b, b.role)
	case "SqlApplicationRole":
		create(b, b.applicationRole)
	case "SqlRoleMembership":
		create(b, b.roleMembership)
	case "SqlPermissionStatement":
		create(b, b.permission)
	case "SqlExtendedProperty":
		create(b, b.extendedProperty)
	case "SqlFilegroup":
		create(b, b.filegroup)
	case "SqlPartitionFunction":
		create(b, b.partitionFunction)
	case "SqlPartitionScheme":
		create(b, b.partitionScheme)
	case "SqlUserDefinedDataType":
		create(b, b.aliasType)
	case "SqlTableType":
		create(b, b.tableType)
	case "SqlTable":
		create(b, b.table)
	case "SqlPrimaryKeyConstraint":
		create(b, b.primaryKey)
	case "SqlUniqueConstraint":
		create(b, b.uniqueConstraint)
	case "SqlForeignKeyConstraint":
		create(b, b.foreignKey)
	case "SqlCheckConstraint":
		create(b, b.checkConstraint)
	case "SqlDefaultConstraint":
		create(b, b.defaultConstraint)
	case "SqlEdgeConstraint":
		create(b, b.edgeConstraint)
	case "SqlSecurityPolicy":
		create(b, b.securityPolicy)
	case "SqlIndex":
		create(b, b.tableIndex)
	case "SqlColumnStoreIndex":
		create(b, b.columnStoreIndex)
	case "SqlXmlIndex":
		create(b, b.xmlIndex)
	case "SqlSelectiveXmlIndex":
		create(b, b.selectiveIndex)
	case "SqlSpatialIndex":
		create(b, b.spatialIndex)
	case "SqlStatistic":
		create(b, b.statistic)
	case "SqlFullTextCatalog":
		create(b, b.fullTextCatalog)
	case "SqlFullTextStopList":
		create(b, b.fullTextStopList)
	case "SqlSearchPropertyList":
		create(b, b.searchPropertyList)
	case "SqlSearchProperty":
		create(b, b.searchProperty)
	case "SqlFullTextIndex":
		create(b, b.fullTextIndex)
	case "SqlView":
		create(b, b.view)
	case "SqlProcedure":
		create(b, b.procedure)
	case "SqlScalarFunction":
		create(b, b.scalarFunction)
	case "SqlInlineTableValuedFunction":
		create(b, b.inlineFunction)
	case "SqlMultiStatementTableValuedFunction":
		create(b, b.tableFunction)
	case "SqlDmlTrigger":
		create(b, b.trigger)
	case "SqlDatabaseDdlTrigger":
		create(b, b.databaseTrigger)
	case "SqlSequence":
		create(b, b.sequence)
	case "SqlSynonym":
		create(b, b.synonym)
	case "SqlXmlSchemaCollection":
		create(b, b.xmlSchemaCollection)
	case "SqlRule":
		create(b, b.rule)
	case "SqlDefault":
		create(b, b.defaultObject)
	case "SqlMessageType":
		create(b, b.messageType)
	case "SqlContract":
		create(b, b.contract)
	case "SqlQueue":
		create(b, b.queue)
	case "SqlService":
		create(b, b.service)
	case "SqlRemoteServiceBinding":
		create(b, b.remoteServiceBinding)
	case "SqlBrokerPriority":
		create(b, b.brokerPriority)
	case "SqlRoute":
		create(b, b.route)
	default:
		b.unsupported("an object of this type")
	}
}

func (b *builder) result(action string) ([]Statement, error) {
	if len(b.problems) > 0 {
		return nil, fmt.Errorf("ddl: %s %s: %w", action, label(b.element), errors.Join(b.problems...))
	}
	return b.out, nil
}

func label(e *model.Element) string {
	if e.Name != "" {
		return e.Type + " " + e.Name
	}
	for _, r := range []string{"DefiningTable", "ForColumn"} {
		if n := e.Relationship(r); len(n) == 1 && n[0].Reference != nil {
			return e.Type + " on " + n[0].Reference.Name
		}
	}
	return e.Type
}

// builder collects the statements for one element, and all that is wrong with it.
type builder struct {
	*Generator
	element   *model.Element
	afterRows bool // all batches are for when the rows are there
	out       []Statement
	problems  []error

	formerOwner       string                    // who can grant no more what is granted again
	dropExisting      bool                      // an index takes the place of the one with its name
	spells, spellsXML bool                      // the compression in full: see spell
	defaults          map[string]*model.Element // those that come with the columns of a table, by column
	smart             bool                      // Work.SmartDefaults
	unchecked         bool                      // Change.Unchecked
	only              map[string]bool           // the options of the database that differ; nil to write all
}

// create calls write with the view of b's element.
func create[T any](b *builder, write func(T)) {
	if v, ok := view[T](b, b.element); ok {
		write(v)
	}
}

func view[T any](b *builder, e *model.Element) (T, bool) {
	v, err := model.View[T](e)
	if err != nil {
		b.problems = append(b.problems, err)
	}
	return v, err == nil
}

func (b *builder) unsupported(format string, args ...any) {
	b.problems = append(b.problems, fmt.Errorf("%w: "+format, append([]any{ErrUnsupported}, args...)...))
}

// refuse is unsupported, if is.
func (b *builder) refuse(is bool, what string) {
	if is {
		b.unsupported("%s", what)
	}
}

func (b *builder) invalid(format string, args ...any) {
	b.problems = append(b.problems, fmt.Errorf("%w: "+format, append([]any{model.ErrFormat}, args...)...))
}

// since refuses what before a major version of SQL Server does not exist.
func (b *builder) since(major int, year, what string) {
	if !b.target.Azure && b.target.Major != 0 && b.target.Major < major {
		b.unsupported("%s before SQL Server %s", what, year)
	}
}

// add adds a batch, under the settings of the scripts in it.
func (b *builder) add(sql string, scripts ...model.Script) *Statement {
	s := model.ScriptSettings{QuotedIdentifiers: true, AnsiNulls: true}
	for _, x := range scripts {
		if x.Settings != nil {
			s.QuotedIdentifiers = s.QuotedIdentifiers && x.Settings.QuotedIdentifiers
			s.AnsiNulls = s.AnsiNulls && x.Settings.AnsiNulls
		}
	}
	b.out = append(b.out, Statement{Element: b.element, SQL: sql, Settings: s, AfterRows: b.afterRows, Alone: b.isAlone()})
	return &b.out[len(b.out)-1]
}

// isAlone reports whether the batches for b's element cannot be in a transaction.
func (b *builder) isAlone() bool {
	switch e := b.element; e.Type {
	case "SqlFilegroup", "SqlDatabaseOptions", "SqlGenericDatabaseScopedConfigurationOptions",
		"SqlFullTextCatalog", "SqlFullTextStopList", "SqlFullTextIndex", "SqlSearchPropertyList", "SqlSearchProperty":
		return true
	case "SqlTable", "SqlTableType":
		return inMemory(e)
	case "SqlPermissionStatement", "SqlExtendedProperty":
		return false
	default:
		if b.inlineIn(e) != nil || isTrue(e, "IsNativeCompiled") {
			return true
		}
		for _, n := range e.Relationship("FunctionBody") {
			if n.Element != nil && isTrue(n.Element, "IsNativeCompiled") {
				return true
			}
		}
		return slices.ContainsFunc(b.On(e), inMemory)
	}
}

// name checks that a name has as many parts as it must, and quotes each.
func (b *builder) name(name string, parts int) string {
	p, err := model.SplitName(name)
	if err != nil || len(p) != parts {
		b.invalid("the name %q", name)
		return ""
	}
	return model.JoinName(p...)
}

// lastName is the last part of a name, unquoted: that of a column, an index or a
// constraint.
func (b *builder) lastName(name string) string {
	p, err := model.SplitName(name)
	if err != nil {
		b.invalid("the name %q", name)
		return ""
	}
	return p[len(p)-1]
}

func (b *builder) quotedLast(name string) string { return tsql.QuoteName(b.lastName(name)) }

func (b *builder) columns(refs []model.Reference) string {
	var out []string
	for _, r := range refs {
		out = append(out, b.columnName(r))
	}
	return strings.Join(out, ", ")
}

func (b *builder) keyColumns(cols []model.IndexedColumn) string {
	var out []string
	for _, c := range cols {
		s := b.columnName(c.Column)
		if !c.IsAscending {
			s += " DESC"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

// expression is a script to go on after. A project has its author's text, which
// can end in a comment that would swallow what follows.
func (b *builder) expression(s model.Script) string {
	text := strings.TrimSpace(s.Text)
	if text == "" {
		b.invalid("an empty expression")
	}
	var last tsql.Span
	for last = range tsql.Spans(text) {
	}
	if last.Kind == tsql.SpanLineComment {
		text += "\n"
	}
	return text
}

// keyword is the word for a value of an enumeration.
func keyword[T ~int](b *builder, what string, v T, words map[T]string) string {
	w, ok := words[v]
	if !ok {
		b.unsupported("%s %d", what, int(v))
	}
	return w
}

// find is the element of one of the types that a reference points at, or nil.
func (b *builder) find(r model.Reference, types ...string) *model.Element {
	return findIn(b.index, r, types...)
}

func findIn(index *model.Index, r model.Reference, types ...string) *model.Element {
	for _, e := range index.Find(r) {
		if slices.Contains(types, e.Type) {
			return e
		}
	}
	return nil
}

func isTrue(e *model.Element, property string) bool {
	p := e.Property(property)
	return p != nil && strings.EqualFold(p.Value, "true")
}

// owner is the full name of the table or view that a constraint, an index or a
// statistic is on. It is false when the element has no statement of its own: a
// constraint of a function's returned table is in the function's text.
func (b *builder) owner(r model.Reference) (string, bool) {
	e := b.find(r, "SqlTable", "SqlView")
	if e == nil {
		if b.find(r, "SqlMultiStatementTableValuedFunction") == nil {
			b.invalid("%s, which it is on, is not there", r)
		}
		return "", false
	}
	b.afterRows = b.afterRows || b.late[e]
	return b.name(e.Name, 2), true
}

func (b *builder) schema(s model.Schema) {
	sql := "CREATE SCHEMA " + b.name(s.Name, 1)
	if s.Authorizer != nil {
		sql += " AUTHORIZATION " + b.name(s.Authorizer.Name, 1)
	}
	b.add(sql + ";")
}
