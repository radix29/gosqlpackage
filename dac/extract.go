package dac

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/internal/catalog"
	"github.com/radix29/gosqlpackage/dac/model"
)

// ExtractOptions is how [Extract] works. The zero value is what Microsoft's Extract does.
type ExtractOptions struct {
	// Name, Version and Description are of the application in the package. Without them they
	// are the name of the database, 1.0 and none.
	Name, Version, Description string
	// ProductName and ProductVersion are of the program that makes the package. The version is
	// any text; the package has the numbers that it begins with by themselves too.
	ProductName, ProductVersion string

	// AllowUnsupportedObjects leaves out what a package of ours cannot have, and what needs
	// it, rather than refusing the database.
	AllowUnsupportedObjects bool
	// Permissions has the permissions in the package too.
	Permissions bool
	// IgnoreExtendedProperties leaves out the extended properties.
	IgnoreExtendedProperties bool
	// IgnoreLogins makes each user of a login one without. IgnoreServerObjects leaves out the
	// logins of the users, which name them still.
	IgnoreLogins, IgnoreServerObjects bool
	// Verify refuses a database with a view or an inline function that names an object that is
	// not there, or in another database; with a module that names a column that is not there; and with
	// a user whose login is gone.
	Verify bool

	// AllTableData has the rows of all tables in the package, and DataOptions.Tables those of some.
	AllTableData bool
	DataOptions

	// Compression is that of the package.
	Compression Compression
	// CommandTimeout is the longest that a query may take. 0 is no limit.
	CommandTimeout time.Duration
}

// Compression is how much a package is compressed.
type Compression int

// The levels, as Microsoft's tools name them.
const (
	CompressionNormal Compression = iota
	CompressionMaximum
	CompressionFast
	CompressionSuperFast
	CompressionNone
)

// level is that of compress/flate.
func (c Compression) level() int {
	return map[Compression]int{CompressionMaximum: 9, CompressionFast: 3, CompressionSuperFast: 1, CompressionNone: 0, CompressionNormal: 6}[c]
}

// ExtractResult is what [Extract] did.
type ExtractResult struct {
	Model    *model.Model
	Metadata dacpac.Metadata
	LeftOut  []ddl.Refused // by AllowUnsupportedObjects
	// Lost is the attributes that the package does not have, nor would one of Microsoft's. The
	// objects are there. An Element here is only a type and a name, in LeftOut too.
	Lost []ddl.Refused
	// Tables is those whose rows were asked for, with how many there are; Notes is what the caller may not expect of them.
	Tables []TableRows
	Notes  []string
}

// Extract writes the schema of db to w as a DACPAC.
//
// What the package cannot have in full is refused with an [UnsupportedError], and by
// ExtractOptions.Verify with an [UnresolvedError]; with rows also what keeps them out, with a [NotExportableError].
// All of that is before anything is written.
func Extract(ctx context.Context, db *gosmo.Database, w io.Writer, o ExtractOptions) (*ExtractResult, error) {
	res, err := extract(ctx, db, w, o)
	if err != nil {
		return nil, fmt.Errorf("dac: extract: %w", err)
	}
	return res, nil
}

func extract(ctx context.Context, db *gosmo.Database, w io.Writer, o ExtractOptions) (*ExtractResult, error) {
	started := time.Now()
	if o.AllTableData && len(o.Tables) > 0 {
		return nil, errors.New("the rows of all tables are asked for, and those of some")
	}
	if err := checkServer(db.Server().Info()); err != nil {
		return nil, err
	}
	res := &ExtractResult{Metadata: dacpac.Metadata{Name: cmp.Or(o.Name, db.Name), Version: cmp.Or(o.Version, "1.0"), Description: o.Description}}
	var err error
	res.Model, res.LeftOut, res.Lost, err = readCatalog(ctx, db, catalog.Options{
		AllowUnsupportedObjects: o.AllowUnsupportedObjects, IgnorePermissions: !o.Permissions, IgnoreExtendedProperties: o.IgnoreExtendedProperties,
		IgnoreLogins: o.IgnoreLogins, IgnoreServerObjects: o.IgnoreServerObjects, Timeout: o.CommandTimeout,
	})
	if err != nil {
		return nil, err
	}
	if o.Verify {
		columns, err := catalog.MissingColumns(ctx, db, o.CommandTimeout)
		if err != nil {
			return nil, err
		}
		if problems := unresolved(res.Model, columns); len(problems) > 0 {
			return nil, &UnresolvedError{problems}
		}
	}
	c := contents{model: res.Model, metadata: res.Metadata, started: started, productName: o.ProductName, productVersion: o.ProductVersion,
		level: o.Compression.level(), limit: o.CommandTimeout}
	if o.AllTableData || len(o.Tables) > 0 {
		if c.tables, err = chosenTables(res.Model, o.Tables); err != nil {
			return nil, err
		}
		problems, err := checkRows(ctx, db, res.Model, c.tables, true, o.CommandTimeout)
		if err != nil {
			return nil, err
		}
		if len(problems) > 0 {
			return nil, &NotExportableError{problems}
		}
		c.rows = o.rows(c.level)
	}
	res.Tables, res.Notes, err = c.write(ctx, db, w)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// readCatalog is [catalog.Read] with the errors and lists of this package.
func readCatalog(ctx context.Context, db *gosmo.Database, o catalog.Options) (m *model.Model, leftOut, lost []ddl.Refused, err error) {
	m, all, err := catalog.Read(ctx, db, o)
	if e, ok := errors.AsType[*catalog.RefusedError](err); ok {
		u := &UnsupportedError{ofDatabase: true}
		for _, r := range e.Refused {
			u.Refused = append(u.Refused, refusedOf(r))
		}
		return nil, nil, nil, u
	}
	if err != nil {
		return nil, nil, nil, err
	}
	for _, r := range all {
		if r.Lost {
			lost = append(lost, refusedOf(r))
		} else {
			leftOut = append(leftOut, refusedOf(r))
		}
	}
	return m, leftOut, lost, nil
}

// contents is what is in a package.
type contents struct {
	model                       *model.Model
	metadata                    dacpac.Metadata
	isBacpac                    bool
	started                     time.Time
	productName, productVersion string
	level                       int
	tables                      []*model.Element // whose rows are in it
	rows                        rowsOptions
	limit                       time.Duration // of a query, but for the rows
}

// write reads the rows from db and writes the package to w. It says how many there are, and what the caller may not expect of them.
func (c *contents) write(ctx context.Context, db *gosmo.Database, w io.Writer) ([]TableRows, []string, error) {
	fail := func(err error) ([]TableRows, []string, error) { return nil, nil, err }
	statistics, err := sourceStatistics(ctx, db, c.limit)
	if err != nil {
		return fail(err)
	}
	notes, err := filteredRows(c.model, c.tables)
	if err != nil {
		return fail(err)
	}
	p := dacpac.NewWriter(w)
	p.SetLevel(c.level)
	p.Metadata = c.metadata
	p.Origin = dacpac.Origin{Identity: newGUID(), Start: c.started, ProductName: c.productName, ProductVersion: versionNumbers.FindString(strings.TrimPrefix(c.productVersion, "v")),
		ServerVersion: db.Server().Info().OSVersion, ObjectCounts: objectCounts(c.model), Statistics: statistics, ModelSchemaVersion: c.model.SchemaVersion,
		ContainsExportedData: c.isBacpac} // also without a row, as Microsoft's
	if c.productVersion != "" {
		p.Origin.ProductName += ", Version=" + c.productVersion
	}
	to, err := p.CreateModel()
	if err != nil {
		return fail(err)
	}
	if err := c.model.Write(ctxWriter{ctx, to}); err != nil {
		return fail(err)
	}
	var tables []TableRows
	if len(c.tables) > 0 {
		read, err := writeRows(ctx, db, p, c.model.Index(), c.tables, c.rows)
		if err != nil {
			return fail(err)
		}
		for _, r := range read {
			tables = append(tables, TableRows{Schema: r.schema, Table: r.table, Rows: r.rows})
			if r.lost > 0 {
				notes = append(notes, fmt.Sprintf("%d values of type sql_variant in %s have characters that the package cannot hold: it has a question mark for each, as one of Microsoft's.",
					r.lost, gosmo.QualifiedName(r.schema, r.table)))
			}
		}
	}
	if err := p.Close(); err != nil {
		return fail(err)
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	return tables, notes, nil
}

// versionNumbers is what Microsoft's tools take for a version. Longer numbers are none.
var versionNumbers = regexp.MustCompile(`^\d{1,9}(\.\d{1,9}){1,3}\b`)

func refusedOf(r catalog.Refused) ddl.Refused {
	return ddl.Refused{Element: &model.Element{Type: r.Type, Name: r.Name}, Err: r.Err}
}

// sourceStatistics is what Origin.xml says of the size of the source: the space taken by the
// data with the files of the log, and the rows of its tables.
func sourceStatistics(ctx context.Context, db *gosmo.Database, limit time.Duration) (*dacpac.ExportStatistics, error) {
	s := &dacpac.ExportStatistics{}
	ctx, cancel := within(ctx, limit)
	defer cancel()
	err := db.InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
		return conn.QueryRowContext(ctx, `
SELECT 8 * (ISNULL((SELECT SUM(a.total_pages) FROM sys.allocation_units a), 0) + ISNULL((SELECT SUM(CONVERT(bigint, f.size)) FROM sys.database_files f WHERE f.type = 1), 0)),
	ISNULL((SELECT SUM(p.rows) FROM sys.partitions p JOIN sys.tables t ON t.object_id = p.object_id WHERE p.index_id IN (0, 1) AND t.is_ms_shipped = 0), 0)`).
			Scan(&s.SourceDatabaseSize, &s.TableRowCount)
	})
	if err != nil {
		return nil, fmt.Errorf("read the size of the database: %w", err)
	}
	return s, nil
}

// objectCounts counts the elements of m and their parts, but for those that only say
// something of another.
func objectCounts(m *model.Model) []dacpac.ObjectCount {
	counts := map[string]int64{}
	var count func(e *model.Element)
	count = func(e *model.Element) {
		typ := strings.TrimPrefix(e.Type, "Sql")
		if !strings.HasSuffix(typ, "Specifier") && typ != "IndexedColumnSpecification" && typ != "DynamicColumnSource" {
			counts[typ]++
		}
		for _, r := range e.Relationships {
			for _, n := range r.Entries {
				if n.Element != nil {
					count(n.Element)
				}
			}
		}
	}
	for _, e := range m.Elements {
		count(e)
	}
	var out []dacpac.ObjectCount
	for _, typ := range slices.Sorted(maps.Keys(counts)) {
		out = append(out, dacpac.ObjectCount{Type: typ, Count: counts[typ]})
	}
	return out
}

// newGUID is a random one.
func newGUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// ctxWriter ends a write when ctx does.
type ctxWriter struct {
	ctx context.Context
	io.Writer
}

func (w ctxWriter) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.Writer.Write(b)
}
