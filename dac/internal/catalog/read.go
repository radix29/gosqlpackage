package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/model"
)

// ErrNoDefinitions is that the login cannot see all of the catalog, which would leave out
// objects without a word.
var ErrNoDefinitions = errors.New("the login needs the permission VIEW DEFINITION on the database")

// ErrEncrypted is that a module was made WITH ENCRYPTION: nobody can read its text.
var ErrEncrypted = errors.New("the module is encrypted")

// newestMajor is the version whose platform a Managed Instance has.
const newestMajor = 17

// Options is how [Read] works.
type Options struct {
	// AllowUnsupportedObjects leaves out what a package of ours cannot have, instead of
	// refusing the database.
	AllowUnsupportedObjects bool

	// What is left out of the model, as Extract's properties do. What is lost of it, or not
	// supported in it, is not listed then.
	IgnorePermissions, IgnoreExtendedProperties bool
	// IgnoreLogins makes each user of a login one without, and IgnoreServerObjects leaves the
	// logins themselves out, which a user then names all the same.
	IgnoreLogins, IgnoreServerObjects bool
	// Routes has those of Service Broker in the model, with what is on them. Extract loses them without a word, but
	// they are in the way of what a package from a project creates. Without this they are listed.
	Routes bool

	// LeaveOut, unless nil, finds more that the package cannot have, in the whole model but for the numbers of its
	// elements. It is left out as what AllowUnsupportedObjects leaves out, each element with what needs it.
	LeaveOut func(*model.Model) []model.Problem

	// Timeout is the longest that a query may take; 0 is no limit.
	Timeout time.Duration
}

// Read reads db. What the model cannot have, be it an object or an attribute of one, is a
// [RefusedError], or left out of the model and listed if o allows that. What Extract loses too
// is only listed, as [Refused.Lost].
func Read(ctx context.Context, db *gosmo.Database, o Options) (*model.Model, []Refused, error) {
	r := &reader{ctx: ctx, o: o, gone: map[thing]string{}, objects: map[int]*object{}, inBodies: map[thing]bool{}, meant: map[*model.Reference]string{}, bound: map[int]*model.Element{}, unnamed: map[string]*model.Element{}}
	info := db.Server().Info()
	r.major = info.VersionMajor
	if info.IsAzure() { // its version number says nothing
		r.major = newestMajor
	}
	platform := strconv.Itoa(r.major) + "0"
	if info.IsDatabaseScoped() {
		platform, r.azure = "AzureV12", true
	}
	r.m = &model.Model{SchemaVersion: model.NewestSchemaVersion,
		Provider: "Microsoft.Data.Tools.Schema.Sql.Sql" + platform + "DatabaseSchemaProvider"}
	err := db.InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
		r.ctx, r.conn = ctx, conn
		for _, read := range []func() error{
			r.database, r.principals, r.schemas, r.inventory, r.memberships, r.dataSpaces, r.databaseOptions, r.types, r.partitionFunctions, r.partitionSchemes, r.xmlSchemas,
			r.tables, r.tableTypes, r.modules, r.parameters, r.triggerEvents, r.dependencies, r.sequences, r.synonyms, r.columns, r.sensitivity, r.bindings,
			r.messageTypes, r.contracts, r.queues, r.services, r.remoteServiceBindings, r.brokerPriorities, r.routes,
			r.defaults, r.checks, r.compression, r.xmlCompression, r.indexes, r.fullText, r.foreignKeys, r.edgeConstraints, r.statistics,
			r.securityPolicies, r.permissions, r.extendedProperties,
		} {
			if err := read(); err != nil {
				return err
			}
		}
		return r.finish()
	})
	if err != nil {
		return nil, nil, fmt.Errorf("read the catalog of %s: %w", db.Name, err)
	}
	if !o.AllowUnsupportedObjects {
		if refused := slices.DeleteFunc(slices.Clone(r.refused), func(x Refused) bool { return x.Lost }); len(refused) > 0 {
			return nil, nil, fmt.Errorf("read the catalog of %s: %w", db.Name, &RefusedError{refused})
		}
	}
	return r.m, r.refused, nil
}

type reader struct {
	ctx   context.Context
	o     Options
	conn  *sql.Conn
	major int
	azure bool // Azure SQL Database
	m     *model.Model
	id    int // the last one given out

	collation        string
	options          *model.Element
	principalByID    map[int]principal
	schemaNames      map[int]string
	spaces           map[int]space
	defaultFilegroup int
	typeNames        map[int]typeName
	objects          map[int]*object // by object_id; that of its table for a table type
	order            []*object
	compressed       map[indexKey][]*model.Element
	xmlCompressed    map[indexKey][]*model.Element
	modulesRead      []*sqlModule
	moduleByID       map[int]*sqlModule
	bound            map[int]*model.Element // rules and defaults
	later            []func() error         // what needs all columns
	needs            map[dependent][]dependency
	unnamed          map[string]*model.Element // constraints, by the names that the server made up
	synonymOf        map[int]int               // the object behind a synonym of this database
	refused          []Refused
	gone             map[thing]string // the types of what is refused as a whole
	inBodies         map[thing]bool   // the objects of Service Broker
	// meant is the kind, as in kindOf, of what a dependency of one part is to, unless that is a partition function.
	meant map[*model.Reference]string
}

// object is what has columns.
type object struct {
	*model.Element
	kind         objectKind
	schema, name string
	columns      map[int]*column
	named        map[string][]*column // the same by folded name, once a text needs it
	space        int                  // of the rows
	inMemory     bool                 // memory-optimized
	node         bool                 // of a graph; an edge otherwise
	tracked      bool                 // by change tracking

	primaryKey []*column
	// The parts of a table type, in the order that they are written.
	unique, primary, check, defaults, indexes []*model.Element
	graphIndex                                bool // it was seen

	module *sqlModule // of a view or a function
}

type objectKind int

const (
	table objectKind = iota
	tableType
	view
	inlineFunction
	tableFunction
	queue
)

// path is the full name of the object, or of a part of it.
func (o *object) path(parts ...string) string {
	return model.JoinName(append([]string{o.schema, o.name}, parts...)...)
}

// column is a column of an object. The internal ones of a graph table have the name of the
// pseudocolumn that they are behind.
type column struct {
	*model.Element // nil for one that no element shows
	name, path     string
	graphType      int
}

type indexKey struct{ object, index int }

// query calls row for each row of q, of all its statements; what says what is read, for an error.
func (r *reader) query(what, q string, row func(scan func(...any) error) error) error {
	err := func() error {
		ctx := r.ctx
		if r.o.Timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, r.o.Timeout)
			defer cancel()
		}
		rows, err := r.conn.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		defer rows.Close()
		for more := true; more; more = rows.NextResultSet() {
			for rows.Next() {
				if err := row(rows.Scan); err != nil {
					return err
				}
			}
		}
		return rows.Err()
	}()
	if err != nil {
		return fmt.Errorf("read the %s: %w", what, err)
	}
	return nil
}

// since is column from a version on, and otherwise in place of it.
func (r *reader) since(major int, column, otherwise string) string {
	if r.major >= major {
		return column
	}
	return otherwise
}

// changed is that something is not there that something else needs.
func changed(what string, id int) error {
	return fmt.Errorf("%s %d is not there: the schema was changed while it was read", what, id)
}

func (r *reader) database() error {
	return r.query("database", `
SELECT d.name, CONVERT(int, COLLATIONPROPERTY(d.name, 'LCID')), CONVERT(int, COLLATIONPROPERTY(d.name, 'ComparisonStyle')), HAS_PERMS_BY_NAME(DB_NAME(), 'DATABASE', 'VIEW DEFINITION')
FROM (SELECT CONVERT(sysname, DATABASEPROPERTYEX(DB_NAME(), 'Collation')) AS name) d`, func(scan func(...any) error) error {
		var style, allowed int
		if err := scan(&r.collation, &r.m.CollationLCID, &style, &allowed); err != nil {
			return err
		}
		if allowed != 1 {
			return ErrNoDefinitions
		}
		const ignoreCase = 1
		r.m.CaseSensitive = style&ignoreCase == 0
		r.id++
		r.options = r.add("SqlDatabaseOptions", "")
		r.options.ID = r.id
		return nil
	})
}

// add puts a new element into the model.
func (r *reader) add(typ, name string) *model.Element {
	e := &model.Element{Type: typ, Name: name}
	r.m.Elements = append(r.m.Elements, e)
	return e
}

// object keeps what r.objects has of the object id.
func (r *reader) object(id, schema int, name string, kind objectKind) (*object, error) {
	s, ok := r.schemaNames[schema]
	if !ok {
		return nil, changed("schema", schema)
	}
	o := &object{kind: kind, schema: s, name: name, columns: map[int]*column{}}
	if typ := map[objectKind]string{table: "SqlTable", tableType: "SqlTableType", queue: "SqlQueue"}[kind]; typ != "" {
		o.Element = r.add(typ, o.path())
		relate(o.Element, "Schema", r.schema(schema))
	}
	r.objects[id] = o
	r.order = append(r.order, o)
	return o, nil
}

// finish writes what is known only when all is read.
func (r *reader) finish() error {
	r.returnedConstraints()
	for _, f := range r.later {
		if err := f(); err != nil {
			return err
		}
	}
	for _, m := range r.modulesRead {
		if err := r.bodyDependencies(m); err != nil {
			return err
		}
	}
	for _, o := range r.order {
		if o.kind == tableType {
			relateParts(o.Element, "Constraints", append(append(append(o.unique, o.primary...), o.check...), o.defaults...))
			relateParts(o.Element, "Indexes", o.indexes)
		}
		if o.tracked {
			o.changeTable()
		}
	}
	if r.o.LeaveOut != nil {
		r.leaveOutMore(r.o.LeaveOut(r.m))
	}
	r.leaveOut()
	r.number()
	return nil
}

// annotate adds a note to e and ties it to another element.
func (r *reader) annotate(e *model.Element, typ, name string, to *model.Element) {
	r.id++
	e.Annotations = append(e.Annotations, &model.Annotation{Type: typ, Name: name, ID: r.id})
	to.Attached = append(to.Attached, r.id)
}

// Types of annotations.
const (
	annInlineConstraint = "SqlInlineConstraintAnnotation"
	annInlineIndex      = "SqlInlineIndexAnnotation"
	annNotTrusted       = "IsNotTrustedPropertyAnnotation"
	annOnline           = "OnlinePropertyAnnotation"
	annModuleText       = "SysCommentsObjectAnnotation"
	annUnresolved       = "PersistedResolvableAnnotation"
	annUndeployable     = "UndeployableElementAnnotation"
)

func refer(name string) model.Entry {
	return model.Entry{Reference: &model.Reference{Name: name}}
}

func builtIn(parts ...string) model.Entry {
	return model.Entry{Reference: &model.Reference{Name: model.JoinName(parts...), External: "BuiltIns"}}
}

func relate(e *model.Element, name string, entries ...model.Entry) {
	if len(entries) > 0 {
		e.Relationships = append(e.Relationships, model.Relationship{Name: name, Entries: entries})
	}
}

func relateParts(e *model.Element, name string, parts []*model.Element) {
	var entries []model.Entry
	for _, p := range parts {
		entries = append(entries, model.Entry{Element: p})
	}
	relate(e, name, entries...)
}

func relateColumns(e *model.Element, name string, columns []*column) {
	var entries []model.Entry
	for _, c := range columns {
		entries = append(entries, refer(c.path))
	}
	relate(e, name, entries...)
}

func set(e *model.Element, name, value string) {
	e.Properties = append(e.Properties, model.Property{Name: name, Value: value})
}

// setBool sets a property unless it is what the file leaves out.
func setBool(e *model.Element, name string, v, otherwise bool) {
	switch {
	case v == otherwise:
	case v:
		set(e, name, "True")
	default:
		set(e, name, "False")
	}
}

func setInt(e *model.Element, name string, v, otherwise int) {
	if v != otherwise {
		set(e, name, strconv.Itoa(v))
	}
}

func setScript(e *model.Element, name, sql string) {
	e.Properties = append(e.Properties, model.Property{Name: name, Value: sql, Script: true})
}

// definition is a text that the server hides from a login without the permission.
func definition(s sql.NullString, of string) (string, error) {
	if !s.Valid {
		return "", fmt.Errorf("the definition of %s: %w", of, ErrNoDefinitions)
	}
	return s.String, nil
}
