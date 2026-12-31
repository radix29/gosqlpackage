package dac

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/gosmo"
	"github.com/radix29/gosmo/gosmotest"

	"github.com/radix29/gosqlpackage/dac/bcp"
	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/model"
)

func openPackage(t *testing.T, file string) (*dacpac.Package, *model.Model) {
	t.Helper()
	p, err := dacpac.Open(file, dacpac.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	r, err := p.OpenModel()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	m, err := model.Read(r)
	if err != nil {
		t.Fatal(err)
	}
	return p, m
}

// loadTable is a table of a package with its rows.
func loadTable(t *testing.T, p *dacpac.Package, m *model.Model, name string) (*model.Element, *dacpac.TableData) {
	t.Helper()
	i := slices.IndexFunc(m.Elements, func(e *model.Element) bool { return e.Type == "SqlTable" && e.Name == name })
	if i < 0 {
		t.Fatalf("no table %s", name)
	}
	parts, err := model.SplitName(name)
	if err != nil {
		t.Fatal(err)
	}
	return m.Elements[i], p.TableData(parts[0], parts[1])
}

// serverColumns answers the read of a table's columns as a server would that has the
// table of the model, in code page 1252 or that of the database, which is codePage[""].
func serverColumns(t *testing.T, f *gosmotest.Fake, x *model.Index, table *model.Element, codePage map[string]int) {
	t.Helper()
	columns, err := dataColumns(x, table)
	if err != nil {
		t.Fatal(err)
	}
	database := 1252
	if page, ok := codePage[""]; ok {
		database = page
	}
	var rows [][]any
	for _, c := range columns {
		length := c.Length
		if c.IsMax {
			length = -1
		}
		page, ok := codePage[c.Name]
		if !ok {
			page = database
		}
		rows = append(rows, []any{c.Name, c.Type, length, c.Precision, c.Scale, page, database})
	}
	f.On("OBJECT_ID(@p1)", gosmotest.Rows(rows...))
}

// The values reach the driver in the form that it sends without loss.
func TestLoadValues(t *testing.T) {
	p, m := openPackage(t, "testdata/packages/17/types.bacpac")
	x := m.Index()
	load := func(name string, codePage map[string]int) (rows [][]any, text string) {
		t.Helper()
		f := gosmotest.New(t)
		e, data := loadTable(t, p, m, name)
		serverColumns(t, f, x, e, codePage)
		// The bytes of a value are valid until the next row, so they are copied here.
		var sent [][]any
		f.OnFunc(func(q gosmotest.Query) bool {
			if strings.HasPrefix(q.Text, "INSERTBULK ") {
				text = q.Text
				var row []any
				for i := range q.Args {
					v := q.Arg(i)
					if b, ok := v.([]byte); ok {
						v = bytes.Clone(b)
					}
					row = append(row, v)
				}
				sent = append(sent, row)
			}
			return false
		}, gosmotest.Rows())
		l, err := newTableLoader(t.Context(), f.Server().DatabaseRef("d"), x, e, data)
		if err != nil {
			t.Fatal(err)
		}
		total := int64(0)
		for _, part := range data.Rows {
			n, err := l.load(t.Context(), part)
			if err != nil {
				t.Fatal(err)
			}
			total += n
		}
		if int64(len(sent)) != total || total == 0 {
			t.Fatalf("%s: %d rows loaded, %d sent", name, total, len(sent))
		}
		return sent, text
	}
	check := func(row []any, want map[int]any) {
		t.Helper()
		for i, w := range want {
			got := row[i]
			if b, ok := w.([]byte); ok {
				if g, ok := got.([]byte); ok && bytes.Equal(g, b) {
					continue
				}
			} else if at, ok := w.(time.Time); ok {
				if g, ok := got.(time.Time); ok && g.Equal(at) {
					continue
				}
			} else if got == w {
				continue
			}
			t.Errorf("value %d is %#v, want %#v", i, got, w)
		}
	}

	numbers, text := load("[dbo].[Numbers]", nil)
	if !strings.Contains(text, `"KeepNulls":true`) || !strings.Contains(text, `"FireTriggers":false`) {
		t.Errorf("options: %s", text)
	}
	if strings.Contains(text, `"rv"`) || strings.Contains(text, `"c"`) || !strings.Contains(text, `"id"`) {
		t.Errorf("columns: %s", text)
	}
	check(numbers[0], map[int]any{0: int64(10), 1: int64(0), 9: false,
		16: "-99999999999999999999999999999999999999", 17: "-0.99999999999999999999999999999999999999",
		21: "-922337203685477.5808", 22: "-0.0001", 23: "-214748.3648"})

	times, _ := load("[dbo].[Times]", nil)
	clock := times[1][5].(time.Time)
	if h, mi, s := clock.Clock(); h != 23 || mi != 59 || s != 59 || clock.Nanosecond() != 999999900 {
		t.Errorf("the time is %v", clock)
	}
	check(times[2], map[int]any{1: time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC), 2: nil,
		12: time.Date(2024, 2, 29, 12, 34, 56, 3e6, time.UTC)})

	texts, _ := load("[dbo].[Texts]", nil)
	check(texts[1], map[int]any{1: []byte("abc     "), 3: []byte("\xe5\x65\x2c\x67 \x00 \x00 \x00 \x00 \x00 \x00"),
		5: []byte("caf\xe9"), 6: []byte("x  "), 18: []byte("<\x00a\x00/\x00>\x00<\x00b\x00/\x00>\x00t\x00e\x00x\x00t\x00")})

	// Microsoft's tool writes U+FFFD for half a surrogate pair, another may not.
	if got := loadConversion("nvarchar")(bcp.Text{0x00, 0xDC}); !bytes.Equal(got.([]byte), []byte{0x00, 0xDC}) {
		t.Errorf("half a surrogate pair is %v", got)
	}

	// char(8) in UTF-8 has 8 characters in the data, and room for 3 spaces here.
	utf8, _ := load("[dbo].[Utf8]", map[string]int{"c": 65001, "v": 65001})
	check(utf8[0], map[int]any{1: "漢é   ", 2: "漢é😀"})

	binaries, _ := load("[dbo].[Binaries]", nil)
	check(binaries[1], map[int]any{1: []byte{255, 255, 255, 255},
		9: []byte{0x33, 0x22, 0x11, 0x00, 0x55, 0x44, 0x77, 0x66, 0x88, 0x99, 0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF}})
	vectors, _ := load("[dbo].[Vectors]", nil)
	check(vectors[0], map[int]any{1: "[1,2,3]"})
}

// A table that a bulk load would panic on or load wrong goes through a staging table.
func TestLoadNeedsStaging(t *testing.T) {
	p, m := openPackage(t, "testdata/packages/17/types.bacpac")
	x := m.Index()
	for name, c := range map[string]struct {
		pages map[string]int
		want  bool
	}{
		"[dbo].[Variants]":  {nil, true},
		"[dbo].[CodePages]": {map[string]int{"ru": 1251}, true},
		"[dbo].[Heap]":      {map[string]int{"": 1361}, true}, // gosmo has no encoder for it
		"[dbo].[Texts]":     {nil, false},
		"[dbo].[Utf8]":      {map[string]int{"c": 65001, "v": 65001}, false},
	} {
		f := gosmotest.New(t)
		f.On("CnstIsDisabled", gosmotest.Rows())
		e, data := loadTable(t, p, m, name)
		serverColumns(t, f, x, e, c.pages)
		l, err := newTableLoader(t.Context(), f.Server().DatabaseRef("d"), x, e, data)
		if err != nil {
			t.Fatal(err)
		}
		if (l.stage != nil) != c.want {
			t.Errorf("%s: staged %v", name, l.stage != nil)
		}
	}
}

// stagedLoad loads a table of the types package through a staging table, with at most
// kinds of sql_variant in an INSERT, and gives what the server got of the load.
func stagedLoad(t *testing.T, name string, pages map[string]int, kinds int) (*gosmotest.Fake, *tableLoader, []gosmotest.Query, error) {
	t.Helper()
	p, m := openPackage(t, "testdata/packages/17/types.bacpac")
	f := gosmotest.New(t)
	f.On("CnstIsDisabled", gosmotest.Rows([]any{"a]b"}, []any{"c"}))
	f.On("fn_helpcollations", gosmotest.Rows([]any{"Some_Collation", 1252, "Windows", 1252}))
	f.On("FROM tempdb.sys.columns", gosmotest.Rows())
	f.OnFunc(func(q gosmotest.Query) bool {
		for i, v := range q.Args { // valid until the next row
			if b, ok := v.([]byte); ok {
				q.Args[i] = bytes.Clone(b)
			}
		}
		return false
	}, nil)
	e, data := loadTable(t, p, m, name)
	serverColumns(t, f, m.Index(), e, pages)
	l, err := newTableLoader(t.Context(), f.Server().DatabaseRef("d"), m.Index(), e, data)
	if err != nil {
		t.Fatal(err)
	}
	if kinds > 0 {
		l.stage.kinds = kinds
	}
	before := len(f.Queries())
	_, err = l.load(t.Context(), data.Rows[0])
	return f, l, f.Queries()[before:], err
}

func TestLoadStaged(t *testing.T) {
	// The Fake reports no rows for the INSERT, so load ends with an error about their number.
	texts := func(queries []gosmotest.Query, prefix string) (out []string) {
		for _, q := range queries {
			if strings.HasPrefix(q.Text, prefix) {
				out = append(out, q.Text)
			}
		}
		return out
	}
	f, l, sent, err := stagedLoad(t, "[dbo].[CodePages]", map[string]int{"ja": 932, "jan": 932, "ru": 1251, "rum": 1251}, 0)
	if err == nil || !strings.Contains(err.Error(), "took 0 of 2 rows") {
		t.Errorf("rows that the server did not take: %v", err)
	}
	if got := texts(sent, "CREATE TABLE"); len(got) != 1 || got[0] != "CREATE TABLE #gosqlpackage_stage (c0 int NULL, c1 nvarchar(8) NULL, c2 nvarchar(20) NULL, c3 nvarchar(20) NULL, c4 nvarchar(max) NULL, c5 nvarchar(20) NULL)" {
		t.Errorf("the staging table: %s", got)
	}
	if got := texts(sent, "INSERT "); len(got) != 1 || got[0] != "INSERT [dbo].[CodePages] WITH (TABLOCKX) ([id], [ja], [jan], [ru], [rum], [bi]) SELECT c0, c1, c2, c3, c4, c5 FROM #gosqlpackage_stage" {
		t.Errorf("the insert: %s", got)
	}
	if rows := texts(sent, "INSERTBULK"); len(rows) != 2 || !strings.Contains(rows[0], `"KeepNulls":true`) {
		t.Errorf("the bulk load: %s", rows)
	}
	if len(texts(sent, "COMMIT")) != 1 || len(texts(sent, "SET IDENTITY_INSERT")) != 0 {
		t.Errorf("sent: %v", sent)
	}
	for _, q := range sent {
		if strings.HasPrefix(q.Text, "INSERTBULK") {
			if b, _ := q.Arg(1).([]byte); !bytes.Equal(b, []byte{0xe5, 0x65, 0x2c, 0x67}) { // without the surplus spaces
				t.Errorf("char is sent as % x", b)
			}
			break
		}
	}
	if err := l.finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	all := f.Queries()
	if off := texts(all, "ALTER TABLE"); len(off) != 2 || off[0] != "ALTER TABLE [dbo].[CodePages] NOCHECK CONSTRAINT [a]]b], [c]" || off[1] != "ALTER TABLE [dbo].[CodePages] WITH NOCHECK CHECK CONSTRAINT [a]]b], [c]" {
		t.Errorf("the constraints: %s", off)
	}

	if _, _, sent, _ = stagedLoad(t, "[dbo].[Variants]", nil, 0); len(texts(sent, "INSERT ")) != 1 {
		t.Errorf("one INSERT is enough: %s", texts(sent, "INSERT "))
	}
	insert := texts(sent, "INSERT ")[0]
	for _, want := range []string{
		"CONVERT(sql_variant, CONVERT(decimal(5,2), CONVERT(nvarchar(100), c1b)))", "CONVERT(sql_variant, CONVERT(real, c2f))",
		"ISNULL(CONVERT(char(5), NULL) COLLATE Some_Collation, c1b)", "CONVERT(nvarchar(3), c2b) COLLATE Some_Collation",
		"CONVERT(binary(4), c1b)", "CONVERT(time(3), CONVERT(nvarchar(100), c2b))",
	} {
		if !strings.Contains(insert, want) {
			t.Errorf("no %s in %s", want, insert)
		}
	}
	// Every INSERT has at most five branches, and the rows are all there, in order.
	_, _, sent, _ = stagedLoad(t, "[dbo].[Variants]", nil, 5)
	inserts := texts(sent, "INSERT ")
	if len(inserts) < 5 || len(inserts) != len(texts(sent, "TRUNCATE")) {
		t.Errorf("%d INSERTs", len(inserts))
	}
	for _, q := range inserts {
		if n := strings.Count(q, "CONVERT(sql_variant"); n < 1 || n > 5 {
			t.Errorf("%d branches in %s", n, q)
		}
	}
	id := int64(0)
	for _, q := range sent {
		if strings.HasPrefix(q.Text, "INSERTBULK") {
			if id++; q.Arg(0) != id {
				t.Errorf("row %d is %v", id, q.Args)
			}
		}
	}
	if id != 14 {
		t.Errorf("%d rows", id)
	}
}

// A load that is cancelled while the server works does not commit.
func TestLoadStagedCancelled(t *testing.T) {
	p, m := openPackage(t, "testdata/packages/17/types.bacpac")
	f := gosmotest.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	f.On("CnstIsDisabled", gosmotest.Rows())
	f.On("FROM tempdb.sys.columns", gosmotest.Rows())
	f.On("fn_helpcollations", gosmotest.Rows([]any{"Some_Collation", 1252, "Windows", 1252}))
	f.OnFunc(func(q gosmotest.Query) bool {
		if strings.HasPrefix(q.Text, "INSERT [") {
			cancel()
			return true
		}
		return false
	}, gosmotest.Hold(nil, gosmotest.Rows()))
	e, data := loadTable(t, p, m, "[dbo].[Variants]")
	serverColumns(t, f, m.Index(), e, nil)
	l, err := newTableLoader(t.Context(), f.Server().DatabaseRef("d"), m.Index(), e, data)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := l.load(ctx, data.Rows[0]); n != 0 || !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), data.Rows[0].Name) {
		t.Errorf("cancelled: %d, %v", n, err)
	}
	for _, q := range f.Queries() {
		if strings.HasPrefix(q.Text, "COMMIT") {
			t.Error("it commits")
		}
	}
}

// What ends a load is an error that names the file: damage in it, ctx, and a value
// that the column of the server does not take.
func TestLoadFails(t *testing.T) {
	p, m := openPackage(t, "testdata/packages/17/types.bacpac")
	x := m.Index()
	e, data := loadTable(t, p, m, "[dbo].[Heap]")
	prepare := func() (*tableLoader, *gosmotest.Fake) {
		f := gosmotest.New(t)
		serverColumns(t, f, x, e, nil)
		l, err := newTableLoader(t.Context(), f.Server().DatabaseRef("d"), x, e, data)
		if err != nil {
			t.Fatal(err)
		}
		return l, f
	}
	part := data.Rows[0]
	named := func(err error) bool { return err != nil && strings.Contains(err.Error(), part.Name) }

	l, _ := prepare()
	wrong, err := bcp.NewLayout([]bcp.Column{{Name: "a", Type: "bigint"}, {Name: "b", Type: "varchar", Length: 5}})
	if err != nil {
		t.Fatal(err)
	}
	l.layout = wrong
	if n, err := l.load(t.Context(), part); !named(err) || !errors.Is(err, bcp.ErrFormat) || n != 0 {
		t.Errorf("damage: %d, %v", n, err)
	}

	l, f := prepare()
	ctx, cancel := context.WithCancel(t.Context())
	f.OnFunc(func(q gosmotest.Query) bool {
		if strings.HasPrefix(q.Text, "INSERTBULK ") {
			cancel()
		}
		return false
	}, gosmotest.Rows())
	if n, err := l.load(ctx, part); !named(err) || !errors.Is(err, context.Canceled) || n != 0 {
		t.Errorf("cancelled: %d, %v", n, err)
	}

	f = gosmotest.New(t)
	f.On("OBJECT_ID(@p1)", gosmotest.Rows([]any{"a", "int", 4, 10, 0, 0, 1252}, []any{"b", "varchar", 0, 0, 0, 1252, 1252}, []any{"b", "bit", 1, 0, 0, 0, 1252}))
	if l, err = newTableLoader(t.Context(), f.Server().DatabaseRef("d"), x, e, data); err != nil {
		t.Fatal(err)
	}
	l.fields[1].convert = func(any) any { return "\xff" }
	if _, err := l.load(t.Context(), part); !named(err) {
		t.Errorf("a wrong value: %v", err)
	} else if ve, ok := errors.AsType[*gosmo.BulkValueError](err); !ok || ve.Row != 1 || ve.Column != "b" {
		t.Errorf("a wrong value: %v", err)
	}
}
