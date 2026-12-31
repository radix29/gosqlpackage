package dac

import (
	"context"
	"errors"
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

// errStaging is a table that a bulk load cannot fill: go-mssqldb panics on a
// sql_variant, and has the server read the text of a varchar in the code page of the
// database, whatever that of the column.
var errStaging = errors.New("its rows need a staging table")

// tableLoader loads the data files of one table, each as one bulk load and one
// transaction. The columns are read from the server once. It can be used concurrently.
//
// The table is as [ddl.Generator.CreateAll] leaves it before the AfterRows batches:
// without a period, so that the columns of it can be written, and without triggers.
type tableLoader struct {
	data   *dacpac.TableData
	layout *bcp.Layout
	bulk   *gosmo.BulkLoader
	fields []loadField

	// The first load marks the constraints of the table as not trusted. That is a change
	// of the table, with which another load at that moment fails: "Insert bulk failed due
	// to a schema change of the target table" (4891), or a deadlock (1205). So the first
	// one runs alone, holding first.
	first  chan struct{}
	marked atomic.Bool
}

// loadField is a column that is loaded.
type loadField struct {
	at      int             // in the layout
	convert func(v any) any // from what bcp decodes to what gosmo takes; nil for the same
}

// newTableLoader prepares the load of data into table, which exists in db with the
// columns of the model. The error is an errStaging when a bulk load would lose data.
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
	l := &tableLoader{data: data, first: make(chan struct{}, 1)}
	if l.layout, err = bcp.NewLayout(columns); err != nil {
		return fail(err)
	}
	bulk := gosmo.BulkCopy{Schema: name[0], Table: name[1],
		// Without KeepNulls a NULL becomes the default of the column.
		Options: gosmo.BulkOptions{KeepNulls: true}}
	for i, c := range columns {
		if c.Type == "rowversion" || c.Type == "timestamp" {
			continue // the server gives new ones, and refuses these
		}
		bulk.Columns = append(bulk.Columns, c.Name)
		l.fields = append(l.fields, loadField{i, loadConversion(c.Type)})
	}
	if len(l.fields) == 0 {
		return fail(errors.New("it has only a rowversion, which cannot be written"))
	}
	if l.bulk, err = db.PrepareBulkInsert(ctx, bulk); err != nil {
		return fail(err)
	}
	if err := needsStaging(l.bulk.Columns()); err != nil {
		return fail(err)
	}
	return l, nil
}

// needsStaging is an errStaging that names the columns a bulk load cannot fill.
func needsStaging(columns []gosmo.BulkColumn) error {
	var why []string
	for _, c := range columns {
		switch c.Type {
		case "sql_variant":
			why = append(why, gosmo.QuoteName(c.Name)+" is a sql_variant")
		case "char", "varchar", "text":
			// Text for a UTF-8 column travels as UTF-16.
			if c.CodePage != 65001 && c.CodePage != c.DatabaseCodePage {
				why = append(why, fmt.Sprintf("%s has code page %d, the database %d", gosmo.QuoteName(c.Name), c.CodePage, c.DatabaseCodePage))
			}
		}
	}
	if why == nil {
		return nil
	}
	return fmt.Errorf("%w: %s", errStaging, strings.Join(why, ", "))
}

// load loads one of the files of rows of the table and gives the number of its rows.
// With an error none of them is there.
func (l *tableLoader) load(ctx context.Context, part *dacpac.Part) (int64, error) {
	fail := func(err error) (int64, error) { return 0, fmt.Errorf("dac: %s: %w", part.Name, err) }
	if !l.marked.Load() {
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
	sent := int64(0)
	n, err := l.bulk.Load(ctx, func(yield func([]any, error) bool) {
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
	if err != nil {
		return fail(err)
	}
	if n > 0 {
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
		// As UTF-16 bytes: half a surrogate pair would not survive a string.
		return func(v any) any { return []byte(v.(bcp.Text)) }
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
