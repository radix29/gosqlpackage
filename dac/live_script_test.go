//go:build livedb

package dac

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/model"
)

// sqlcmd runs the script of p, as a person would.
func (s *liveServer) sqlcmd(t *testing.T, p *Plan, o ScriptOptions) string {
	t.Helper()
	tool, err := exec.LookPath("sqlcmd")
	if err != nil {
		tool = "/opt/mssql-tools18/bin/sqlcmd"
		if _, err := os.Stat(tool); err != nil {
			t.Skip("no sqlcmd")
		}
	}
	var b bytes.Buffer
	if err := p.Script(&b, o); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "script.sql")
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	c := exec.CommandContext(t.Context(), tool, "-S", "tcp:"+s.Host+","+s.Port, "-U", s.User, "-C", "-b", "-i", file)
	c.Env = append(os.Environ(), "SQLCMDPASSWORD="+s.Password)
	out, err := c.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Update complete.") {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		t.Errorf("sqlcmd: %v\n%s", err, strings.Join(lines[max(0, len(lines)-12):], "\n"))
	}
	return string(out)
}

// strictly fails t for each difference that Microsoft's strict script finds between a package and a database, but for those of but.
func (s *liveServer) strictly(t *testing.T, file, database string, but *regexp.Regexp) {
	t.Helper()
	diff, err := s.tool.SchemaDiff(t.Context(), s.Server, file, database)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range diff {
		if strings.Contains(d, "ABLE TRIGGER ") && strings.HasSuffix(d, "ON DATABASE") || but != nil && but.MatchString(d) { // the first is around all that it does
			continue
		}
		t.Errorf("sqlpackage: %.600s", d)
	}
}

// strictOptions let every difference count, and drop what the source does not have.
func (s *liveServer) strictOptions() PublishOptions {
	o := DefaultPublishOptions()
	o.Compare = compare.Options{Normalize: s.db}
	dropAll(&o)
	o.AllowUnsafeRowLevelSecurityDataMovement, o.BlockOnPossibleDataLoss, o.DeferConstraintChecks = true, false, true
	return o
}

// TestLiveScriptNew has the script make a database of each package of the corpus.
func TestLiveScriptNew(t *testing.T) {
	t.Parallel()
	s := live(t)
	for _, name := range []string{"schema", "attributes", "options", "types", "names", "heads", "memory", "fulltext", "search", "broker", "server"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s.skipWithout(t, name)
			file := fmt.Sprintf("testdata/packages/%d/%s.dacpac", s.major, name)
			if _, err := os.Stat(file); err != nil {
				t.Skip(err)
			}
			_, m := openPackage(t, file)
			s.dropLogins(t, m)
			database := "gosmo_script_" + name
			s.session(t, database, "").Close()
			platform := model.Platform{Major: s.major}
			source, refused, err := Supported(m, platform)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range refused {
				t.Logf("left out: %s", r)
			}
			p, err := NewPlan(t.Context(), source, NewDatabase(source, platform), s.strictOptions())
			if err != nil {
				t.Fatal(err)
			}
			if s.sqlcmd(t, p, ScriptOptions{Database: database, Create: true, Drop: true}); t.Failed() {
				return
			}
			var but *regexp.Regexp
			if name == "options" {
				but = regexp.MustCompile(`\[dbo\]\.\[Q\]`) // a queue, which is not supported
			}
			s.strictly(t, file, database, but)
		})
	}
}

// TestLiveScript has scripts take a database from the first schemas of a file of pairs to the second: with what the options add, too.
func TestLiveScript(t *testing.T) {
	t.Parallel()
	s := live(t)
	info, err := s.smo.FullTextInfo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, file string
		options    ScriptOptions
	}{
		{"alter", "alter.sql", ScriptOptions{SwitchOffTriggers: true, StateChecks: true}},
		{"transaction", "alter.sql", ScriptOptions{SwitchOffTriggers: true, Transaction: true, SingleUser: true}},
		{"rename", "rename.sql", ScriptOptions{SwitchOffTriggers: true, Transaction: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cases := slices.DeleteFunc(alterCases(t, c.file, s.major, info.Installed), func(x alterCase) bool { return x.refused })
			database := "gosmo_script_" + c.name
			for j := range 2 {
				s.make(t, database+strings.Repeat("_to", j), cases, j)
			}
			on := s.use(t, database)
			// The first would refuse the script.
			for _, c := range []*sql.Conn{on, s.use(t, database+"_to")} {
				for _, q := range []string{"CREATE TRIGGER stays ON DATABASE FOR CREATE_TABLE, ALTER_TABLE AS THROW 50000, 'not here', 1;", "CREATE TRIGGER rests ON DATABASE FOR CREATE_TABLE AS RETURN;", "DISABLE TRIGGER rests ON DATABASE"} {
					if _, err := c.ExecContext(t.Context(), q); err != nil {
						t.Fatal(err)
					}
				}
			}
			file := filepath.Join(t.TempDir(), "to.dacpac")
			if err := s.tool.Extract(t.Context(), s.Server, database+"_to", file); err != nil {
				t.Fatal(err)
			}
			o := s.strictOptions()
			renames := 0
			for _, x := range cases {
				renames += x.renames
				for i, l := range x.log {
					f := strings.Split(l, "|")
					r := Refactoring{Key: fmt.Sprintf("00000000-0000-0000-0000-%s%09d", x.schema, i)}
					if f[0] == "move" {
						r.ElementType, r.ElementName, r.NewSchema = f[1], f[2], f[3]
					} else {
						r.ElementType, r.ElementName, r.NewName = f[0], f[1], f[2]
					}
					o.Refactorings = append(o.Refactorings, r)
				}
			}
			p, err := NewPlan(t.Context(), s.model(t, database+"_to"), s.model(t, database), o)
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Renames) != renames {
				t.Errorf("%d renames, want %d: not done %v", len(p.Renames), renames, p.Skipped)
			}
			if p.Kept != nil {
				t.Errorf("kept %v", p.Kept)
			}
			c.options.Database = database
			if s.sqlcmd(t, p, c.options); t.Failed() {
				return
			}
			s.strictly(t, file, database, nil)
			on = s.use(t, database) // single-user mode ended the other
			got := checkOf(t, on, "SELECT CONCAT(name, is_disabled) FROM sys.triggers WHERE parent_class = 0 AND name IN ('stays', 'rests') ORDER BY 1")
			if !slices.Equal(got, []string{"rests1", "stays0"}) {
				t.Errorf("the triggers are %v", got)
			}
			if c.name != "rename" {
				return
			}
			for _, x := range cases {
				if got := checkOf(t, on, x.check); len(got) != x.rows {
					t.Errorf("%s: %q", x.name, got)
				}
			}
			// Nothing of it is done again.
			if o.Deployed, err = DeployedRefactorings(t.Context(), s.smo.DatabaseRef(database)); err != nil || len(o.Deployed) != len(o.Refactorings) {
				t.Errorf("%d keys, %v", len(o.Deployed), err)
			}
			if p, err = NewPlan(t.Context(), s.model(t, database+"_to"), s.model(t, database), o); err != nil || len(p.Statements)+len(p.RefactorKeys()) > 0 {
				t.Errorf("again: %v %s", err, statementsOf(p))
			}
		})
	}
}

// TestLiveScriptOwn runs what a package has of its own in a script: its scripts, with variables and rows that are wrong until the last of
// them, and modules with a text that sqlcmd would take for a variable.
func TestLiveScriptOwn(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database = "gosmo_script_own"
	batches := func(name string, b ...string) {
		c := s.session(t, name, "")
		for _, q := range b {
			if _, err := c.ExecContext(t.Context(), q); err != nil {
				t.Fatalf("%v\n%s", err, q)
			}
		}
	}
	batches(database, "CREATE TABLE dbo.t (a int NULL, x nvarchar(50) NULL); INSERT dbo.t VALUES (-1, N'');")
	const odd = "CREATE PROCEDURE dbo.p AS SELECT '$(nope)', N'it''s $(DatabaseName', '$' -- $(x"
	batches(database+"_to", "CREATE TABLE dbo.t (a int NULL CONSTRAINT ck CHECK (a > 0), x nvarchar(50) NULL, CHECK (a < 10)); CREATE SEQUENCE dbo.sq AS int; ", odd,
		"CREATE VIEW dbo.v AS SELECT '$(Region) $(Region)' AS r", "DECLARE @i int = NEXT VALUE FOR dbo.sq; SET @i = NEXT VALUE FOR dbo.sq")
	file := filepath.Join(t.TempDir(), "to.dacpac")
	if err := s.tool.Extract(t.Context(), s.Server, database+"_to", file); err != nil {
		t.Fatal(err)
	}
	o := s.strictOptions()
	o.Variables = map[string]string{"region": `so "it" is]`}
	p, err := NewPlan(t.Context(), s.model(t, database+"_to"), s.model(t, database), o)
	if err != nil {
		t.Fatal(err)
	}
	out := s.sqlcmd(t, p, ScriptOptions{Database: database, PreDeploy: "PRINT N'before $(Region)';\r\nGO\r\nUPDATE dbo.t SET x = N'$(DatabaseName)';\r\nGO",
		PostDeploy: "SET QUOTED_IDENTIFIER OFF;\nUPDATE dbo.t SET a = 1;\n"})
	if t.Failed() {
		return
	}
	if !strings.Contains(out, `before so "it" is]`) {
		t.Error(out)
	}
	c := s.use(t, database)
	for query, want := range map[string]string{
		"SELECT CONCAT(a, x) FROM dbo.t":                                      "1" + database,
		"SELECT OBJECT_DEFINITION(OBJECT_ID('dbo.p'))":                        odd,
		"SELECT r FROM dbo.v":                                                 `so "it" is] so "it" is]`,
		"SELECT COUNT(*) FROM sys.check_constraints WHERE is_not_trusted = 0": "2",
		"SELECT NEXT VALUE FOR dbo.sq":                                        fmt.Sprint(checkOf(t, s.use(t, database+"_to"), "SELECT NEXT VALUE FOR dbo.sq")[0]),
	} {
		if got := checkOf(t, c, query); got[0] != want {
			t.Errorf("%s: %q, want %q", query, got[0], want)
		}
	}
	s.strictly(t, file, database, regexp.MustCompile(`\[dbo\]\.\[v\]|VIEW dbo\.v`))
}
