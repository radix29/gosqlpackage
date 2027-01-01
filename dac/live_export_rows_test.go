//go:build livedb

package dac

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/bcp"
	"github.com/radix29/gosqlpackage/dac/internal/catalog"
	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

// ourRows reads a table as the data files have it, a sorted text for each row with the bytes of every value,
// and the number of values that lost characters.
func (s *liveServer) ourRows(t *testing.T, database string, m *model.Model, table *model.Element) ([]string, int64) {
	t.Helper()
	r, err := newTableReader(m.Index(), table)
	if err != nil {
		t.Fatal(err)
	}
	var columns []bcp.Column
	for _, c := range r.columns {
		columns = append(columns, c.Column)
	}
	var out []string
	var lost int64
	var file []byte
	err = s.smo.DatabaseRef(database).InSession(t.Context(), func(ctx context.Context, conn *sql.Conn) error {
		lost, err = r.read(ctx, conn, func(row []bcp.Value) error {
			out = append(out, rowText(columns, row))
			var err error
			file, err = r.layout.AppendRow(file[:0], row) // checks each value
			return err
		})
		return err
	})
	if err != nil {
		t.Errorf("%v\n%s", err, r.query)
	}
	slices.Sort(out)
	return out, lost
}

// rowText has U+FFFD for half a surrogate pair, as Microsoft's Export does: we keep those.
func rowText(columns []bcp.Column, row []bcp.Value) string {
	var b strings.Builder
	for i, v := range row {
		if v.Null {
			b.WriteString("NULL | ")
			continue
		}
		switch columns[i].Type {
		case "char", "nchar", "varchar", "nvarchar", "text", "ntext", "sysname":
			v.Data, _ = bcp.NewText(bcp.Text(v.Data).String())
		}
		fmt.Fprintf(&b, "%x | ", v.Data)
	}
	return b.String()
}

// sameRows compares what we read of every table of a database with the rows of Microsoft's Export of it, byte for
// byte. It gives the number of tables with rows, and of values that lost characters.
func (s *liveServer) sameRows(t *testing.T, database, file string) (tables int, lost int64) {
	t.Helper()
	p, theirs := openPackage(t, file)
	m, _, err := catalog.Read(t.Context(), s.smo.DatabaseRef(database), catalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range m.Elements {
		if e.Type != "SqlTable" {
			continue
		}
		table, data := loadTable(t, p, theirs, e.Name)
		var want []string
		if data != nil {
			tables++
			columns, err := dataColumns(theirs.Index(), table)
			if err != nil {
				t.Fatal(err)
			}
			layout, err := bcp.NewLayout(columns)
			if err != nil {
				t.Fatal(err)
			}
			for _, part := range data.Rows {
				r, f, err := openRows(t.Context(), part, data, layout, nil)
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
					want = append(want, rowText(columns, row))
				}
				f.Close()
			}
			slices.Sort(want)
		}
		got, n := s.ourRows(t, database, m, e)
		lost += n
		if len(got) != len(want) {
			t.Errorf("%s: %d rows, want %d", e.Name, len(got), len(want))
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				a, b := strings.Split(got[i], " | "), strings.Split(want[i], " | ")
				for j := range min(len(a), len(b)) {
					if a[j] != b[j] {
						t.Errorf("%s, row %d, value %d: %.300s, want %.300s", e.Name, i, j, a[j], b[j])
					}
				}
			}
		}
	}
	return tables, lost
}

// TestLiveReadRows reads the rows of the corpus as Microsoft's Export does.
func TestLiveReadRows(t *testing.T) {
	t.Parallel()
	s := live(t)
	for name, least := range map[string]int{"names": 3, "schema": 3, "types": 12, "attributes": 0} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			database := "gosmo_read_" + name
			s.source(t, name, database)
			file := filepath.Join(t.TempDir(), "x.bacpac")
			if err := s.tool.Export(t.Context(), s.Server, database, file); err != nil {
				t.Fatal(err)
			}
			if n, _ := s.sameRows(t, database, file); n < least {
				t.Errorf("only %d tables with rows", n)
			}
		})
	}
}

// TestLiveReadRowsDetails reads what the corpus does not have: every scale, long text, the whitespace and
// entities of XML, options of a session, the code pages of a sql_variant.
func TestLiveReadRowsDetails(t *testing.T) {
	t.Parallel()
	s := live(t)
	const name = "gosmo_read_details"
	c := s.session(t, name, " COLLATE Latin1_General_100_CI_AS")
	exec := func(q string) {
		t.Helper()
		if _, err := c.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	var defs, first, last []string
	for i := range 8 {
		defs = append(defs, fmt.Sprintf("t%[1]d time(%[1]d) NULL, d%[1]d datetime2(%[1]d) NULL, o%[1]d datetimeoffset(%[1]d) NOT NULL", i))
		first = append(first, "'12:34:56.1234567', '2024-02-29T12:34:56.1234567', '2024-02-29T01:34:56.1234567+05:45'")
		last = append(last, "NULL, '0001-01-01', '2024-02-29T23:34:56.9876543-11:30'")
	}
	exec("CREATE TABLE dbo.Scales (" + strings.Join(defs, ", ") + ")")
	exec("INSERT dbo.Scales VALUES (" + strings.Join(first, ", ") + "), (" + strings.Join(last, ", ") + ")")
	exec(`CREATE TABLE dbo.Decimals (a decimal(9,2) NULL, b decimal(10,0) NOT NULL, c decimal(19,19) NULL, d numeric(20,1) NULL, e decimal(28,28) NULL, f decimal(29,3) NOT NULL);
INSERT dbo.Decimals VALUES (-9999999.99, 9999999999, -0.9999999999999999999, 9999999999999999999.9, 0, -99999999999999999999999999.999), (0, 0, NULL, NULL, NULL, 0)`)
	exec(`CREATE TABLE dbo.Long (v varchar(8000) NULL, j varchar(8000) COLLATE Japanese_CI_AS NULL, n nvarchar(4000) NULL, c char(5000) NOT NULL, b varbinary(8000) NULL);
INSERT dbo.Long VALUES (REPLICATE('é', 8000), REPLICATE(CONVERT(nvarchar(max), N'日'), 4000), REPLICATE(N'漢', 4000), 'x', CONVERT(varbinary(8000), REPLICATE('b', 8000))), ('', '', N'', '', 0x)`)
	exec(`CREATE TABLE dbo.Longer (d char(4000) NULL, nc nchar(2000) NULL); INSERT dbo.Longer VALUES ('y', N'z'), (NULL, NULL);
CREATE TABLE dbo.Longest (c char(8000) NOT NULL); INSERT dbo.Longest VALUES (REPLICATE('é', 8000)), ('')`)
	exec(`CREATE TABLE dbo.Xmls (x xml NOT NULL);
INSERT dbo.Xmls VALUES (CONVERT(xml, N'<a> <b> </b>&#xD;&#xA;&lt;&amp;<c k="&quot;&#x9;''">x</c><d></d><![CDATA[<e>]]><!-- f --><?g h?></a>', 1)), (N''), (N'text &amp; é漢😀'), (CONVERT(xml, N'<?xml version="1.0" encoding="utf-16"?><a/>'))`)
	exec(`CREATE TABLE dbo.[a]]b.c] ([x]]y] int NULL, [$node_id] int NULL, [select] float(24) NULL);
INSERT dbo.[a]]b.c] VALUES (1, 2, 1.5E-40), (NULL, NULL, NULL)`)
	exec(`CREATE TABLE dbo.Variants (v sql_variant NULL);
INSERT dbo.Variants SELECT v FROM (VALUES (CONVERT(sql_variant, 5E-324)), (CONVERT(real, -3.4E38)), (CONVERT(datetime2(0), '0001-01-01')), (CONVERT(time(0), '23:59:59')), (CONVERT(time(7), '23:59:59.9999999')),
 (CONVERT(datetimeoffset(3), '0001-01-02T00:00:00.001+14:00')), (CONVERT(datetime, '17530101 00:00:00.007')), (CONVERT(smalldatetime, '20790606 23:59')), (CONVERT(date, '9999-12-31')),
 (CONVERT(decimal(38, 38), -0.99999999999999999999999999999999999999)), (CONVERT(numeric(1, 0), 7)), (CONVERT(money, -922337203685477.5808)), (CONVERT(smallmoney, 214748.3647)),
 (CONVERT(bigint, -9223372036854775808)), (CONVERT(smallint, -2)), (CONVERT(tinyint, 255)), (CONVERT(bit, 0)), (CONVERT(varbinary(8000), REPLICATE('x', 8000))), (CONVERT(varbinary(9), 0x)), (REPLICATE('y', 8000)), (REPLICATE(N'漢', 4000)),
 (N'漢' COLLATE Latin1_General_BIN2), ('é' COLLATE SQL_Latin1_General_CP1_CI_AS), ('é' COLLATE SQL_Latin1_General_CP850_BIN2), (CONVERT(char(10), N'日本' COLLATE Japanese_CI_AS)), (CONVERT(varchar(3), N'한' COLLATE Korean_Wansung_CI_AS)),
 (CHAR(129)+CHAR(141)), (CONVERT(varchar(9), N'é' COLLATE SQL_Latin1_General_CP437_CI_AS)), (CONVERT(char(4), N'ñ' COLLATE SQL_Scandinavian_CP850_CI_AS)), (CONVERT(varchar(9), N'中文' COLLATE Chinese_Taiwan_Stroke_CI_AS)),
 (CONVERT(varchar(9), N'中' COLLATE Chinese_Hong_Kong_Stroke_90_CI_AS)), (CONVERT(varchar(9), N'Мир' COLLATE Kazakh_90_CI_AS)), (CONVERT(varchar(9), N'é' COLLATE Georgian_Modern_Sort_CI_AS)), (CONVERT(varchar(9), N'Мир' COLLATE Cyrillic_General_CI_AS)),
 (CONVERT(varchar(9), N'€' COLLATE Serbian_Cyrillic_100_CI_AS)), (CONVERT(varchar(9), N'€' COLLATE Azeri_Cyrillic_100_CI_AS)), (CONVERT(varchar(9), N'aМ' COLLATE SQL_Latin1_General_CP1251_CI_AS)), (NULL)) x (v)`)
	tables := 8
	if s.major >= 14 {
		tables += 2
		exec("CREATE TABLE dbo.Node (id int) AS NODE; CREATE TABLE dbo.Edge (w int) AS EDGE")
		exec("INSERT dbo.Node VALUES (1), (2); INSERT dbo.Edge ($from_id, $to_id, w) SELECT a.$node_id, b.$node_id, 3 FROM dbo.Node a, dbo.Node b")
	}
	if s.major >= 17 {
		tables += 2
		exec("ALTER DATABASE SCOPED CONFIGURATION SET PREVIEW_FEATURES = ON")
		exec("CREATE TABLE dbo.Halves (v vector(3, float16) NULL); INSERT dbo.Halves VALUES ('[65504,0.1,0.00012345]'), ('[1e-5,1,-2.5]'), (NULL)")
		exec(`CREATE TABLE dbo.Vectors (v vector(6) NULL);
INSERT dbo.Vectors VALUES ('[1000.00006103515625,1000.0001220703125,0.0010000000474974513,0.00100000016391277313,1.17549435e-38,-0.1]'),
 ('[3.4028235e38,0,16777216,1e9,123456.79,1e8]'), ('[9e27,0,16777216,1e9,123456.789,1e8]'), ('[1e-5,0.0001,1234567,12345678,1e7,-16777215]')`)
	}
	file := filepath.Join(t.TempDir(), "x.bacpac")
	if err := s.tool.Export(t.Context(), s.Server, name, file); err != nil {
		t.Fatal(err)
	}
	if n, lost := s.sameRows(t, name, file); n != tables || lost != 1 {
		t.Errorf("%d tables with rows, want %d; %d values lost characters, want 1", n, tables, lost)
	}

	// Microsoft's Export fails on these collations.
	exec("DELETE dbo.Variants; INSERT dbo.Variants VALUES (CONVERT(varchar(9), N'é日' COLLATE Japanese_XJIS_100_CI_AS_SC))")
	want := "a7071104d0200003006593fa | "
	if s.major >= 15 {
		exec("DELETE dbo.Variants; INSERT dbo.Variants VALUES (CONVERT(varchar(9), N'é日' COLLATE Latin1_General_100_CI_AS_SC_UTF8))")
		want = "c3a9e697a5 | "
	}
	m, _, err := catalog.Read(t.Context(), s.smo.DatabaseRef(name), catalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	e := m.Elements[slices.IndexFunc(m.Elements, func(e *model.Element) bool { return e.Name == "[dbo].[Variants]" })]
	if got, _ := s.ourRows(t, name, m, e); len(got) != 1 || !strings.HasSuffix(got[0], want) {
		t.Errorf("another collation: %s, want %s", got, want)
	}

	// A cancelled read ends with an error, and not as if there were no more rows.
	exec("INSERT dbo.Xmls SELECT TOP (100000) N'<a/>' FROM sys.all_columns a CROSS JOIN sys.all_columns b")
	e = m.Elements[slices.IndexFunc(m.Elements, func(e *model.Element) bool { return e.Name == "[dbo].[Xmls]" })]
	r, err := newTableReader(m.Index(), e)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := 0
	err = s.smo.DatabaseRef(name).InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
		_, err := r.read(ctx, conn, func([]bcp.Value) error {
			if n++; n == 10 {
				cancel()
			}
			return nil
		})
		return err
	})
	if !errors.Is(err, context.Canceled) || n > 50000 {
		t.Errorf("cancelled after 10 rows: %d rows, %v", n, err)
	}
}

// TestLiveUnreadable refuses a table with a disabled clustered index, where Microsoft's Export fails; one that
// has no rows too. Other disabled indexes are no matter.
func TestLiveUnreadable(t *testing.T) {
	t.Parallel()
	s := live(t)
	const name = "gosmo_unreadable"
	c := s.session(t, name, "")
	for _, q := range []string{
		"CREATE TABLE dbo.Keyed (i int NOT NULL CONSTRAINT PK_Keyed PRIMARY KEY)", "ALTER INDEX PK_Keyed ON dbo.Keyed DISABLE",
		"CREATE TABLE dbo.Indexed (i int, j int); INSERT dbo.Indexed VALUES (1, 1)", "CREATE CLUSTERED INDEX x ON dbo.Indexed (i)", "ALTER INDEX x ON dbo.Indexed DISABLE",
		"CREATE TABLE dbo.Stored (i int)", "CREATE CLUSTERED COLUMNSTORE INDEX cs ON dbo.Stored", "ALTER INDEX cs ON dbo.Stored DISABLE",
		"CREATE TABLE dbo.Fine (i int NOT NULL PRIMARY KEY, j int)", "CREATE INDEX x ON dbo.Fine (j)", "ALTER INDEX x ON dbo.Fine DISABLE",
		"CREATE VIEW dbo.V WITH SCHEMABINDING AS SELECT i FROM dbo.Fine", "CREATE UNIQUE CLUSTERED INDEX x ON dbo.V (i)", "ALTER INDEX x ON dbo.V DISABLE",
	} {
		if _, err := c.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	var refused *oracle.RefusedError
	if err := s.tool.Export(t.Context(), s.Server, name, filepath.Join(t.TempDir(), "x.bacpac")); !errors.As(err, &refused) || !bytes.Contains([]byte(refused.Output), []byte("is disabled")) {
		t.Errorf("Microsoft's: %v", err)
	}
	db := s.smo.DatabaseRef(name)
	m, _, err := catalog.Read(t.Context(), db, catalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	e, ok := errors.AsType[*NotExportableError](checkExport(t.Context(), db, m, false, 0))
	if !ok {
		t.Fatal("nothing is refused")
	}
	if got, want := of(t, e.Problems), []string{"[dbo].[Indexed]", "[dbo].[Keyed]", "[dbo].[Stored]"}; !slices.Equal(got, want) {
		t.Errorf("%s, want %s", got, want)
	}
}
