package dac

import (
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
	// not there, or in another database.
	Verify bool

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
}

// UnresolvedError is that [ExtractOptions.Verify] found names that stand for nothing in the database.
type UnresolvedError struct{ Problems []model.Problem }

func (e *UnresolvedError) Error() string {
	return fmt.Sprintf("%d names in the database stand for nothing in it, the first in %s", len(e.Problems), e.Problems[0])
}

// Extract writes the schema of db to w as a DACPAC.
//
// What the package cannot have in full is refused with an [UnsupportedError], and by
// ExtractOptions.Verify with an [UnresolvedError], before anything is written.
func Extract(ctx context.Context, db *gosmo.Database, w io.Writer, o ExtractOptions) (*ExtractResult, error) {
	res, err := extract(ctx, db, w, o)
	if err != nil {
		return nil, fmt.Errorf("dac: extract: %w", err)
	}
	return res, nil
}

func extract(ctx context.Context, db *gosmo.Database, w io.Writer, o ExtractOptions) (*ExtractResult, error) {
	started := time.Now()
	info := db.Server().Info()
	if err := checkServer(info); err != nil {
		return nil, err
	}
	m, left, err := catalog.Read(ctx, db, catalog.Options{
		AllowUnsupportedObjects: o.AllowUnsupportedObjects, IgnorePermissions: !o.Permissions, IgnoreExtendedProperties: o.IgnoreExtendedProperties,
		IgnoreLogins: o.IgnoreLogins, IgnoreServerObjects: o.IgnoreServerObjects, Timeout: o.CommandTimeout,
	})
	if e, ok := errors.AsType[*catalog.RefusedError](err); ok {
		u := &UnsupportedError{ofDatabase: true}
		for _, r := range e.Refused {
			u.Refused = append(u.Refused, refusedOf(r))
		}
		return nil, u
	}
	if err != nil {
		return nil, err
	}
	if o.Verify {
		if problems := unresolved(m); len(problems) > 0 {
			return nil, &UnresolvedError{problems}
		}
	}
	res := &ExtractResult{Model: m, Metadata: dacpac.Metadata{Name: o.Name, Version: o.Version, Description: o.Description}}
	if o.Name == "" {
		res.Metadata.Name = db.Name
	}
	if o.Version == "" {
		res.Metadata.Version = "1.0"
	}
	for _, r := range left {
		if r.Lost {
			res.Lost = append(res.Lost, refusedOf(r))
		} else {
			res.LeftOut = append(res.LeftOut, refusedOf(r))
		}
	}
	statistics, err := sourceStatistics(ctx, db, o.CommandTimeout)
	if err != nil {
		return nil, err
	}

	p := dacpac.NewWriter(w)
	p.SetLevel(o.Compression.level())
	p.Metadata = res.Metadata
	p.Origin = dacpac.Origin{Identity: newGUID(), Start: started, ProductName: o.ProductName, ProductVersion: versionNumbers.FindString(strings.TrimPrefix(o.ProductVersion, "v")),
		ServerVersion: info.OSVersion, ObjectCounts: objectCounts(m), Statistics: statistics, ModelSchemaVersion: m.SchemaVersion}
	if o.ProductVersion != "" {
		p.Origin.ProductName += ", Version=" + o.ProductVersion
	}
	to, err := p.CreateModel()
	if err != nil {
		return nil, err
	}
	if err := m.Write(ctxWriter{ctx, to}); err != nil {
		return nil, err
	}
	if err := p.Close(); err != nil {
		return nil, err
	}
	return res, ctx.Err()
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

// unresolved finds the views and inline functions that name what is not there. Microsoft's
// tool takes the same in anything that the server binds only when it runs, such as a procedure.
func unresolved(m *model.Model) []model.Problem {
	x := m.Index()
	var out []model.Problem
	for _, e := range m.Elements {
		if e.Type != "SqlView" && e.Type != "SqlInlineTableValuedFunction" {
			continue
		}
		for _, r := range e.Relationships {
			if r.Name != "QueryDependencies" && r.Name != "BodyDependencies" {
				continue
			}
			for _, n := range r.Entries {
				if len(n.Unresolved) > 0 {
					out = append(out, model.Problem{Element: e, Text: "it names " + nameSought(n) + ", which is not in the database"})
				}
				if n.Reference == nil || n.Reference.External != "" {
					continue
				}
				for _, to := range x.Find(*n.Reference) {
					if to.Type != "SqlSynonym" {
						continue
					}
					if target := to.Relationship("ForObject"); len(target) == 1 && len(target[0].Unresolved) > 0 {
						out = append(out, model.Problem{Element: e, Text: "it names the synonym " + to.Name + " of " + nameSought(target[0]) + ", which is not in the database"})
					}
				}
			}
		}
	}
	return out
}

// nameSought is the name behind an entry that stands for nothing. One of another database has
// it before a bar.
func nameSought(n model.Entry) string {
	return strings.ReplaceAll(n.Unresolved[0].Name, "]|[", "].[")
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
