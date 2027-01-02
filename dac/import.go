package dac

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// ImportOptions is how [Import] works. The zero value is what Microsoft's Import does.
type ImportOptions struct {
	// Model is in place of that of the package, whose checksum then does not matter.
	Model *model.Model
	// AllowUnsupportedObjects leaves out what cannot be created, with its rows, rather
	// than refusing the package.
	AllowUnsupportedObjects bool
	MaxParallelism          int // files loaded, or tables whose indexes are rebuilt, at once; default 8
	// KeepIndexes leaves the nonclustered indexes on while the rows are loaded. They are
	// disabled then and rebuilt after it otherwise, which is faster.
	KeepIndexes bool
	// SerialIndexes rebuilds each index on one processor.
	SerialIndexes bool
	// PreserveIdentityLastValues has an identity column go on after the last value that
	// the source gave, not after the last one that is in a row.
	PreserveIdentityLastValues bool

	// The service tier of a new Azure SQL Database (gosmo.CreateDatabaseRequest).
	Edition, ServiceObjective string
	MaxSizeGB                 int

	// CommandTimeout is the longest that a statement may take, and LongCommandTimeout
	// that for one that goes through rows, or makes the database. 0 is no limit.
	CommandTimeout, LongCommandTimeout time.Duration

	// Progress, unless nil, is told when a phase begins and each time that a file of rows
	// is loaded; one call at a time.
	Progress func(ImportProgress)
}

// ImportPhase is a part of the work of [Import].
type ImportPhase string

// The phases, in their order.
const (
	ImportDatabase    ImportPhase = "create the database"
	ImportSchema      ImportPhase = "create the schema"
	ImportRows        ImportPhase = "load the rows"
	ImportIndexes     ImportPhase = "rebuild the indexes"
	ImportConstraints ImportPhase = "check the constraints"
	ImportRest        ImportPhase = "create what comes after the rows"
	ImportDone        ImportPhase = "done"
)

// ImportProgress is how far [Import] has come.
type ImportProgress struct {
	Phase             ImportPhase
	Schema, Table     string // whose file was loaded; empty when a phase begins
	Rows              int64  // so far
	Bytes, TotalBytes int64  // of the files of rows, uncompressed
}

// ImportResult is what [Import] did.
type ImportResult struct {
	Created bool          // the database; false for an empty one that was there
	Phase   ImportPhase   // the last that began; ImportDone when all went well
	Tables  []TableRows   // the rows that are loaded, for each table that has some
	Rows    int64         // of all Tables
	LeftOut []ddl.Refused // by AllowUnsupportedObjects
	Notes   []string      // what the caller may not expect

	index map[*tableFiles]int // in Tables
}

// UnsupportedError is the refusal of a package, for what in it cannot be created whole, or of a
// database, for what a package cannot have of it.
type UnsupportedError struct {
	Refused []ddl.Refused

	ofDatabase bool
}

func (e *UnsupportedError) Error() string {
	const most = 3
	var names []string
	for _, r := range e.Refused[:min(len(e.Refused), most)] {
		names = append(names, strings.ReplaceAll(r.String(), "\n", "; "))
	}
	if n := len(e.Refused) - most; n > 0 {
		names = append(names, fmt.Sprintf("and %d more", n))
	}
	what := "%d objects of the package cannot be created: %s"
	if e.ofDatabase {
		what = "%d things of the database cannot be in the package: %s"
	}
	return fmt.Sprintf(what, len(e.Refused), strings.Join(names, "; "))
}

// Unwrap gives the reasons.
func (e *UnsupportedError) Unwrap() []error {
	var out []error
	for _, r := range e.Refused {
		out = append(out, r.Err)
	}
	return out
}

// ErrNotEmpty is that the database is there, and not as empty as Import needs it.
var ErrNotEmpty = errors.New("the database is not empty")

type importer struct {
	s    *gosmo.Server
	name string
	o    ImportOptions

	model         *model.Model
	elements      []*model.Element // that are created
	files         []*tableFiles    // of the tables among them
	collation     string
	target        model.Platform
	inMaster      []ddl.Statement
	before, after []ddl.Statement // the rows
	memory        []ddl.Statement // a filegroup for memory-optimized tables that the package has none for

	mu          sync.Mutex // the rest
	result      *ImportResult
	bytes       int64
	total       int64
	indexes     map[int][]disabledIndex // by the table's object_id
	online      bool                    // rebuild them so
	constraints []constraint            // as created
}

// Import creates the database name on s from a BACPAC: the schema, the rows, and the
// constraints as trusted as those of the source. A database that is there is taken when
// it has no objects; it keeps its collation.
//
// What cannot be created in full is refused with an [UnsupportedError] before anything
// is done, and so is a database that is not empty, with [ErrNotEmpty].
//
// There is no result with an error of before the first change. After one, Import leaves
// the database as it is then, also when ctx is cancelled, and the result says what it has.
func Import(ctx context.Context, s *gosmo.Server, p *dacpac.Package, name string, o ImportOptions) (*ImportResult, error) {
	im := &importer{s: s, name: name, o: o, result: &ImportResult{index: map[*tableFiles]int{}}}
	im.o.MaxParallelism = cmp.Or(max(o.MaxParallelism, 0), 8)
	err := im.plan(ctx, p)
	if err == nil {
		err = im.database(ctx)
	}
	if err != nil && !im.result.Created {
		return nil, fmt.Errorf("dac: import: %w", err)
	}
	if err == nil {
		err = im.run(ctx)
	}
	if err != nil {
		return im.result, fmt.Errorf("dac: import: %s: %w", im.result.Phase, err)
	}
	im.begin(ImportDone)
	return im.result, nil
}

// plan does all that needs no database, and refuses there what it can.
func (im *importer) plan(ctx context.Context, p *dacpac.Package) error {
	info := im.s.Info()
	if err := checkServer(info); err != nil {
		return err
	}
	im.target = PlatformOf(info)

	im.model = im.o.Model
	if im.model == nil {
		if err := p.VerifyModel(); err != nil {
			return err
		}
		var err error
		if im.model, err = readModel(ctx, p.Part(dacpac.KindModel)); err != nil {
			return err
		}
	}
	if err := im.elementsOf(ctx); err != nil {
		return err
	}
	return im.filesOf(p)
}

// checkServer refuses a server that nothing here is made for.
func checkServer(info *gosmo.ServerInfo) error {
	switch {
	case info.EngineEdition == gosmo.EngineAzureSynapse || info.EngineEdition == gosmo.EngineAzureSynapseSrvls || info.IsFabricSQLDatabase():
		return fmt.Errorf("%w: %s", gosmo.ErrUnsupported, info.EngineEdition)
	case !info.Supported():
		return fmt.Errorf("%w: SQL Server %s; it takes 2016 SP1 or later", gosmo.ErrUnsupportedVersion, info.ProductVersion)
	}
	return nil
}

// unknownOf is what this version does not know of m: by element, and of the model as a whole.
func unknownOf(m *model.Model) (unknown map[*model.Element]error, whole []ddl.Refused) {
	unknown = map[*model.Element]error{}
	for _, x := range m.Check() {
		err := fmt.Errorf("%w: %s", ddl.ErrUnsupported, x.Text)
		if x.Element == nil {
			whole = append(whole, ddl.Refused{Err: err})
		} else {
			unknown[x.Element] = errors.Join(unknown[x.Element], err)
		}
	}
	return unknown, whole
}

// withoutFullText adds the full-text indexes of the package to unknown when the server cannot have one. It
// takes the catalogs and stoplists all the same, and would refuse the indexes only after the rows.
func (im *importer) withoutFullText(ctx context.Context, unknown map[*model.Element]error) error {
	checked := false
	for _, e := range im.model.Elements {
		if e.Type != "SqlFullTextIndex" {
			continue
		}
		if !checked {
			limited, cancel := within(ctx, im.o.CommandTimeout)
			info, err := im.s.FullTextInfo(limited)
			cancel()
			if err != nil {
				return err
			}
			if info.Installed {
				return nil
			}
			checked = true
		}
		unknown[e] = errors.Join(unknown[e], fmt.Errorf("%w: full-text search is not installed on the server", ddl.ErrUnsupported))
	}
	return nil
}

// elementsOf chooses the elements to create, and writes the statements.
func (im *importer) elementsOf(ctx context.Context) error {
	unknown, whole := unknownOf(im.model)
	if len(whole) > 0 { // which cannot be left out
		return &UnsupportedError{Refused: whole}
	}
	if err := im.withoutFullText(ctx, unknown); err != nil {
		return err
	}
	g := ddl.New(im.model, im.target)
	kept, refused := g.Supported(im.model.Elements, unknown)
	if len(refused) > 0 && !im.o.AllowUnsupportedObjects {
		return &UnsupportedError{Refused: refused}
	}
	im.elements, im.result.LeftOut = kept, refused
	all, err := g.CreateAll(kept)
	if err != nil {
		return err
	}
	for _, s := range all {
		switch {
		case s.Master:
			im.inMaster = append(im.inMaster, s)
		case s.AfterRows:
			im.after = append(im.after, s)
		default:
			im.before = append(im.before, s)
		}
	}
	if err := im.memoryFilegroup(); err != nil {
		return err
	}
	for _, e := range im.model.Elements { // also when they are left out
		if e.Type == "SqlDatabaseOptions" && e.Property("Collation") != nil {
			im.collation = e.Property("Collation").Value
		}
	}
	for _, e := range kept {
		if e.Type != "SqlSequence" {
			continue
		}
		out, err := g.Advance(e)
		if err != nil {
			return err
		}
		im.before = append(im.before, out...)
	}
	return nil
}

// memoryFilegroup prepares the filegroup that memory-optimized tables and types need outside of Azure, when the package
// has none, as one from Azure: Microsoft's Import fails on that.
func (im *importer) memoryFilegroup() error {
	needed := false
	names := map[string]bool{}
	for _, e := range im.elements {
		if e.Type == "SqlFilegroup" {
			if e.Property("ContainsMemoryOptimizedData") != nil {
				return nil
			}
			names[strings.ToLower(e.Name)] = true
		}
		needed = needed || isInMemory(e)
	}
	if !needed || im.target.Azure {
		return nil
	}
	name := "[memory_optimized]"
	for n := 2; names[name]; n++ {
		name = fmt.Sprintf("[memory_optimized_%d]", n)
	}
	e := &model.Element{Type: "SqlFilegroup", Name: name, Properties: []model.Property{{Name: "ContainsMemoryOptimizedData", Value: "True"}}}
	var err error
	im.memory, err = ddl.New(&model.Model{Elements: []*model.Element{e}}, im.target).Create(e)
	return err
}

func (im *importer) filesOf(p *dacpac.Package) error {
	files, damage := filesOfTables(p, im.model)
	x := im.model.Index()
	created := map[*model.Element]bool{}
	for _, e := range im.elements {
		created[e] = true
	}
	for _, f := range files {
		if !created[f.element] {
			continue
		}
		if _, err := layoutOf(x, f.element); err != nil {
			damage = append(damage, fmt.Errorf("the rows of %s: %w", f.element.Name, err))
		}
		im.files = append(im.files, f)
		for _, part := range slices.Concat(f.data.Rows, f.data.Blobs) {
			im.total += part.Size
		}
	}
	return errors.Join(damage...)
}

// database makes the database, or looks whether the one that is there will do.
func (im *importer) database(ctx context.Context) error {
	db, err := im.s.DatabaseByName(ctx, im.name)
	if err == nil {
		return im.existing(ctx, db)
	}
	if !errors.Is(err, gosmo.ErrNotFound) {
		return err
	}
	im.begin(ImportDatabase)
	req := gosmo.CreateDatabaseRequest{Name: im.name, Collation: im.collation}
	if im.target.Azure {
		req.Edition, req.ServiceObjective, req.MaxSizeGB = im.o.Edition, im.o.ServiceObjective, im.o.MaxSizeGB
	} else if im.o.Edition != "" || im.o.ServiceObjective != "" || im.o.MaxSizeGB != 0 {
		im.result.Notes = append(im.result.Notes, "The edition, service objective and maximum size are only for Azure SQL Database: they have no effect here.")
	}
	im.result.Created, err = createDatabase(ctx, im.s, req, im.o.LongCommandTimeout)
	return err
}

// createDatabase reports whether the database is there, which it can be with an error too: the connection broke, or ctx
// ended, just after.
func createDatabase(ctx context.Context, s *gosmo.Server, req gosmo.CreateDatabaseRequest, limit time.Duration) (bool, error) {
	limited, cancel := within(ctx, limit)
	defer cancel()
	_, err := s.CreateDatabase(limited, req)
	if err == nil {
		return true, nil
	}
	look, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_, gone := s.DatabaseByName(look, req.Name)
	return gone == nil, err
}

// existing refuses a database with objects, as Microsoft's Import does, which counts
// neither users nor schemas nor types.
func (im *importer) existing(ctx context.Context, db *gosmo.Database) error {
	switch {
	case db.IsSystem() || db.IsDistributor || db.IsSnapshot():
		return fmt.Errorf("%w: %s belongs to the server, or is a snapshot", ErrNotEmpty, im.name)
	case db.IsReadOnly:
		return fmt.Errorf("%w: %s is read-only", gosmo.ErrUnsupported, im.name)
	}
	im.name = db.Name // the case can differ
	ctx, cancel := within(ctx, im.o.CommandTimeout)
	defer cancel()
	return db.InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var n int
		var first sql.NullString
		var ignoresCase bool
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*), MIN(QUOTENAME(SCHEMA_NAME(o.schema_id)) + N'.' + QUOTENAME(o.name)), CONVERT(bit, CASE WHEN N'a' = N'A' THEN 1 ELSE 0 END)
FROM sys.objects o WHERE o.is_ms_shipped = 0 AND NOT EXISTS (SELECT 1 FROM sys.extended_properties p
	WHERE p.class = 1 AND p.major_id = o.object_id AND p.minor_id = 0 AND p.name = N'microsoft_database_tools_support')`).Scan(&n, &first, &ignoresCase); err != nil {
			return fmt.Errorf("read the database: %w", err)
		}
		if n > 0 {
			return fmt.Errorf("%w: %s has %d objects, among them %s", ErrNotEmpty, im.name, n, first.String)
		}
		if !ignoresCase && !im.model.CaseSensitive {
			// Microsoft's refuses it too (SQL72030).
			return fmt.Errorf("%w: %s is case-sensitive (%s), and the database of the package is not (%s)", gosmo.ErrUnsupported, im.name, db.Collation, im.collation)
		}
		if ignoresCase && im.model.CaseSensitive {
			if a, b, ok := differInCase(im.elements); ok {
				return fmt.Errorf("%w: %s ignores case (%s), and the package has both %s and %s", gosmo.ErrUnsupported, im.name, db.Collation, a, b)
			}
		}
		if im.collation != "" && !strings.EqualFold(db.Collation, im.collation) {
			im.result.Notes = append(im.result.Notes, fmt.Sprintf("The database was there and keeps its collation, %s; that of the package is %s.", db.Collation, im.collation))
		}
		return im.taken(ctx, &runner{im: im, conn: conn})
	})
}

// differInCase finds two names, of elements or of their parts, that are one where case does
// not count.
func differInCase(elements []*model.Element) (a, b string, ok bool) {
	seen := map[[2]string]string{}
	var walk func(all []*model.Element)
	walk = func(all []*model.Element) {
		for _, e := range all {
			if ok {
				return
			}
			key := [2]string{e.Type, strings.ToLower(e.Name)}
			if other := seen[key]; other != "" && other != e.Name {
				a, b, ok = other, e.Name, true
				return
			}
			seen[key] = e.Name
			for _, r := range e.Relationships {
				for _, n := range r.Entries {
					if n.Element != nil {
						walk([]*model.Element{n.Element})
					}
				}
			}
		}
	}
	walk(elements)
	return a, b, ok
}

// taken refuses a database that has something of the package already. Microsoft's Import
// compares the two and changes what differs.
func (im *importer) taken(ctx context.Context, r *runner) error {
	there := map[[2]string]bool{}
	if err := r.read(ctx, `SELECT CASE type WHEN 'R' THEN 'SqlRole' WHEN 'A' THEN 'SqlApplicationRole' ELSE 'SqlUser' END, QUOTENAME(name) FROM sys.database_principals WHERE principal_id > 4 AND principal_id < 16384
UNION ALL SELECT 'SqlSchema', QUOTENAME(name) FROM sys.schemas WHERE schema_id > 4 AND schema_id < 16384
UNION ALL SELECT 'SqlUserDefinedDataType', QUOTENAME(SCHEMA_NAME(schema_id)) + N'.' + QUOTENAME(name) FROM sys.types WHERE is_user_defined = 1
UNION ALL SELECT 'SqlXmlSchemaCollection', QUOTENAME(SCHEMA_NAME(schema_id)) + N'.' + QUOTENAME(name) FROM sys.xml_schema_collections WHERE xml_collection_id > 1
UNION ALL SELECT 'SqlPartitionFunction', QUOTENAME(name) FROM sys.partition_functions
UNION ALL SELECT 'SqlPartitionScheme', QUOTENAME(name) FROM sys.partition_schemes
UNION ALL SELECT 'SqlFullTextCatalog', QUOTENAME(name) FROM sys.fulltext_catalogs
UNION ALL SELECT 'SqlFullTextStopList', QUOTENAME(name) FROM sys.fulltext_stoplists
UNION ALL SELECT 'SqlSearchPropertyList', QUOTENAME(name) FROM sys.registered_search_property_lists
UNION ALL SELECT 'SqlMessageType', QUOTENAME(name) COLLATE DATABASE_DEFAULT FROM sys.service_message_types WHERE message_type_id >= 65536
UNION ALL SELECT 'SqlContract', QUOTENAME(name) COLLATE DATABASE_DEFAULT FROM sys.service_contracts WHERE service_contract_id >= 65536
UNION ALL SELECT 'SqlService', QUOTENAME(name) COLLATE DATABASE_DEFAULT FROM sys.services WHERE service_id >= 65536
UNION ALL SELECT 'SqlRemoteServiceBinding', QUOTENAME(name) FROM sys.remote_service_bindings
UNION ALL SELECT 'SqlBrokerPriority', QUOTENAME(name) FROM sys.conversation_priorities
UNION ALL SELECT 'SqlRoute', QUOTENAME(name) FROM sys.routes WHERE name <> N'AutoCreatedLocal'
UNION ALL SELECT 'SqlFilegroup', QUOTENAME(name) FROM sys.filegroups WHERE data_space_id > 1`, func(scan func(...any) error) error {
		var typ, name string
		err := scan(&typ, &name)
		there[[2]string{typ, strings.ToLower(name)}] = true
		return err
	}); err != nil {
		return fmt.Errorf("read the database: %w", err)
	}
	var both []string
	for _, e := range im.elements {
		if there[[2]string{e.Type, strings.ToLower(e.Name)}] {
			both = append(both, e.Type+" "+e.Name)
		}
	}
	if len(both) > 0 {
		return fmt.Errorf("%w: %s has %s already, which the package has too", ErrNotEmpty, im.name, strings.Join(both, ", "))
	}
	return im.memoryTaken(ctx, r)
}

// memoryTaken looks for a filegroup for memory-optimized data, of which a database has one at most.
func (im *importer) memoryTaken(ctx context.Context, r *runner) error {
	there := ""
	if err := r.read(ctx, "SELECT QUOTENAME(name) FROM sys.filegroups WHERE type = 'FX'", func(scan func(...any) error) error { return scan(&there) }); err != nil {
		return fmt.Errorf("read the database: %w", err)
	}
	if there == "" {
		return nil
	}
	im.memory = nil
	for _, e := range im.elements {
		if e.Type == "SqlFilegroup" && e.Property("ContainsMemoryOptimizedData") != nil {
			return fmt.Errorf("%w: %s has the filegroup %s for memory-optimized data already, and the package has %s", ErrNotEmpty, im.name, there, e.Name)
		}
	}
	return nil
}

// run is all from the empty database on.
func (im *importer) run(ctx context.Context) error {
	im.begin(ImportSchema)
	if len(im.inMaster) > 0 {
		if err := im.session(ctx, "master", func(ctx context.Context, r *runner) error {
			return r.run(ctx, im.inMaster, im.o.CommandTimeout)
		}); err != nil {
			return err
		}
	}
	if err := im.session(ctx, im.name, func(ctx context.Context, r *runner) error {
		if err := r.run(ctx, im.memory, im.o.CommandTimeout); err != nil {
			return err
		}
		if err := r.run(ctx, im.before, im.o.CommandTimeout); err != nil {
			return err
		}
		if len(im.files) == 0 {
			return nil
		}
		var err error
		if im.constraints, err = r.constraints(ctx); err != nil || im.o.KeepIndexes {
			return err
		}
		filled, err := r.tableIDs(ctx, im.files)
		if err != nil {
			return err
		}
		im.indexes, err = r.disableIndexes(ctx, filled)
		return err
	}); err != nil {
		return err
	}
	if len(im.files) > 0 {
		im.begin(ImportRows)
		loaders, err := im.loaders(ctx)
		if err != nil {
			return err
		}
		if err := im.load(ctx, loaders); err != nil {
			return err
		}
		im.begin(ImportIndexes)
		if err := im.rebuildIndexes(ctx); err != nil {
			return err
		}
	}
	return im.session(ctx, im.name, func(ctx context.Context, r *runner) error {
		if len(im.files) > 0 {
			im.begin(ImportConstraints)
			if err := r.restoreConstraints(ctx, im.constraints); err != nil {
				return err
			}
		}
		im.begin(ImportRest)
		if im.o.PreserveIdentityLastValues {
			if err := r.identities(ctx, im.elements); err != nil {
				return err
			}
		}
		return r.run(ctx, im.after, im.o.LongCommandTimeout) // an index of a late view goes through its rows
	})
}

// begin says that a phase begins.
func (im *importer) begin(phase ImportPhase) {
	im.mu.Lock()
	defer im.mu.Unlock()
	im.result.Phase = phase
	im.tell(ImportProgress{})
}

func (im *importer) tell(p ImportProgress) {
	if im.o.Progress != nil {
		p.Phase, p.Rows, p.Bytes, p.TotalBytes = im.result.Phase, im.result.Rows, im.bytes, im.total
		im.o.Progress(p)
	}
}

// loaded counts n rows of a file of rows.
func (im *importer) loaded(f *tableFiles, part *dacpac.Part, n int64) {
	im.mu.Lock()
	defer im.mu.Unlock()
	r := im.result
	i, ok := r.index[f]
	if !ok {
		i = len(r.Tables)
		r.index[f] = i
		r.Tables = append(r.Tables, TableRows{Schema: f.schema, Table: f.table, Data: f.data})
	}
	r.Tables[i].Rows += n
	r.Rows += n
	im.bytes += part.Size
	im.tell(ImportProgress{Schema: f.schema, Table: f.table})
}

// runner runs statements on one session of a database.
type runner struct {
	im       *importer
	conn     *sql.Conn
	settings model.ScriptSettings // of the session
}

// defaultSettings is what the driver starts a session with.
var defaultSettings = model.ScriptSettings{QuotedIdentifiers: true, AnsiNulls: true}

func (im *importer) session(ctx context.Context, database string, f func(context.Context, *runner) error) error {
	return im.s.DatabaseRef(database).InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
		r := &runner{im: im, conn: conn, settings: defaultSettings}
		err := f(ctx, r)
		if err == nil {
			err = r.set(ctx, defaultSettings) // the session goes back to the pool
		}
		if err != nil {
			gosmo.DiscardConn(conn)
		}
		return err
	})
}

func (r *runner) run(ctx context.Context, statements []ddl.Statement, limit time.Duration) error {
	return ddl.Run(ctx, statements, func(ctx context.Context, s ddl.Statement) error {
		if err := r.set(ctx, s.Settings); err != nil {
			return err
		}
		return r.exec(ctx, s.SQL, limit)
	})
}

func (r *runner) exec(ctx context.Context, q string, limit time.Duration) error {
	ctx, cancel := within(ctx, limit)
	defer cancel()
	_, err := r.conn.ExecContext(ctx, q)
	return err
}

func (r *runner) set(ctx context.Context, s model.ScriptSettings) error {
	if s == r.settings {
		return nil
	}
	onOff := map[bool]string{true: "ON", false: "OFF"}
	if err := r.exec(ctx, "SET QUOTED_IDENTIFIER "+onOff[s.QuotedIdentifiers]+"; SET ANSI_NULLS "+onOff[s.AnsiNulls], r.im.o.CommandTimeout); err != nil {
		return err
	}
	r.settings = s
	return nil
}

// within is ctx for no longer than limit, unless that is 0.
func within(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	if limit <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, limit)
}
