package dac

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/bcp"
	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/model"
)

// tableLoader loads the data files of one table, each in one transaction: with a bulk load,
// or through a temporary table where that would lose data. The columns are read from the
// server once. load can be used concurrently.
//
// The table is as [ddl.Generator.CreateAll] leaves it before the AfterRows batches:
// without a period, so that the columns of it can be written, and without triggers.
type tableLoader struct {
	db     *gosmo.Database
	data   *dacpac.TableData
	layout *bcp.Layout
	bulk   *gosmo.BulkLoader
	fields []loadField
	stage  *staging // nil for a bulk load

	// The first load marks the constraints of the table as not trusted. That is a change
	// of the table, with which another load at that moment fails: "Insert bulk failed due
	// to a schema change of the target table" (4891), or a deadlock (1205). So the first
	// one runs alone, holding first. It is not so with stage.
	first  chan struct{}
	marked atomic.Bool
}

// loadField is a column that is loaded.
type loadField struct {
	at      int             // in the layout
	convert func(v any) any // from what bcp decodes to what gosmo takes; nil for the same
}

// newTableLoader prepares the load of data into table, which exists in db with the
// columns of the model. finish has to follow the last load.
//
// It may have to switch off the constraints of the table, which waits for a load of a
// table that a foreign key of it refers to. So the loaders of all tables are to be made
// before the first load, and finished after the last.
func newTableLoader(ctx context.Context, db *gosmo.Database, x *model.Index, table *model.Element, data *dacpac.TableData) (*tableLoader, error) {
	fail := func(err error) (*tableLoader, error) {
		return nil, fmt.Errorf("dac: load %s: %w", table.Name, err)
	}
	name, err := model.SplitName(table.Name)
	if err == nil && len(name) != 2 {
		err = fmt.Errorf("%w: table name %q", model.ErrFormat, table.Name)
	}
	if err != nil {
		return fail(err)
	}
	columns, err := dataColumns(x, table)
	if err != nil {
		return fail(err)
	}
	l := &tableLoader{db: db, data: data, first: make(chan struct{}, 1)}
	if l.layout, err = bcp.NewLayout(columns); err != nil {
		return fail(err)
	}
	bulk := gosmo.BulkCopy{Schema: name[0], Table: name[1],
		// Without KeepNulls a NULL becomes the default of the column.
		Options: gosmo.BulkOptions{KeepNulls: true}}
	var loaded []bcp.Column
	for i, c := range columns {
		if c.Type == "rowversion" || c.Type == "timestamp" {
			continue // the server gives new ones, and refuses these
		}
		loaded = append(loaded, c)
		bulk.Columns = append(bulk.Columns, c.Name)
		l.fields = append(l.fields, loadField{i, loadConversion(c.Type)})
	}
	target := gosmo.QualifiedName(name[0], name[1])
	if len(l.fields) == 0 {
		// Only rowversion columns: a row is one with the defaults.
		l.stage = newStaging(target, nil, nil, false)
	} else {
		if l.bulk, err = db.PrepareBulkInsert(ctx, bulk); err != nil {
			return fail(err)
		}
		if server := l.bulk.Columns(); needsStaging(server) {
			identity, err := hasIdentity(table)
			if err != nil {
				return fail(err)
			}
			l.stage = newStaging(target, loaded, server, identity)
			for i := range l.fields {
				l.fields[i].convert = nil // stage has its own
			}
		}
	}
	if l.stage != nil {
		l.stage.inMemory = isInMemory(table)
		if err := db.InSession(ctx, l.stage.prepare); err != nil {
			return fail(err)
		}
	}
	return l, nil
}

// isInMemory tells of a memory-optimized table.
func isInMemory(table *model.Element) bool {
	p := table.Property("IsMemoryOptimized")
	return p != nil && p.Value == "True"
}

// finish puts the table back as it was before newTableLoader, once nothing is loading.
// The constraints that were on are on, but not trusted.
func (l *tableLoader) finish(ctx context.Context) error {
	if l.stage == nil {
		return nil
	}
	if err := l.db.InSession(ctx, l.stage.finish); err != nil {
		return fmt.Errorf("dac: load %s: %w", l.stage.target, err)
	}
	return nil
}

// load loads one of the files of rows of the table and gives the number of its rows.
// With an error none of them is there.
func (l *tableLoader) load(ctx context.Context, part *dacpac.Part) (int64, error) {
	fail := func(err error) (int64, error) { return 0, fmt.Errorf("dac: %s: %w", part.Name, err) }
	if l.stage == nil && !l.marked.Load() {
		select {
		case l.first <- struct{}{}:
		case <-ctx.Done():
			return fail(ctx.Err())
		}
		release := sync.OnceFunc(func() { <-l.first })
		defer release()
		if l.marked.Load() {
			release()
		}
	}
	r, f, err := openRows(ctx, part, l.data, l.layout, nil)
	if err != nil {
		return fail(err)
	}
	defer f.Close()
	sent, n := int64(0), int64(0)
	if l.stage != nil {
		row := make([]any, len(l.fields))
		err = l.db.InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
			load := l.stage.load
			if len(l.fields) == 0 {
				load = l.stage.loadDefaults
			}
			var err error
			sent, n, err = load(ctx, conn, func() ([]any, error) { return row, l.next(r, row) })
			return err
		})
	} else {
		n, err = l.bulk.Load(ctx, func(yield func([]any, error) bool) {
			row := make([]any, len(l.fields)) // sent before the next is read
			for {
				err := l.next(r, row)
				if err == io.EOF {
					return
				}
				if !yield(row, err) || err != nil {
					return
				}
				sent++
			}
		})
	}
	if err != nil {
		return fail(err)
	}
	if l.stage == nil && n > 0 {
		l.marked.Store(true)
	}
	if n != sent {
		// They are committed: an index with IGNORE_DUP_KEY drops rows with a warning only.
		return n, fmt.Errorf("dac: %s: the server took %d of %d rows", part.Name, n, sent)
	}
	return n, nil
}

// next reads a row into row.
func (l *tableLoader) next(r *bcp.Reader, row []any) error {
	values, err := r.Read()
	if err != nil {
		return err
	}
	for i, f := range l.fields {
		v, err := l.layout.Decode(f.at, values[f.at])
		if err != nil {
			return err
		}
		if v != nil && f.convert != nil {
			v = f.convert(v)
		}
		row[i] = v
	}
	return nil
}

// loadConversion is how the values of a type go from bcp to gosmo, which checks them
// against the column; nil when they are the same.
func loadConversion(typ string) func(v any) any {
	switch typ {
	case "nchar", "nvarchar", "sysname", "ntext", "xml":
		return textBytes
	case "char":
		// It has as many characters as the column has bytes: too many in a double-byte
		// code page or UTF-8. gosmo pads it to the length in bytes.
		return func(v any) any { return strings.TrimRight(v.(bcp.Text).String(), " ") }
	case "varchar", "text", "json", "vector":
		return func(v any) any { return v.(bcp.Text).String() }
	case "money", "smallmoney", "decimal", "numeric":
		return func(v any) any { return v.(fmt.Stringer).String() }
	case "uniqueidentifier":
		return func(v any) any { g := v.(bcp.GUID); return g[:] }
	case "time":
		return func(v any) any { return time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).Add(v.(time.Duration)) }
	}
	return nil
}
