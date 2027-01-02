package dac

import (
	"database/sql/driver"
	"errors"
	"slices"
	"strings"
	"testing"

	mssql "github.com/microsoft/go-mssqldb"
	"github.com/radix29/gosmo"
	"github.com/radix29/gosmo/gosmotest"

	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// newShop is a plan for a new database, with a trigger that was there, as no plan for a new one has.
func newShop(t *testing.T) *Plan {
	t.Helper()
	source := modelOf(t, "projects/shop")
	o := DefaultPublishOptions()
	o.Variables = map[string]string{"Region": "north"}
	o.DeferConstraintChecks = true
	p, err := NewPlan(t.Context(), source, NewDatabase(source, model.Platform{Major: 16}), o)
	if err != nil {
		t.Fatal(err)
	}
	p.Triggers = []*model.Element{{Type: "SqlDatabaseDdlTrigger", Name: "[it's]"}, {Type: "SqlDatabaseDdlTrigger", Name: "[goes]"}}
	p.Stays = map[*model.Element]bool{p.Triggers[0]: true}
	p.Skipped = []SkippedRefactoring{{Refactoring{Key: key1, ElementType: "SqlTable", ElementName: "[a].[b]", NewName: "c"}, "it is not there"}}
	return p
}

// runServer is importServer with what Run reads.
func runServer(t *testing.T, there bool, trancount ...[]any) *gosmotest.Fake {
	return importServer(t, there).On("SELECT @@TRANCOUNT", gosmotest.Rows(trancount...)).
		On("InstanceDefaultDataPath')), CONVERT", gosmotest.Rows([]any{`D:\data\`, `D:\log\`}))
}

func TestRun(t *testing.T) {
	for _, inTransaction := range []bool{false, true} {
		p := newShop(t)
		f := runServer(t, false, []any{int64(0)})
		f.OnExec("PRINT 'pre", func(gosmotest.Query) gosmotest.Result {
			return gosmotest.Result{Notices: []mssql.Error{{Message: "said"}}}
		})
		var phases []RunPhase
		var said []string
		begun := 0
		res, err := p.Run(t.Context(), f.Server(), RunOptions{Confirm: "d", ScriptOptions: ScriptOptions{Database: "d", Create: true, Backup: true, SingleUser: true, SwitchOffTriggers: true,
			Transaction: inTransaction, PreDeploy: "PRINT 'pre $(Region) $(DefaultLogPath)'\nGO 2", PostDeploy: "PRINT 'post $(databasename)'"},
			Progress: func(p RunProgress) {
				switch {
				case p.Statement != nil:
					begun++
				case p.Message != "":
					said = append(said, p.Message)
				default:
					phases = append(phases, p.Phase)
				}
			}})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Created || res.Dropped || res.Backup != "" || res.Phase != RunDone || res.Failed != nil || len(res.Applied) != len(p.Statements)+len(p.Checks) || begun != len(res.Applied) {
			t.Errorf("%+v", res)
		}
		if want := []RunPhase{RunCheck, RunDatabase, RunPrepare, RunPreDeploy, RunChanges, RunPostDeploy, RunFinish, RunDone}; !slices.Equal(phases, want) {
			t.Errorf("phases %q", phases)
		}
		if !slices.Equal(said, []string{"said", "said"}) {
			t.Errorf("messages %q", said)
		}
		all := strings.Join(writes(f), "\n;;\n")
		inOrder(t, all, "CREATE DATABASE [d] COLLATE", "SET SINGLE_USER", "DISABLE TRIGGER [it's], [goes] ON DATABASE", `PRINT 'pre north D:\log\'`, `PRINT 'pre north D:\log\'`, "SET NOEXEC OFF",
			"CREATE TABLE [stock].[Part]", "N'north'", "__RefactorLog", key1, "PRINT 'post d'", "N'it''s'", "ENABLE TRIGGER [it''s] ON DATABASE", "SET MULTI_USER")
		if inTransaction {
			inOrder(t, all, "BEGIN TRANSACTION", "CREATE TABLE [stock].[Part]", "COMMIT TRANSACTION", "__RefactorLog")
		} else if strings.Contains(all, "BEGIN TRANSACTION") {
			t.Error("there is a transaction")
		}
	}
}

// What fails leaves a result that says what is done, and a database that all can use.
func TestRunFails(t *testing.T) {
	no := mssql.Error{Number: 50000, Class: 16, LineNo: 2, Message: "no"}
	for _, c := range []struct {
		name     string
		at       string // the statement that fails
		trans    bool
		result   gosmotest.Result
		open     [][]any // of @@TRANCOUNT
		phase    RunPhase
		says     string
		applied  string // is among what is done
		not      string // is not
		attempts int    // to let all users in
	}{
		{"statement", "CREATE TABLE [stock].[Part]", false, gosmotest.Result{Err: no}, [][]any{{int64(0)}}, RunChanges, "create", "CREATE SCHEMA [stock]", "CREATE TABLE [stock].[Part]", 1},
		{"transaction", "CREATE TABLE [stock].[Part]", true, gosmotest.Result{Err: no}, [][]any{{int64(0)}}, RunChanges, "create Table [stock].[Part]", "", "CREATE SCHEMA [stock]", 1},
		{"script", "PRINT 'post'", false, gosmotest.Result{Err: no}, [][]any{{int64(0)}}, RunPostDeploy, "line 4 of the script", "CREATE TABLE [stock].[Part]", "", 1},
		{"session gone", "PRINT 'post'", false, gosmotest.Result{Err: driver.ErrBadConn, DropConn: true}, [][]any{{int64(0)}}, RunPostDeploy, "bad connection", "CREATE TABLE [stock].[Part]", "", 1},
		{"left open", "", false, gosmotest.Result{}, [][]any{{int64(1)}}, RunPreDeploy, "leaves a transaction open", "", "CREATE SCHEMA [stock]", 1},
		{"no execution", "", false, gosmotest.Result{}, nil, RunPreDeploy, "SET NOEXEC ON", "", "CREATE SCHEMA [stock]", 1},
		{"not single", "SET SINGLE_USER", false, gosmotest.Result{Err: no}, nil, RunPrepare, "no", "", "CREATE SCHEMA [stock]", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newShop(t)
			f := runServer(t, false, c.open...)
			if c.at != "" {
				f.OnExec(c.at, func(gosmotest.Query) gosmotest.Result { return c.result })
			}
			if c.result.DropConn { // nor does it take what comes next
				lost := false
				f.OnFunc(func(q gosmotest.Query) bool {
					is := !lost && strings.Contains(q.Text, "ROLLBACK;")
					lost = lost || is
					return is
				}, gosmotest.Fail(driver.ErrBadConn))
			}
			res, err := p.Run(t.Context(), f.Server(), RunOptions{ScriptOptions: ScriptOptions{Database: "d", Create: true, SingleUser: true, SwitchOffTriggers: true,
				Transaction: c.trans, PreDeploy: "PRINT 'pre'", PostDeploy: "\nGO\n\nPRINT 'post'\n"}})
			if err == nil || !strings.Contains(err.Error(), c.says) || res == nil || res.Phase != c.phase {
				t.Fatalf("%+v, %v", res, err)
			}
			done := ""
			for _, x := range res.Applied {
				done += x.SQL + "\n"
			}
			if !strings.Contains(done, c.applied) || c.not != "" && strings.Contains(done, c.not) {
				t.Errorf("done: %s", done)
			}
			if strings.HasPrefix(c.at, "CREATE") && (len(res.Failed) == 0 || !slices.ContainsFunc(res.Failed, func(x ddl.Statement) bool { return strings.Contains(x.SQL, c.at) })) {
				t.Errorf("failed: %v", res.Failed)
			}
			all := strings.Join(writes(f), "\n")
			if n := strings.Count(all, "SET MULTI_USER"); n != c.attempts {
				t.Errorf("all users are let in %d times", n)
			}
			if n := strings.Count(all, "ENABLE TRIGGER [it''s]"); n != c.attempts {
				t.Errorf("the trigger is switched on %d times", n)
			}
			if len(res.Notes) > 0 {
				t.Errorf("notes %q", res.Notes)
			}
		})
	}
}

// What is wrong is refused before the server is told to do anything.
func TestRunRefuses(t *testing.T) {
	for _, c := range []struct {
		name  string
		there bool
		o     RunOptions
		edit  func(*Plan)
		want  error
		says  string
	}{
		{"another name", false, RunOptions{Confirm: "e", ScriptOptions: ScriptOptions{Create: true, Drop: true}}, nil, ErrConfirm, "it is d, not e"},
		{"another case", false, RunOptions{Confirm: "D", ScriptOptions: ScriptOptions{Create: true}}, nil, ErrConfirm, ""},
		{"is there now", true, RunOptions{ScriptOptions: ScriptOptions{Create: true}}, nil, ErrChanged, "a database d now"},
		{"is gone", false, RunOptions{}, nil, gosmo.ErrNotFound, ""},
		{"command", false, RunOptions{ScriptOptions: ScriptOptions{Create: true, PostDeploy: ":r x"}}, nil, ErrOptions, "the post-deployment script: not valid options: line 1"},
		{"no value", false, RunOptions{ScriptOptions: ScriptOptions{Create: true}}, func(p *Plan) { p.variables = nil }, ErrOptions, "no value: Region"},
		{"another server", false, RunOptions{ScriptOptions: ScriptOptions{Create: true}}, func(p *Plan) { p.platform.Major = 17 }, ErrChanged, "another version"},
	} {
		p := newShop(t)
		if c.edit != nil {
			c.edit(p)
		}
		c.o.Database = "d"
		f := runServer(t, c.there, []any{int64(0)})
		res, err := p.Run(t.Context(), f.Server(), c.o)
		if res != nil || !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %+v, %v", c.name, res, err)
		}
		if w := writes(f); len(w) > 0 {
			t.Errorf("%s: it ran %q", c.name, w)
		}
	}
}
