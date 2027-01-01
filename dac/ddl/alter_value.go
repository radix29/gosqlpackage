package ddl

import (
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/model"
)

// firstValue is the value that a sequence starts with, also when the file leaves that out because it is its
// lowest or, descending, its highest. It is empty when the type does not tell.
func firstValue(e *model.Element) string {
	s, err := model.View[model.Sequence](e)
	if err != nil {
		return ""
	}
	low, high := sequenceRange(s)
	switch {
	case s.StartValue != "":
		return string(s.StartValue)
	case strings.HasPrefix(string(s.Increment), "-"):
		return high
	}
	return low
}

// sequenceRange is the lowest and the highest value, empty for what is not known.
func sequenceRange(s model.Sequence) (low, high string) {
	switch typeName(s.TypeSpecifier.Type) {
	case "tinyint":
		low, high = "0", "255"
	case "smallint":
		low, high = "-32768", "32767"
	case "int":
		low, high = "-2147483648", "2147483647"
	case "bigint":
		low, high = "-9223372036854775808", "9223372036854775807"
	case "decimal", "numeric":
		if s.TypeSpecifier.Precision > 0 {
			high = strings.Repeat("9", s.TypeSpecifier.Precision)
			low = "-" + high
		}
	}
	if s.MinValue != "" {
		low = string(s.MinValue)
	}
	if s.MaxValue != "" {
		high = string(s.MaxValue)
	}
	return low, high
}

// isLess compares two whole numbers. It is false if one is none.
func isLess(a, b string) bool {
	x, ok := new(big.Int).SetString(a, 10)
	y, ok2 := new(big.Int).SetString(b, 10)
	return ok && ok2 && x.Cmp(y) < 0
}

// alterSequence changes what differs. Another first value takes a restart, after which the sequence goes on where
// it was: it must not give a value twice.
func (b *builder) alterSequence(s model.Sequence, target *model.Element, d map[string]bool) {
	name := b.name(s.Name, 2)
	var sql string
	first := firstValue(s.Element)
	restart := d["StartValue"] && first != firstValue(target)
	if restart {
		sql += " RESTART WITH " + first
	}
	if d["Increment"] {
		sql += " INCREMENT BY " + string(s.Increment)
	}
	limit := func(word string, none bool, value model.Number) string {
		if none {
			return " NO " + word
		}
		return b.limit(word, none, value)
	}
	if d["MinValue"] || d["HasNoMinValue"] {
		sql += limit("MINVALUE", s.HasNoMinValue, s.MinValue)
	}
	if d["MaxValue"] || d["HasNoMaxValue"] {
		sql += limit("MAXVALUE", s.HasNoMaxValue, s.MaxValue)
	}
	if d["IsCycling"] {
		sql += map[bool]string{true: " CYCLE", false: " NO CYCLE"}[s.IsCycling]
	}
	if d["IsCached"] || d["CacheSize"] {
		switch {
		case !s.IsCached:
			sql += " NO CACHE"
		case s.CacheSize != 0:
			sql += fmt.Sprintf(" CACHE %d", s.CacheSize)
		default:
			sql += " CACHE"
		}
	}
	if sql == "" {
		return
	}
	// What the server would only refuse when all before it is done (11704, 11732).
	if value, ok := target.CurrentValue(); ok {
		low, high := sequenceRange(s)
		isDown := strings.HasPrefix(string(s.Increment), "-")
		tooLow, tooHigh := isLess(string(value), low), isLess(high, string(value))
		if restart { // a value that is still to come is no matter
			tooLow, tooHigh = tooLow && isDown, tooHigh && !isDown
		}
		if tooLow || tooHigh {
			b.unsupported("a range without its current value %s", value)
		}
	}
	sql = "ALTER SEQUENCE " + name + sql + ";"
	if !restart {
		b.add(sql)
		return
	}
	// SQL Server 2016 does not tell an unused sequence from one that gave its first value: that one is then left out.
	used := "1"
	if b.target.Azure || b.target.Major == 0 || b.target.Major >= 14 {
		used = "IIF(last_used_value IS NULL, 0, 1)"
	}
	quoted := tsql.QuoteLiteral(name)
	b.add(`DECLARE @value decimal(38, 0), @used bit, @count bigint, @first sql_variant;
SELECT @value = CONVERT(decimal(38, 0), current_value), @used = ` + used + ` FROM sys.sequences WHERE object_id = OBJECT_ID(` + quoted + `);
` + sql + `
SELECT @count = FLOOR((@value - start) / step) + 1
FROM (SELECT CONVERT(decimal(38, 0), start_value), CONVERT(decimal(38, 0), increment) FROM sys.sequences WHERE object_id = OBJECT_ID(` + quoted + `)) AS s (start, step)
WHERE @used = 1 AND (@value - start) * SIGN(step) >= 0;
IF @count IS NOT NULL EXEC sys.sp_sequence_get_range ` + quoted + `, @count, @first OUTPUT;`)
}

// boundaryKey is a boundary value in a form that is the same for the ways in which a project and Extract write it.
func boundaryKey(t model.DataType, literal string) string {
	text := strings.TrimSpace(literal)
	switch typeName(t.Type) {
	case "date", "datetime", "smalldatetime", "datetime2", "datetimeoffset":
		value := strings.Trim(strings.TrimPrefix(text, "N"), "'")
		for _, layout := range []string{"01/02/2006 15:04:05", "01/02/2006 15:04:05 -07:00", "2006-01-02", "20060102", "2006-01-02T15:04:05", "2006-01-02 15:04:05",
			"2006-01-02T15:04:05-07:00", "2006-01-02 15:04:05 -07:00", "2006-01-02 15:04:05-07:00", "20060102 15:04:05"} {
			if v, err := time.Parse(layout, value); err == nil {
				return v.UTC().Format(time.RFC3339Nano)
			}
		}
	}
	if s, ok := strings.CutPrefix(text, "N'"); ok {
		text = "'" + s
	}
	return module.Canonical(text, false)
}

// repartition is how a partition function becomes another of the same kind.
type repartition struct {
	isRight bool
	merges  []int    // of the boundaries of the target, the last first
	splits  []int    // of those of the source, the first first
	from    []string // the boundaries of the target and of the source, as they are written
	to      []string
}

func repartitionOf(source, target *model.Element) (r repartition, err error) {
	s, err := model.View[model.PartitionFunction](source)
	if err != nil {
		return r, err
	}
	t, err := model.View[model.PartitionFunction](target)
	if err != nil {
		return r, err
	}
	r.isRight = s.Range == model.RangeRight
	at, there := map[string]bool{}, map[string]bool{}
	for _, v := range s.BoundaryValues {
		at[boundaryKey(s.ParameterType, v.ExpressionScript.Text)] = true
		r.to = append(r.to, v.ExpressionScript.Text)
	}
	for i, v := range t.BoundaryValues {
		k := boundaryKey(t.ParameterType, v.ExpressionScript.Text)
		there[k] = true
		r.from = append(r.from, v.ExpressionScript.Text)
		if !at[k] {
			r.merges = append([]int{i}, r.merges...)
		}
	}
	for i, v := range s.BoundaryValues {
		if !there[boundaryKey(s.ParameterType, v.ExpressionScript.Text)] {
			r.splits = append(r.splits, i)
		}
	}
	return r, nil
}

// filegroups is where the partitions of a scheme are afterwards, and which filegroup each split has to take. want is those of the
// scheme in the source, nil for one that only the target has: a new partition then goes where the one is that it is cut from.
//
// The partition that holds a boundary value goes with that, and comes with it: the one on its left for
// RANGE LEFT, the one on its right for RANGE RIGHT.
func (r repartition) filegroups(groups, want []string) (after, next []string, ok bool) {
	if len(groups) <= len(r.from) || want != nil && len(want) <= len(r.to) {
		return nil, nil, false
	}
	side := 0
	if r.isRight {
		side = 1
	}
	after = append(after, groups[:len(r.from)+1]...)
	for _, i := range r.merges {
		after = append(after[:i+side], after[i+side+1:]...)
	}
	for _, i := range r.splits {
		to := after[i]
		if want != nil {
			to = want[i+side]
		}
		next = append(next, to)
		after = append(after[:i+side], append([]string{to}, after[i+side:]...)...)
	}
	return after, next, true
}

func filegroupsOf(scheme *model.Element) (out []string) {
	s, err := model.View[model.PartitionScheme](scheme)
	if err != nil {
		return nil // whoever writes it reports that
	}
	for _, f := range s.Filegroups {
		out = append(out, f.Filegroup.Name)
	}
	return out
}

// functionsOf is the partition functions of a scheme that is altered.
func functionsOf(source, target *Generator, scheme, was *model.Element) (s, t *model.Element) {
	from, on := source.related(scheme, "PartitionFunction"), target.related(was, "PartitionFunction")
	if len(from) != 1 || len(on) != 1 || source.lexicon.key(from[0].Name) != source.lexicon.key(on[0].Name) {
		return nil, nil
	}
	return from[0], on[0]
}

// samePartitions reports whether the partitions of a scheme are where they have to be once its function is
// altered. They cannot be moved.
func samePartitions(source, target *Generator, c Change) bool {
	s, t := functionsOf(source, target, c.Source, c.Target)
	if s == nil {
		return false
	}
	r, err := repartitionOf(s, t)
	if err != nil {
		return false
	}
	want := filegroupsOf(c.Source)
	after, _, ok := r.filegroups(filegroupsOf(c.Target), want)
	if !ok {
		return false
	}
	for i, name := range after {
		if target.lexicon.key(name) != target.lexicon.key(want[i]) {
			return false
		}
	}
	return true
}

// nextUsed is the filegroup that a scheme has for the next partition; empty for none.
func nextUsed(groups []string, boundaries int) string {
	if len(groups) > boundaries+1 {
		return groups[boundaries+1]
	}
	return ""
}

func (b *builder) setNext(scheme *model.Element, filegroup string) string {
	sql := "ALTER PARTITION SCHEME " + b.name(scheme.Name, 1) + " NEXT USED"
	if filegroup != "" {
		b.checkFilegroup(filegroup)
		sql += " " + b.name(filegroup, 1)
	}
	return sql + ";"
}

// alterPartitions takes boundaries out of a partition function and adds others, each with the filegroup of the new
// partition for every scheme of the function.
func (b *builder) alterPartitions(target *Generator, was *model.Element, isDropped func(*model.Element) bool) {
	r, err := repartitionOf(b.element, was)
	if err != nil {
		b.problems = append(b.problems, err)
		return
	}
	f, ok := view[model.PartitionFunction](b, b.element)
	if !ok {
		return
	}
	type scheme struct {
		*model.Element
		groups, want, next []string
	}
	var schemes []scheme
	for _, e := range target.elements {
		if e.Type != "SqlPartitionScheme" || isDropped(e) || nameIn(e, "PartitionFunction") != was.Name {
			continue
		}
		x := scheme{Element: e, groups: filegroupsOf(e)}
		if s := b.like(e); s != nil {
			x.want = filegroupsOf(s)
		}
		if _, x.next, ok = r.filegroups(x.groups, x.want); !ok {
			b.invalid("the partition scheme %s has too few filegroups", e.Name)
			return
		}
		schemes = append(schemes, x)
	}
	alter := "ALTER PARTITION FUNCTION " + b.name(f.Name, 1) + "() "
	for _, i := range r.merges {
		b.add(alter + "MERGE RANGE (" + boundaryDate(f.ParameterType, r.from[i]) + ");")
	}
	for n, i := range r.splits {
		sql := ""
		for _, x := range schemes {
			sql += b.setNext(x.Element, x.next[n]) + "\n"
		}
		b.add(sql + alter + "SPLIT RANGE (" + boundaryDate(f.ParameterType, r.to[i]) + ");")
	}
	for _, x := range schemes {
		has := nextUsed(x.groups, len(r.from))
		if len(r.splits) > 0 { // which used it up
			has = ""
		}
		want := has
		if x.want != nil {
			want = nextUsed(x.want, len(r.to))
		}
		if b.lexicon.key(has) != b.lexicon.key(want) && len(r.merges)+len(r.splits) > 0 {
			b.add(b.setNext(x.Element, want))
		}
	}
}

// alterScheme sets the filegroup for the next partition. The rest comes with the function.
func (b *builder) alterScheme(target *Generator, c Change) {
	s, t := functionsOf(b.Generator, target, c.Source, c.Target)
	if s == nil || !samePartitions(b.Generator, target, c) {
		b.unsupported("partitions in other filegroups")
		return
	}
	r, err := repartitionOf(s, t)
	if err != nil {
		b.problems = append(b.problems, err)
		return
	}
	has, want := nextUsed(filegroupsOf(c.Target), len(r.from)), nextUsed(filegroupsOf(c.Source), len(r.to))
	if len(r.merges)+len(r.splits) == 0 && b.lexicon.key(has) != b.lexicon.key(want) {
		b.add(b.setNext(c.Source, want))
	}
}
