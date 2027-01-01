package compare

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/model"
)

// oneCheck is a table with a check constraint, a function and a type.
func oneCheck(text string) *model.Model {
	m := &model.Model{}
	typ := func(of ...any) model.Relationship { return parts("Type", add(nil, "SqlTypeSpecifier", "", of...)) }
	add(m, "SqlDatabaseOptions", "", prop("Collation", "French_CI_AS"))
	add(m, "SqlUserDefinedDataType", "[dbo].[Al]", refs("Schema", "[dbo]"), refs("Type", "[varchar]"), prop("Length", "9"))
	add(m, "SqlScalarFunction", "[dbo].[F]", typ(refs("Type", "[dbo].[Al]")))
	add(m, "SqlTable", "[dbo].[t]", parts("Columns", column("[dbo].[t]", "a"), column("[dbo].[t]", "b"),
		add(nil, "SqlComputedColumn", "[dbo].[t].[c]", script("ExpressionScript", "b + 1"), prop("IsPersisted", "True"))))
	check(m, "[dbo].[CK]", "[dbo].[t]", text)
	return m
}

func trialOf(t *testing.T, m *model.Model) (*trial, error) {
	t.Helper()
	c := newComparer(m, m, Options{})
	for _, es := range c.expressions(c.source) {
		if es[0].place == asCheck {
			return c.trial(c.source, c.library(c.source), es[0])
		}
	}
	t.Fatal("no expression")
	return nil, nil
}

// A call is a column of the type that the function gives, and only the columns that are named are there.
func TestTrial(t *testing.T) {
	x, err := trialOf(t, oneCheck("dbo.f(A, default, dbo.[F](1)) = 'y' and c > 1 -- end"))
	if err != nil {
		t.Fatal(err)
	}
	const want = `CREATE TABLE #gosqlpackage_expression (
[b] [int],
[c] AS (b + 1
) PERSISTED,
[x1] [varchar](9) COLLATE French_CI_AS,
[a] [int],
[x1_1] AS (A
),
[x2] [varchar](9) COLLATE French_CI_AS,
[x2_1] AS (1
),
[x1_3] AS ( [x2]
),
CHECK ([x1] = 'y' and c > 1 -- end
)
);
EXEC sys.sp_executesql N'SELECT N'''', definition FROM tempdb.sys.check_constraints WHERE parent_object_id = OBJECT_ID(N''tempdb..#gosqlpackage_expression'') UNION ALL SELECT name, definition FROM tempdb.sys.computed_columns WHERE object_id = OBJECT_ID(N''tempdb..#gosqlpackage_expression'')';`
	if x.sql != want {
		t.Errorf("got\n%s", x.sql)
	}
	x.answers = map[string]string{"": "([x1]='y' AND [c]>(1))", "x1_1": "([a])", "x1_3": "([x2])", "x2_1": "((1))"}
	if got := x.normal(); got.refused != "" || got.text != "([dbo].[f]([a],DEFAULT,[dbo].[F]((1)))='y' AND [c]>(1))" {
		t.Errorf("got %+v", got)
	}
	delete(x.answers, "x1_1")
	if got := x.normal(); got.refused == "" {
		t.Errorf("an argument is missing: %+v", got)
	}
}

// What could end the parentheses around it, and so be a statement, is not sent.
func TestTrialRefused(t *testing.T) {
	for _, text := range []string{"1 = 1); DROP TABLE x; SELECT (1", "1 = 1) --", "a = 'x", "a = 1 /*", "dbo.F(a", "a = [x"} {
		if x, err := trialOf(t, oneCheck(text)); !errors.Is(err, errNoExpression) {
			t.Errorf("%q: %v, %+v", text, err, x)
		}
	}
	// A collation is no place for more, either.
	m := oneCheck("b > 1")
	m.Elements[0].Property("Collation").Value = "X); DROP TABLE x --"
	m.Elements[3].Relationship("Columns")[1].Element.Relationship("TypeSpecifier")[0].Element.Relationship("Type")[0].Reference.Name = "[varchar]"
	if x, err := trialOf(t, m); err != nil || strings.Contains(x.sql, "DROP") || !strings.Contains(x.sql, "[varchar]") {
		t.Errorf("%v, %+v", err, x)
	}
	// Nor is the prefix of our names one that the text has.
	if x, err := trialOf(t, oneCheck("dbo.F(a) <> '[X1]'")); err != nil || x.prefix != "x_" {
		t.Errorf("%v, %+v", err, x)
	}
	m = oneCheck("dbo.F(1) = 'y' and c > 1") // c = x1 + 1
	columns := m.Elements[3].Relationship("Columns")
	columns[1].Element.Name = "[dbo].[t].[x1]"
	columns[2].Element.Property("ExpressionScript").Value = "x1 + 1"
	if x, err := trialOf(t, m); err != nil || x.prefix != "x_" {
		t.Errorf("%v, %+v", err, x)
	}
}

type offline struct{ asked int }

var errOffline = errors.New("offline")

func (o *offline) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	o.asked++
	return nil, errOffline
}

// The server is asked only when an expression differs in more than its tokens, and that it does not
// answer is an error.
func TestNormalizeAsks(t *testing.T) {
	for _, c := range []struct {
		text  string
		asked int
	}{{"([a]>(1))", 0}, {"a  >  1", 0}, {"a > 2", 1}} {
		o := &offline{}
		_, err := Compare(t.Context(), oneCheck(c.text), oneCheck("([a]>(1))"), Options{Normalize: o})
		if o.asked != c.asked || errors.Is(err, errOffline) != (c.asked > 0) {
			t.Errorf("%s: asked %d times, %v", c.text, o.asked, err)
		}
	}
}

// What only one side has is no matter of how it is written.
func TestUncertain(t *testing.T) {
	filtered := func(of ...any) *model.Model {
		m := &model.Model{}
		table(m, "[dbo].[t]", "a")
		add(m, "SqlIndex", "[dbo].[t].[i]", append(of, refs("IndexedObject", "[dbo].[t]"))...)
		return m
	}
	typeWith := func(text string) *model.Model {
		m := &model.Model{}
		add(m, "SqlTableType", "[dbo].[tt]", parts("Constraints", add(nil, "SqlTableTypeCheckConstraint", "", script("CheckExpressionScript", text))))
		return m
	}
	for _, c := range []struct {
		name      string
		a, b      *model.Model
		uncertain bool
	}{
		{"filter changed", filtered(script("FilterPredicate", "a > 1")), filtered(script("FilterPredicate", "a > 2")), true},
		{"filter added", filtered(script("FilterPredicate", "a > 1")), filtered(), false},
		{"check of a type", typeWith("a > 1"), typeWith("a > 2"), true},
		{"more checks of a type", typeWith("a > 1"), func() *model.Model {
			m := typeWith("a > 1")
			r := &m.Elements[0].Relationships[0]
			r.Entries = append(r.Entries, r.Entries[0])
			return m
		}(), false},
	} {
		d := diff(t, c.a, c.b, Options{})
		if len(d.Changes) != 1 || (d.Changes[0].Uncertain != "") != c.uncertain {
			t.Errorf("%s: %+v", c.name, d.Changes)
		}
	}
}
