package dac

import (
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosmo/gosmotest"

	"github.com/radix29/gosqlpackage/dac/bcp"
	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/model"
)

// writeTables runs writeRows for tables of the types corpus, and reads the package that it made. Of other queries f
// has to answer that of tableSizes.
func writeTables(t *testing.T, ctx context.Context, f *gosmotest.Fake, o rowsOptions, names ...string) ([]rowsRead, *dacpac.Package, *model.Model, error) {
	t.Helper()
	p, m := openPackage(t, "testdata/packages/17/types.bacpac")
	var tables []*model.Element
	for _, name := range names {
		e, _ := loadTable(t, p, m, name)
		tables = append(tables, e)
	}
	var b bytes.Buffer
	w := dacpac.NewWriter(&b)
	w.Metadata = dacpac.Metadata{Name: "x", Version: "1.0"}
	to, err := w.CreateModel()
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Write(to); err != nil {
		t.Fatal(err)
	}
	got, err := writeRows(ctx, f.Server().DatabaseRef("d"), w, m.Index(), tables, o)
	if err != nil {
		return got, nil, m, err
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	made, err := dacpac.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()), dacpac.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return got, made, m, nil
}

const sizesQuery = "sys.allocation_units"

func number(n int) []byte { return []byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)} }

// Files end with the first row that fills them, and have every row once; an empty table has none.
func TestWriteRows(t *testing.T) {
	const n = 100
	var rows [][]any
	for i := range n {
		rows = append(rows, []any{number(i), []byte("a\x00b\x00")})
	}
	f := gosmotest.New(t).On(sizesQuery, gosmotest.Rows()).On("FROM [dbo].[Heap]", gosmotest.Rows(rows...)).On("FROM [dbo].[Utf8]", gosmotest.Rows())
	for _, size := range []int{1, 64, 0} {
		got, p, m, err := writeTables(t, t.Context(), f, rowsOptions{parallelism: 4, level: flate.BestSpeed, partSize: size}, "[dbo].[Utf8]", "[dbo].[Heap]")
		if err != nil {
			t.Fatal(err)
		}
		if want := []rowsRead{{"dbo", "Utf8", 0, 0}, {"dbo", "Heap", n, 0}}; !slices.Equal(got, want) {
			t.Errorf("%+v, want %+v", got, want)
		}
		if _, data := loadTable(t, p, m, "[dbo].[Utf8]"); data != nil {
			t.Errorf("files of a table without rows: %+v", data)
		}
		table, data := loadTable(t, p, m, "[dbo].[Heap]")
		columns, err := dataColumns(m.Index(), table)
		if err != nil {
			t.Fatal(err)
		}
		layout, err := bcp.NewLayout(columns)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int
		var longest int64
		for _, part := range data.Rows {
			longest = max(longest, part.Size)
			r, c, err := openRows(t.Context(), part, data, layout, nil)
			if err != nil {
				t.Fatal(err)
			}
			for {
				row, err := r.Read()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, int(row[0].Data[0]))
			}
			c.Close()
		}
		slices.Sort(ids)
		if len(ids) != n || len(slices.Compact(ids)) != n {
			t.Errorf("size %d: rows %v", size, ids)
		}
		// A row is 11 bytes: two lengths, a number and two characters.
		if files, most := map[int]int{1: n, 64: 17, 0: 1}[size], map[int]int64{1: 11, 64: 66, 0: 1100}[size]; len(data.Rows) != files || longest != most {
			t.Errorf("size %d: %d files, the longest %d", size, len(data.Rows), longest)
		}
	}
}

// A long binary value has a file of its own, whether it is copied or not, and the row the name of it.
func TestWriteRowsLargeValues(t *testing.T) {
	short, long, longest := []byte("short"), bytes.Repeat([]byte("l"), bcp.FileSize), bytes.Repeat([]byte("L"), copiedValue+1)
	_, m := openPackage(t, "testdata/packages/17/types.bacpac")
	i := slices.IndexFunc(m.Elements, func(e *model.Element) bool { return e.Name == "[dbo].[Large]" })
	r, err := newTableReader(m.Index(), m.Elements[i])
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(r.columns, func(c readColumn) bool { return c.Type == "varbinary" && c.IsMax })
	var rows [][]any
	for i, v := range [][]byte{short, long, longest} {
		row := make([]any, len(r.columns))
		for j, c := range r.columns {
			if !c.Nullable {
				row[j] = number(i)
			}
		}
		row[at] = v
		rows = append(rows, row)
	}
	f := gosmotest.New(t).On("FROM [dbo].[Large]", gosmotest.Rows(rows...))
	_, p, m, err := writeTables(t, t.Context(), f, rowsOptions{parallelism: 1, level: flate.BestSpeed}, "[dbo].[Large]")
	if err != nil {
		t.Fatal(err)
	}
	_, data := loadTable(t, p, m, "[dbo].[Large]")
	if len(data.Blobs) != 2 {
		t.Errorf("%d files of values", len(data.Blobs))
	}
	in, closer, err := openRows(t.Context(), data.Rows[0], data, r.layout, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closer.Close()
	for _, want := range [][]byte{short, long, longest} {
		row, err := in.Read()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(row[at].Data, want) || (row[at].File != "") != (len(want) >= bcp.FileSize) {
			t.Errorf("%d bytes in file %q, want %d", len(row[at].Data), row[at].File, len(want))
		}
	}
}

// The memory of a value is the driver's again once its row is taken, also when the value is still to be compressed.
func TestAddValueCopies(t *testing.T) {
	w := &rowsWriter{rowsOptions: rowsOptions{level: flate.BestSpeed, partSize: partSize}, p: dacpac.NewWriter(io.Discard), busy: make(chan struct{}, 1), free: make(chan []byte, 1)}
	w.ctx, w.stop = context.WithCancelCause(t.Context())
	defer w.stop(nil)
	data := bytes.Repeat([]byte("v"), bcp.FileSize)
	if err := w.addValue(t.Context(), &tableReader{schema: "dbo", table: "t"}, newGUID(), data); err != nil {
		t.Fatal(err)
	}
	clear(data)
	w.wg.Wait()
	if kept := <-w.free; len(bytes.Trim(kept[:len(data)], "v")) > 0 {
		t.Error("the value changed with the memory of its row")
	}
}

// The largest table is read first, and with a snapshot each session is set to it and back.
func TestWriteRowsOrder(t *testing.T) {
	last := make(chan struct{}) // the read of the largest waits, so that the other session has the rest
	f := gosmotest.New(t).On(sizesQuery, gosmotest.Rows([]any{"dbo", "Heap", int64(5)}, []any{"dbo", "Utf8", int64(900)}, []any{"dbo", "Jsons", int64(70)})).
		On("FROM [dbo].[Utf8]", gosmotest.Hold(last, gosmotest.Rows())).
		On("FROM [dbo].[Heap]", func(gosmotest.Query) gosmotest.Result {
			close(last)
			return gosmotest.Result{Sets: []gosmotest.Set{{}}}
		}).
		On("FROM [dbo].", gosmotest.Rows())
	if _, _, _, err := writeTables(t, t.Context(), f, rowsOptions{parallelism: 2, snapshot: true}, "[dbo].[Heap]", "[dbo].[Jsons]", "[dbo].[Utf8]"); err != nil {
		t.Fatal(err)
	}
	var levels, tables []string
	for _, q := range f.Queries() {
		if _, level, ok := strings.Cut(q.Text, "ISOLATION LEVEL "); ok {
			levels = append(levels, level)
		}
		if _, table, ok := strings.Cut(q.Text, "FROM [dbo]."); ok && table != "[Utf8]" {
			tables = append(tables, table)
		}
	}
	if want := []string{"[Jsons]", "[Heap]"}; !slices.Equal(tables, want) {
		t.Errorf("read %q, want %q", tables, want)
	}
	slices.Sort(levels)
	if want := []string{"READ COMMITTED", "READ COMMITTED", "SNAPSHOT", "SNAPSHOT"}; !slices.Equal(levels, want) {
		t.Errorf("levels %q, want %q", levels, want)
	}
}

// failAfter fails when more than n bytes are written.
type failAfter struct {
	n   int
	err error
}

func (w *failAfter) Write(b []byte) (int, error) {
	if w.n -= len(b); w.n < 0 {
		return 0, w.err
	}
	return len(b), nil
}

// The error that is told is the first one, not that of what it ended.
func TestWriteRowsFails(t *testing.T) {
	broken := errors.New("broken")
	heap := gosmotest.Rows([]any{number(1), nil}, []any{number(2), nil})
	o := rowsOptions{parallelism: 3, level: flate.BestSpeed, partSize: 1}

	f := gosmotest.New(t).On(sizesQuery, gosmotest.Rows()).On("FROM [dbo].[Heap]", heap).On("FROM [dbo].[Utf8]", gosmotest.Fail(broken))
	if _, _, _, err := writeTables(t, t.Context(), f, o, "[dbo].[Heap]", "[dbo].[Utf8]"); !errors.Is(err, broken) || !strings.Contains(fmt.Sprint(err), "[dbo].[Utf8]") {
		t.Errorf("a table that cannot be read: %v", err)
	}
	f = gosmotest.New(t).On(sizesQuery, gosmotest.Fail(broken))
	if _, _, _, err := writeTables(t, t.Context(), f, o, "[dbo].[Heap]", "[dbo].[Utf8]"); !errors.Is(err, broken) {
		t.Errorf("no sizes: %v", err)
	}
	f = gosmotest.New(t).On("FROM [dbo].[Heap]", heap)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, _, err := writeTables(t, ctx, f, o, "[dbo].[Heap]"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}

	// A full disk ends the read of a table that goes on.
	var rows [][]any
	for i := range 20000 {
		rows = append(rows, []any{number(i * 7919), nil})
	}
	p, m := openPackage(t, "testdata/packages/17/types.bacpac")
	e, _ := loadTable(t, p, m, "[dbo].[Heap]")
	f = gosmotest.New(t).On("FROM [dbo].[Heap]", gosmotest.Rows(rows...))
	got, err := writeRows(t.Context(), f.Server().DatabaseRef("d"), dacpac.NewWriter(&failAfter{100000, broken}), m.Index(), []*model.Element{e}, o)
	if !errors.Is(err, broken) || got != nil {
		t.Errorf("a full disk: %v", err)
	}
}
