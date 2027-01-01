package dac

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosmo/gosmotest"

	"github.com/radix29/gosqlpackage/dac/bcp"
	"github.com/radix29/gosqlpackage/dac/model"
)

// TestReadQuery has each column by name, in the order of the package, with a length that cuts nothing.
func TestReadQuery(t *testing.T) {
	queries := map[string]string{}
	for _, name := range []string{"types", "schema"} {
		_, m := openPackage(t, "testdata/packages/17/"+name+".bacpac")
		x := m.Index()
		for _, e := range m.Elements {
			if e.Type != "SqlTable" {
				continue
			}
			r, err := newTableReader(x, e)
			if err != nil {
				t.Fatal(err)
			}
			queries[e.Name] = r.query
		}
	}
	for table, want := range map[string]string{
		"[dbo].[Sparse]":  "SELECT CONVERT(varbinary(4), [id]), CONVERT(varbinary(max), CONVERT(nvarchar(max), [every])) FROM [dbo].[Sparse]",
		"[dbo].[Aliased]": "SELECT CONVERT(varbinary(4), [id]), CONVERT(varbinary(40), CONVERT(nvarchar(20), [p])), CONVERT(varbinary(40), CONVERT(nvarchar(20), [pn])), CONVERT(varbinary(max), [n]), CONVERT(varbinary(max), [nr]), CONVERT(varbinary(20), [pr]), CONVERT(varbinary(20), [prn]) FROM [dbo].[Aliased]",
		"[dbo].[Heap]":    "SELECT CONVERT(varbinary(4), [a]), CONVERT(varbinary(10), CONVERT(nvarchar(5), [b])) FROM [dbo].[Heap]",
	} {
		if got := queries[table]; got != want {
			t.Errorf("%s:\n%s, want\n%s", table, got, want)
		}
	}
	if !slices.ContainsFunc([]string{queries["[dbo].[Numbers]"]}, func(q string) bool {
		return strings.Contains(q, "[rv]") && !strings.Contains(q, "[c]") && !strings.Contains(q, "[cp]")
	}) {
		t.Errorf("Numbers: %s", queries["[dbo].[Numbers]"])
	}
	for _, n := range []int{4000, 4001} {
		field, _, err := readConversion(bcp.Column{Type: "varchar", Length: n}, "c")
		want := map[int]string{4000: "CONVERT(varbinary(8000), CONVERT(nvarchar(4000), c))", 4001: "CONVERT(varbinary(max), CONVERT(nvarchar(max), c))"}[n]
		if err != nil || field != want {
			t.Errorf("varchar(%d): %s, %v", n, field, err)
		}
	}
	if _, _, err := readConversion(bcp.Column{Type: "cursor"}, "c"); err == nil {
		t.Error("a type that there is not")
	}
}

// The binary forms are those that SQL Server gave.
func TestAppendScalar(t *testing.T) {
	for _, x := range []struct{ typ, from, want string }{
		{"int", "fffffffe", "feffffff"}, {"bit", "01", "01"}, {"tinyint", "ff", "ff"}, {"smallint", "8001", "0180"},
		{"real", "3fc00000", "0000c03f"}, {"money", "ffffffffffffc568", "ffffffff68c5ffff"}, {"smallmoney", "ffffc568", "68c5ffff"},
		{"datetime", "0000b12500cf5941", "25b100004159cf00"}, {"smalldatetime", "b12502f2", "25b1f202"}, {"date", "80460b", "80460b"},
		{"decimal", "050200017d000000", "0502017d000000000000000000000000000000"}, {"numeric", "1400000007000000", "14000007000000000000000000000000000000"},
		{"time", "020e1e45", "c01cfc7669"}, {"datetimeoffset", "039b4e770180460b5901", "b0866e443980460b5901"},
		{"int", "01", ""}, {"decimal", "0502", ""}, {"time", "080e1e45", ""}, {"datetime2", "0000", ""}, {"date", "80460b00", ""},
	} {
		b, _ := hex.DecodeString(x.from)
		got, err := appendScalar([]byte{9}, x.typ, b)
		if x.want == "" {
			if err == nil || len(got) != 1 {
				t.Errorf("%s of %s: % x, %v", x.typ, x.from, got, err)
			}
			continue
		}
		if err != nil || hex.EncodeToString(got[1:]) != x.want {
			t.Errorf("%s of %s: %x, want %s, %v", x.typ, x.from, got[1:], x.want, err)
		}
	}
}

func TestAppendVector(t *testing.T) {
	for from, want := range map[string]string{
		"[1.0000001e+003,1.0000000e-001,-1.0000000e+010][1000.0000610352,0.1000000015,-10000000000.0000000000]": "[1000.00006,0.1,-1E+10]",
		"[1.0000002e-004,0.0000000e+000][0.0001000000,0.0000000000]":                                            "[0.00010000002,0]",
		"[3.4028235e+038,1.5000000e+000]":                                                                       "[3.4028235E+38,1.5]",
		"[1.0000000e-002,1.0000000e-004][0.0100000009,0.0001000001]":                                            "[0.010000001,0.0001]",
		"[1.0e+000][1.0,2.0]": "", "[x]": "", "": "",
	} {
		got, err := appendVector(nil, []byte(from))
		if (err != nil) != (want == "") || bcp.Text(got).String() != want {
			t.Errorf("%s: %s, want %s, %v", from, bcp.Text(got), want, err)
		}
	}
}

func TestAppendVariant(t *testing.T) {
	utf16 := func(s string) []byte {
		b, err := bcp.NewText(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	head := func(precision, scale byte, collation, typ string) []byte {
		b, _ := hex.DecodeString(collation)
		return append(append([]byte{precision, scale}, b...), typ...)
	}
	const none, latin, kazakh, taiwan = "0000000000", "0904d00034", "3f04d00000", "0404d00000"
	for _, x := range []struct {
		b, head, text []byte
		want          string
		lost          bool
	}{
		{[]byte{0, 0, 0, 1}, head(10, 0, none, "int"), nil, "380001000000", false},
		{[]byte{1, 0, 0, 0, 7, 0, 0, 0}, head(1, 0, none, "numeric"), nil, "6c0201000007000000000000000000000000000000", false},
		{[]byte("ab"), head(0, 0, latin, "varchar"), nil, "a7070904d0003402006162", false},
		{[]byte{}, head(0, 0, latin, "varchar"), nil, "a7070904d000340000", false},
		{[]byte("x"), head(0, 0, latin, "varchar"), utf16("é€М"), "a7070904d000340300e9803f", true},
		{[]byte("x"), head(0, 0, kazakh, "char"), utf16("é"), "af073f04d000000200c3a9", false},
		{[]byte("x"), head(0, 0, taiwan, "varchar"), utf16("中"), "a7070404d000000200d6d0", false},
		{[]byte("x"), head(0, 0, kazakh, "varchar"), utf16(strings.Repeat("М", 4001)), "", false},
		{[]byte("x"), head(0, 0, none, "xml"), nil, "", false},
		{[]byte("x"), []byte{1}, nil, "", false},
	} {
		got, lost, err := appendVariant(nil, x.b, x.head, x.text)
		if (err != nil) != (x.want == "") || hex.EncodeToString(got) != x.want || lost != x.lost {
			t.Errorf("%s: %x, want %s, lost %t, %v", x.head, got, x.want, lost, err)
		}
	}
}

func TestUnreadable(t *testing.T) {
	m := &model.Model{Elements: []*model.Element{{Type: "SqlTable", Name: "[dbo].[a]"}, {Type: "SqlTable", Name: "[dbo].[b]"}, {Type: "SqlPrimaryKeyConstraint", Name: "[dbo].[b]"}}}
	got := texts(unreadable(allTables(t, m), map[string]string{"[dbo].[b]": "PK]b", "[dbo].[left_out]": "x"}))
	if want := []string{"[dbo].[b] its rows cannot be read, as its clustered index [PK]]b] is disabled"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// An empty value is not NULL, a value of a row stays when the ones after it need more room, and lost text is counted.
func TestReadRows(t *testing.T) {
	p, m := openPackage(t, "testdata/packages/17/types.bacpac")
	read := func(name string, answer gosmotest.Responder, row func([]bcp.Value) error) (int64, error) {
		t.Helper()
		e, _ := loadTable(t, p, m, name)
		r, err := newTableReader(m.Index(), e)
		if err != nil {
			t.Fatal(err)
		}
		var lost int64
		err = gosmotest.New(t).On(r.query, answer).Server().DatabaseRef("d").InSession(t.Context(), func(ctx context.Context, conn *sql.Conn) error {
			var err error
			lost, err = r.read(ctx, conn, row)
			return err
		})
		return lost, err
	}
	var got []string
	keep := func(row []bcp.Value) error {
		text := ""
		for _, v := range row {
			if v.Null {
				text += "NULL "
				continue
			}
			text += hex.EncodeToString(v.Data) + " "
		}
		got = append(got, text)
		return nil
	}
	one, head := []byte{0, 0, 0, 1}, append([]byte{0, 0, 9, 4, 0xD0, 0, 0x34}, "varchar"...)
	if _, err := read("[dbo].[Heap]", gosmotest.Rows([]any{one, []byte{}}, []any{nil, nil}), keep); err != nil {
		t.Error(err)
	}
	lost, err := read("[dbo].[Variants]", gosmotest.Rows([]any{one, nil, nil, nil, []byte{}, head, nil}, []any{one, []byte("a"), head, nil, []byte("?"), head, []byte{0x1C, 4}}), keep)
	if err != nil || lost != 1 {
		t.Errorf("%d lost, %v", lost, err)
	}
	want := []string{"01000000  ", "NULL NULL ", "01000000 NULL a7070904d000340000 ", "01000000 a7070904d00034010061 a7070904d0003401003f "}
	if !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}

	broken := errors.New("broken")
	if _, err := read("[dbo].[Heap]", gosmotest.Fail(broken), keep); !errors.Is(err, broken) || !strings.Contains(err.Error(), "[dbo].[Heap]") {
		t.Errorf("no answer: %v", err)
	}
	if _, err := read("[dbo].[Heap]", gosmotest.Rows([]any{one, nil}, []any{one, nil}), func([]bcp.Value) error { return broken }); !errors.Is(err, broken) {
		t.Errorf("a row that is not taken: %v", err)
	}
	if _, err := read("[dbo].[Heap]", gosmotest.Rows([]any{[]byte{1}, nil}), keep); err == nil || !strings.Contains(err.Error(), "column [a]") {
		t.Errorf("a short int: %v", err)
	}
}
