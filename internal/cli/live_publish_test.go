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

// TestLivePublishRows puts the rows of a package in the place of others, and is stopped by a row that refers to one of them.
func TestLivePublishRows(t *testing.T) {
	const name = "gsp_cli_publish_rows"
	db, run, side := liveDatabase(t, name)
	run(t.Context(), "CREATE DATABASE "+name)
	run(t.Context(), "CREATE TABLE "+name+".dbo.T (id int NOT NULL); INSERT "+name+".dbo.T VALUES (7), (8)")
	args := append(side("t"), "/a:Publish", "/sf:"+asDacpac(t, testPackage(t, "", ints(1, 2, 3), 3)))
	rows := func(want string) {
		t.Helper()
		var got string
		if err := db.QueryRowContext(t.Context(), "SELECT CONCAT(COUNT(*), ' ', MIN(id), ' ', MAX(id)) FROM "+name+".dbo.T").Scan(&got); err != nil || got != want {
			t.Errorf("rows %q, %v, want %q", got, err, want)
		}
	}
	for _, x := range []struct {
		property string
		exit     int
		want     []string
	}{
		{"", 0, []string{"COMPLETE: true", "ROWS: 3", "dbo    | T     | 3", "in the place of those that were in [dbo].[T]"}},
		{"/p:RebuildIndexesOfflineForDataPhase=True", 0, []string{"ROWS: 3"}},
	} {
		exit, stdout, stderr := runMain(append(args, strings.Fields(x.property)...)...)
		for _, want := range x.want {
			if exit != x.exit || !strings.Contains(stdout, want) || strings.Contains(stdout+stderr, "has no effect") {
				t.Errorf("exit %d, no %q in\n%s%s", exit, want, stdout, stderr)
			}
		}
		rows("3 1 3")
	}
	run(t.Context(), "CREATE UNIQUE INDEX U ON "+name+".dbo.T (id); CREATE TABLE "+name+".dbo.R (id int)")
	run(t.Context(), "USE "+name+"; ALTER TABLE dbo.R ADD CONSTRAINT F FOREIGN KEY (id) REFERENCES dbo.T (id); INSERT dbo.R VALUES (3); INSERT dbo.T VALUES (4); USE master")
	exit, stdout, _ := runMain(append(args, "/p:DropIndexesNotInSource=False")...)
	if exit != 7 || !strings.Contains(stdout, "[dbo].[R] to [dbo].[T] by [dbo].[F]") || !strings.Contains(stdout, "Nothing was changed.") {
		t.Errorf("referred: exit %d\n%s", exit, stdout)
	}
	rows("4 1 4")
}

// TestLivePublishVerification has something that only the target has in the way of a change. Microsoft's Publish goes on with VerifyDeployment=False and
// drops the index for good; ours puts it back. With a column that goes, a view bound to the schema is refused whatever the property is.
func TestLivePublishVerification(t *testing.T) {
	const name = "gsp_cli_publish_verify"
	db, run, side := liveDatabase(t, name)
	run(t.Context(), "CREATE DATABASE "+name)
	run(t.Context(), "CREATE TABLE "+name+".dbo.T (id smallint NOT NULL); CREATE INDEX I ON "+name+".dbo.T (id)")
	args := append(side("t"), "/a:Publish", "/sf:"+asDacpac(t, testPackage(t, "", nil, 0)), "/p:DropIndexesNotInSource=False", "/p:BlockOnPossibleDataLoss=False")
	publish := func(property string, wantExit int, want ...string) {
		t.Helper()
		exit, stdout, stderr := runMain(append(slices.Clone(args), "/p:"+property)...)
		for _, w := range append(want, "/p:"+property[:strings.Index(property, "=")]+"= has no effect here") {
			if exit != wantExit || !strings.Contains(stdout, w) {
				t.Errorf("%s: exit %d, no %q in\n%s%s", property, exit, w, stdout, stderr)
			}
		}
	}
	publish("VerifyDeployment=False", 0, "COMPLETE: true")
	var got string
	if err := db.QueryRowContext(t.Context(), "SELECT CONCAT(TYPE_NAME(c.system_type_id), ' ', i.name) FROM "+name+".sys.columns c JOIN "+name+".sys.indexes i ON i.object_id = c.object_id AND i.name = 'I' WHERE c.name = 'id'").Scan(&got); err != nil || got != "int I" {
		t.Errorf("%q, %v", got, err)
	}
	run(t.Context(), "ALTER TABLE "+name+".dbo.T ADD gone int")
	run(t.Context(), "EXEC "+name+".sys.sp_executesql N'CREATE VIEW dbo.V WITH SCHEMABINDING AS SELECT gone FROM dbo.T'")
	for _, property := range []string{"VerifyDeployment=False", "TreatVerificationErrorsAsWarnings=True"} {
		publish(property, 11, "SqlView [dbo].[V] stays, which needs it", "Nothing was changed.")
	}
}
