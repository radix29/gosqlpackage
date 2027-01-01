package dac

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/internal/catalog"
	"github.com/radix29/gosqlpackage/dac/model"
)

// TableName is the name of a table, its parts without brackets.
type TableName struct{ Schema, Table string }

func (n TableName) String() string { return gosmo.QualifiedName(n.Schema, n.Table) }

// ParseTableName reads a name of two parts as T-SQL writes it, such as dbo.t or [dbo].[my table].
func ParseTableName(s string) (TableName, error) {
	parts, err := gosmo.SplitName(s)
	if err != nil || len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return TableName{}, fmt.Errorf("dac: %q is not the name of a table with its schema", s)
	}
	return TableName{parts[0], parts[1]}, nil
}

// DataOptions is how the rows of a database are read into a package.
type DataOptions struct {
	// Tables is those whose rows are in the package; of the others it has the schema only. A name is found as
	// the collation of the database compares it.
	Tables         []TableName
	MaxParallelism int // tables read at once; default 8
	// LongCommandTimeout is the longest that reading one table may take. 0 is no limit.
	LongCommandTimeout time.Duration
	// Progress, unless nil, is told when a table is read, one call at a time.
	Progress func(TableRows)
}

func (o *DataOptions) rows(level int) rowsOptions {
	return rowsOptions{parallelism: cmp.Or(max(o.MaxParallelism, 0), 8), level: level, timeout: o.LongCommandTimeout, progress: o.Progress}
}

// ExportOptions is how [Export] works. The zero value is what Microsoft's Export does.
type ExportOptions struct {
	// ProductName and ProductVersion are as in [ExtractOptions].
	ProductName, ProductVersion string

	// AllowUnsupportedObjects leaves out what a package of ours cannot have, and what no BACPAC can,
	// such as a user of a Windows account, with what needs it, rather than refusing the database.
	AllowUnsupportedObjects bool
	// SkipVerify takes the database with names that stand for nothing in it, or are of another database.
	SkipVerify bool

	// DataOptions has in Tables those to export the rows of; without any it is all.
	DataOptions
	// SnapshotIsolation reads each table as it was when the read of it began. The database has to allow it
	// ([ErrNoSnapshot]). Otherwise a row that is changed meanwhile can be missing or there twice.
	SnapshotIsolation bool

	// Compression is that of the package.
	Compression Compression
	// CommandTimeout is the longest that a query may take, but for the rows. 0 is no limit.
	CommandTimeout time.Duration
}

// ExportResult is what [Export] did.
type ExportResult struct {
	Model         *model.Model
	Tables        []TableRows   // those exported, also without a row
	Rows          int64         // of all Tables
	LeftOut, Lost []ddl.Refused // as in [ExtractResult]
	Notes         []string      // what the caller may not expect
}

// ErrNoSnapshot is that the database does not allow snapshot isolation.
var ErrNoSnapshot = errors.New("the database does not allow snapshot isolation")

// Export writes the schema and the rows of db to w as a BACPAC.
//
// What the package cannot have in full is refused with an [UnsupportedError] or a [NotExportableError] before anything is
// written. After an error later what w has is not a package.
//
// Each table is read by itself: the package has the database as it was at one instant only when nobody writes.
func Export(ctx context.Context, db *gosmo.Database, w io.Writer, o ExportOptions) (*ExportResult, error) {
	res, err := export(ctx, db, w, o)
	if err != nil {
		return nil, fmt.Errorf("dac: export: %w", err)
	}
	return res, nil
}

func export(ctx context.Context, db *gosmo.Database, w io.Writer, o ExportOptions) (*ExportResult, error) {
	started := time.Now()
	if err := checkServer(db.Server().Info()); err != nil {
		return nil, err
	}
	if o.SnapshotIsolation {
		if err := checkSnapshot(ctx, db, o.CommandTimeout); err != nil {
			return nil, err
		}
	}
	read := catalog.Options{AllowUnsupportedObjects: o.AllowUnsupportedObjects, Timeout: o.CommandTimeout}
	if o.AllowUnsupportedObjects {
		read.LeaveOut = notInBacpac
	}
	res := &ExportResult{}
	var err error
	if res.Model, res.LeftOut, res.Lost, err = readCatalog(ctx, db, read); err != nil {
		return nil, err
	}
	tables, err := chosenTables(res.Model, o.Tables)
	if err != nil {
		return nil, err
	}
	if err := checkExport(ctx, db, res.Model, tables, !o.SkipVerify, o.CommandTimeout); err != nil {
		return nil, err
	}
	c := contents{model: res.Model, metadata: dacpac.Metadata{Name: db.Name, Version: "0.0.0.0"}, isBacpac: true, started: started,
		productName: o.ProductName, productVersion: o.ProductVersion, level: o.Compression.level(), tables: tables, limit: o.CommandTimeout}
	c.rows = o.rows(c.level)
	c.rows.snapshot, c.rows.inMemory = o.SnapshotIsolation, readInMemory(res.Model)
	if res.Tables, res.Notes, err = c.write(ctx, db, w); err != nil {
		return nil, err
	}
	for _, t := range res.Tables {
		res.Rows += t.Rows
	}
	return res, nil
}

// chosenTables is the tables of m with these names, each once, or all when there are none.
func chosenTables(m *model.Model, names []TableName) ([]*model.Element, error) {
	fold := strings.ToLower
	if m.CaseSensitive {
		fold = func(s string) string { return s }
	}
	wanted := map[string]bool{} // whether it is not found yet
	for _, n := range names {
		wanted[fold(model.JoinName(n.Schema, n.Table))] = true
	}
	var out []*model.Element
	for _, e := range m.Elements {
		if e.Type != "SqlTable" {
			continue
		}
		name := fold(e.Name)
		if _, ok := wanted[name]; ok || len(names) == 0 {
			wanted[name] = false
			out = append(out, e)
		}
	}
	for _, n := range names {
		if wanted[fold(model.JoinName(n.Schema, n.Table))] {
			return nil, fmt.Errorf("%w: the package has no table %s to put rows in", gosmo.ErrNotFound, n)
		}
	}
	return out, nil
}

func checkSnapshot(ctx context.Context, db *gosmo.Database, limit time.Duration) error {
	ctx, cancel := within(ctx, limit)
	defer cancel()
	var allowed bool
	err := db.InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
		return conn.QueryRowContext(ctx, "SELECT CONVERT(bit, IIF(snapshot_isolation_state = 1, 1, 0)) FROM sys.databases WHERE database_id = DB_ID()").Scan(&allowed)
	})
	if err != nil {
		return fmt.Errorf("read the isolation of the database: %w", err)
	}
	if !allowed {
		return ErrNoSnapshot
	}
	return nil
}

// filteredRows tells of the tables that a security policy filters. It does so for everybody, sysadmin included, and without
// an error: the package would be taken for whole.
func filteredRows(m *model.Model, tables []*model.Element) ([]string, error) {
	in := map[string]bool{}
	for _, e := range tables {
		in[e.Name] = true
	}
	var notes []string
	filtered := map[string]bool{}
	for _, e := range m.Elements {
		if e.Type != "SqlSecurityPolicy" {
			continue
		}
		policy, err := model.View[model.SecurityPolicy](e)
		if err != nil {
			return nil, err
		}
		for _, p := range policy.Predicates {
			if name := p.TargetObject.Name; policy.Enabled && p.PredicateType == model.FilterPredicate && in[name] && !filtered[name] {
				filtered[name] = true
				notes = append(notes, "The security policy "+e.Name+" filters the rows of "+name+": the package has only those that the login sees.")
			}
		}
	}
	return notes, nil
}

// maskedQuery gives the tables with a column that the login sees masked. UNMASK is of the database up to 2019, where
// HAS_PERMS_BY_NAME gives NULL for a column.
const maskedQuery = `
SELECT DISTINCT s.name, t.name FROM sys.masked_columns c JOIN sys.tables t ON t.object_id = c.object_id JOIN sys.schemas s ON s.schema_id = t.schema_id
WHERE c.is_masked = 1 AND COALESCE(HAS_PERMS_BY_NAME(QUOTENAME(s.name) + N'.' + QUOTENAME(t.name), 'OBJECT', 'UNMASK', QUOTENAME(c.name), 'COLUMN'), HAS_PERMS_BY_NAME(DB_NAME(), 'DATABASE', 'UNMASK'), 0) = 0
ORDER BY s.name, t.name`

func maskedTables(ctx context.Context, db *gosmo.Database, limit time.Duration) ([]string, error) {
	ctx, cancel := within(ctx, limit)
	defer cancel()
	var out []string
	err := db.InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
		rows, err := conn.QueryContext(ctx, maskedQuery)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var schema, table string
			if err := rows.Scan(&schema, &table); err != nil {
				return err
			}
			out = append(out, model.JoinName(schema, table))
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("look for masked columns: %w", err)
	}
	return out, nil
}
