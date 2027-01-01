package ddl

import (
	"context"
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/model"
)

// typeNamed is a type of the server as testdata/types.txt writes it.
func typeNamed(t *testing.T, s string) model.DataType {
	t.Helper()
	m := regexp.MustCompile(`^(\w+)(?:\((\w+)(?:,(\d+))?\))?$`).FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("the type %q", s)
	}
	out := model.DataType{Type: model.Reference{External: "BuiltIns", Name: "[" + m[1] + "]"}}
	n, _ := strconv.Atoi(m[2])
	switch {
	case m[2] == "max":
		out.IsMax = true
	case strings.Contains("decimal numeric", m[1]):
		out.Precision = n
		out.Scale, _ = strconv.Atoi(m[3])
	case m[1] == "float":
		if out.Precision = n; n == 0 {
			out.Precision = 53
		}
	case strings.Contains("datetime2 datetimeoffset time", m[1]) && m[2] != "":
		out.Scale = n
	default:
		out.Length = n
	}
	return out
}

// TestTypeChanges compares with what Microsoft's guards, and with what the server did to extreme values.
func TestTypeChanges(t *testing.T) {
	text, err := os.ReadFile("testdata/types.txt")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for line := range strings.Lines(string(text)) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		head, all, ok := strings.Cut(strings.TrimSpace(line), ": ")
		from, verdict, ok2 := strings.Cut(head, " > ")
		if !ok || !ok2 {
			t.Fatalf("the line %q", line)
		}
		was := typeNamed(t, from)
		for _, to := range strings.Fields(all) {
			is := typeNamed(t, to)
			n++
			if got := blocksRows(was, is); got != (verdict == "guard") {
				t.Errorf("%s > %s is %s, blocks %v", from, to, verdict, got)
			}
			if verdict != "lossy" && verdict != "same" {
				continue
			}
			// Not every text is XML, nor every binary a text, though those that were tried are.
			careful := verdict == "same" && (to == "xml" || strings.Contains(from, "binary") && strings.Contains(to, "char"))
			if got := keepsValues(was, is); got != (verdict == "same" && !careful) {
				t.Errorf("%s > %s is %s, keeps the values %v", from, to, verdict, got)
			}
		}
	}
	if n < 2500 {
		t.Errorf("only %d pairs", n)
	}
	if x := typeNamed(t, "nvarchar(max)"); blocksRows(x, x) || !keepsValues(x, x) {
		t.Error("a type to itself")
	}
	if !slices.Contains(unguarded["varchar"], "json") || blocksRows(typeNamed(t, "varchar(50)"), typeNamed(t, "json")) || keepsValues(typeNamed(t, "varchar(50)"), typeNamed(t, "json")) {
		t.Error("a text that becomes json")
	}
}

func TestCodePageOf(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"SQL_Latin1_General_CP1_CI_AS", "Latin1_General_100_BIN2", true},
		{"SQL_Latin1_General_CP1_CI_AS", "SQL_Latin1_General_CP850_BIN", false},
		{"Latin1_General_CI_AS", "Cyrillic_General_CI_AS", false},
		{"Latin1_General_100_CI_AS_SC_UTF8", "Latin1_General_100_CI_AS_SC", false},
	} {
		if got := codePageOf(c.a) == codePageOf(c.b); got != c.same {
			t.Errorf("%s and %s: %v", c.a, c.b, got)
		}
	}
}

// What an alias type stands for can change while the file of the table says the same: an alert, but no guard, as with Microsoft's.
func TestAlertOfAliasType(t *testing.T) {
	typed := func(name string, external bool) []model.Relationship {
		r := to("Type", name)
		if external {
			r.Entries[0].Reference.External = "BuiltIns"
		}
		return []model.Relationship{r}
	}
	models := func(length string) []*model.Element {
		es := aroundModel()
		alias := related("SqlUserDefinedDataType", "[dbo].[al]", append(typed("[varchar]", true), to("Schema", "[dbo]"))...)
		alias.Properties = []model.Property{{Name: "Length", Value: length}}
		for i, n := range es[1].Relationships[0].Entries { // [dbo].[u], on which there is less
			n.Element.Name = []string{"[dbo].[u].[a]", "[dbo].[u].[b]"}[i]
		}
		es[1].Relationships[0].Entries[1].Element.Relationships[0].Entries[0].Element.Relationships = typed("[dbo].[al]", false)
		return append(es, alias)
	}
	for _, c := range []struct {
		length string
		alerts int
	}{{"10", 1}, {"30", 0}} {
		from, on := models(c.length), models("20")
		w := pairOf(&model.Model{Elements: from}, &model.Model{Elements: on}, 17)
		w.Changes = []Change{w.Alteration(elementNamed(t, from, "[dbo].[al]"), elementNamed(t, on, "[dbo].[al]"), []string{"Length"})}
		a := w.Around()
		if len(a.Kept) > 0 || len(a.Tables) != 1 {
			t.Fatalf("kept %v, %d tables", a.Kept, len(a.Tables))
		}
		alerts := w.Alerts(w.Settle(slices.Concat(a.Replace, a.Tables)))
		if len(alerts) != c.alerts || len(w.Guards(alerts)) != 0 {
			t.Errorf("to %s: %v", c.length, alerts)
		}
		if c.alerts == 1 && !strings.Contains(alerts[0].Message, "[dbo].[u].[b] changes from varchar(20) to varchar(10)") {
			t.Error(alerts[0].Message)
		}
	}
}

// A policy can hide the rows from who asks, so that the server is asked for their number too.
func TestGuardOfHiddenRows(t *testing.T) {
	m := corpusModel(t, "17/options")
	g := New(m, model.Platform{Major: 17})
	w := Work{Source: g, Target: g}
	n := 0
	for _, e := range m.Elements {
		if e.Type != "SqlTable" {
			continue
		}
		hidden := len(g.PoliciesOn(e)) > 0
		guards := w.Guards(w.Alerts([]Change{{Target: e}}))
		if len(guards) != 1 || !guards[0].Guard || strings.Contains(guards[0].SQL, "sys.partitions") != hidden {
			t.Errorf("%s: %v", e.Name, guards)
		}
		if hidden {
			n++
		}
	}
	if n == 0 {
		t.Error("no table with a policy")
	}
}

// The collation of the database counts for a column without one.
func TestAlertOfCollation(t *testing.T) {
	m := &model.Model{Elements: []*model.Element{{Type: "SqlDatabaseOptions", Properties: []model.Property{{Name: "Collation", Value: "Latin1_General_CI_AS"}}}}}
	w := Work{Target: New(m, model.Platform{})}
	c := &model.Element{Type: "SqlSimpleColumn"}
	if got := w.collationOf(c); got != "Latin1_General_CI_AS" {
		t.Error(got)
	}
	c.Properties = []model.Property{{Name: "Collation", Value: "Greek_CI_AS"}}
	if got := w.collationOf(c); got != "Greek_CI_AS" {
		t.Error(got)
	}
}

// A guard that finds rows is not tried again, and nothing runs after it.
func TestRunEndsAtGuard(t *testing.T) {
	e := &model.Element{Type: "SqlTable", Name: "[dbo].[t]"}
	ran := 0
	err := Run(t.Context(), []Statement{{Element: e, Guard: true}, {Element: &model.Element{Type: "SqlTable", Name: "[dbo].[u]"}, Guard: true}, {Element: e, stage: stageObjects}}, func(context.Context, Statement) error {
		ran++
		return refusal(16)
	})
	if !errors.Is(err, refusal(16)) || ran != 1 {
		t.Errorf("%d ran, %v", ran, err)
	}
}
