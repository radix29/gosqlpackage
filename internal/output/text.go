package output

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"

	"github.com/clipperhouse/displaywidth"
	"github.com/radix29/gokit/slicex"
	"github.com/radix29/gokit/textutil"
)

// renderText writes the text format: KEY: value header lines, a blank line
// before each further section, fixed === markers a script can split on.
//
//	STATUS: OK               header (dropped by /Quiet)
//	COMMAND: Inspect
//	DURATION_MS: 0
//
//	NAME: app                Fields, as KEY: value
//
//	=== RESULT 1: tables (5 rows) ===   Sets, aligned by display width
//	schema | table
//	-------+------
//
//	=== WARNINGS ===
//
//	ERROR_CODE: USAGE_ERROR  one block per error
//	MESSAGE: …
//	HINT: …
//
// Every value is one line: a line break or tab inside it prints as a space,
// so no value can forge a header or marker line.
func renderText(w io.Writer, r *Result, o Options) error {
	var sections [][]string
	if !o.Quiet {
		h := []string{
			keyValue("STATUS", strings.ToUpper(string(r.Status))),
			keyValue("COMMAND", r.Command),
			keyValue("DURATION_MS", strconv.FormatInt(r.Duration.Milliseconds(), 10)),
		}
		if len(r.Sets) > 0 {
			h = append(h, keyValue("RESULT_SETS", strconv.Itoa(len(r.Sets))))
		}
		sections = append(sections, h)
	}
	if len(r.Fields) > 0 {
		sections = append(sections, slicex.Map(r.Fields, func(f Field) string { return keyValue(upperSnake(f.Key), f.Value) }))
	}
	for i, s := range r.Sets {
		sections = append(sections, textSet(i+1, s))
	}
	if len(r.Warnings) > 0 {
		sections = append(sections, append([]string{"=== WARNINGS ==="}, slicex.Map(r.Warnings, textutil.OneLine)...))
	}
	for _, e := range r.Errors {
		b := []string{keyValue("ERROR_CODE", string(e.Code)), keyValue("MESSAGE", e.Message)}
		if e.Hint != "" {
			b = append(b, keyValue("HINT", e.Hint))
		}
		sections = append(sections, b)
	}
	return writeSections(w, sections)
}

func writeSections(w io.Writer, sections [][]string) error {
	bw := bufio.NewWriter(w)
	for i, s := range sections {
		if i > 0 {
			bw.WriteByte('\n')
		}
		for _, line := range s {
			bw.WriteString(line)
			bw.WriteByte('\n')
		}
	}
	return bw.Flush()
}

// textSet is one set: its marker line, then the column names and rows as a
// table whose columns align by display width. The last column is not padded,
// so no line ends in spaces.
func textSet(n int, s Set) []string {
	name := ""
	if s.Name != "" {
		name = ": " + textutil.OneLine(s.Name)
	}
	rows := textutil.Thousands(len(s.Rows)) + " rows"
	if len(s.Rows) == 1 {
		rows = "1 row"
	}
	out := []string{fmt.Sprintf("=== RESULT %d%s (%s) ===", n, name, rows)}
	if len(s.Columns) == 0 {
		return out
	}
	head := slicex.Map(s.Columns, func(c Column) string { return textutil.OneLine(c.Name) })
	var cells [][]string
	for _, row := range s.Rows {
		line := make([]string, len(s.Columns))
		for i := range line {
			switch {
			case i >= len(row):
			case row[i] == nil:
				line[i] = "NULL"
			default:
				line[i] = textutil.OneLine(*row[i])
			}
		}
		cells = append(cells, line)
	}
	return append(out, alignedTable(head, cells, len(s.Columns))...)
}

// alignedTable is head, a -+- rule and rows, " | "-separated
// and padded to each column's display width.
func alignedTable(head []string, rows [][]string, ncols int) []string {
	widths := columnWidths(head, rows, ncols)
	join := func(line []string) string {
		var b strings.Builder
		for i, c := range line {
			if i > 0 {
				b.WriteString(" |")
				if c != "" || i < len(line)-1 {
					b.WriteByte(' ')
				}
			}
			if i < len(line)-1 {
				c = padCell(c, widths[i])
			}
			b.WriteString(c)
		}
		return b.String()
	}
	var out []string
	out = append(out, join(head))
	rule := slicex.Map(widths, func(wd int) string { return strings.Repeat("-", wd) })
	out = append(out, strings.Join(rule, "-+-"))
	for _, line := range rows {
		out = append(out, join(line))
	}
	return out
}

// columnWidths is each column's widest display width over head and rows.
func columnWidths(head []string, rows [][]string, ncols int) []int {
	widths := make([]int, ncols)
	for _, line := range append([][]string{head}, rows...) {
		for i, c := range line {
			widths[i] = max(widths[i], displaywidth.String(c))
		}
	}
	return widths
}

// padCell is c padded with spaces to w display columns (c is never wider).
// A cell ending in a Unicode Prepend character (U+0600–U+0605, U+06DD END OF
// AYAH, …) joins whatever follows (UAX #29 GB9b): the first pad space, or
// the separator after an exact-width cell, vanished into its cluster and
// shifted every later column on the row. One more space closes the cluster
// at no width, so the cell is still w columns and ends in a space. tuikit's
// core.PadRight does the same.
func padCell(c string, w int) string {
	if c != "" {
		g := displaywidth.StringGraphemes(c + " ")
		last := ""
		for g.Next() {
			last = g.Value()
		}
		if last != " " {
			c += " "
		}
	}
	return c + strings.Repeat(" ", max(w-displaywidth.String(c), 0))
}

// keyValue is one "KEY: value" line; "KEY:" alone for an empty value, so no
// line ends in a space.
func keyValue(key, value string) string {
	if value == "" {
		return key + ":"
	}
	return key + ": " + textutil.OneLine(value)
}

// upperSnake is a camelCase JSON key as a text key: "schemaVersion" ->
// "SCHEMA_VERSION", "durationMs" -> "DURATION_MS".
func upperSnake(key string) string {
	var b strings.Builder
	for i, r := range key {
		if i > 0 && unicode.IsUpper(r) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToUpper(r))
	}
	return b.String()
}
