package cli

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
	"github.com/radix29/gosqlpackage/internal/output"
)

// Each option of package compare but Normalize, a connection, is a property, with the same default.
func TestCompareOptions(t *testing.T) {
	for f, v := range reflect.ValueOf(compare.DefaultOptions()).Fields() {
		if f.Name == "Normalize" {
			continue
		}
		i := slices.IndexFunc(properties, func(p property) bool { return p.name == f.Name && p.actions&deploys == deploys })
		if i < 0 {
			t.Errorf("no property %s", f.Name)
			continue
		}
		if got := v.Bool(); got != (properties[i].def == "True") {
			t.Errorf("%s is %v, want %s", f.Name, got, properties[i].def)
		}
		if p := findProperty(Compare, f.Name); p == nil {
			t.Errorf("Compare has no property %s", f.Name)
		}
	}
	options := func(args ...string) compare.Options {
		r, err := Read(append([]string{"/a:Compare", "/sf:x", "/tf:y"}, args...), Env{})
		if err != nil {
			t.Fatal(err)
		}
		return r.compareOptions()
	}
	// But for the permissions, which a package does not have by default.
	want := compare.DefaultOptions()
	want.IgnorePermissions = true
	if got := options(); got != want {
		t.Errorf("the defaults: %+v", got)
	}
	want.IgnorePermissions, want.IgnoreWhitespace, want.IgnoreColumnOrder = false, false, true
	if got := options("/p:IgnorePermissions=False", "/p:IgnoreWhitespace=False", "/p:IgnoreColumnOrder=True"); got != want {
		t.Errorf("%+v", got)
	}
}

func check(name, expression string) string {
	return `<Element Type="SqlCheckConstraint" Name="[dbo].[` + name + `]">
	<Property Name="CheckExpressionScript"><Value><![CDATA[` + expression + `]]></Value></Property>
	<Relationship Name="DefiningTable"><Entry><References Name="[dbo].[T]" /></Entry></Relationship>
</Element>`
}

func view(text string) string {
	return `<Element Type="SqlView" Name="[dbo].[V]">
	<Property Name="QueryScript"><Value><![CDATA[` + text + `]]></Value></Property>
	<Relationship Name="Schema"><Entry><References ExternalSource="BuiltIns" Name="[dbo]" /></Entry></Relationship>
</Element>`
}

func runCompare(t *testing.T, args ...string) (*output.Result, error) {
	t.Helper()
	r, err := Read(append([]string{"/a:Compare"}, args...), Env{})
	if err != nil {
		t.Fatal(err)
	}
	return Run(context.Background(), r)
}

func TestCompare(t *testing.T) {
	long := "SELECT " + strings.Repeat("1 + ", 50)
	a := testPackage(t, check("C", "[id] BETWEEN 1 AND 2")+check("D", "[id]>(0)")+view(long+"2 AS [n]"), nil, 0)
	b := testPackage(t, check("C", "[id]>=(1) AND [id]<=(2)")+check("E", "[id]>(0)")+view(long+"3 AS [n]"), nil, 0)
	res, err := runCompare(t, "/sf:"+a, "/tf:"+b, "/OutputFormat:json")
	if err != nil || len(res.Warnings) > 0 {
		t.Fatal(err, res.Warnings)
	}
	for key, want := range map[string]string{"source": a, "target": b, "targetPlatform": "SQL Server 2016", "equal": "false", "creates": "1", "alters": "2", "drops": "1", "uncertain": "1"} {
		if got := field(res, key); got != want {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
	got := strings.Split(rowsOf(res, "changes"), "|")
	if len(got) != 4 || !strings.HasPrefix(got[0], "Alter CheckConstraint [dbo].[C] only the text") || got[1] != "Create CheckConstraint [dbo].[D] " ||
		got[2] != "Alter View [dbo].[V] " || got[3] != "Drop CheckConstraint [dbo].[E] " {
		t.Errorf("changes: %q", got)
	}
	if got := rowsOf(res, "properties"); !strings.Contains(got, "CheckConstraint [dbo].[C] CheckExpressionScript [id] BETWEEN 1 AND 2 [id]>=(1) AND [id]<=(2) only") ||
		!strings.Contains(got, long+"2 AS [n]") {
		t.Errorf("properties: %s", got)
	}
	// In a table for the eye, where a long text differs.
	if res, err = runCompare(t, "/sf:"+a, "/tf:"+b); err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(res, "properties"); !strings.Contains(got, " + 1 + 2 AS [n] …") || !strings.Contains(got, " + 1 + 3 AS [n] ") || strings.Contains(got, long) {
		t.Errorf("properties: %s", got)
	}
	res, err = runCompare(t, "/sf:"+a, "/tf:"+a)
	if err != nil || field(res, "equal") != "true" || rowsOf(res, "changes") != "" {
		t.Errorf("with itself: %v, %+v", err, res)
	}
}

func TestCompareRefuses(t *testing.T) {
	a := testPackage(t, "", nil, 0)
	junk := filepath.Join(t.TempDir(), "junk.dacpac")
	if err := os.WriteFile(junk, []byte("not a zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	for line, want := range map[string]struct {
		code    output.Code
		message string
	}{
		"/sf:" + a:                    {output.CodeUsageError, "needs /TargetFile: or /TargetServerName:"},
		"/tf:" + a:                    {output.CodeUsageError, "needs /SourceFile: or /SourceServerName:"},
		"/sf:" + a + "|/tsn:x":        {output.CodeUsageError, "needs /TargetDatabaseName:"},
		"/sf:" + a + "|/tf:no.dacpac": {output.CodeUsageError, "/TargetFile: "},
		"/sf:" + a + "|/tf:" + junk:   {output.CodeGeneralError, junk},
		"/sf:" + a + "|/tsn:127.0.0.1,9|/tdn:d|/tu:u|/tp:p": {output.CodeConnectionFailed, "the target: "},
	} {
		_, err := runCompare(t, strings.Split(line, "|")...)
		if e, ok := err.(*output.Error); !ok || e.Code != want.code || !strings.Contains(e.Message, want.message) {
			t.Errorf("%s: %v", line, err)
		}
	}
}

// What a side left out is not missing there, nor is what goes with it.
func TestCompareLeftOut(t *testing.T) {
	x := &schemaSide{ReadResult: dac.ReadResult{Model: &model.Model{}, LeftOut: []ddl.Refused{
		{Element: &model.Element{Type: "SqlTable", Name: "[dbo].[T]"}}, {Element: &model.Element{Type: "SqlDatabaseOptions"}}}}}
	to := func(typ, name, relationship, of string) *model.Element {
		e := &model.Element{Type: typ, Name: name}
		if of != "" {
			e.Relationships = []model.Relationship{{Name: relationship, Entries: []model.Entry{{Reference: &model.Reference{Name: of}}}}}
		}
		return e
	}
	for _, tc := range []struct {
		e    *model.Element
		want bool
	}{
		{to("SqlTable", "[DBO].[t]", "", ""), true},
		{to("SqlView", "[dbo].[T]", "", ""), false},
		{to("SqlTable", "[dbo].[T2]", "", ""), false},
		{to("SqlIndex", "[dbo].[T].[i]", "IndexedObject", "[dbo].[T]"), true},
		{to("SqlExtendedProperty", "[p]", "Host", "[dbo].[T].[c]"), true},
		{to("SqlForeignKeyConstraint", "[dbo].[F]", "ForeignTable", "[dbo].[T]"), false},
		{to("SqlDatabaseOptions", "", "", ""), false},
	} {
		if got := x.leftOut(tc.e); got != tc.want {
			t.Errorf("%s %s: %v", tc.e.Type, tc.e.Name, got)
		}
	}
	x.Model.CaseSensitive = true
	if x.leftOut(to("SqlTable", "[dbo].[t]", "", "")) {
		t.Error("another name was taken for it")
	}
}
