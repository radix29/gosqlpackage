// Package output is the command line's result, its error model and its two
// renderers, text and JSON (docs/cli.md § Output).
package output

import (
	"fmt"
	"io"
	"time"
)

// SchemaVersion is the JSON envelope's version. It changes only when the
// structure breaks compatibility.
const SchemaVersion = "1.0"

// Format is an /OutputFormat value.
type Format string

const (
	FormatText Format = "text"
	FormatJSON Format = "json"
)

// Options is how a Result is rendered.
type Options struct {
	Format Format
	Quiet  bool // text: no header block
}

// Status is a Result's outcome.
type Status string

const (
	StatusOK        Status = "ok"
	StatusError     Status = "error"
	StatusBlocked   Status = "blocked"
	StatusCancelled Status = "cancelled"
)

// Result is what an action returns to be rendered.
type Result struct {
	Status   Status
	Command  string // the action, "Inspect"; empty when none was read
	Duration time.Duration
	// Fields is a record answer, in output order; nil when there is none.
	Fields   []Field
	Sets     []Set
	Warnings []string
	Errors   []*Error
}

// Field is one key/value of a record answer. Key is the JSON key, camelCase;
// text prints it as UPPER_SNAKE ("schemaVersion" -> "SCHEMA_VERSION").
type Field struct {
	Key   string
	Value string
	// Null is a value that is not there (JSON null; text prints KEY: as for
	// an empty one).
	Null bool
}

// Set is one table of the answer. A nil cell is NULL.
type Set struct {
	Name    string
	Columns []Column
	Rows    [][]*string
}

// Column is one column of a Set.
type Column struct {
	Name string
	Type string // the SQL type name: "bigint" is a JSON number
}

// Render writes r to w in o's format. Quiet drops text's header; a JSON
// envelope is always whole, since a parser relies on its shape.
func Render(w io.Writer, r *Result, o Options) error {
	switch o.Format {
	case FormatText:
		return renderText(w, r, o)
	case FormatJSON:
		return renderJSON(w, r)
	}
	return fmt.Errorf("output format %q is not implemented", o.Format)
}
