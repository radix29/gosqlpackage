//go:build livedb

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLiveRegister registers a database with Publish, and has drift stop the next one, but only that which registers too.
func TestLiveRegister(t *testing.T) {
	const name = "gsp_cli_register"
	db, run, side := liveDatabase(t, name)
	unregister := `DECLARE @id uniqueidentifier = (SELECT instance_id FROM msdb.dbo.sysdac_instances WHERE instance_name = '` + name + `');
IF @id IS NOT NULL EXEC msdb.dbo.sp_sysdac_delete_instance @instance_id = @id;`
	run(t.Context(), unregister)
	t.Cleanup(func() { db.Exec(unregister) })
	expect := func(what, action string, wantExit int, want []string, args ...string) {
		t.Helper()
		exit, stdout, stderr := runMain(append(append(side("t"), "/a:"+action), args...)...)
		if exit != wantExit {
			t.Fatalf("%s: exit %d\n%s%s", what, exit, stdout, stderr)
		}
		for _, w := range want {
			if !strings.Contains(stdout+stderr, w) {
				t.Errorf("%s: no %q in\n%s%s", what, w, stdout, stderr)
			}
		}
	}
	report, script := filepath.Join(t.TempDir(), "drift.xml"), filepath.Join(t.TempDir(), "x.sql")
	shop := []string{"/sf:" + shopFile, "/v:Region=north", "/p:IgnorePostDeployScript=True", "/p:IgnorePreDeployScript=True", "/p:DropObjectsNotInSource=True"}
	register := with(shop, "/p:RegisterDataTierApplication=True")

	expect("new, not registered", "Publish", 0, []string{"COMPLETE: true"}, shop...)
	expect("no registration", "DriftReport", 8, []string{"not registered", "Nothing was written."}, "/op:"+report)
	if _, err := os.Stat(report); err == nil {
		t.Error("there is a report")
	}
	expect("registered", "Publish", 0, []string{"STATEMENTS: 0", "REGISTERED: true"}, register...)
	expect("no drift", "DriftReport", 0, []string{"DRIFTED: false", "ADDITIONS: 0"}, "/op:"+report)
	expect("registered again", "Publish", 0, []string{"REGISTERED: true"}, register...)

	run(t.Context(), "CREATE TABLE "+name+".dbo.Extra (a int)")
	expect("drift", "DriftReport", 0, []string{"DRIFTED: true", "ADDITIONS: 1", "Addition | Table | [dbo].[Extra]"}, "/op:"+report)
	b, err := os.ReadFile(report)
	if err != nil || !strings.Contains(string(b), `<Object Name="[Extra]" Parent="[dbo]" Type="SqlTable">`) {
		t.Errorf("%v\n%s", err, b)
	}
	expect("an older report", "DriftReport", 7, []string{"is there already"}, "/op:"+report, "/of:False")
	expect("stopped", "Publish", 7, []string{"has drifted", ": drift (1 row) ===", "[dbo].[Extra]", "Nothing was changed."}, with(register, "/dsp:"+script)...)
	if _, err := os.Stat(script); err == nil {
		t.Error("there is a script")
	}
	var n int
	if err := db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+name+".sys.tables WHERE name = 'Extra'").Scan(&n); err != nil || n != 1 {
		t.Errorf("%d tables, %v", n, err)
	}
	expect("all the same", "Publish", 0, []string{"COMPLETE: true", "REGISTERED: true"}, with(register, "/p:BlockWhenDriftDetected=False")...)
	expect("gone", "DriftReport", 0, []string{"DRIFTED: false"}, "/op:"+report)
	run(t.Context(), "CREATE TABLE "+name+".dbo.Extra (a int)")
	expect("drift, without registering", "Publish", 0, []string{"COMPLETE: true"}, shop...)
	// A new database in the place of one that has drifted keeps its registration.
	run(t.Context(), "CREATE TABLE "+name+".dbo.Extra (a int)")
	expect("anew", "Publish", 0, []string{"REGISTERED: true"}, with(register, "/p:CreateNewDatabase=True")...)
	expect("anew, no drift", "DriftReport", 0, []string{"DRIFTED: false"}, "/op:"+report)
}
