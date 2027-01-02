package cli

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/internal/output"
)

const (
	shopFile  = "../../dac/testdata/packages/projects/shop.dacpac"
	emptyFile = "../../dac/testdata/packages/17/empty.dacpac"
)

// Each option of a plan that is on or off is a property of Publish, with the default that the plan has too.
func TestPublishOptions(t *testing.T) {
	r, err := Read([]string{"/a:Script", "/sf:x.dacpac", "/tf:y.dacpac", "/op:z"}, Env{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.publishOptions()
	if err != nil {
		t.Fatal(err)
	}
	want := dac.DefaultPublishOptions()
	for f, v := range reflect.ValueOf(got).Fields() {
		if f.Type.Kind() != reflect.Bool || f.Name == "DeferConstraintChecks" {
			continue
		}
		if findProperty(Script, f.Name) == nil {
			t.Errorf("there is no property %s", f.Name)
		}
		if is := reflect.ValueOf(want).FieldByIndex(f.Index).Bool(); is != v.Bool() {
			t.Errorf("%s is %v by default, and %v in a plan", f.Name, v.Bool(), is)
		}
	}
}

func profileFile(t *testing.T, text string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "x.publish.xml")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

const project = "\ufeff" + `<?xml version="1.0" encoding="utf-8"?>
<Project ToolsVersion="14.0" xmlns="http://schemas.microsoft.com/developer/msbuild/2003">`

func TestProfile(t *testing.T) {
	file := profileFile(t, project+`
  <PropertyGroup>
    <IncludeCompositeObjects>True</IncludeCompositeObjects>
    <TargetDatabaseName>fromProfile</TargetDatabaseName>
    <DeployScriptFileName>x.sql</DeployScriptFileName>
    <ProfileVersionNumber>1</ProfileVersionNumber>
    <TargetConnectionString>Data Source=there;Integrated Security=False;User ID=u;Password=hunter2</TargetConnectionString>
    <dropobjectsnotinsource>true</dropobjectsnotinsource>
    <IgnoreComments>True</IgnoreComments>
    <ExcludeUsers>True</ExcludeUsers><ExcludeLogins>False</ExcludeLogins><DoNotDropTables>True</DoNotDropTables>
    <Whatever>1</Whatever>
  </PropertyGroup>
  <ItemGroup>
    <SqlCmdVariable Include="Region"><DefaultValue>d</DefaultValue><Value>north</Value></SqlCmdVariable>
    <SqlCmdVariable Include="Other"><Value>x</Value></SqlCmdVariable>
    <SqlCmdVariable Include="Unset"><DefaultValue>d</DefaultValue></SqlCmdVariable>
  </ItemGroup>
</Project>`)
	env := Env{ReadFile: os.ReadFile}
	r, err := Read([]string{"/a:Script", "/sf:x.dacpac", "/op:z", "/pr:" + file, "/p:IgnoreComments=False", "/v:region=south"}, env)
	if err != nil {
		t.Fatal(err)
	}
	o, err := r.publishOptions()
	if err != nil {
		t.Fatal(err)
	}
	if !o.DropObjectsNotInSource || o.Compare.IgnoreComments || !slices.Equal(o.ExcludeObjectTypes, []string{"Users"}) || !slices.Equal(o.DoNotDropObjectTypes, []string{"Tables"}) {
		t.Errorf("got %+v", o)
	}
	if want := map[string]string{"region": "south", "Other": "x"}; !reflect.DeepEqual(o.Variables, want) {
		t.Errorf("variables %v", o.Variables)
	}
	if c := r.connections["Target"]; c == nil || c.options.Server != "there" || c.options.Database != "fromProfile" || c.options.User != "u" {
		t.Errorf("target %+v", c)
	}
	warnings := strings.Join(r.Warnings, "\n")
	if !strings.Contains(warnings, "Whatever") || strings.Contains(warnings, "hunter2") || strings.Contains(warnings, "ProfileVersionNumber") {
		t.Errorf("warnings %s", warnings)
	}

	// What the command line says of the target wins.
	r, err = Read([]string{"/a:Script", "/sf:x.dacpac", "/op:z", "/pr:" + file, "/tsn:here", "/tdn:mine", "/tu:v", "/tp:p"}, env)
	if err != nil {
		t.Fatal(err)
	}
	if c := r.connections["Target"]; c.options.Server != "here" || c.options.Database != "mine" {
		t.Errorf("target %+v", c)
	}
	r, err = Read([]string{"/a:Script", "/sf:x.dacpac", "/op:z", "/pr:" + file, "/tf:y.dacpac"}, env)
	if err != nil || r.connections["Target"] != nil || r.profileDatabase != "fromProfile" || !strings.Contains(strings.Join(r.Warnings, "\n"), "/TargetFile") {
		t.Errorf("%v, %+v, %v", err, r.connections["Target"], r.Warnings)
	}

	for text, want := range map[string]string{
		"<Project>": "EOF",
		"<a/>":      "not a Project",
		"<Project><PropertyGroup><IgnoreComments>Maybe</IgnoreComments></PropertyGroup></Project>":                                      "True or False",
		"<Project><PropertyGroup><ExcludeTables>Maybe</ExcludeTables></PropertyGroup></Project>":                                        "ExcludeTables",
		"<Project><PropertyGroup><IgnoreComments>True</IgnoreComments><ignorecomments>False</ignorecomments></PropertyGroup></Project>": "twice",
	} {
		_, err := Read([]string{"/a:Script", "/sf:x.dacpac", "/op:z", "/pr:" + profileFile(t, text)}, env)
		if err == nil || !strings.Contains(hinted(err), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
	if _, err := Read([]string{"/a:Script", "/sf:x.dacpac", "/op:z", "/pr:/not/there.xml"}, env); err == nil {
		t.Error("a profile that is not there")
	}
}

func TestSameFile(t *testing.T) {
	dir := t.TempDir()
	there := filepath.Join(dir, "There.sql")
	if err := os.WriteFile(there, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	folds := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{filepath.Join(dir, "a.sql"), dir + "/./a.sql", true},
		{filepath.Join(dir, "a.sql"), filepath.Join(dir, "b.sql"), false},
		{filepath.Join(dir, "a.sql"), filepath.Join(dir, "A.SQL"), folds},
		{there, filepath.Join(dir, "THERE.sql"), folds},
		{there, filepath.Join(dir, "a.sql"), false},
		{"a.sql", filepath.Join(dir, "a.sql"), false},
		{filepath.Join(dir, "no", "a.sql"), filepath.Join(dir, "no", "a.sql"), true},
	} {
		if got := sameFile(c.a, c.b); got != c.want {
			t.Errorf("%s and %s: %v", c.a, c.b, got)
		}
	}
}

func TestScript(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.sql")
	base := []string{"/a:Script", "/sf:" + shopFile, "/tf:" + emptyFile}
	exit, stdout, stderr := runMain(append(base, "/tdn:shop", "/dsp:"+out, "/drp:"+out+".xml", "/v:Region=north", "/p:IgnorePostDeployScript=True")...)
	if exit != 0 {
		t.Fatalf("exit %d: %s", exit, stderr)
	}
	for _, want := range []string{"DATABASE: shop", "CREATES: 19", "SCRIPT: " + out, "REPORT: " + out + ".xml", "Create | ScalarFunction", "[stock].[Twice]"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("no %q in\n%s", want, stdout)
		}
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); !strings.Contains(s, `:setvar Region "north"`) || !strings.Contains(s, "before $(Region)") || strings.Contains(s, "after $(Region)") {
		t.Errorf("%s", s)
	}
	if b, err = os.ReadFile(out + ".xml"); err != nil || !strings.Contains(string(b), "<DeploymentReport") {
		t.Errorf("%v %s", err, b)
	}
	report := filepath.Join(dir, "report.xml")
	if exit, _, stderr = runMain("/a:DeployReport", "/sf:"+shopFile, "/tf:"+emptyFile, "/tdn:shop", "/op:"+report); exit != 0 {
		t.Fatalf("exit %d: %s", exit, stderr)
	}
	if b, err = os.ReadFile(report); err != nil || !strings.Contains(string(b), "<DeploymentReport") {
		t.Errorf("%v %s", err, b)
	}

	empty := filepath.Join(dir, "no")
	for _, c := range []struct {
		args string
		exit int
		want string
	}{
		{"/tdn:shop", 2, "needs /OutputPath"},
		{"/op:" + empty, 2, "needs /TargetDatabaseName"},
		{"/tdn:shop /op:" + empty + " /dsp:" + empty, 2, "/OutputPath is given"},
		{"/tdn:shop /dsp:" + empty + " /drp:" + empty, 2, "the same file"},
		{"/tdn:shop /op:" + filepath.Join(empty, "x.sql"), 2, "has to be there"},
		{"/tdn:shop /op:" + dir, 2, "is a folder"},
		{"/tdn:shop /op:" + out + " /of:False", 7, "is there already"},
		{"/tdn:shop /op:" + empty + " /p:DoNotEvaluateSqlCmdVariables=False", 2, "have no value: Region"},
		{"/tdn:shop /op:" + empty + " /p:ExcludeObjectTypes=Nothing", 2, "Nothing"},
	} {
		exit, stdout, stderr := runMain(append(base, strings.Fields(c.args)...)...)
		if exit != c.exit || !strings.Contains(stdout+stderr, c.want) {
			t.Errorf("%s: exit %d: %s", c.args, exit, stderr)
		}
		if _, err := os.Stat(empty); err == nil {
			t.Fatalf("%s: a file was written", c.args)
		}
	}
	if exit, stdout, stderr := runMain("/a:Script", "/sf:"+emptyFile, "/tf:../../dac/testdata/packages/13/empty.dacpac", "/tdn:x", "/op:"+empty); exit != 7 || !strings.Contains(stdout+stderr, "AllowIncompatiblePlatform") {
		t.Errorf("a newer platform: exit %d: %s", exit, stderr)
	}
}

// hinted is an error with its hint.
func hinted(err error) string {
	if e, ok := errors.AsType[*output.Error](err); ok {
		return e.Message + " " + e.Hint
	}
	return err.Error()
}
