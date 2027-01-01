//go:build livedb

package dac

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/internal/catalog"
	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

// toVerify makes a database with names of each kind that stand for nothing, in each kind of module, and
// with what a BACPAC cannot hold.
func (s *liveServer) toVerify(t *testing.T, database, login string) {
	t.Helper()
	c := s.session(t, database, "")
	defer c.Close()
	for _, q := range []string{
		"CREATE TABLE dbo.Gone (a int)", "CREATE TABLE dbo.Kept (a int, late int)", "CREATE SCHEMA o", "CREATE SYNONYM dbo.Far FOR msdb.dbo.sysjobs", "CREATE SYNONYM dbo.Near FOR dbo.Kept",
		"CREATE SYNONYM dbo.Temp FOR tempdb.sys.objects", "CREATE SYNONYM dbo.Self FOR " + database + ".dbo.Kept", "CREATE SYNONYM dbo.None FOR dbo.Never",
		"CREATE VIEW dbo.V_gone AS SELECT a FROM dbo.Gone", "CREATE VIEW dbo.V_other AS SELECT name FROM msdb.dbo.sysjobs",
		"CREATE VIEW dbo.V_self AS SELECT a FROM " + database + ".dbo.Kept", "CREATE VIEW dbo.V_far AS SELECT name FROM dbo.Far",
		"CREATE VIEW dbo.V_near AS SELECT a FROM dbo.Near", "CREATE VIEW dbo.V_system AS SELECT name FROM sys.objects",
		"CREATE VIEW dbo.V_temp AS SELECT name FROM tempdb.sys.objects", "CREATE VIEW dbo.V_over_temp AS SELECT name FROM dbo.Temp",
		"CREATE VIEW dbo.V_over AS SELECT a FROM dbo.V_gone", "CREATE VIEW dbo.V_method AS SELECT x.c.value('.', 'int') AS v FROM (SELECT CONVERT(xml, '<a>1</a>') AS d) t CROSS APPLY t.d.nodes('/a') x (c)",
		"CREATE FUNCTION dbo.F_gone () RETURNS TABLE AS RETURN SELECT a FROM dbo.Gone",
		"CREATE FUNCTION dbo.F_late () RETURNS int AS BEGIN RETURN (SELECT COUNT(*) FROM dbo.Never) END",
		"CREATE PROCEDURE dbo.P_late AS SELECT * FROM dbo.Never; EXEC dbo.NoProc; SELECT * FROM msdb.dbo.sysjobs",
		"CREATE PROCEDURE dbo.P_server AS EXEC master..xp_cmdshell 'x'", "CREATE VIEW dbo.V_server AS SELECT name FROM master.sys.databases",
		"CREATE PROCEDURE dbo.P_temp AS SELECT name FROM tempdb.sys.objects; SELECT a INTO #t FROM dbo.Kept; SELECT zzz FROM #t; EXEC dbo.P_late @nosuch = 1",

		"CREATE VIEW dbo.V_column AS SELECT k.late AS other FROM dbo.Kept k", "CREATE VIEW dbo.V_where AS SELECT a FROM dbo.Near WHERE late = 1",
		"CREATE VIEW dbo.V_over_column AS SELECT other FROM dbo.V_column", "CREATE VIEW dbo.V_star AS SELECT * FROM dbo.Kept",
		"CREATE FUNCTION dbo.F_column () RETURNS TABLE AS RETURN SELECT late FROM dbo.Kept",
		"CREATE FUNCTION dbo.F_scalar () RETURNS int AS BEGIN RETURN (SELECT MAX(late) FROM dbo.Kept) END",
		"CREATE FUNCTION dbo.F_table () RETURNS @r TABLE (q int) AS BEGIN INSERT @r SELECT late FROM dbo.Kept RETURN END",
		"CREATE PROCEDURE dbo.P_column AS SELECT x FROM dbo.Never; UPDATE dbo.Kept SET late = 1",
		"CREATE PROCEDURE o.P_column AS SELECT a FROM dbo.Kept", // another of the name that is not broken
		"CREATE TRIGGER dbo.T_column ON dbo.Kept AFTER INSERT AS SELECT late FROM inserted",
		"CREATE TRIGGER T_database ON DATABASE FOR DROP_ASSEMBLY AS SELECT late FROM dbo.Kept; SELECT 1 FROM msdb.dbo.sysjobs",
		"DROP TABLE dbo.Gone", "ALTER TABLE dbo.Kept DROP COLUMN late",

		"IF SUSER_ID('" + login + "') IS NOT NULL DROP LOGIN " + login, "CREATE LOGIN " + login + " WITH PASSWORD = 'Gosmo-dac-1!'",
		"CREATE USER orphan FOR LOGIN " + login, "DROP LOGIN " + login,

		`CREATE USER windows FOR LOGIN [NT AUTHORITY\SYSTEM]`, "GRANT CONNECT TO guest", "CREATE PROCEDURE dbo.P_replicated WITH RECOMPILE FOR REPLICATION AS SELECT 1 AS x",
		"CREATE SECURITY POLICY dbo.Pol WITH (STATE = OFF)", "EXEC sys.sp_addextendedproperty N'e', 1, N'SCHEMA', N'dbo', N'SECURITY POLICY', N'Pol'",
		"CREATE TRIGGER T_event ON DATABASE FOR DDL_COLUMN_MASTER_KEY_EVENTS, DROP_ASSEMBLY AS RETURN",
		"CREATE SEARCH PROPERTY LIST spl; ALTER SEARCH PROPERTY LIST spl ADD N'Title' WITH (PROPERTY_SET_GUID = 'F29F85E0-4FF9-1068-AB91-08002B27B3D9', PROPERTY_INT_ID = 2);",
	} {
		if _, err := c.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	if s.major >= 17 { // the others have no database for semantics
		if _, err := c.ExecContext(t.Context(), `CREATE FULLTEXT CATALOG c; CREATE TABLE dbo.Meaning (id int NOT NULL CONSTRAINT PK_Meaning PRIMARY KEY, t nvarchar(max) NULL);
CREATE FULLTEXT INDEX ON dbo.Meaning (t LANGUAGE 1033 STATISTICAL_SEMANTICS) KEY INDEX PK_Meaning ON c`); err != nil {
			t.Fatal(err)
		}
	}
}

// named gives the names that the groups of x find in what Microsoft's tool said, each once and sorted.
func named(said string, x ...string) []string {
	var out []string
	for _, x := range x {
		for _, found := range regexp.MustCompile(x).FindAllStringSubmatch(said, -1) {
			out = append(out, found[1])
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// of gives the names of the elements with a problem in the same way.
func of(t *testing.T, problems []model.Problem) []string {
	t.Helper()
	var out []string
	for _, x := range problems {
		t.Log(x)
		name := x.Element.Name
		switch x.Element.Type {
		case "SqlPermissionStatement":
			name = x.Element.Relationship("Grantee")[0].Name()
		case "SqlExtendedProperty":
			name = strings.TrimPrefix(name, "[SqlSecurityPolicy].")
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

const anElement = `Error validating element (\[\w+\](?:\.\[\w+\])?): `

// TestLiveExtractVerify refuses what Microsoft's tool refuses with VerifyExtraction.
func TestLiveExtractVerify(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database = "gosmo_extract_verify"
	s.toVerify(t, database, "gosmo_extract_gone")
	file := filepath.Join(t.TempDir(), "x.dacpac")
	err := s.tool.Extract(t.Context(), s.Server, database, file, "VerifyExtraction=True")
	refusal, ok := errors.AsType[*oracle.RefusedError](err)
	if !ok {
		t.Fatalf("Microsoft's: %v", err)
	}
	want := named(refusal.Output, `Error SQL\d+: `+anElement)
	_, err = s.extractTo(t, database, file, ExtractOptions{Verify: true})
	e, ok := errors.AsType[*UnresolvedError](err)
	if !ok {
		t.Fatal(err)
	}
	if got := of(t, e.Problems); !slices.Equal(got, want) {
		t.Errorf("%s, want %s\n%s", got, want, refusal.Output)
	}
	if info, err := os.Stat(file); err != nil || info.Size() != 0 {
		t.Errorf("something was written: %v", err)
	}
	if _, err := s.extractTo(t, database, file, ExtractOptions{}); err != nil {
		t.Error(err)
	}
	if p, err := dacpac.Open(file, dacpac.Limits{}); err != nil {
		t.Error(err)
	} else {
		p.Close()
	}
}

// TestLiveExportCheck refuses what Microsoft's Export refuses, with and without VerifyExtraction.
func TestLiveExportCheck(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database = "gosmo_export_check"
	s.toVerify(t, database, "gosmo_export_gone")
	db := s.smo.DatabaseRef(database)
	m, _, err := catalog.Read(t.Context(), db, catalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Run("as", func(t *testing.T) { // so that the database is there until both are done
		for name, verify := range map[string]bool{"True": true, "False": false} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				err := s.tool.Export(t.Context(), s.Server, database, filepath.Join(dir, name+".bacpac"), "VerifyExtraction="+name)
				refusal, ok := errors.AsType[*oracle.RefusedError](err)
				if !ok {
					t.Fatalf("Microsoft's: %v", err)
				}
				want := named(refusal.Output, `Error SQL\d+: `+anElement, `The element [\w ]+: (\[.+\]) (?:has property|is not supported)`, `The element Full-text Index on (\[.+\]) has property`, `SQL\d+: [\w ]+: (\[.+\]) contains a statement`, `for the target object '(guest)'`)
				if i := slices.Index(want, "guest"); i >= 0 {
					want[i] = "[guest]"
					slices.Sort(want)
				}
				e, ok := errors.AsType[*NotExportableError](checkExport(t.Context(), db, m, allTables(t, m), verify, 0))
				if !ok {
					t.Fatal("nothing is refused")
				}
				if got := of(t, e.Problems); !slices.Equal(got, want) {
					t.Errorf("%s, want %s\n%s", got, want, refusal.Output)
				}
			})
		}
	})
}

// TestLiveExportCheckTakes takes the databases that Microsoft's Export took.
func TestLiveExportCheckTakes(t *testing.T) {
	t.Parallel()
	s := live(t)
	for _, name := range []string{"names", "schema", "types", "attributes", "fulltext", "memory"} {
		t.Run(name, func(t *testing.T) {
			s.skipWithout(t, name)
			t.Parallel()
			database := "gosmo_takes_" + name
			s.source(t, name, database)
			db := s.smo.DatabaseRef(database)
			m, _, err := catalog.Read(t.Context(), db, catalog.Options{})
			if err == nil {
				err = checkExport(t.Context(), db, m, allTables(t, m), true, 0)
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
}
