package ddl

import (
	"fmt"
	"strings"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

func (b *builder) sequence(s model.Sequence) {
	sql := "CREATE SEQUENCE " + b.name(s.Name, 2) + " AS " + b.dataType(s.TypeSpecifier)
	if s.StartValue != "" {
		sql += " START WITH " + string(s.StartValue)
	}
	sql += " INCREMENT BY " + string(s.Increment) + b.limit("MINVALUE", s.HasNoMinValue, s.MinValue) + b.limit("MAXVALUE", s.HasNoMaxValue, s.MaxValue)
	if s.IsCycling {
		sql += " CYCLE"
	}
	switch {
	case !s.IsCached && s.CacheSize != 0:
		b.invalid("a cache of %d for a sequence without one", s.CacheSize)
	case !s.IsCached:
		sql += " NO CACHE"
	case s.CacheSize != 0:
		sql += fmt.Sprintf(" CACHE %d", s.CacheSize)
	}
	b.add(sql + ";")
}

func (b *builder) limit(word string, none bool, value model.Number) string {
	if none != (value == "") {
		b.invalid("%s %q where it is said to have none, or the reverse", word, value)
	}
	if none {
		return ""
	}
	return " " + word + " " + string(value)
}

// Advance gives the batch that takes a new sequence to the value it had when the
// package was made, so that it does not give the same values again. There is none
// for a sequence that was not used, nor when the package does not say.
//
// A package from SQL Server 2016 does not tell a sequence that gave only its first
// value from an unused one: it is taken for unused.
func (g *Generator) Advance(e *model.Element) ([]Statement, error) {
	b := &builder{Generator: g, element: e}
	create(b, b.advance)
	return b.result("advance")
}

func (b *builder) advance(s model.Sequence) {
	unused := ""
	value, ok := s.LastUsedValue()
	if !ok {
		if value, ok = s.CurrentValue(); !ok {
			return
		}
		unused = " WHERE start <> @value"
	}
	name := tsql.QuoteLiteral(b.name(s.Name, 2))
	// RESTART WITH would change the start value too. One that cycles can be on the
	// other side of its start.
	b.add(`DECLARE @value decimal(38, 0) = ` + string(value) + `, @count bigint, @first sql_variant;
SELECT @count = CASE WHEN (@value - start) * SIGN(step) >= 0 THEN FLOOR((@value - start) / step) + 1
	ELSE FLOOR((CASE WHEN step > 0 THEN high ELSE low END - start) / step) + FLOOR((@value - CASE WHEN step > 0 THEN low ELSE high END) / step) + 2 END
FROM (SELECT CONVERT(decimal(38, 0), start_value), CONVERT(decimal(38, 0), increment), CONVERT(decimal(38, 0), minimum_value), CONVERT(decimal(38, 0), maximum_value)
	FROM sys.sequences WHERE object_id = OBJECT_ID(` + name + `)) AS s (start, step, low, high)` + unused + `;
IF @count IS NOT NULL EXEC sys.sp_sequence_get_range ` + name + `, @count, @first OUTPUT;`)
}

func (b *builder) synonym(s model.Synonym) {
	b.add("CREATE SYNONYM " + b.name(s.Name, 2) + " FOR " + b.expression(s.ForObjectScript) + ";")
}

func (b *builder) xmlSchemaCollection(c model.XMLSchemaCollection) {
	b.add("CREATE XML SCHEMA COLLECTION " + b.name(c.Name, 2) + " AS " + b.expression(c.SchemaExpression) + ";")
}

func (b *builder) rule(r model.Rule) {
	b.legacy("RULE", "sys.sp_bindrule", r.Name, r.ExpressionScript, r.BoundTargets)
}

func (b *builder) defaultObject(d model.Default) {
	b.legacy("DEFAULT", "sys.sp_bindefault", d.Name, d.ExpressionScript, d.BoundTargets)
}

// legacy binds when the rows are there. A rule does not look at rows that exist,
// but would refuse those that come. And a table made after its type was bound
// takes the binding over, though the file may say that its column has none.
func (b *builder) legacy(kind, bind, name string, expression model.Script, targets []model.Reference) {
	name = b.name(name, 2)
	s := b.add("CREATE " + kind + " " + name + " AS " + b.expression(expression) + ";")
	// Extract does not say under which setting it was made. No name of a column can
	// be in it, so that what is in double quotes is a string.
	s.Settings.QuotedIdentifiers = !strings.Contains(expression.Text, `"`)
	for _, r := range targets {
		p, err := model.SplitName(r.Name)
		sql := "EXEC " + bind + " " + tsql.QuoteLiteral(name) + ", " + tsql.QuoteLiteral(model.JoinName(p...))
		switch {
		case err != nil || len(p) != 2 && len(p) != 3:
			b.invalid("the name %q", r.Name)
		case len(p) == 2: // a type; its columns are targets of their own
			sql += ", N'futureonly'"
		}
		b.add(sql + ";").AfterRows = true
	}
}
