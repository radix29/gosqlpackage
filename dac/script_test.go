package dac

import (
	"bytes"
	"encoding/xml"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

func scriptOf(t *testing.T, p *Plan, o ScriptOptions) string {
	t.Helper()
	var b bytes.Buffer
	if err := p.Script(&b, o); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// inOrder fails t unless parts come one after the other.
func inOrder(t *testing.T, text string, parts ...string) {
	t.Helper()
	at := 0
	for _, p := range parts {
		i := strings.Index(text[at:], p)
		if i < 0 {
			t.Errorf("no %q, or not there:\n%.3000s", p, text[at:])
			return
		}
		at += i + len(p)
	}
}

func shopPlan(t *testing.T, edit func(*PublishOptions)) *Plan {
	t.Helper()
	o := DefaultPublishOptions()
	o.Variables = map[string]string{"REGION": "north"}
	o.DeferConstraintChecks = true
	edit(&o)
	p, err := NewPlan(t.Context(), modelOf(t, "projects/shop"), modelOf(t, "17/empty"), o)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestScript(t *testing.T) {
	p := shopPlan(t, func(*PublishOptions) {})
	p.Skipped = []SkippedRefactoring{{Refactoring{Key: key1, ElementType: "SqlTable", ElementName: "[a].[it's]", NewName: "b"}, "it is not there"}}
	p.Triggers = []*model.Element{{Type: "SqlDatabaseDdlTrigger", Name: "[on]"}, {Type: "SqlDatabaseDdlTrigger", Name: "[goes]"}}
	p.Stays = map[*model.Element]bool{p.Triggers[0]: true}
	s := scriptOf(t, p, ScriptOptions{Database: "shop", DataPath: `D:\data\`, PreDeploy: "\ufeffPRINT 'pre $(Region)';\r\ngo\r\n", PostDeploy: "PRINT 'post';",
		Backup: true, SingleUser: true, StateChecks: true, Transaction: true, SwitchOffTriggers: true})
	inOrder(t, s, ":setvar DatabaseName \"shop\"\n", ":setvar DefaultFilePrefix \"shop\"\n", `:setvar DefaultDataPath "D:\data\"`, `:setvar Region "north"`, ":on error exit\n", "SET NOEXEC ON;",
		"DB_ID(N'$(DatabaseName)') IS NULL", "BACKUP DATABASE [$(DatabaseName)]", "USE [$(DatabaseName)];", "SET SINGLE_USER", "DISABLE TRIGGER [on], [goes] ON DATABASE", "GO\nPRINT 'pre $(Region)';\nGO\n",
		"is skipped: SqlTable [a].[it''s]", "BEGIN TRANSACTION;", "CREATE TABLE [stock].[Part]", "N'$(Region)'", "COMMIT TRANSACTION;", key1, "PRINT 'post';", "ENABLE TRIGGER [on] ON DATABASE", "SET MULTI_USER", "Update complete.")
	// An option of the database is not for a transaction.
	if begin, alter := strings.Index(s, "BEGIN TRANSACTION"), strings.Index(s, "SET DISABLE_BROKER"); alter > begin {
		t.Error("an option of the database is changed in a transaction")
	}
	if strings.Contains(s, "north'") || strings.Contains(s, "\ufeff") || strings.Contains(s, "GO\nGO") {
		t.Error(s)
	}

	s = scriptOf(t, p, ScriptOptions{Database: "a]b'c", Create: true, Drop: true, Backup: true, StateChecks: true, CommentVariables: true})
	inOrder(t, s, "/*\n:setvar DatabaseName \"a]b'c\"", "*/\nGO\n:on error exit", "DROP DATABASE [a]]b'c]", "CREATE DATABASE [a]]b'c] COLLATE ", "USE [a]]b'c];")
	for _, no := range []string{"BACKUP", "RAISERROR", "TRIGGER [", "BEGIN TRAN"} {
		if strings.Contains(s, no) {
			t.Errorf("there is %s", no)
		}
	}
	if s = scriptOf(t, p, ScriptOptions{Database: "x", Create: true}); strings.Contains(s, "DROP DATABASE") {
		t.Error("a database is dropped that nobody asked to drop")
	}

	p.variables = map[string]string{"Region": "a\n:!! rm"}
	if err := p.Script(&bytes.Buffer{}, ScriptOptions{Database: "x"}); !errors.Is(err, ErrOptions) {
		t.Errorf("a value of two lines: %v", err)
	}
	p.variables = map[string]string{"Region": `a "b"`}
	inOrder(t, scriptOf(t, p, ScriptOptions{Database: "x"}), `:setvar Region "a ""b"""`)
}

// A text of a database may have what sqlcmd takes for a variable.
func TestScriptVariables(t *testing.T) {
	s := &scripter{known: map[string]bool{"region": true}}
	for _, c := range []struct{ sql, want string }{
		{"SELECT '$(Region)', '$(REGION)'", "SELECT '$(Region)', '$(REGION)'"},
		{"SELECT '$(x)'", "DECLARE @sql nvarchar(max) = CONVERT(nvarchar(max), N'') + N'SELECT ''$' + N'(x)''';\nEXEC (@sql);"},
		{"SELECT 1 -- $(", "DECLARE @sql nvarchar(max) = CONVERT(nvarchar(max), N'') + N'SELECT 1 -- $' + N'(';\nEXEC (@sql);"},
	} {
		if got := s.text(c.sql, nil); got != c.want {
			t.Errorf("got %s", got)
		}
	}
	if got := s.text("SELECT 'a', 'a'", [][2]string{{"'a', 'a'", "'$(Region)', 'a'"}}); got != "SELECT '$(Region)', 'a'" {
		t.Errorf("got %s", got)
	}
	if got := comment("a */ b $(c)\n:!! x"); got != "a * / b $ (c) :!! x" {
		t.Errorf("got %q", got)
	}
	if got := Unset(modelOf(t, "projects/shop"), nil); !slices.Equal(got, []string{"Region"}) {
		t.Errorf("got %v", got)
	}
}

func TestPlanScriptOptions(t *testing.T) {
	// The tables of the package without one of their constraints.
	target := modelOf(t, "projects/shop")
	target.Elements = slices.DeleteFunc(target.Elements, func(e *model.Element) bool {
		return e.Type == "SqlCheckConstraint" || e.Type == "SqlForeignKeyConstraint" || e.Type == "SqlIndex"
	})
	plan := func(edit func(*PublishOptions)) *Plan {
		o := DefaultPublishOptions()
		edit(&o)
		p, err := NewPlan(t.Context(), modelOf(t, "projects/shop"), target, o)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	count := func(p *Plan, text string) int { return strings.Count(statementsOf(p), text) }
	if p := plan(func(o *PublishOptions) {}); count(p, "NOCHECK") > 0 || len(p.Checks) > 0 || count(p, "ONLINE") > 0 {
		t.Errorf("without the options: %s", statementsOf(p))
	}
	p := plan(func(o *PublishOptions) { o.DeferConstraintChecks, o.PerformIndexOperationsOnline = true, true })
	// Two unnamed checks are one batch.
	if got := count(p, "WITH NOCHECK"); got != 4 || len(p.Checks) != 3 || count(p, "ONLINE = ON") != 1 {
		t.Errorf("%d not looked at, %d checks: %s", got, len(p.Checks), statementsOf(p))
	}
	if p = plan(func(o *PublishOptions) { o.DeferConstraintChecks, o.ScriptNewConstraintValidation = true, false }); count(p, "WITH NOCHECK") != 4 || len(p.Checks) > 0 {
		t.Errorf("%d checks: %s", len(p.Checks), statementsOf(p))
	}

	// With a table, its constraints are new on no rows.
	if p = shopPlan(t, func(*PublishOptions) {}); count(p, "NOCHECK") > 0 || len(p.Checks) > 0 {
		t.Errorf("new tables: %s", statementsOf(p))
	}

	for _, c := range []struct {
		name           string
		source, target string
		want           error
	}{{"older", "13/empty", "17/empty", nil}, {"newer", "17/empty", "13/empty", ErrPlatform}} {
		o := DefaultPublishOptions()
		if _, err := NewPlan(t.Context(), modelOf(t, c.source), modelOf(t, c.target), o); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		o.AllowIncompatiblePlatform = true
		if _, err := NewPlan(t.Context(), modelOf(t, c.source), modelOf(t, c.target), o); err != nil {
			t.Errorf("%s, allowed: %v", c.name, err)
		}
	}
	source, sensitive := modelOf(t, "17/empty"), modelOf(t, "17/empty")
	sensitive.CaseSensitive = true
	o := DefaultPublishOptions()
	if _, err := NewPlan(t.Context(), source, sensitive, o); !errors.Is(err, ErrCollation) {
		t.Errorf("got %v", err)
	}
	if _, err := NewPlan(t.Context(), sensitive, source, o); err != nil {
		t.Error(err)
	}
	o.VerifyCollationCompatibility = false
	if _, err := NewPlan(t.Context(), source, sensitive, o); err != nil {
		t.Error(err)
	}
}

func TestPlanNewDatabase(t *testing.T) {
	platform := model.Platform{Major: 17}
	for _, files := range []bool{true, false} {
		source := modelOf(t, "17/attributes")
		o := DefaultPublishOptions()
		o.PopulateFilesOnFileGroups = files
		p, err := NewPlan(t.Context(), source, NewDatabase(source, platform), o)
		if err != nil {
			t.Fatal(err)
		}
		if got := statementsOf(p); strings.Contains(got, "ADD FILE ") != files || !strings.Contains(got, "ADD FILEGROUP") {
			t.Errorf("files %v: %.2000s", files, got)
		}
	}
}

func TestReport(t *testing.T) {
	read := func(p *Plan) (alerts []string, items map[string][]string) {
		var b bytes.Buffer
		if err := p.Report(&b); err != nil {
			t.Fatal(err)
		}
		var r struct {
			XMLName xml.Name `xml:"http://schemas.microsoft.com/sqlserver/dac/DeployReport/2012/02 DeploymentReport"`
			Alerts  []struct {
				Name   string `xml:",attr"`
				Issues []struct {
					Value string `xml:",attr"`
					ID    string `xml:"Id,attr"`
				} `xml:"Issue"`
			} `xml:"Alerts>Alert"`
			Operations []struct {
				Name  string `xml:",attr"`
				Items []struct {
					Value  string `xml:",attr"`
					Type   string `xml:",attr"`
					Issues []struct {
						ID string `xml:"Id,attr"`
					} `xml:"Issue"`
				} `xml:"Item"`
			} `xml:"Operations>Operation"`
		}
		if err := xml.Unmarshal(b.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		for _, a := range r.Alerts {
			for _, i := range a.Issues {
				alerts = append(alerts, a.Name+" "+i.ID+" "+i.Value)
			}
		}
		items = map[string][]string{}
		for _, o := range r.Operations {
			for _, i := range o.Items {
				s := i.Type + " " + i.Value
				for _, x := range i.Issues {
					s += " #" + x.ID
				}
				items[o.Name] = append(items[o.Name], s)
			}
		}
		return alerts, items
	}
	alerts, items := read(shopPlan(t, func(*PublishOptions) {}))
	if len(alerts) > 0 || len(items) != 1 {
		t.Errorf("%v %v", alerts, items)
	}
	// As sqlpackage has them (docs/format.md).
	for _, want := range []string{"SqlTable [stock].[Part]", "SqlPermissionStatement Permission", "SqlForeignKeyConstraint Foreign Key: unnamed constraint on [dbo].[PartUse]",
		"SqlDefaultConstraint Default Constraint: unnamed constraint on [stock].[Part]", "SqlCheckConstraint Check Constraint: unnamed constraint on [stock].[Part]", "SqlExtendedProperty [stock].[Part].[MS_Description]"} {
		if !slices.Contains(items["Create"], want) {
			t.Errorf("no %s among %q", want, items["Create"])
		}
	}

	// A table that goes has the number of its alert.
	o := DefaultPublishOptions()
	dropAll(&o)
	p, err := NewPlan(t.Context(), modelOf(t, "17/empty"), modelOf(t, "17/schema"), o)
	if err != nil {
		t.Fatal(err)
	}
	alerts, items = read(p)
	if !slices.ContainsFunc(alerts, func(s string) bool { return strings.HasPrefix(s, string(ddl.DataIssue)+" 1 ") }) ||
		!slices.ContainsFunc(items["Drop"], func(s string) bool { return strings.HasPrefix(s, "SqlTable ") && strings.HasSuffix(s, " #1") }) {
		t.Errorf("%q %q", alerts, items["Drop"])
	}

	o.Refactorings = []Refactoring{{Key: key1, ElementType: "SqlSimpleColumn", ElementName: was, NewName: "placed"}}
	if p, err = NewPlan(t.Context(), modelOf(t, "17/schema"), before(t), o); err != nil {
		t.Fatal(err)
	}
	if _, items = read(p); !slices.Equal(items["Rename"], []string{"SqlSimpleColumn " + placed}) {
		t.Errorf("%q", items)
	}
}
