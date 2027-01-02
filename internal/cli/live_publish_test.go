//go:build livedb

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// with is a and more, in a slice of its own.
func with(a []string, more ...string) []string { return slices.Concat(a, more) }

// TestLivePublish makes a database of a project, changes it, and is stopped in each way that leaves it alone.
func TestLivePublish(t *testing.T) {
	const name = "gsp_cli_publish"
	db, run, side := liveDatabase(t, name)
	publish := func(args ...string) (exit int, stdout, stderr string) {
		t.Helper()
		exit, stdout, stderr = runMain(append(append(side("t"), "/a:Publish"), args...)...)
		for _, x := range side("t") {
			if p, ok := strings.CutPrefix(x, "/tp:"); ok && strings.Contains(stdout+stderr, p) {
				t.Error("the password is shown")
			}
		}
		return exit, stdout, stderr
	}
	expect := func(what string, wantExit int, want []string, args ...string) {
		t.Helper()
		exit, stdout, stderr := publish(args...)
		if exit != wantExit {
			t.Fatalf("%s: exit %d\n%s%s", what, exit, stdout, stderr)
		}
		for _, w := range want {
			if !strings.Contains(stdout+stderr, w) {
				t.Errorf("%s: no %q in\n%s%s", what, w, stdout, stderr)
			}
		}
	}
	value := func(q, want string) {
		t.Helper()
		var got string
		if err := db.QueryRowContext(t.Context(), q).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %q, %v, want %q", q, got, err, want)
		}
	}
	dir := t.TempDir()
	script, report := filepath.Join(dir, "x.sql"), filepath.Join(dir, "x.xml")
	shop := []string{"/sf:" + shopFile, "/v:Region=north"}

	// The script after the changes inserts a row that a constraint of the project refuses.
	expect("new", 5, []string{"CREATES_DATABASE: true", "STATEMENTS: 33", "APPLIED: 33", "COMPLETE: false", "before north", "after 33 of 33 statements", "SCRIPT: " + script}, with(shop, "/dsp:"+script, "/drp:"+report)...)
	for _, f := range []string{script, report} {
		if _, err := os.Stat(f); err != nil {
			t.Error(err)
		}
	}
	shop = with(shop, "/p:IgnorePostDeployScript=True")
	value("SELECT COUNT(*) FROM "+name+".sys.tables WHERE name IN ('Part', 'PartUse')", "2")
	expect("again", 0, []string{"CREATES_DATABASE: false", "STATEMENTS: 0", "COMPLETE: true"}, shop...)
	value("SELECT user_access_desc FROM sys.databases WHERE name = '"+name+"'", "MULTI_USER")

	// A table that only the target has, with a row.
	run(t.Context(), "CREATE TABLE "+name+".dbo.Extra (a int); INSERT "+name+".dbo.Extra VALUES (1)")
	lose := with(shop, "/p:DropObjectsNotInSource=True", "/p:IgnorePreDeployScript=True")
	expect("data loss", 7, []string{"data loss might occur", "Nothing was changed.", "COMPLETE: false", "=== RESULT 2: alerts"}, with(lose)...)
	value("SELECT COUNT(*) FROM "+name+".dbo.Extra", "1")
	expect("another name", 7, []string{"the database is not the one to confirm"}, with(lose, "/ConfirmDatabase:other", "/p:BlockOnPossibleDataLoss=False")...)
	value("SELECT COUNT(*) FROM "+name+".dbo.Extra", "1")
	expect("single user", 0, []string{"COMPLETE: true"}, with(lose, "/p:BlockOnPossibleDataLoss=False", "/p:DeployDatabaseInSingleUserMode=True", "/p:IncludeTransactionalScripts=True", "/ConfirmDatabase:"+name)...)
	value("SELECT COUNT(*) FROM "+name+".sys.tables WHERE name = 'Extra'", "0")
	value("SELECT user_access_desc FROM sys.databases WHERE name = '"+name+"'", "MULTI_USER")

	// A new database in its place, which is said before.
	exit, stdout, stderr := publish(with(shop, "/p:CreateNewDatabase=True", "/OutputFormat:json")...)
	if exit != 0 || !strings.Contains(stderr, "warning: The database "+name+" is dropped now") || !strings.Contains(stdout, `"complete": "true"`) {
		t.Errorf("anew: exit %d\n%s%s", exit, stdout, stderr)
	}
	exit, _, stderr = publish(with(shop, "/p:CreateNewDatabase=True", "/ConfirmDatabase:other")...)
	if exit != 7 || strings.Contains(stderr, "dropped now") {
		t.Errorf("anew, with another name: exit %d\n%s", exit, stderr)
	}
}

// TestLivePublishVariable has the name of the database in an object: the second Publish finds no difference. A row that a new constraint refuses ends it half way.
func TestLivePublishVariable(t *testing.T) {
	const name = "gsp_cli_publish_variable"
	db, run, side := liveDatabase(t, name)
	run(t.Context(), "CREATE DATABASE "+name)
	// The length is that of the whole text, as in a project's package.
	head, body := "CREATE VIEW [dbo].[V] AS", " SELECT N'$(DatabaseName) $(DefaultDataPath)' AS [n]"
	whole := strings.Replace(view(body), "</Element>", fmt.Sprintf(`<Annotation Type="SysCommentsObjectAnnotation"><Property Name="Length" Value="%d" />
	<Property Name="StartLine" Value="1" /><Property Name="StartColumn" Value="1" /><Property Name="HeaderContents" Value="%s" /></Annotation></Element>`, len(head+body), head), 1)
	file := asDacpac(t, testPackage(t, whole+check("C", "[id]>(5)"), nil, 0))
	args := append(side("t"), "/a:Publish", "/sf:"+file)
	run(t.Context(), "CREATE TABLE "+name+".dbo.T (id int NOT NULL); INSERT "+name+".dbo.T VALUES (1)")
	exit, stdout, stderr := runMain(args...)
	for _, want := range []string{"COMPLETE: false", "APPLIED: 2", "STATEMENTS: 3", `in the phase "check the rows against the new constraints", after 2 of 3`, "failed"} {
		if exit != 5 || !strings.Contains(stdout, want) {
			t.Fatalf("exit %d, no %q in\n%s%s", exit, want, stdout, stderr)
		}
	}
	run(t.Context(), "UPDATE "+name+".dbo.T SET id = 6")
	for i, want := range []string{"", "STATEMENTS: 0"} {
		if exit, stdout, stderr := runMain(args...); exit != 0 || !strings.Contains(stdout, want) {
			t.Errorf("run %d: exit %d\n%s%s", i, exit, stdout, stderr)
		}
	}
	var got string
	if err := db.QueryRowContext(t.Context(), "SELECT n FROM "+name+".dbo.V").Scan(&got); err != nil || !strings.HasPrefix(got, name+" ") || strings.Contains(got, "$(") {
		t.Errorf("%q, %v", got, err)
	}
}
