package dac

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/bcp"
	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/model"
)

const (
	// partSize is the length from which a file of rows ends with the row, as with Microsoft's Export.
	partSize = 4 << 20
	// copiedValue is the longest value for a file of its own that is copied, so that the next row can be
	// read while it is compressed. A longer one waits for that: it is in memory once.
	copiedValue = 8 * partSize
)

// rowsOptions is how [writeRows] works.
type rowsOptions struct {
	parallelism int // tables read at once
	level       int // of compress/flate
	partSize    int // for tests; 0 is partSize
	// snapshot has each table read as it was when the read of it began. The database has to allow it.
	snapshot bool
	// inMemory is the tables that a session in snapshot isolation cannot read, by their quoted names (readInMemory).
	inMemory map[string]bool
	timeout  time.Duration // for the rows of one table; 0 is no limit
	// progress, unless nil, is told when a table is read, one call at a time.
	progress func(TableRows)
}

// rowsRead is what [writeRows] read of a table.
type rowsRead struct {
	schema, table string
	rows          int64
	lost          int64 // values that lost characters (tableReader.read)
}

// rowsWriter cuts the rows of tables into files and puts them into a package.
//
// A reader has one table at a time, and one session for all of its tables. It makes a file in memory, and another
// goroutine compresses it and adds it to the package, while the reader goes on. There is no temporary
// file. At most parallelism files are filled and as many compressed at one time, so the memory does
// not depend on the size of the database, but on that and on the largest values.
type rowsWriter struct {
	rowsOptions
	db *gosmo.Database

	telling sync.Mutex // progress

	mu sync.Mutex // p
	p  *dacpac.Writer

	// stop ends ctx, which is that of all the work, with the first error of a compression.
	ctx  context.Context
	stop context.CancelCauseFunc

	busy chan struct{} // one for each file that is compressed or added
	wg   sync.WaitGroup
	free chan []byte // the memory of files that are done
}

// writeRows reads the rows of tables, each a table of x, from db and adds them to p, which nobody else may use
// meanwhile. What it gives is in the order of tables. After an error p is of no use.
func writeRows(ctx context.Context, db *gosmo.Database, p *dacpac.Writer, x *model.Index, tables []*model.Element, o rowsOptions) ([]rowsRead, error) {
	readers := make([]*tableReader, len(tables))
	out := make([]rowsRead, len(tables))
	order := make([]int, len(tables))
	for i, e := range tables {
		var err error
		if readers[i], err = newTableReader(x, e); err != nil {
			return nil, err
		}
		out[i].schema, out[i].table = readers[i].schema, readers[i].table
		order[i] = i
	}
	if o.partSize == 0 {
		o.partSize = partSize
	}
	o.parallelism = max(o.parallelism, 1)
	if o.parallelism > 1 && len(tables) > 1 {
		// The largest first: one that begins last would be read alone at the end.
		sizes, err := tableSizes(ctx, db, o.timeout)
		if err != nil {
			return nil, err
		}
		slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(sizes[readers[b].name], sizes[readers[a].name]) })
	}
	w := &rowsWriter{rowsOptions: o, db: db, p: p, busy: make(chan struct{}, min(o.parallelism, runtime.GOMAXPROCS(0)))}
	w.free = make(chan []byte, o.parallelism+cap(w.busy))
	w.ctx, w.stop = context.WithCancelCause(ctx)
	defer w.stop(nil)

	var next atomic.Int64
	sessions := make([]func(context.Context) error, min(o.parallelism, len(tables)))
	for i := range sessions {
		sessions[i] = func(ctx context.Context) error {
			return w.session(ctx, func(ctx context.Context, conn *sql.Conn) error {
				for {
					n := int(next.Add(1)) - 1
					if n >= len(order) {
						return nil
					}
					if err := w.isolated(ctx, conn, readers[order[n]], &out[order[n]]); err != nil {
						return err
					}
					w.tell(out[order[n]])
				}
			})
		}
	}
	if err := parallel(w.ctx, o.parallelism, sessions); err != nil {
		w.stop(err)
	}
	w.wg.Wait()
	if err := context.Cause(w.ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// session runs f on a session that reads as the options say.
func (w *rowsWriter) session(ctx context.Context, f func(context.Context, *sql.Conn) error) error {
	return w.db.InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
		if !w.snapshot {
			return f(ctx, conn)
		}
		_, err := conn.ExecContext(ctx, "SET TRANSACTION ISOLATION LEVEL SNAPSHOT")
		if err == nil {
			err = f(ctx, conn)
		}
		if err == nil {
			_, err = conn.ExecContext(ctx, "SET TRANSACTION ISOLATION LEVEL READ COMMITTED")
		}
		if err != nil {
			gosmo.DiscardConn(conn) // not every version resets the level for the next one
		}
		return err
	})
}

// readInMemory is the memory-optimized tables of m, and the history tables of those: the server adds to the rows on
// disk those that it still has in memory.
func readInMemory(m *model.Model) map[string]bool {
	out := map[string]bool{}
	for _, e := range m.Elements {
		if e.Type != "SqlTable" || !isInMemory(e) {
			continue
		}
		out[e.Name] = true
		for _, n := range e.Relationship("TemporalSystemVersioningHistoryTable") {
			out[n.Name()] = true
		}
	}
	return out
}

// isolated is table for a session of w.session. The server refuses a memory-optimized table to one in snapshot isolation,
// and gives a single statement in any other the table as it was when the statement began: the same. That is not so for
// the part of a history table that is on disk, to which the server only adds.
func (w *rowsWriter) isolated(ctx context.Context, conn *sql.Conn, r *tableReader, out *rowsRead) error {
	if !w.snapshot || !w.inMemory[r.name] {
		return w.table(ctx, conn, r, out)
	}
	if _, err := conn.ExecContext(ctx, "SET TRANSACTION ISOLATION LEVEL READ COMMITTED"); err != nil {
		return err
	}
	if err := w.table(ctx, conn, r, out); err != nil {
		return err
	}
	_, err := conn.ExecContext(ctx, "SET TRANSACTION ISOLATION LEVEL SNAPSHOT")
	return err
}

func (w *rowsWriter) tell(r rowsRead) {
	if w.progress != nil {
		w.telling.Lock()
		defer w.telling.Unlock()
		w.progress(TableRows{Schema: r.schema, Table: r.table, Rows: r.rows})
	}
}

// table reads one table into files. The last of them may be still on its way when it returns.
func (w *rowsWriter) table(ctx context.Context, conn *sql.Conn, r *tableReader, out *rowsRead) error {
	ctx, cancel := within(ctx, w.timeout)
	defer cancel()
	var part []byte
	end := func() error {
		full := part
		part = nil
		return w.add(ctx, full, func(z *dacpac.CompressedPart) error { return w.p.AddRows(r.schema, r.table, z) })
	}
	lost, err := r.read(ctx, conn, func(row []bcp.Value) error {
		if part == nil {
			part = w.memory()
		}
		for i := range row {
			if !r.layout.WantsFile(i, row[i]) {
				continue
			}
			id := newGUID()
			if err := w.addValue(ctx, r, id, row[i].Data); err != nil {
				return err
			}
			row[i].File = id
		}
		var err error
		if part, err = r.layout.AppendRow(part, row); err != nil {
			return err
		}
		out.rows++
		if len(part) >= w.partSize {
			return end()
		}
		return nil
	})
	out.lost = lost
	if err == nil && len(part) > 0 {
		err = end()
	}
	return err
}

// addValue adds a value for a file of its own. data is the caller's again when it returns.
func (w *rowsWriter) addValue(ctx context.Context, r *tableReader, id string, data []byte) error {
	put := func(z *dacpac.CompressedPart) error { return w.p.AddBlob(r.schema, r.table, id, z) }
	if len(data) <= copiedValue {
		return w.add(ctx, append(w.memory(), data...), put)
	}
	select {
	case w.busy <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-w.busy }()
	return w.write(data, put)
}

// add compresses data, which is w's from now on, and has put add it to the package: behind the caller, who waits
// only until fewer are at it. An error of that ends w.ctx.
func (w *rowsWriter) add(ctx context.Context, data []byte, put func(*dacpac.CompressedPart) error) error {
	select {
	case w.busy <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	w.wg.Go(func() {
		defer func() { <-w.busy }()
		if err := w.write(data, put); err != nil {
			w.stop(err)
			return
		}
		if cap(data) <= 2*w.partSize { // that of a long value is not kept
			select {
			case w.free <- data[:0]:
			default:
			}
		}
	})
	return nil
}

// write is not under the limit of a table: that is over when the table is read.
func (w *rowsWriter) write(data []byte, put func(*dacpac.CompressedPart) error) error {
	z, err := dacpac.Compress(w.ctx, data, w.level)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.ctx.Err(); err != nil {
		return err
	}
	return put(z)
}

// memory is empty, for a file to be.
func (w *rowsWriter) memory() []byte {
	select {
	case b := <-w.free:
		return b
	default:
		return []byte{}
	}
}

// tableSizes is the pages that the rows of each table take, by its quoted name.
func tableSizes(ctx context.Context, db *gosmo.Database, limit time.Duration) (map[string]int64, error) {
	ctx, cancel := within(ctx, limit)
	defer cancel()
	out := map[string]int64{}
	err := db.InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
		rows, err := conn.QueryContext(ctx, `
SELECT s.name, t.name, SUM(a.used_pages) FROM sys.tables t JOIN sys.schemas s ON s.schema_id = t.schema_id
JOIN sys.partitions p ON p.object_id = t.object_id AND p.index_id IN (0, 1) JOIN sys.allocation_units a ON a.container_id = p.partition_id
GROUP BY s.name, t.name`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var schema, table string
			var pages int64
			if err := rows.Scan(&schema, &table, &pages); err != nil {
				return err
			}
			out[gosmo.QualifiedName(schema, table)] = pages
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("dac: read the sizes of the tables: %w", err)
	}
	return out, nil
}
