//go:build livedb

package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/internal/output"
)

// TestLiveCompare compares a database with its own package and with one of a project's text, on either side, and two databases.
func TestLiveCompare(t *testing.T) {
	const name = "gsp_cli_compare"
	_, run, side := liveDatabase(t, name)
	run(t.Context(), "CREATE DATABASE "+name)
	run(t.Context(), "CREATE TABLE "+name+".dbo.T (id int NOT NULL CONSTRAINT C CHECK (id BETWEEN 1 AND 2))")
	run(t.Context(), "USE "+name+"; EXEC ('CREATE USER u WITHOUT LOGIN'); EXEC ('CREATE PROCEDURE dbo.X WITH ENCRYPTION AS SELECT 1'); USE master")

	allow := "/p:AllowUnsupportedObjects=True"
	file := filepath.Join(t.TempDir(), "own.dacpac")
	r, err := Read(append(side("s"), "/a:Extract", "/tf:"+file, allow), Env{})
	if err == nil {
		_, err = Run(t.Context(), r)
	}
	if err != nil {
		t.Fatal(err)
	}

	res, err := runCompare(t, append(side("s"), "/tf:"+file)...)
	if e, ok := err.(*output.Error); !ok || e.Code != output.CodeUnsupported || !strings.HasPrefix(e.Message, "the source: ") || !strings.Contains(rowsOf(res, "unsupported"), "[dbo].[X]") {
		t.Fatalf("an encrypted module: %v, %+v", err, res)
	}
	own := append(side("t"), "/sf:"+file, allow)
	for what, args := range map[string][]string{"source": append(side("s"), "/tf:"+file, allow), "target": own, "both": append(append(side("s"), side("t")...), allow)} {
		res, err := runCompare(t, args...)
		if err != nil || field(res, "equal") != "true" || !strings.Contains(rowsOf(res, "unsupported"), "[dbo].[X]") {
			t.Errorf("its own package, the database as %s: %v, %+v", what, err, res)
		}
	}
	// The server is asked, whichever side it is.
	written := testPackage(t, check("C", "id BETWEEN 1 AND 2")+`<Element Type="SqlProcedure" Name="[dbo].[X]" />`, nil, 0)
	for what, args := range map[string][]string{"source": append(side("s"), "/tf:"+written, allow), "target": append(side("t"), "/sf:"+written, allow)} {
		res, err := runCompare(t, args...)
		if err != nil || strings.Contains(rowsOf(res, "changes"), "[dbo].[C]") || strings.Contains(rowsOf(res, "changes"), "[dbo].[X]") || field(res, "uncertain") != "0" {
			t.Errorf("the text of a project, the database as %s: %v, %s", what, err, rowsOf(res, "changes"))
		}
	}
	run(t.Context(), "ALTER TABLE "+name+".dbo.T ADD a int NULL")
	if res, err = runCompare(t, own...); err != nil || rowsOf(res, "changes") != "Alter Table [dbo].[T] " {
		t.Errorf("a new column: %v, %s", err, rowsOf(res, "changes"))
	}
}
