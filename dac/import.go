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
	// Dropped is what a database that was there had, and the package does not: it goes before the rows come. After an error in
	// ImportSchema some of it can still be there.
	Dropped []*model.Element
	Notes   []string // what the caller may not expect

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
// it has no objects; it keeps its collation. All else that it has, such as users, schemas, types and options, becomes
// what the package has, and what that does not have is dropped, as with Microsoft's Import.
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
	im.place(all)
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

// place takes the statements that make the schema, in the place of those it had.
func (im *importer) place(all []ddl.Statement) {
	im.inMaster, im.before, im.after = nil, nil, nil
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
