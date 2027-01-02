//go:build livedb

package dac

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// do runs batches in a database.
func (s *liveServer) do(t *testing.T, database string, batches ...string) {
	t.Helper()
	c := s.use(t, database)
	defer c.Close()
	for _, q := range batches {
		if _, err := c.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
}

// planTo is a plan from one database to another, with the options that all differences count.
func (s *liveServer) planTo(t *testing.T, source, target string, edit func(*PublishOptions)) *Plan {
	t.Helper()
	got, err := ReadTarget(t.Context(), s.smo.DatabaseRef(target), 0)
	if err != nil {
		t.Fatal(err)
	}
	o := s.strictOptions()
	o.LeftOut = got.LeftOut
	if edit != nil {
		edit(&o)
	}
	p, err := NewPlan(t.Context(), s.model(t, source), got.Model, o)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// freed fails t unless all users may be in a database, and its triggers are as in want.
func (s *liveServer) freed(t *testing.T, database string, want ...string) {
	t.Helper()
	c := s.use(t, database)
	defer c.Close()
	got := checkOf(t, c, "SELECT user_access_desc COLLATE DATABASE_DEFAULT FROM sys.databases WHERE database_id = DB_ID() UNION ALL SELECT CONCAT(name, is_disabled) FROM sys.triggers WHERE parent_class = 0 AND name IN ('stays', 'rests') ORDER BY 1")
	if want = append([]string{"MULTI_USER"}, want...); !slices.Equal(got, want) {
		t.Errorf("access and triggers are %q, want %q", got, want)
	}
}

// TestLiveRun takes databases from the first schemas of alter.sql to the second. Each statement has to do at once, nothing may differ afterwards to
// Microsoft's tool, and there is nothing left for a second plan.
func TestLiveRun(t *testing.T) {
	t.Parallel()
	s := live(t)
	info, err := s.smo.FullTextInfo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name    string
		options ScriptOptions
	}{
		{"alter", ScriptOptions{}},
		{"transaction", ScriptOptions{Transaction: true, SingleUser: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cases := slices.DeleteFunc(alterCases(t, "alter.sql", s.major, info.Installed), func(x alterCase) bool { return x.refused })
			database := "gosmo_run_" + c.name
			for j := range 2 {
				name := database + strings.Repeat("_to", j)
				s.make(t, name, cases, j)
				// The first would refuse the plan.
				s.do(t, name, "CREATE TRIGGER stays ON DATABASE FOR CREATE_TABLE, ALTER_TABLE AS THROW 50000, 'not here', 1;",
					"CREATE TRIGGER rests ON DATABASE FOR CREATE_TABLE AS RETURN;", "DISABLE TRIGGER rests ON DATABASE")
			}
			file := filepath.Join(t.TempDir(), "to.dacpac")
			if err := s.tool.Extract(t.Context(), s.Server, database+"_to", file); err != nil {
				t.Fatal(err)
			}
			p := s.planTo(t, database+"_to", database, nil)
			c.options.Database, c.options.SwitchOffTriggers = database, true
			begun := 0
			res, err := p.Run(t.Context(), s.smo, RunOptions{ScriptOptions: c.options, Progress: func(p RunProgress) {
				if p.Statement != nil {
					begun++
				}
			}})
			if err != nil {
				t.Fatalf("%v\n%+v", err, res.Failed)
			}
			if want := len(p.Statements) + len(p.Checks); len(res.Applied) != want || begun != want {
				t.Errorf("%d statements, %d begun, %d done", want, begun, len(res.Applied))
			}
			s.freed(t, database, "rests1", "stays0")
			s.strictly(t, file, database, nil)
			if p := s.planTo(t, database+"_to", database, nil); len(p.Statements) > 0 {
				t.Errorf("again: %s", statementsOf(p))
			}
		})
	}
}

// TestLiveRunNew makes a database of a package, in the place of one that is there.
func TestLiveRunNew(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database = "gosmo_run_new"
	s.session(t, database, "").Close()
	s.do(t, database, "CREATE TABLE dbo.old (a int)")
	file := fmt.Sprintf("testdata/packages/%d/schema.dacpac", s.major)
	_, m := openPackage(t, file)
	s.dropLogins(t, m)
	p, err := NewPlan(t.Context(), m, NewDatabase(m, model.Platform{Major: s.major}), s.strictOptions())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Run(t.Context(), s.smo, RunOptions{ScriptOptions: ScriptOptions{Database: database, Create: true}}); !errors.Is(err, ErrChanged) {
		t.Errorf("without Drop: %v", err)
	}
	if _, err := p.Run(t.Context(), s.smo, RunOptions{Confirm: "gosmo_run_other", ScriptOptions: ScriptOptions{Database: database, Create: true, Drop: true}}); !errors.Is(err, ErrConfirm) {
		t.Errorf("another name: %v", err)
	}
	checkOf(t, s.use(t, database), "SELECT name FROM sys.tables WHERE name = 'old'")
	res, err := p.Run(t.Context(), s.smo, RunOptions{Confirm: database, ScriptOptions: ScriptOptions{Database: database, Create: true, Drop: true, SingleUser: true}})
	if err != nil || !res.Dropped || !res.Created {
		t.Fatalf("%+v, %v", res, err)
	}
	s.strictly(t, file, database, nil)
}

// TestLiveRunOwn runs the scripts of a package: on one session, which they may leave in any state.
func TestLiveRunOwn(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database = "gosmo_run_own"
	for _, name := range []string{database, database + "_to"} {
		s.session(t, name, "").Close()
	}
	s.do(t, database, "CREATE TABLE dbo.t (a int NULL, x nvarchar(50) NULL); INSERT dbo.t VALUES (-1, N'');", "CREATE TABLE dbo.gone (a int); INSERT dbo.gone VALUES (7)")
	s.do(t, database+"_to", "CREATE TABLE dbo.t (a int NULL CONSTRAINT ck CHECK (a > 0), x nvarchar(50) NULL)", "CREATE PROCEDURE dbo.p AS SELECT '$(DatabaseName)', '$(nope)'")
	block := func(o *PublishOptions) { o.BlockOnPossibleDataLoss = true }
	p := s.planTo(t, database+"_to", database, block)

	// Without a script nothing is done: there is a row in dbo.gone.
	res, err := p.Run(t.Context(), s.smo, RunOptions{ScriptOptions: ScriptOptions{Database: database, SingleUser: true}})
	if res != nil || !errors.Is(err, ErrDataLoss) || !strings.Contains(err.Error(), "[dbo].[gone]") {
		t.Fatalf("%+v, %v", res, err)
	}
	// With one that does not see to it, the guard ends it after the script.
	res, err = p.Run(t.Context(), s.smo, RunOptions{ScriptOptions: ScriptOptions{Database: database, PreDeploy: "SELECT 1 AS a"}})
	if res == nil || !errors.Is(err, ErrDataLoss) || len(res.Applied) > 0 || res.Phase != RunChanges {
		t.Fatalf("%+v, %v", res, err)
	}
	var said []string
	res, err = p.Run(t.Context(), s.smo, RunOptions{ScriptOptions: ScriptOptions{Database: database, SingleUser: true,
		PreDeploy: "SELECT a INTO #keep FROM dbo.gone;\nDELETE dbo.gone;\nGO\nSET QUOTED_IDENTIFIER OFF;\nSET ROWCOUNT 1;\nSET XACT_ABORT ON;\nUSE master;\nGO\nPRINT \"in \" + DB_NAME()\nGO 2",
		// Until then there is a row that the new constraint refuses.
		PostDeploy: "UPDATE dbo.t SET a = (SELECT a FROM #keep), x = N'$(DatabaseName)';\nPRINT CONCAT(DB_NAME(), @@OPTIONS & 16384);\nSET NOEXEC ON;\nGO\nPRINT 'not this'"},
		Progress: func(p RunProgress) {
			if p.Message != "" && p.Phase != RunPrepare {
				said = append(said, p.Message)
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"in master", "in master", database + "0"}; !slices.Equal(slices.DeleteFunc(said, func(x string) bool { return strings.HasPrefix(x, "Changed database") }), want) {
		t.Errorf("messages %q", said)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "[dbo].[gone]") {
		t.Errorf("notes %q", res.Notes)
	}
	s.freed(t, database)
	c := s.use(t, database)
	for query, want := range map[string]string{
		"SELECT CONCAT(a, x) FROM dbo.t":                                      "7" + database,
		"SELECT COUNT(*) FROM sys.check_constraints WHERE is_not_trusted = 0": "1",
		"SELECT COUNT(*) FROM sys.tables":                                     "1",
		"SELECT OBJECT_DEFINITION(OBJECT_ID('dbo.p'))":                        "CREATE PROCEDURE dbo.p AS SELECT '" + database + "', '$(nope)'",
	} {
		if got := checkOf(t, c, query); got[0] != want {
			t.Errorf("%s: %q, want %q", query, got[0], want)
		}
	}
}

// TestLiveRunChanged changes a database after the plan for it was made: nothing is done then. What goes with its rows is no change.
func TestLiveRunChanged(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database = "gosmo_run_changed"
	for _, name := range []string{database, database + "_to"} {
		s.session(t, name, "").Close()
		s.do(t, name, "CREATE TABLE dbo.t (a int IDENTITY, b int, c int)", "CREATE PROCEDURE dbo.p AS SELECT 1", "CREATE SEQUENCE dbo.s AS int", "CREATE ROLE r", "CREATE USER u WITHOUT LOGIN",
			"CREATE TYPE dbo.ty FROM int", "CREATE SYNONYM dbo.sy FOR dbo.t", "GRANT SELECT ON dbo.t TO u")
	}
	s.do(t, database+"_to", "CREATE TABLE dbo.new (a int)")
	p := s.planTo(t, database+"_to", database, nil)
	run := func(ctx context.Context) (*RunResult, error) {
		return p.Run(ctx, s.smo, RunOptions{ScriptOptions: ScriptOptions{Database: database}})
	}
	for _, x := range [][2]string{
		{"ALTER TABLE dbo.t ADD d int", "ALTER TABLE dbo.t DROP COLUMN d"},
		{"GRANT UPDATE ON dbo.t TO u", "REVOKE UPDATE ON dbo.t FROM u"},
		{"ALTER ROLE r ADD MEMBER u", "ALTER ROLE r DROP MEMBER u"},
		{"CREATE STATISTICS st ON dbo.t (b, c)", "DROP STATISTICS dbo.t.st"},
		{"EXEC sp_addextendedproperty 'x', 'y'", "EXEC sp_dropextendedproperty 'x'"},
		{"ALTER PROCEDURE dbo.p AS SELECT 1 -- x", "ALTER PROCEDURE dbo.p AS SELECT 1"},
		{"ALTER DATABASE CURRENT SET RECURSIVE_TRIGGERS ON", "ALTER DATABASE CURRENT SET RECURSIVE_TRIGGERS OFF"},
		{"CREATE PROCEDURE dbo.hidden WITH ENCRYPTION AS SELECT 1", "DROP PROCEDURE dbo.hidden"},
	} {
		s.do(t, database, x[0])
		if res, err := run(t.Context()); res != nil || !errors.Is(err, ErrChanged) {
			t.Errorf("%s: %+v, %v", x[0], res, err)
		}
		s.do(t, database, x[1])
	}
	s.do(t, database, "INSERT dbo.t VALUES (1, 1), (2, 2); SELECT * FROM dbo.t WHERE b = 2; DECLARE @i int = NEXT VALUE FOR dbo.s;")
	if res, err := run(t.Context()); err != nil || len(res.Applied) != 1 {
		t.Errorf("%+v, %v", res, err)
	}
	// It is done, so that the plan is for another database now.
	if _, err := run(t.Context()); !errors.Is(err, ErrChanged) {
		t.Errorf("again: %v", err)
	}
	s.do(t, "master", "ALTER DATABASE "+database+" SET READ_ONLY WITH ROLLBACK IMMEDIATE")
	if _, err := run(t.Context()); !errors.Is(err, gosmo.ErrUnsupported) {
		t.Errorf("read-only: %v", err)
	}
}

// TestLiveRunFails has a plan fail, be cancelled, and lose its session: others can use the database again, and what is said to be done is.
func TestLiveRunFails(t *testing.T) {
	t.Parallel()
	s := live(t)
	for i, c := range []struct {
		name      string
		trans     bool
		pre, post string
		cancel    bool
		want      error
		says      string
		tables    string
	}{
		{"script", false, "", "PRINT 1\nGO\n\nRAISERROR('bad', 16, 1)\nGO\nDROP TABLE dbo.t", false, nil, "line 4 of the script", "new,t"},
		{"statement", false, "EXEC ('CREATE VIEW dbo.new AS SELECT 1 AS a')", "", false, nil, "create", "t"},
		{"transaction", true, "EXEC ('CREATE VIEW dbo.new AS SELECT 1 AS a')", "", false, nil, "create Table [dbo].[new]", "t"},
		{"left open", false, "BEGIN TRANSACTION; CREATE TABLE dbo.x (a int)", "", false, nil, "transaction open", "t"},
		{"no execution", false, "SET NOEXEC ON", "", false, nil, "NOEXEC", "t"},
		{"cancelled", false, "WAITFOR DELAY '00:01:00'", "", true, context.Canceled, "", "t"},
		{"killed", false, "", "RAISERROR('gone', 20, 1) WITH LOG", false, nil, "gone", "new,t"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			database := fmt.Sprintf("gosmo_run_fails%d", i)
			for j, name := range []string{database, database + "_to"} {
				s.session(t, name, "").Close()
				s.do(t, name, "CREATE TABLE dbo.t (a int)", "CREATE TRIGGER stays ON DATABASE FOR CREATE_TABLE AS RETURN")
				if j == 1 {
					s.do(t, name, "CREATE SCHEMA first", "CREATE TABLE dbo.new (a int)")
				}
			}
			p := s.planTo(t, database+"_to", database, nil)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			start := time.Now()
			res, err := p.Run(ctx, s.smo, RunOptions{ScriptOptions: ScriptOptions{Database: database, PreDeploy: c.pre, PostDeploy: c.post, SingleUser: true, SwitchOffTriggers: true, Transaction: c.trans},
				Progress: func(p RunProgress) {
					if c.cancel && p.Phase == RunPreDeploy {
						time.AfterFunc(time.Second, cancel)
					}
				}})
			if res == nil || err == nil || c.want != nil && !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.says) {
				t.Fatalf("%+v, %v", res, err)
			}
			if d := time.Since(start); d > 25*time.Second {
				t.Errorf("it took %v", d)
			}
			t.Log(err)
			if len(res.Notes) > 0 {
				t.Errorf("notes %q", res.Notes)
			}
			s.freed(t, database, "stays0")
			on := s.use(t, database)
			if got := checkOf(t, on, "SELECT STUFF((SELECT ',' + name FROM sys.tables ORDER BY name FOR XML PATH('')), 1, 1, '')")[0]; got != c.tables {
				t.Errorf("tables %s, want %s", got, c.tables)
			}
			// What it says is done is what is there.
			said := slices.ContainsFunc(res.Applied, func(x ddl.Statement) bool { return x.Element.Name == "[first]" })
			if is := checkOf(t, on, "SELECT COUNT(*) FROM sys.schemas WHERE name = 'first'")[0] == "1"; is != said {
				t.Errorf("the schema is there: %v, and is said to be: %v", is, said)
			}
		})
	}
}

// TestLiveRunBackup makes a backup first, which can be read.
func TestLiveRunBackup(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database = "gosmo_run'backup"
	quoted := gosmo.QuoteName(database)
	drop := func() {
		_, _ = s.db.ExecContext(context.Background(), "IF DB_ID("+gosmo.QuoteLiteral(database)+") IS NOT NULL DROP DATABASE "+quoted)
	}
	drop()
	_, source := openPackage(t, fmt.Sprintf("testdata/packages/%d/empty.dacpac", s.major))
	p, err := NewPlan(t.Context(), source, NewDatabase(source, model.Platform{Major: s.major}), s.strictOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(drop)
	// The first time there is none to back up.
	for i := range 2 {
		res, err := p.Run(t.Context(), s.smo, RunOptions{ScriptOptions: ScriptOptions{Database: database, Create: true, Drop: true, Backup: true}})
		if err != nil {
			t.Fatal(err)
		}
		if (res.Backup != "") != (i == 1) {
			t.Errorf("run %d: backup %q", i, res.Backup)
		}
		if res.Backup == "" {
			continue
		}
		t.Cleanup(func() {
			if _, err := s.db.ExecContext(context.Background(), "EXEC master.sys.xp_delete_file 0, @p1", sql.Named("p1", res.Backup)); err != nil {
				t.Errorf("delete %s: %v", res.Backup, err)
			}
		})
		if _, err := s.db.ExecContext(t.Context(), "RESTORE VERIFYONLY FROM DISK = "+gosmo.QuoteLiteral(res.Backup)); err != nil {
			t.Error(err)
		}
	}
}
