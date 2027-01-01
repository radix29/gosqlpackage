package dac

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/bcp"
	"github.com/radix29/gosqlpackage/dac/internal/catalog"
	"github.com/radix29/gosqlpackage/dac/model"
)

// tableReader reads the rows of one table as the values of its data files. read can be used
// concurrently.
//
// The server converts every column to binary. The driver's own values are text for a decimal and
// a Go string for an nvarchar, which loses half a surrogate pair. Converting costs nothing worth
// the name for any type, and takes half the time for a decimal (docs/format.md § Reading rows with go-mssqldb).
type tableReader struct {
	schema, table string
	name          string // of both, quoted
	layout        *bcp.Layout
	query         string
	columns       []readColumn
}

// readColumn is a column of the table, and what the query has for it.
type readColumn struct {
	bcp.Column
	// put appends the value that the package has to dst, and the query gives it as b, which is
	// not NULL; nil when they are the same.
	put func(dst, b []byte) ([]byte, error)
}

// The query has three columns for a sql_variant: its bytes; what it is (variantHead); and, when its text
// is to be in another code page than it is in, that as UTF-16.
const variantFields = 3

func newTableReader(x *model.Index, table *model.Element) (*tableReader, error) {
	fail := func(err error) (*tableReader, error) { return nil, fmt.Errorf("dac: read %s: %w", table.Name, err) }
	name, err := model.SplitName(table.Name)
	if err == nil && len(name) != 2 {
		err = fmt.Errorf("%w: table name %q", model.ErrFormat, table.Name)
	}
	if err != nil {
		return fail(err)
	}
	view, err := model.View[model.Table](table)
	if err != nil {
		return fail(err)
	}
	columns, err := dataColumns(x, table)
	if err != nil {
		return fail(err)
	}
	r := &tableReader{schema: name[0], table: name[1], name: gosmo.QualifiedName(name[0], name[1])}
	if r.layout, err = bcp.NewLayout(columns); err != nil {
		return fail(err)
	}
	halves := map[string]bool{} // the vectors of float16
	for _, e := range view.Columns {
		if e.Type != "SqlSimpleColumn" {
			continue
		}
		c, err := model.View[model.Column](e)
		if err != nil {
			return fail(err)
		}
		if name, err := model.SplitName(e.Name); err == nil && c.TypeSpecifier.BaseType == model.VectorFloat16 {
			halves[name[len(name)-1]] = true
		}
	}
	var fields []string
	for _, c := range columns {
		quoted := gosmo.QuoteName(c.Name)
		if (view.IsNode || view.IsEdge) && slices.Contains([]string{"$node_id", "$edge_id", "$from_id", "$to_id"}, c.Name) {
			quoted = c.Name // not found in brackets
		}
		if c.Type == "sql_variant" {
			fields = append(fields, variantSelect(quoted)...)
			r.columns = append(r.columns, readColumn{Column: c})
			continue
		}
		if halves[c.Name] {
			c.Type = "json" // the text that the server makes of it is exact, and Microsoft's Export has it too
		}
		field, put, err := readConversion(c, quoted)
		if err != nil {
			return fail(fmt.Errorf("column %s: %w", quoted, err))
		}
		fields = append(fields, field)
		r.columns = append(r.columns, readColumn{c, put})
	}
	r.query = "SELECT " + strings.Join(fields, ", ") + " FROM " + r.name
	return r, nil
}

// readConversion is the expression that gives a column as binary, and the way from there to the value in
// the package. A varbinary of a length is used where one does: with (max) a row of four
// short columns takes four times as long. CONVERT cuts what is too long without a word, so each
// length here is the most that the type can have.
func readConversion(c bcp.Column, name string) (string, func(dst, b []byte) ([]byte, error), error) {
	typ := c.Type
	if typ == "float" && c.Precision > 0 && c.Precision <= 24 {
		typ = "real"
	}
	to := func(binary string) string { return "CONVERT(" + binary + ", " + name + ")" }
	// text is the conversion of text with at most n characters, 0 when there is no such limit.
	text := func(x string, n int) string {
		if n < 1 || n > 4000 {
			return "CONVERT(varbinary(max), " + x + ")"
		}
		return "CONVERT(varbinary(" + strconv.Itoa(2*n) + "), " + x + ")"
	}
	n := c.Length
	if c.IsMax {
		n = 0
	}
	switch typ {
	case "char", "varchar":
		// In no code page has a character fewer bytes than it has UTF-16 units.
		unicode := "nvarchar(max)"
		if n > 0 && n <= 4000 {
			unicode = "nvarchar(" + strconv.Itoa(n) + ")"
		}
		field := text("CONVERT("+unicode+", "+name+")", n)
		if typ == "char" && !c.Nullable {
			return field, padded(2 * n), nil
		}
		return field, nil, nil
	case "nchar", "nvarchar":
		return text(name, n), nil, nil
	case "sysname":
		return text(name, 128), nil, nil
	case "vector":
		return "CONVERT(varbinary(max), CONVERT(varchar(max), " + name + ") + CASE WHEN VECTOR_NORM(" + name + ", 'norminf') < 1E28 THEN CONVERT(varchar(max), CONVERT(json, " + name + ")) ELSE '' END)", appendVector, nil
	case "text", "ntext", "xml", "json":
		return text("CONVERT(nvarchar(max), "+name+")", 0), nil, nil
	case "binary", "varbinary", "image", "rowversion", "timestamp":
		return name, nil, nil
	case "hierarchyid":
		return to("varbinary(892)"), nil, nil
	case "geometry", "geography":
		return to("varbinary(max)"), nil, nil
	}
	size, ok := binarySizes[typ]
	if !ok {
		return "", nil, fmt.Errorf("unknown type %q", c.Type)
	}
	return to("varbinary(" + strconv.Itoa(size) + ")"), func(dst, b []byte) ([]byte, error) { return appendScalar(dst, typ, b) }, nil
}

// binarySizes is the most bytes that CONVERT to varbinary gives for a type.
var binarySizes = map[string]int{
	"tinyint": 1, "smallint": 2, "int": 4, "bigint": 8, "bit": 1, "real": 4, "float": 8, "money": 8, "smallmoney": 4,
	"decimal": 20, "numeric": 20, "uniqueidentifier": 16, "datetime": 8, "smalldatetime": 4,
	"date": 3, "time": 6, "datetime2": 9, "datetimeoffset": 11,
}

// reversed is the bytes of a number in the values that have the high byte first; a type with two
// numbers has them in the same order.
var reversed = map[string]int{
	"smallint": 2, "int": 4, "bigint": 8, "real": 4, "float": 8, "money": 4, "smallmoney": 4, "datetime": 4, "smalldatetime": 2,
}

// appendScalar appends the value that the package has for b, which is what CONVERT to varbinary gives for a
// value of the type. A decimal begins with its precision and scale.
func appendScalar(dst []byte, typ string, b []byte) ([]byte, error) {
	bad := func() ([]byte, error) { return dst, fmt.Errorf("a %s of % x", typ, b) }
	switch typ {
	case "decimal", "numeric": // precision, scale, 0, sign, and as many digits as there have to be
		if len(b) < 8 || len(b) > 20 {
			return bad()
		}
		dst = append(append(dst, b[0], b[1]), b[3:]...)
		return append(dst, make([]byte, 20-len(b))...), nil
	case "time", "datetime2", "datetimeoffset": // the scale, the time in its units, and the rest
		rest := map[string]int{"time": 0, "datetime2": 3, "datetimeoffset": 5}[typ]
		n := len(b) - 1 - rest
		if n < 3 || n > 5 || b[0] > 7 {
			return bad()
		}
		var p [8]byte
		copy(p[:], b[1:1+n])
		ticks := binary.LittleEndian.Uint64(p[:])
		for range 7 - b[0] {
			ticks *= 10
		}
		binary.LittleEndian.PutUint64(p[:], ticks)
		return append(append(dst, p[:5]...), b[1+n:]...), nil
	}
	if len(b) != binarySizes[typ] {
		return bad()
	}
	start := len(dst)
	dst = append(dst, b...)
	if n := reversed[typ]; n > 0 {
		for part := range slices.Chunk(dst[start:], n) {
			slices.Reverse(part)
		}
	}
	return dst, nil
}

// appendVector appends the text that the package has for a vector. The server converts one to text only, and
// in none with all the digits of a float32: as such it has 8 of them, as JSON 10 behind the point.
// b has one after the other, the second not when a number is 1E28 or more: the server cannot write it so. From 0.001
// on the second gives every float32 back. The first can give the neighbour, as from 0.0001 to 0.00012, and
// has to do for the smaller ones until the driver reads a vector (docs/open-threads.md).
func appendVector(dst, b []byte) ([]byte, error) {
	digits, places, both := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(string(b), "["), "]"), "][")
	a, c := strings.Split(digits, ","), strings.Split(places, ",")
	if both && len(a) != len(c) {
		return dst, fmt.Errorf("a vector of %d and %d numbers", len(a), len(c))
	}
	text := []byte{'['}
	for i := range a {
		if i > 0 {
			text = append(text, ',')
		}
		x, err := strconv.ParseFloat(a[i], 32)
		if err != nil {
			return dst, fmt.Errorf("a vector with the number %q", a[i])
		}
		number := a[i]
		if both && math.Abs(x) >= 0.001 {
			number = c[i]
		}
		if number, err = catalog.Float(number, 32); err != nil {
			return dst, err
		}
		text = append(text, number...)
	}
	for _, x := range append(text, ']') {
		dst = append(dst, x, 0)
	}
	return dst, nil
}

// padded fills a char up to size bytes: in a double-byte code page or UTF-8 it has
// fewer characters than the column has bytes, and the package has as many.
func padded(size int) func(dst, b []byte) ([]byte, error) {
	return func(dst, b []byte) ([]byte, error) {
		dst = append(dst, b...)
		for n := len(b); n < size; n += 2 {
			dst = append(dst, ' ', 0)
		}
		return dst, nil
	}
}

// variantSelect is the fields for a sql_variant.
func variantSelect(name string) []string {
	property := func(p string) string { return "SQL_VARIANT_PROPERTY(" + name + ", '" + p + "')" }
	number := func(p string) string {
		return "ISNULL(CONVERT(binary(1), CONVERT(tinyint, " + property(p) + ")), 0x00)"
	}
	typ := "CONVERT(varchar(30), " + property("BaseType") + ")"
	collation := func(p string) string {
		return "COLLATIONPROPERTY(CONVERT(nvarchar(128), " + property("Collation") + "), '" + p + "')"
	}
	page, locale := "CONVERT(int, "+collation("CodePage")+")", "CONVERT(int, "+collation("LCID")+") & 0xFFFF"
	// TDSCollation is not documented; the server's own sp_tablecollations_100 uses it.
	return []string{
		"CONVERT(varbinary(8000), " + name + ")",
		number("Precision") + " + " + number("Scale") + " + ISNULL(CONVERT(binary(5), " + collation("TDSCollation") + "), 0x0000000000) + CONVERT(varbinary(30), " + typ + ")",
		"CASE WHEN " + typ + " IN ('char', 'varchar') AND " + page + " <> 65001 AND (" + page + " = 950 OR " + locale + " IN (1079, 1087, 2092, 3098, 8218) OR " +
			locale + " IN (1033, 1035) AND " + page + " <> 1252) THEN CONVERT(varbinary(max), CONVERT(nvarchar(max), " + name + ")) END",
	}
}

// variantPage is the code page in which the package has the text of a char or varchar whose collation has the
// locale, for those that variantSelect gives as UTF-16: not that of the collation, as Microsoft's Import reads
// it in that of the locale (docs/format.md § Values). staging.collation has the other way.
func variantPage(locale int64) int {
	switch locale & 0xFFFF {
	case 1079, 1087: // Georgian and Kazakh, as Microsoft's Export writes them on Linux
		return 65001
	case 1028, 3076, 5124: // traditional Chinese
		return 936
	}
	return 1252
}

// appendVariant appends the value that the package has for a sql_variant. lost is that its text
// has characters that the package cannot have.
func appendVariant(dst, b, head, text []byte) (out []byte, lost bool, err error) {
	if len(head) < 8 {
		return dst, false, fmt.Errorf("a sql_variant of % x", head)
	}
	v := bcp.Variant{Type: string(head[7:]), Collation: [5]byte(head[2:7])}
	switch v.Type {
	case "decimal", "numeric", "time", "datetime2", "datetimeoffset":
		v.Precision, v.Scale = int(head[0]), int(head[1])
	}
	switch v.Type {
	case "char", "varchar":
		if text != nil {
			if b, lost, err = encodeText(bcp.Text(text).String(), variantPage(localeOf(v.Collation))); err != nil {
				return dst, false, err
			}
		}
		v.MaxLength = len(b)
	case "nchar", "nvarchar", "binary", "varbinary":
		v.MaxLength = len(b)
	default:
		if binarySizes[v.Type] == 0 {
			return dst, false, fmt.Errorf("a sql_variant of type %q", v.Type)
		}
		if b, err = appendScalar(nil, v.Type, b); err != nil {
			return dst, false, err
		}
		if v.Type == "decimal" || v.Type == "numeric" {
			b = b[2:]
		}
	}
	dst, err = v.AppendData(dst, b)
	return dst, lost, err
}

// encodeText gives s in a code page, with a question mark for each character that it does not have.
func encodeText(s string, page int) ([]byte, bool, error) {
	if page == 65001 {
		return []byte(s), false, nil
	}
	e, ok := gosmo.CodePageEncoding(page)
	if !ok {
		return nil, false, fmt.Errorf("no code page %d", page)
	}
	encoder := e.NewEncoder()
	if b, err := encoder.Bytes([]byte(s)); err == nil {
		return b, false, nil
	}
	var out []byte
	for _, r := range s {
		b, err := encoder.Bytes(utf8.AppendRune(nil, r))
		if err != nil {
			b = []byte{'?'}
		}
		out = append(out, b...)
	}
	return out, true, nil
}

// read gives every row of the table to row, whose values are there only until it returns. lost is the number
// of values of a sql_variant that lost characters, as they do with Microsoft's Export.
func (r *tableReader) read(ctx context.Context, conn *sql.Conn, row func([]bcp.Value) error) (lost int64, err error) {
	fail := func(err error) (int64, error) { return lost, fmt.Errorf("dac: read %s: %w", r.name, err) }
	rows, err := conn.QueryContext(ctx, r.query)
	if err != nil {
		return fail(err)
	}
	defer rows.Close()
	n := len(r.columns)
	for _, c := range r.columns {
		if c.Type == "sql_variant" {
			n += variantFields - 1
		}
	}
	fields, dest := make([]sql.RawBytes, n), make([]any, n)
	for i := range fields {
		dest[i] = &fields[i]
	}
	values := make([]bcp.Value, len(r.columns))
	var buf []byte // of the row; when it moves, the values before stay in the old one
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return fail(err)
		}
		buf = buf[:0]
		f := fields
		for i := range r.columns {
			c := &r.columns[i]
			b, start, take := f[0], len(buf), 1
			null := b == nil
			var err error
			switch {
			case c.Type == "sql_variant":
				take = variantFields
				if !null {
					var less bool
					if buf, less, err = appendVariant(buf, b, f[1], f[2]); less {
						lost++
					}
					b = sql.RawBytes(buf[start:])
				}
			case !null && c.put != nil:
				buf, err = c.put(buf, b)
				b = sql.RawBytes(buf[start:])
			}
			if err != nil {
				return fail(fmt.Errorf("column %s: %w", gosmo.QuoteName(c.Name), err))
			}
			values[i] = bcp.Value{Null: null, Data: b}
			f = f[take:]
		}
		if err := row(values); err != nil {
			return fail(err)
		}
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}
	return lost, nil
}
