package ddl

import (
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

const (
	textTypes   = " char varchar nchar nvarchar"
	binaryTypes = " binary varbinary"
	exactTypes  = " decimal numeric"
)

// unguarded is the types to which Microsoft's Script changes a column without a guard, by what it was
// (docs/format.md § Publish, as Microsoft does it). testdata/types.txt has its answers.
var unguarded = func() map[string][]string {
	const (
		dates   = " date datetime2 datetimeoffset time"
		fromBit = " smallint int bigint smallmoney money real float" + exactTypes + textTypes + binaryTypes + " sql_variant"
	)
	m := map[string]string{
		"bit": "tinyint" + fromBit, "tinyint": "datetime smalldatetime" + fromBit, "smallint": fromBit, "int": "bigint money real float" + textTypes + binaryTypes + " sql_variant",
		"bigint": "real float" + textTypes + binaryTypes + " sql_variant", "smallmoney": "money real float" + exactTypes + textTypes + " varbinary sql_variant", "money": "real float" + exactTypes + textTypes + " varbinary sql_variant",
		"real": "float" + textTypes + binaryTypes + " sql_variant", "float": textTypes + binaryTypes + " sql_variant", "decimal": "real float" + exactTypes + textTypes + binaryTypes + " sql_variant",
		"date": "datetime smalldatetime datetime2 datetimeoffset" + textTypes + binaryTypes + " sql_variant", "datetime": dates + textTypes + binaryTypes + " sql_variant",
		"smalldatetime": "datetime" + dates + textTypes + binaryTypes + " sql_variant", "datetime2": "datetimeoffset" + textTypes + binaryTypes + " sql_variant",
		"datetimeoffset": textTypes + binaryTypes + " sql_variant", "time": "datetime2 datetimeoffset" + textTypes + binaryTypes + " sql_variant",
		"char":  dates + textTypes + binaryTypes + " text ntext image xml json sql_variant",
		"nchar": dates + " nchar nvarchar ntext xml json sql_variant" + binaryTypes, "nvarchar": dates + " nchar nvarchar ntext xml json sql_variant",
		"text": textTypes + " ntext xml", "ntext": "nchar nvarchar xml", "image": "varbinary", "binary": textTypes + binaryTypes + " image xml sql_variant",
		"uniqueidentifier": textTypes + " varbinary sql_variant",
	}
	m["varchar"], m["numeric"], m["varbinary"] = m["char"], m["decimal"], m["binary"]
	out := map[string][]string{}
	for from, to := range m {
		out[from] = strings.Fields(to)
	}
	return out
}()

// sizes is the bytes of a value, which Microsoft's takes for the length that a text or binary needs.
var sizes = map[string]int{"bit": 1, "tinyint": 1, "smallint": 2, "int": 4, "bigint": 8, "smallmoney": 4, "money": 8, "real": 4, "float": 8, "decimal": 17, "numeric": 17,
	"date": 3, "datetime": 8, "smalldatetime": 4, "datetime2": 8, "datetimeoffset": 10, "time": 5, "uniqueidentifier": 16}

func isOneOf(name, names string) bool { return slices.Contains(strings.Fields(names), name) }

// serverType is the name and the type itself, without the other names that some have.
func serverType(t model.DataType) (string, model.DataType) {
	name := typeName(t.Type)
	switch name {
	case "sysname":
		name, t.Length = "nvarchar", 128
	case "timestamp":
		name = "rowversion"
	}
	return name, t
}

// blocksRows reports whether Microsoft's has a guard before a column becomes of another type.
func blocksRows(was, is model.DataType) bool {
	from, was := serverType(was)
	to, is := serverType(is)
	isText := isOneOf(to, textTypes)
	switch {
	case from == "" || to == "":
		return was.Type != is.Type // one that is not of the server
	case isOneOf(from, exactTypes) && isOneOf(to, exactTypes):
		return is.Scale < was.Scale || is.Precision-is.Scale < was.Precision-was.Scale
	case from == "float" && to == "real":
		return was.Precision > 24
	case from != to && !slices.Contains(unguarded[from], to):
		return true
	case !isText && !isOneOf(to, binaryTypes) || is.IsMax || was.IsMax:
		return false
	case isOneOf(from, textTypes):
		return isText && is.Length < was.Length
	}
	return is.Length < sizes[from]
}

// keepsValues reports whether each value of a type is the same as one of another: measured with ALTER COLUMN on 2016 and 2025, which
// changes some without a word.
func keepsValues(was, is model.DataType) bool {
	from, was := serverType(was)
	to, is := serverType(is)
	holds := func(length int) bool { return is.IsMax || is.Length >= length }
	digits, scale := digitsOf(from, was)
	switch {
	case from == "" || to == "":
		return was.Type == is.Type
	case isOneOf(to, textTypes):
		switch {
		case isOneOf(from, textTypes):
			return holds(was.Length) && (is.IsMax || !was.IsMax) && (to[0] == 'n' || from[0] != 'n')
		case isOneOf(from, "text ntext"):
			return is.IsMax && (to[0] == 'n' || from == "text")
		}
		// A datetime, money or float is written shorter than it is.
		length, ok := map[string]int{"bit": 1, "tinyint": 3, "smallint": 6, "int": 11, "bigint": 20, "decimal": was.Precision + 3, "numeric": was.Precision + 3, "date": 10, "smalldatetime": 19,
			"datetime2": 27, "datetimeoffset": 34, "time": 16, "uniqueidentifier": 36}[from]
		return ok && holds(length)
	case isOneOf(to, binaryTypes):
		switch {
		case isOneOf(from, binaryTypes):
			return holds(was.Length) && (is.IsMax || !was.IsMax) && (to == "varbinary" || from == "binary")
		case from == "image":
			return is.IsMax
		}
		return isOneOf(from, "bit tinyint smallint int bigint smallmoney money uniqueidentifier"+exactTypes) && holds(sizes[from])
	case isOneOf(to, exactTypes):
		return digits > 0 && is.Scale >= scale && is.Precision-is.Scale >= digits-scale
	case isOneOf(to, "datetime2 datetimeoffset time") && from != to && isOneOf(from, "date smalldatetime"):
		return to != "time"
	case isOneOf(to, "datetime2 datetimeoffset time"):
		if from == "datetime" {
			was.Scale = 3
		}
		return is.Scale >= was.Scale && (from == to || isOneOf(from, "datetime datetime2 time") && to != "time" && !(from == "datetime2" && to == "time"))
	case to == "float" || to == "real":
		holds := 15
		if to == "real" || is.Precision > 0 && is.Precision <= 24 {
			holds = 7
		}
		if from == "float" || from == "real" {
			return holds == 15 || from == "real" || was.Precision > 0 && was.Precision <= 24
		}
		return digits > 0 && digits <= holds
	case isOneOf(to, "bit tinyint smallint int bigint smallmoney money") && digits > 0:
		capacity, decimals := digitsOf(to, is)
		if order := strings.Fields("bit tinyint smallint int bigint"); slices.Contains(order, to) && slices.Contains(order, from) {
			return slices.Index(order, to) >= slices.Index(order, from)
		}
		return decimals >= scale && capacity-decimals >= digits-scale
	case to == "datetime":
		return isOneOf(from, "tinyint smalldatetime datetime")
	case to == "smalldatetime":
		return isOneOf(from, "tinyint smalldatetime")
	case to == "sql_variant":
		return !was.IsMax && !isOneOf(from, "text ntext image xml json hierarchyid geometry geography rowversion")
	case to == "text" || to == "ntext" || to == "image":
		return from == to || from != "text" && slices.Contains(unguarded[from], to) // no ALTER makes an ntext of a text
	}
	return from == to && is.Dimension == was.Dimension
}

// digitsOf is the digits of an exact number, and how many of them are after the point.
func digitsOf(name string, t model.DataType) (digits, scale int) {
	switch name {
	case "decimal", "numeric":
		return t.Precision, t.Scale
	case "smallmoney":
		return 10, 4
	case "money":
		return 19, 4
	}
	return map[string]int{"bit": 1, "tinyint": 3, "smallint": 5, "int": 10, "bigint": 19}[name], 0
}

func isCodePaged(t model.DataType) bool {
	name, _ := serverType(t)
	return isOneOf(name, "char varchar text")
}

// describe is a type for a message.
func describe(t model.DataType) string {
	if typeName(t.Type) == "" {
		return t.Type.Name
	}
	return (&builder{Generator: &Generator{}}).dataType(t)
}

// smartDefault is the value that Microsoft's GenerateSmartDefaults gives the rows that are there in a column that is to take no NULL. It is empty for
// a type that has none: the column is then as without the option.
func (g *Generator) smartDefault(column *model.Element) string {
	if isGenerated(column) {
		return ""
	}
	b := &builder{Generator: g}
	t := typeOf(b.plain(column))
	switch name, _ := serverType(t); name {
	case "bit", "tinyint", "smallint", "int", "bigint", "smallmoney", "money", "real", "float", "decimal", "numeric":
		return "0"
	case "char", "varchar", "text":
		return "''"
	case "nchar", "nvarchar", "ntext", "xml":
		return "N''"
	case "binary", "varbinary", "image":
		return "0x"
	case "date", "datetime", "smalldatetime", "datetime2", "datetimeoffset", "time":
		return fmt.Sprintf("CONVERT(%s, '')", b.dataType(t)) // 1900-01-01
	case "uniqueidentifier":
		return "'00000000-0000-0000-0000-000000000000'"
	}
	return ""
}
