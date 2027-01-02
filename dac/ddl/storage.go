package ddl

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// filegroup gives the filegroup one file, without which nothing can be put in it.
// A package does not have the source's files. The file is in the server's default
// folder; its name has "_fg_", or a filegroup named log would take the name of
// the log file.
func (b *builder) filegroup(f model.Filegroup) {
	contains, extension := "", ".ndf"
	if f.ContainsMemoryOptimizedData {
		if b.target.Azure { // a database there that can have such tables needs none
			return
		}
		contains, extension = " CONTAINS MEMORY_OPTIMIZED_DATA", "" // it is a folder
	}
	b.checkFilegroup(f.Name)
	name := b.lastName(f.Name)
	b.add("ALTER DATABASE CURRENT ADD FILEGROUP " + tsql.QuoteName(name) + contains + ";")

	if b.withoutFiles {
		return
	}
	inLiteral := func(s string) string { return strings.ReplaceAll(s, "'", "''") }
	b.add("DECLARE @folder nvarchar(max) = CONVERT(nvarchar(max), SERVERPROPERTY('InstanceDefaultDataPath')), @db nvarchar(max) = DB_NAME();\n" +
		"DECLARE @sql nvarchar(max) = N'ALTER DATABASE CURRENT ADD FILE (NAME = N''' + REPLACE(@db, N'''', N'''''') + " +
		tsql.QuoteLiteral("_fg_"+inLiteral(name)+"', FILENAME = N'") + " + REPLACE(@folder + @db, N'''', N'''''') + " +
		tsql.QuoteLiteral("_fg_"+inLiteral(fileName(name))+extension+"') TO FILEGROUP "+tsql.QuoteName(name)+";") + ";\n" +
		"EXEC (@sql);")
	if f.IsReadOnly {
		s := b.add("ALTER DATABASE CURRENT MODIFY FILEGROUP " + tsql.QuoteName(name) + " READ_ONLY;")
		s.AfterRows, s.Last = true, true
	}
}

// fileName makes a name fit for a file on every system. Two names stay two.
func fileName(name string) string {
	var out strings.Builder
	for _, r := range name {
		if r < ' ' || strings.ContainsRune(`<>:"/\|?*%`, r) {
			fmt.Fprintf(&out, "%%%02X", r)
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}

func (b *builder) checkFilegroup(name string) {
	if b.target.Azure && !strings.EqualFold(name, "[PRIMARY]") {
		b.unsupported("filegroup %s in Azure SQL Database", name)
	}
}

func (b *builder) partitionFunction(f model.PartitionFunction) {
	side := keyword(b, "RANGE", f.Range, map[model.PartitionRange]string{model.RangeLeft: "LEFT", model.RangeRight: "RIGHT"})
	var values []string
	var scripts []model.Script
	for _, v := range f.BoundaryValues {
		values = append(values, boundaryDate(f.ParameterType, b.expression(v.ExpressionScript)))
		scripts = append(scripts, v.ExpressionScript)
	}
	b.add(fmt.Sprintf("CREATE PARTITION FUNCTION %s (%s) AS RANGE %s FOR VALUES (%s);",
		b.name(f.Name, 1), b.dataType(f.ParameterType), side, strings.Join(values, ", ")), scripts...)
}

// boundaryDate puts a date as Extract writes it, '02/03/2024 04:05:06' for the 3rd
// of February, into a form that no language setting reads otherwise: a German
// session takes it for the 2nd of March without a word.
func boundaryDate(t model.DataType, literal string) string {
	switch typeName(t.Type) {
	case "date", "datetime", "smalldatetime", "datetime2", "datetimeoffset":
	default:
		return literal
	}
	for from, to := range map[string]string{
		"'01/02/2006 15:04:05'":        "'2006-01-02T15:04:05'",
		"'01/02/2006 15:04:05 -07:00'": "'2006-01-02T15:04:05-07:00'",
	} {
		// Parse would take a fraction of a second, and Format drop it.
		if v, err := time.Parse(from, literal); err == nil && v.Nanosecond() == 0 {
			return v.Format(to)
		}
	}
	return literal
}

func (b *builder) partitionScheme(s model.PartitionScheme) {
	var groups []string
	for _, f := range s.Filegroups {
		b.checkFilegroup(f.Filegroup.Name)
		groups = append(groups, b.name(f.Filegroup.Name, 1))
	}
	b.add(fmt.Sprintf("CREATE PARTITION SCHEME %s AS PARTITION %s TO (%s);",
		b.name(s.Name, 1), b.name(s.PartitionFunction.Name, 1), strings.Join(groups, ", ")))
}

// placement is where a table or an index is stored. When the file does not say,
// the clause is left out. Extract leaves it out only when both the index and its
// table are in the default filegroup.
type placement struct {
	filegroup, scheme, column *model.Reference
}

func (b *builder) on(p placement) string {
	switch {
	case p.scheme != nil && p.column != nil:
		return " ON " + b.name(p.scheme.Name, 1) + " (" + b.quotedLast(p.column.Name) + ")"
	case p.scheme != nil || p.column != nil:
		b.invalid("a partition scheme and a column go together")
	case p.filegroup != nil:
		b.checkFilegroup(p.filegroup.Name)
		return " ON " + b.name(p.filegroup.Name, 1)
	}
	return ""
}

var compressionWords = map[model.CompressionLevel]string{
	model.CompressNone: "NONE", model.CompressRow: "ROW", model.CompressPage: "PAGE",
	model.CompressColumnStore: "COLUMNSTORE", model.CompressColumnStoreArchive: "COLUMNSTORE_ARCHIVE",
}

// partitionOption is an option of one partition: DATA_COMPRESSION = PAGE.
type partitionOption struct {
	sql       string
	partition int
}

// compression is the DATA_COMPRESSION and XML_COMPRESSION options, one for each value in use.
func (b *builder) compression(data []model.DataCompression, xml []model.XMLCompression, partitioned bool) []string {
	if b.spells {
		data, xml = b.spelled(data, xml)
	}
	var d, x []partitionOption
	for _, o := range data {
		d = append(d, partitionOption{"DATA_COMPRESSION = " + keyword(b, "compression", o.CompressionLevel, compressionWords), o.PartitionNumber})
	}
	for _, o := range xml {
		x = append(x, partitionOption{"XML_COMPRESSION = " + onOff(o.IsCompressed), o.PartitionNumber})
	}
	if len(x) > 0 {
		b.since(16, "2022", "XML_COMPRESSION")
	}
	return append(b.byPartition(d, partitioned), b.byPartition(x, partitioned)...)
}

func (b *builder) byPartition(options []partitionOption, partitioned bool) []string {
	if len(options) == 0 {
		return nil
	}
	if !partitioned {
		if len(options) > 1 || options[0].partition != 1 {
			b.invalid("compression by partition without a partition scheme")
		}
		return []string{options[0].sql}
	}
	partitions := map[string][]int{}
	var all []string
	for _, o := range options {
		if partitions[o.sql] == nil {
			all = append(all, o.sql)
		}
		partitions[o.sql] = append(partitions[o.sql], o.partition)
	}
	for i, sql := range all {
		all[i] = sql + " ON PARTITIONS (" + ranges(partitions[sql]) + ")"
	}
	return all
}

// ranges writes 1, 2, 3, 7 as "1 TO 3, 7".
func ranges(n []int) string {
	n = slices.Sorted(slices.Values(n))
	var out []string
	for i := 0; i < len(n); {
		j := i
		for j+1 < len(n) && n[j+1] <= n[j]+1 {
			j++
		}
		s := strconv.Itoa(n[i])
		if n[j] != n[i] {
			s += " TO " + strconv.Itoa(n[j])
		}
		out = append(out, s)
		i = j + 1
	}
	return strings.Join(out, ", ")
}
