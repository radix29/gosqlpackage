package dac

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/bcp"
	"github.com/radix29/gosqlpackage/dac/model"
)

// staging loads a table that a bulk load cannot fill. The rows of a file go into a
// temporary table, whose columns the driver sends without loss, and from there with
// INSERT … SELECT into the table; all of it is one transaction.
//
// Unlike a bulk load, an INSERT checks the constraints, and the rows that a foreign key
// needs may not be there yet. So they are switched off from prepare to finish.
type staging struct {
	target   string // the table, quoted
	inMemory bool   // a memory-optimized table: it has no locks, and refuses the hint for one
	identity bool
	columns  []stageColumn
	kinds    int // the most different kinds of sql_variant in one INSERT
	switched string

	mu         sync.Mutex
	collations map[[5]byte]stageCollation // found so far
}

// stageColumn is a loaded column of the table, and what it has in the temporary one.
type stageColumn struct {
	into    string // in the INSERT, quoted
	name    string // in the temporary table; a sql_variant has three, with a suffix each
	typ     string // empty for a sql_variant
	convert func(v any) any
}

const (
	stageTable = "#gosqlpackage_stage"

	// A sql_variant takes the type of an expression, so the INSERT has a branch for each
	// kind of value. The time to compile it grows faster than their number: on 2016 and
	// 2025, 0.07 s for 500 and 1.4 s for 4000. As every length of a string is a kind of
	// its own, a file can have thousands; it goes in several INSERTs then.
	stageKinds = 500
)

// needsStaging reports whether a bulk load would fail, or lose data: go-mssqldb panics
// on a sql_variant, and has the server read the text of a varchar in the code page of the
// database, whatever that of the column.
func needsStaging(columns []gosmo.BulkColumn) bool {
	return slices.ContainsFunc(columns, func(c gosmo.BulkColumn) bool {
		switch c.Type {
		case "sql_variant":
			return true
		case "char", "varchar", "text":
			// Text for a UTF-8 column travels as UTF-16.
			_, err := c.Converter() // fails for a code page that gosmo does not know
			return err != nil || c.CodePage != 65001 && c.CodePage != c.DatabaseCodePage
		}
		return false
	})
}

// newStaging prepares the way through a temporary table. columns are those of the model
// that are loaded, and server the same ones as the server has them.
func newStaging(target string, columns []bcp.Column, server []gosmo.BulkColumn, identity bool) *staging {
	s := &staging{target: target, identity: identity, kinds: stageKinds, collations: map[[5]byte]stageCollation{}}
	for i, c := range columns {
		x := stageColumn{into: gosmo.QuoteName(c.Name), name: "c" + strconv.Itoa(i)}
		switch c.Name {
		case "$node_id", "$edge_id", "$from_id", "$to_id":
			x.into = c.Name // refused in brackets
		}
		x.typ, x.convert = stageType(c.Type, server[i])
		s.columns = append(s.columns, x)
	}
	return s
}

// stageType is the type that a column has in the temporary table, and how its values go
// there. typ is that of the model: the server does not name a CLR type.
func stageType(typ string, c gosmo.BulkColumn) (string, func(v any) any) {
	length := func() string {
		if c.Length < 1 || c.Length > 4000 && c.Type != "binary" && c.Type != "varbinary" {
			return "(max)"
		}
		return "(" + strconv.Itoa(c.Length) + ")"
	}
	switch typ {
	case "sql_variant":
		return "", nil
	case "char":
		// It has as many characters as the column has bytes, so too many spaces in a
		// double-byte code page.
		return "nvarchar" + length(), func(v any) any {
			b := []byte(v.(bcp.Text))
			for bytes.HasSuffix(b, []byte{' ', 0}) {
				b = b[:len(b)-2]
			}
			return b
		}
	case "varchar", "nchar", "nvarchar", "sysname":
		return "nvarchar" + length(), textBytes
	case "text", "ntext", "json", "vector":
		return "nvarchar(max)", textBytes
	case "image":
		return "varbinary(max)", nil
	case "binary", "varbinary":
		return typ + length(), nil
	case "decimal", "numeric":
		typ += fmt.Sprintf("(%d,%d)", c.Precision, c.Scale)
		return typ, loadConversion("decimal")
	case "time", "datetime2", "datetimeoffset":
		return fmt.Sprintf("%s(%d)", typ, c.Scale), loadConversion(typ)
	}
	return typ, loadConversion(typ)
}

// textBytes sends text as its UTF-16 bytes: half a surrogate pair would not survive a
// string.
func textBytes(v any) any { return []byte(v.(bcp.Text)) }

// prepare switches off the constraints of the table that are on, until finish.
func (s *staging) prepare(ctx context.Context, conn *sql.Conn) error {
	rows, err := conn.QueryContext(ctx, `SELECT name FROM sys.objects
WHERE parent_object_id = OBJECT_ID(@p1) AND type IN ('C', 'F', 'EC') AND OBJECTPROPERTY(object_id, 'CnstIsDisabled') = 0
ORDER BY name`, s.target)
	if err != nil {
		return fmt.Errorf("read its constraints: %w", err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return fmt.Errorf("read its constraints: %w", err)
		}
		names = append(names, gosmo.QuoteName(name))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read its constraints: %w", err)
	}
	if len(names) == 0 {
		return nil
	}
	list := strings.Join(names, ", ")
	if _, err := conn.ExecContext(ctx, "ALTER TABLE "+s.target+" NOCHECK CONSTRAINT "+list); err != nil {
		return fmt.Errorf("switch off its constraints: %w", err)
	}
	s.switched = list
	return nil
}

// finish switches the constraints on again, without a check of the rows: they are not
// trusted then, as after a bulk load.
func (s *staging) finish(ctx context.Context, conn *sql.Conn) error {
	if s.switched == "" {
		return nil
	}
	if _, err := conn.ExecContext(ctx, "ALTER TABLE "+s.target+" WITH NOCHECK CHECK CONSTRAINT "+s.switched); err != nil {
		return fmt.Errorf("switch on its constraints: %w", err)
	}
	s.switched = ""
	return nil
}

// stageRow is a row for the temporary table. It counts the kinds of sql_variant of the
// rows since the last reset, and refuses the row with which there would be too many.
type stageRow struct {
	s      *staging
	kinds  []variantKind       // the number of one is its index
	of     map[int][]int       // by column, the numbers of its kinds
	number map[variantKind]int // of a kind
	seen   map[[2]int]bool     // column and number
	values []any               // of the temporary table
}

func (s *staging) newRow() *stageRow {
	r := &stageRow{s: s}
	r.reset()
	return r
}

func (r *stageRow) reset() {
	r.kinds, r.of, r.number, r.seen = nil, map[int][]int{}, map[variantKind]int{}, map[[2]int]bool{}
}

// set takes the values of a row of the table. false is a row for the next INSERT.
func (r *stageRow) set(row []any) (bool, error) {
	r.values = r.values[:0]
	type use struct {
		column int
		kind   variantKind
	}
	var added []use
	for i, v := range row {
		c := &r.s.columns[i]
		switch {
		case c.typ == "" && v == nil:
			r.values = append(r.values, nil, nil, nil)
		case c.typ == "":
			x := v.(bcp.Variant)
			kind := variantKind{x.Type, x.Precision, x.Scale, x.MaxLength, x.Collation, false}
			data, float, err := variantData(x)
			if b, ok := data.([]byte); ok && isUTF8(x, b) {
				kind.utf16 = true
				data, err = utf16Bytes(string(b))
			}
			if err != nil {
				return false, err
			}
			n, ok := r.number[kind]
			if !ok || !r.seen[[2]int{i, n}] {
				added = append(added, use{i, kind})
			}
			r.values = append(r.values, kind, data, float)
		case v != nil && c.convert != nil:
			r.values = append(r.values, c.convert(v))
		default:
			r.values = append(r.values, v)
		}
	}
	if len(r.seen) > 0 && len(r.seen)+len(added) > r.s.kinds {
		return false, nil
	}
	for _, u := range added {
		n, ok := r.number[u.kind]
		if !ok {
			n = len(r.kinds)
			r.number[u.kind] = n
			r.kinds = append(r.kinds, u.kind)
		}
		r.seen[[2]int{u.column, n}] = true
		r.of[u.column] = append(r.of[u.column], n)
	}
	for i, v := range r.values {
		if kind, ok := v.(variantKind); ok {
			r.values[i] = r.number[kind]
		}
	}
	return true, nil
}

// load puts the rows that next gives into the table, on a session of its own, and gives
// the number of rows read and of those the server took. With an error none is there.
func (s *staging) load(ctx context.Context, conn *sql.Conn, next func() ([]any, error)) (sent, taken int64, err error) {
	defer func() {
		if err != nil {
			gosmo.DiscardConn(conn) // and with it the transaction
		}
	}()
	exec := func(q string) (int64, error) {
		r, err := conn.ExecContext(ctx, q)
		if err != nil {
			return 0, err
		}
		return r.RowsAffected()
	}
	var definitions, names []string
	for _, c := range s.columns {
		if c.typ == "" {
			definitions = append(definitions, c.name+"k int NULL", c.name+"b varbinary(8000) NULL", c.name+"f float NULL")
			names = append(names, c.name+"k", c.name+"b", c.name+"f")
			continue
		}
		definitions, names = append(definitions, c.name+" "+c.typ+" NULL"), append(names, c.name)
	}
	if _, err := exec("BEGIN TRANSACTION"); err != nil {
		return 0, 0, err
	}
	if _, err := exec("CREATE TABLE " + stageTable + " (" + strings.Join(definitions, ", ") + ")"); err != nil {
		return 0, 0, fmt.Errorf("create the staging table: %w", err)
	}
	bulk := gosmo.BulkCopy{Table: stageTable, Columns: names, Options: gosmo.BulkOptions{KeepNulls: true, TableLock: true}}
	if s.identity {
		if _, err := exec("SET IDENTITY_INSERT " + s.target + " ON"); err != nil {
			return 0, 0, err
		}
	}

	row := s.newRow()
	values, err := next()
	for err == nil {
		row.reset()
		n, loadErr := gosmo.BulkInsertOn(ctx, conn, bulk, func(yield func([]any, error) bool) {
			for ; err == nil; values, err = next() {
				var fits bool
				if fits, err = row.set(values); err != nil {
					break
				}
				if !fits || !yield(row.values, nil) {
					return
				}
				sent++
			}
			if err != io.EOF {
				yield(nil, err)
			}
		})
		if loadErr != nil {
			return 0, 0, loadErr
		}
		insert, insertErr := s.insert(ctx, conn, row)
		if insertErr != nil {
			return 0, 0, insertErr
		}
		took, insertErr := exec(insert)
		if insertErr != nil {
			return 0, 0, fmt.Errorf("insert %d rows from the staging table: %w", n, insertErr)
		}
		taken += took
		if _, err := exec("TRUNCATE TABLE " + stageTable); err != nil {
			return 0, 0, err
		}
	}
	if err != io.EOF {
		return 0, 0, err
	}
	if s.identity {
		if _, err := exec("SET IDENTITY_INSERT " + s.target + " OFF"); err != nil {
			return 0, 0, err
		}
	}
	if _, err := exec("DROP TABLE " + stageTable); err != nil {
		return 0, 0, err
	}
	if _, err := exec("COMMIT TRANSACTION"); err != nil {
		return 0, 0, fmt.Errorf("commit: %w", err)
	}
	return sent, taken, nil
}

// loadDefaults is load for a table that has only rowversion columns, which the server
// fills: all that is loaded is the number of rows.
func (s *staging) loadDefaults(ctx context.Context, conn *sql.Conn, next func() ([]any, error)) (sent, taken int64, err error) {
	for _, err = next(); err == nil; _, err = next() {
		sent++
	}
	if err != io.EOF || sent == 0 {
		if err == io.EOF {
			err = nil
		}
		return 0, 0, err
	}
	// INSERT … SELECT cannot give a row without a value.
	r, err := conn.ExecContext(ctx, "MERGE "+s.target+` USING (
SELECT TOP (@p1) 1 AS x FROM sys.all_columns a CROSS JOIN sys.all_columns b CROSS JOIN sys.all_columns c) s ON 1 = 0
WHEN NOT MATCHED THEN INSERT DEFAULT VALUES;`, sent)
	if err != nil {
		return 0, 0, err
	}
	taken, err = r.RowsAffected()
	return sent, taken, err
}

// insert is the statement that moves the rows of the temporary table. It locks the table,
// so that of two at the same time one waits, where locks of rows could end in a deadlock.
func (s *staging) insert(ctx context.Context, conn *sql.Conn, row *stageRow) (string, error) {
	var into, from []string
	for i, sc := range s.columns {
		column := sc.name
		into = append(into, sc.into)
		if sc.typ != "" {
			from = append(from, column)
			continue
		}
		numbers := row.of[i]
		if len(numbers) == 0 {
			from = append(from, "NULL")
			continue
		}
		// Nested, as SQL Server takes the branches of a long CASE one inside the other.
		var b strings.Builder
		b.WriteString("CASE")
		for part := range slices.Chunk(slices.Sorted(slices.Values(numbers)), 100) {
			fmt.Fprintf(&b, " WHEN %sk <= %d THEN CASE %sk", column, part[len(part)-1], column)
			for _, n := range part {
				var c stageCollation
				if k := row.kinds[n]; k.isText() {
					var err error
					if c, err = s.collation(ctx, conn, k.collation); err != nil {
						return "", err
					}
				}
				fmt.Fprintf(&b, " WHEN %d THEN CONVERT(sql_variant, %s)", n, row.kinds[n].expression(column, c))
			}
			b.WriteString(" END")
		}
		b.WriteString(" END")
		from = append(from, b.String())
	}
	hint := " WITH (TABLOCKX)"
	if s.inMemory {
		hint = ""
	}
	return "INSERT " + s.target + hint + " (" + strings.Join(into, ", ") + ") SELECT " + strings.Join(from, ", ") + " FROM " + stageTable, nil
}

// stageCollation is a collation of text in a sql_variant.
type stageCollation struct {
	name string
	// bytes is one in whose code page the package has the bytes of a char or varchar.
	bytes string
}

// collationQuery finds the name of a collation by the bytes that the protocol has for it,
// @p2, among those of the locale @p1. Only the columns of a table show these bytes. Some
// have the same, as with and without _SC: the one of the database comes first, then the
// shortest name. The others are its code page, and a Windows collation of the locale with
// the code page of that one; NULL when there is none.
const collationQuery = `DECLARE @q nvarchar(max) = N'CREATE TABLE #c (' + STUFF((
SELECT N', c' + CONVERT(nvarchar(9), n) + N' nvarchar(1) COLLATE ' + name FROM (
	SELECT name, ROW_NUMBER() OVER (ORDER BY CASE WHEN name COLLATE Latin1_General_BIN = CONVERT(nvarchar(128), DATABASEPROPERTYEX(DB_NAME(), 'Collation')) THEN 0 ELSE 1 END, LEN(name), name) n
	FROM sys.fn_helpcollations() WHERE CONVERT(int, COLLATIONPROPERTY(name, 'LCID')) = @p1) x
ORDER BY n FOR XML PATH('')), 1, 2, N'') + N');
SELECT TOP (1) c.collation, CONVERT(int, COLLATIONPROPERTY(c.collation, ''CodePage'')), w.name, w.page
FROM tempdb.sys.syscolumns c LEFT JOIN (
	SELECT TOP (1) name, CONVERT(int, COLLATIONPROPERTY(name, ''CodePage'')) page FROM sys.fn_helpcollations()
	WHERE CONVERT(int, COLLATIONPROPERTY(name, ''LCID'')) = @lcid AND CONVERT(int, COLLATIONPROPERTY(name, ''CodePage'')) NOT IN (0, 65001) AND name NOT LIKE ''SQL[_]%''
	ORDER BY LEN(name), name) w ON 1 = 1
WHERE c.id = OBJECT_ID(N''tempdb..#c'') AND c.tdscollation = @tds ORDER BY c.colid';
EXEC sp_executesql @q, N'@tds binary(5), @lcid int', @p2, @p1`

func (s *staging) collation(ctx context.Context, conn *sql.Conn, tds [5]byte) (stageCollation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.collations[tds]; ok {
		return c, nil
	}
	var c stageCollation
	var page int
	var windows sql.NullString
	var windowsPage sql.NullInt64
	lcid := localeOf(tds)
	switch err := conn.QueryRowContext(ctx, collationQuery, lcid, tds[:]).Scan(&c.name, &page, &windows, &windowsPage); {
	case err == sql.ErrNoRows:
		return c, fmt.Errorf("the server does not have the collation % X of a sql_variant", tds)
	case err != nil:
		return c, fmt.Errorf("find the collation of a sql_variant: %w", err)
	}
	// Microsoft's Export writes the text in the Windows code page of the locale, not in that
	// of the collation (docs/format.md § Values).
	c.bytes = c.name
	switch {
	case page == 65001: // its Export fails on these
	case lcid&0x3FF == 4 && page == 950:
		c.bytes = "Chinese_PRC_BIN"
	case lcid == 2092 || lcid == 3098 || lcid == 8218: // Cyrillic of Azeri, Serbian and Bosnian
		c.bytes = "Latin1_General_BIN"
	case !windows.Valid:
		c.bytes = "Latin1_General_BIN"
	case int64(page) != windowsPage.Int64:
		c.bytes = windows.String
	}
	s.collations[tds] = c
	return c, nil
}

// localeOf is the LCID in the bytes of a collation.
func localeOf(tds [5]byte) int64 { return int64(tds[0]) | int64(tds[1])<<8 | int64(tds[2]&0xF)<<16 }

// isUTF8 reports whether the bytes of a char or varchar are UTF-8: for Kazakh and Georgian,
// Microsoft's Export writes that on Linux, and the code page of the machine on Windows.
func isUTF8(v bcp.Variant, data []byte) bool {
	if v.Type != "char" && v.Type != "varchar" {
		return false
	}
	switch localeOf(v.Collation) & 0xFFFF {
	case 1087, 1079:
		return utf8.Valid(data) && slices.ContainsFunc(data, func(b byte) bool { return b >= utf8.RuneSelf })
	}
	return false
}

// variantKind is the type of a value in a sql_variant.
type variantKind struct {
	name             string
	precision, scale int
	length           int // in bytes
	collation        [5]byte
	utf16            bool // a char or varchar whose data is UTF-16
}

func (k variantKind) isText() bool {
	switch k.name {
	case "char", "varchar", "nchar", "nvarchar":
		return true
	}
	return false
}

// expression is what makes a value of the kind of the columns of the temporary table that
// begin with column.
func (k variantKind) expression(column string, c stageCollation) string {
	typ, data := k.name, column+"b"
	switch k.name {
	case "float", "real":
		// Not from text: SQL Server gives another float for one in some 10,000, even with
		// all 17 digits.
		return "CONVERT(" + typ + ", " + column + "f)"
	case "char", "varchar":
		// CONVERT would take the bytes for text in the code page of the database, ISNULL
		// takes them for text in that of its first argument.
		n := max(k.length, 1)
		if k.utf16 {
			return fmt.Sprintf("CONVERT(%s(%d), CONVERT(nvarchar(4000), %s) COLLATE %s)", typ, n, data, c.name)
		}
		x := fmt.Sprintf("ISNULL(CONVERT(%s(%d), NULL) COLLATE %s, %s)", typ, n, c.bytes, data)
		if c.bytes != c.name {
			x += " COLLATE " + c.name
		}
		return x
	case "nchar", "nvarchar":
		return fmt.Sprintf("CONVERT(%s(%d), %s) COLLATE %s", typ, max(k.length/2, 1), data, c.name)
	case "binary", "varbinary":
		return fmt.Sprintf("CONVERT(%s(%d), %s)", typ, max(k.length, 1), data)
	case "decimal", "numeric":
		typ += fmt.Sprintf("(%d,%d)", k.precision, k.scale)
	case "time", "datetime2", "datetimeoffset":
		typ += fmt.Sprintf("(%d)", k.scale)
	}
	return "CONVERT(" + typ + ", CONVERT(nvarchar(100), " + data + "))"
}

// variantData is a value for the temporary table: a float for float and real, else bytes,
// those of text and binary types as they are and of all others the value as UTF-16 text.
func variantData(v bcp.Variant) (data, float any, err error) {
	text := ""
	switch x := v.Value.(type) {
	case []byte: // char, varchar, binary, varbinary
		return x, nil, nil
	case bcp.Text:
		return []byte(x), nil, nil
	case float64:
		return nil, x, nil
	case float32:
		return nil, float64(x), nil
	case int64:
		text = strconv.FormatInt(x, 10)
	case bool:
		text = "0"
		if x {
			text = "1"
		}
	case fmt.Stringer:
		switch x := x.(type) {
		case time.Time:
			switch v.Type {
			case "date":
				text = x.Format("2006-01-02")
			case "datetime":
				text = x.Format("2006-01-02T15:04:05.000")
			case "smalldatetime":
				text = x.Format("2006-01-02T15:04:05")
			case "datetimeoffset":
				text = x.Format("2006-01-02T15:04:05.0000000-07:00")
			default:
				text = x.Format("2006-01-02T15:04:05.0000000")
			}
		case time.Duration:
			text = time.Time{}.Add(x).Format("15:04:05.0000000")
		default: // Money, Decimal, GUID
			text = x.String()
		}
	default:
		return nil, nil, fmt.Errorf("%w: a %T in a sql_variant of type %s", bcp.ErrFormat, v.Value, v.Type)
	}
	data, err = utf16Bytes(text)
	return data, nil, err
}

func utf16Bytes(s string) ([]byte, error) {
	t, err := bcp.NewText(s)
	return []byte(t), err
}

// hasIdentity reports whether a table has an identity column.
func hasIdentity(table *model.Element) (bool, error) {
	t, err := model.View[model.Table](table)
	if err != nil {
		return false, err
	}
	for _, e := range t.Columns {
		if e.Type != "SqlSimpleColumn" {
			continue
		}
		c, err := model.View[model.Column](e)
		if err != nil || c.IsIdentity {
			return c.IsIdentity, err
		}
	}
	return false, nil
}
