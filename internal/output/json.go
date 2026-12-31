package output

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/radix29/gokit/export"
	"github.com/radix29/gokit/slicex"
	"github.com/radix29/gokit/textutil"
)

// jsonEnvelope is the JSON format. Struct field order is output order, and
// every key but "data" is always present (null or [] when empty) so a parser
// can rely on the shape; "data" appears only for a record answer.
type jsonEnvelope struct {
	SchemaVersion string      `json:"schemaVersion"`
	Status        Status      `json:"status"`
	Command       string      `json:"command"`
	DurationMs    int64       `json:"durationMs"`
	Data          jsonFields  `json:"data,omitempty"`
	ResultSets    []jsonSet   `json:"resultSets"`
	Warnings      []string    `json:"warnings"`
	Errors        []jsonError `json:"errors"`
}

type jsonSet struct {
	Name     *string      `json:"name"`
	Columns  []jsonColumn `json:"columns"`
	Rows     [][]any      `json:"rows"`
	RowCount int          `json:"rowCount"`
}

type jsonColumn struct {
	Name string  `json:"name"`
	Type *string `json:"type"`
}

type jsonError struct {
	Code    Code    `json:"code"`
	Message string  `json:"message"`
	Hint    *string `json:"hint"`
}

// jsonFields is Result.Fields as one JSON object, keys in Fields order
// (encoding/json would sort a map's).
type jsonFields []Field

func (f jsonFields) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, fl := range f {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := json.Marshal(fl.Key)
		if err != nil {
			return nil, err
		}
		v := []byte("null")
		if !fl.Null {
			if v, err = json.Marshal(fl.Value); err != nil {
				return nil, err
			}
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// renderJSON writes r as one indented JSON object and a trailing newline. HTML
// escaping is off: names are full of <, > and &. DEL, C1 controls and bidi
// overrides are spelled \uXXXX, so a cell cannot drive a terminal.
func renderJSON(w io.Writer, r *Result) error {
	env := jsonEnvelope{
		SchemaVersion: SchemaVersion,
		Status:        r.Status,
		Command:       r.Command,
		DurationMs:    r.Duration.Milliseconds(),
		Data:          jsonFields(r.Fields),
		ResultSets:    []jsonSet{},
		Warnings:      r.Warnings,
		Errors:        []jsonError{},
	}
	if env.Warnings == nil {
		env.Warnings = []string{}
	}
	for _, e := range r.Errors {
		env.Errors = append(env.Errors, jsonError{Code: e.Code, Message: e.Message, Hint: textutil.Nullable(e.Hint)})
	}
	for _, s := range r.Sets {
		env.ResultSets = append(env.ResultSets, jsonSet{
			Name: textutil.Nullable(s.Name),
			Columns: slicex.Map(s.Columns, func(c Column) jsonColumn {
				return jsonColumn{Name: c.Name, Type: textutil.Nullable(c.Type)}
			}),
			Rows:     slicex.Map(s.Rows, func(row []*string) []any { return jsonRow(row, s.Columns) }),
			RowCount: len(s.Rows),
		})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(env); err != nil {
		return err
	}
	_, err := w.Write(textutil.JSONEscape(buf.Bytes()))
	return err
}

// jsonRow is one row's cells as JSON values; a short row is padded with
// nulls, so every row has one value per column. A number whose text is not one
// stays a string, so the output is always valid JSON.
func jsonRow(row []*string, cols []Column) []any {
	out := make([]any, len(cols))
	for i, c := range cols {
		switch {
		case i >= len(row) || row[i] == nil:
		case c.Type == "bigint" && export.JSONNumberText(*row[i]):
			out[i] = json.RawMessage(*row[i])
		default:
			out[i] = *row[i]
		}
	}
	return out
}
