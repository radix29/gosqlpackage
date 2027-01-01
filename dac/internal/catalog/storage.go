package catalog

import (
	"database/sql"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/gosqlpackage/dac/model"
)

type space struct {
	name   string
	scheme bool // a partition scheme; a filegroup otherwise
}

func (r *reader) dataSpaces() error {
	r.spaces = map[int]space{}
	return r.query("filegroups", `
SELECT s.data_space_id, s.name, RTRIM(s.type), s.is_default, ISNULL(f.is_read_only, 0)
FROM sys.data_spaces s LEFT JOIN sys.filegroups f ON f.data_space_id = s.data_space_id ORDER BY s.data_space_id`,
		func(scan func(...any) error) error {
			var id int
			var name, typ string
			var isDefault, readOnly bool
			if err := scan(&id, &name, &typ, &isDefault, &readOnly); err != nil {
				return err
			}
			r.spaces[id] = space{name, typ == "PS"}
			if typ == "FG" && isDefault { // a FILESTREAM one has a default of its own
				r.defaultFilegroup = id
			}
			if typ == "FG" && id != primaryFilegroup || typ == "FX" {
				e := r.add("SqlFilegroup", model.JoinName(name))
				setBool(e, "ContainsMemoryOptimizedData", typ == "FX", false)
				setBool(e, "IsReadOnly", readOnly, false)
			}
			return nil
		})
}

const primaryFilegroup = 1

func (r *reader) filegroup(id int) model.Entry {
	if id == primaryFilegroup {
		return builtIn("PRIMARY")
	}
	return refer(model.JoinName(r.spaces[id].name))
}

// place says where e is, a table or an index of it, unless that is the default filegroup and
// the table is there too.
func (r *reader) place(e *model.Element, of *object, id int, partitionColumn *column) error {
	switch s, ok := r.spaces[id]; {
	case of.inMemory, of.kind == tableFunction:
	case !ok:
		return changed("data space", id)
	case s.scheme && partitionColumn == nil:
		return changed("partition column of data space", id)
	case s.scheme:
		relate(e, "PartitionScheme", refer(model.JoinName(s.name)))
		relateColumns(e, "PartitionColumn", []*column{partitionColumn})
	case id != r.defaultFilegroup || of.space != r.defaultFilegroup:
		relate(e, "Filegroup", r.filegroup(id))
	}
	return nil
}

func (r *reader) partitionFunctions() error {
	functions, values := map[int]*model.Element{}, map[int][]*model.Element{}
	types := map[int]string{}
	err := r.query("partition functions", `
SELECT f.function_id, f.name, f.boundary_value_on_right, p.system_type_id, p.max_length, p.precision, p.scale
FROM sys.partition_functions f JOIN sys.partition_parameters p ON p.function_id = f.function_id WHERE f.is_system = 0 ORDER BY f.function_id`,
		func(scan func(...any) error) error {
			var id int
			var name string
			var right bool
			var typ typeUse
			if err := scan(&id, &name, &right, &typ.id, &typ.maxLength, &typ.precision, &typ.scale); err != nil {
				return err
			}
			e := r.add("SqlPartitionFunction", model.JoinName(name))
			if right {
				setInt(e, "Range", int(model.RangeRight), 0)
			}
			specifier, err := r.typeSpecifier(typ)
			if err != nil {
				return err
			}
			relateParts(e, "ParameterType", []*model.Element{specifier})
			functions[id], types[id] = e, r.typeNames[typ.id].base
			return nil
		})
	if err != nil {
		return err
	}
	err = r.query("boundary values", `
SELECT v.function_id, `+constantText("v.value")+`
FROM sys.partition_range_values v JOIN sys.partition_functions f ON f.function_id = v.function_id WHERE f.is_system = 0 ORDER BY v.function_id, v.boundary_id`,
		func(scan func(...any) error) error {
			var id int
			var text sql.NullString
			if err := scan(&id, &text); err != nil {
				return err
			}
			if functions[id] == nil {
				return changed("partition function", id)
			}
			sql := "NULL"
			if text.Valid {
				var err error
				if sql, err = constant(types[id], text.String); err != nil {
					return err
				}
			}
			e := &model.Element{Type: "SqlPartitionValue"}
			setScript(e, "ExpressionScript", sql)
			values[id] = append(values[id], e)
			return nil
		})
	if err != nil {
		return err
	}
	for id, e := range functions {
		relateParts(e, "BoundaryValues", values[id])
	}
	return nil
}

// constant is a boundary value or the value of an extended property as Extract writes it, but
// for a date with a fraction of a second: Extract drops that, and another boundary moves rows
// to another partition. Such a date is in a form that no language setting reads otherwise.
func constant(typ, text string) (string, error) {
	const day, clock, fraction, zone = "01/02/2006", " 15:04:05", ".999999999", "Z07:00"
	switch typ {
	case "float":
		return float(text, 64)
	case "real":
		return float(text, 32)
	case "char", "varchar", "nchar", "nvarchar":
		return literal(text, typ[0] == 'n'), nil
	case "date", "smalldatetime", "datetime", "datetime2", "datetimeoffset":
		in, out := "2006-01-02T15:04:05", day+clock
		if typ == "datetimeoffset" {
			in, out = in+zone, out+" -07:00"
		}
		t, err := time.Parse(in, text) // it takes a fraction too
		if err != nil {
			return "", fmt.Errorf("the value %q: %w", text, err)
		}
		if t.Nanosecond() != 0 {
			out = "2006-01-02T15:04:05" + fraction
			if typ == "datetimeoffset" {
				out += "-07:00"
			}
		}
		return literal(t.Format(out), false), nil
	case "uniqueidentifier":
		return literal(strings.ToLower(text), false), nil
	case "time":
		return literal(strings.TrimSuffix(text, ".0000000"), false), nil
	}
	return text, nil
}

// literal is a T-SQL literal of s. It is nvarchar only where that is asked for, as the
// text has to be that of Extract.
func literal(s string, unicode bool) string {
	s = "'" + strings.ReplaceAll(s, "'", "''") + "'"
	if unicode {
		return "N" + s
	}
	return s
}

// float writes a number as .NET does, for which Script compares the texts: the shortest
// digits that give it back, with an exponent when there would be more than 17 of them, 9
// for a real, or four zeros behind the point.
func float(text string, bits int) (string, error) {
	v, err := strconv.ParseFloat(text, bits)
	if err != nil {
		return "", fmt.Errorf("the number %q: %w", text, err)
	}
	return formatFloat(v, bits), nil
}

func formatFloat(v float64, bits int) string {
	most := map[int]int{32: 9, 64: 17}[bits]
	// The exponent is of the shortest digits: the real 0.0001 is a little less than that.
	e := strconv.FormatFloat(v, 'E', -1, bits)
	_, exponent, _ := strings.Cut(e, "E")
	if n, err := strconv.Atoi(exponent); err == nil && (n < -4 || n >= most) {
		return e
	}
	return strconv.FormatFloat(v, 'f', -1, bits)
}

func (r *reader) partitionSchemes() error {
	schemes := map[int]*model.Element{}
	filegroups := map[int][]*model.Element{}
	err := r.query("partition schemes", `
SELECT s.data_space_id, s.name, f.name FROM sys.partition_schemes s JOIN sys.partition_functions f ON f.function_id = s.function_id
WHERE s.is_system = 0 ORDER BY s.data_space_id`, func(scan func(...any) error) error {
		var id int
		var name, function string
		if err := scan(&id, &name, &function); err != nil {
			return err
		}
		e := r.add("SqlPartitionScheme", model.JoinName(name))
		relate(e, "PartitionFunction", refer(model.JoinName(function)))
		schemes[id] = e
		return nil
	})
	if err != nil {
		return err
	}
	// One more than there are partitions when the scheme has a filegroup for the next.
	err = r.query("filegroups of partition schemes", `
SELECT partition_scheme_id, data_space_id FROM sys.destination_data_spaces ORDER BY partition_scheme_id, destination_id`, func(scan func(...any) error) error {
		var id, filegroup int
		if err := scan(&id, &filegroup); err != nil {
			return err
		}
		e := &model.Element{Type: "SqlFilegroupSpecifier"}
		relate(e, "Filegroup", r.filegroup(filegroup))
		filegroups[id] = append(filegroups[id], e)
		return nil
	})
	if err != nil {
		return err
	}
	for id, e := range schemes {
		relateParts(e, "Filegroups", filegroups[id])
	}
	return nil
}

// indentXML puts each element on a line of its own, as Extract does with the text of an XML
// schema collection, which the server gives in one line. Tags are kept as they are, but for
// the zero in &#x09;.
func indentXML(s string) (string, error) {
	var out strings.Builder
	d := xml.NewDecoder(strings.NewReader(s))
	depth, from := 0, int64(0)
	line := func(tag string) {
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(strings.Repeat("  ", depth) + tag)
	}
	for {
		t, err := d.RawToken()
		if errors.Is(err, io.EOF) {
			return out.String(), nil
		}
		if err != nil {
			return "", fmt.Errorf("the text of an XML schema: %w", err)
		}
		raw := strings.ReplaceAll(s[from:d.InputOffset()], "&#x0", "&#x")
		from = d.InputOffset()
		switch t.(type) {
		case xml.StartElement:
			if head, empty := strings.CutSuffix(raw, "/>"); empty {
				line(strings.TrimRight(head, " ") + " />")
				if _, err := d.RawToken(); err != nil { // the end that the decoder makes of it
					return "", fmt.Errorf("the text of an XML schema: %w", err)
				}
				continue
			}
			line(raw)
			depth++
		case xml.EndElement:
			depth--
			line(raw)
		default:
			return "", fmt.Errorf("the text of an XML schema has %q, which no schema of the server was seen with", raw)
		}
	}
}
