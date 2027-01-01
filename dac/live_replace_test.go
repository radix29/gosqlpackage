//go:build livedb

package dac

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

// copyOf is m once more, with elements of its own.
func copyOf(t *testing.T, m *model.Model) *model.Model {
	t.Helper()
	var b bytes.Buffer
	if err := m.Write(&b); err != nil {
		t.Fatal(err)
	}
	out, err := model.Read(&b)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// between is the work between two models that are the same, for a test to add to.
func (s *liveServer) between(t *testing.T, source, target *model.Model) *work {
	t.Helper()
	platform := model.Platform{Major: s.major}
	o := DefaultPublishOptions()
	o.BlockOnPossibleDataLoss = false
	o.Compare = compare.Options{}
	w, err := o.work(t.Context(), source, target, ddl.New(source, platform), ddl.New(target, platform))
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Changes) > 0 {
		t.Fatalf("%d changes between a model and itself, %s first", len(w.Changes), w.Changes[0])
	}
	return w
}

// possible takes what cannot be done out of w.
func (w *work) possible() (left int) {
	for {
		kept := map[*model.Element]bool{}
		for _, k := range w.Around().Kept {
			kept[k.Element] = true
		}
		if len(kept) == 0 {
			return left
		}
		var changes []ddl.Change
		for _, c := range w.Changes {
			if kept[c.Target] {
				left++
			} else {
				changes = append(changes, c)
			}
		}
		w.Changes = changes
	}
}

// TestLiveReplace drops objects chosen at random and creates them again, with all that is in the way: each statement
// has to do at once, and nothing may differ afterwards. Then it takes off what is on a column, which the server has to drop then.
func TestLiveReplace(t *testing.T) {
	t.Parallel()
	s := live(t)
	for _, name := range planned {
		t.Run(name, func(t *testing.T) {
			s.skipWithout(t, name)
			t.Parallel()
			database := "gosmo_replace_" + name
			c := s.toPlan(t, name, database)
			random := rand.New(rand.NewPCG(2, uint64(s.major)))
			rounds := 5
			if name == "memory" {
				rounds = 2
			}
			now := s.model(t, database)
			for i := range rounds {
				source := now // what comes back is as in the target
				if i%2 == 0 {
					source = copyOf(t, now)
				}
				w := s.between(t, source, now)
				for _, e := range now.Elements {
					if b, err := ddl.New(now, model.Platform{Major: s.major}).Drop(e); err != nil || len(b) == 0 || e.Type == "SqlDatabaseDdlTrigger" ||
						strings.Contains(e.Name, "OnStill") { // in a read-only filegroup
						continue
					}
					if w.Pairs[e] != nil && random.IntN(100) < 8*(i+1) {
						w.Changes = append(w.Changes, ddl.Change{Source: w.Pairs[e], Target: e, Replace: true})
					}
				}
				left := w.possible()
				p, err := w.plan(PublishOptions{ScriptRefreshModule: true, AllowTableRecreation: true, AllowUnsafeRowLevelSecurityDataMovement: true})
				if err != nil {
					t.Fatalf("round %d: %v", i, err)
				}
				s.migrate(t, c, p)
				was := now
				now = s.model(t, database)
				d, err := compare.Compare(t.Context(), was, now, compare.Options{})
				if err != nil {
					t.Fatal(err)
				}
				for _, x := range d.Changes {
					if slices.ContainsFunc(d.Changes, func(y compare.Change) bool { return y.Kind != x.Kind && objectOf(x) == objectOf(y) }) {
						continue // disabled, with the name that the server made up: it was made as one of its own
					}
					var what []string
					for _, p := range x.Properties {
						what = append(what, p.Path+" "+p.SourceValue+" > "+p.TargetValue)
					}
					t.Errorf("round %d: %s %s %s", i, x.Kind, objectOf(x), what)
				}
				t.Logf("round %d: %d replaced, %d cannot be, %d in the way, %d tables made anew, %d statements", i, len(w.Changes), left, len(p.Restored), len(p.Rebuilt), len(p.Statements))
				if t.Failed() {
					t.Log(statementsOf(p))
					return
				}
			}
			if name != "memory" && name != "fulltext" && name != "search" { // not in a transaction
				s.freeColumns(t, c, now, random)
			}
		})
	}
}

// Of the table itself, which the planner leaves to whoever alters it, or of the server, which is not done yet.
var ofTable = regexp.MustCompile(`(?i)The column '[^']*' is dependent on column|only data column|period|system-versioned temporal|pending cleanup of online index`)

func (s *liveServer) freeColumns(t *testing.T, c *sql.Conn, m *model.Model, random *rand.Rand) {
	t.Helper()
	dropped, kept, own := 0, 0, 0
	for _, table := range m.Elements {
		if table.Type != "SqlTable" || strings.Contains(table.Name, "OnStill") {
			continue
		}
		columns := table.Relationship("Columns")
		for _, n := range columns {
			if len(columns) == 1 || random.IntN(3) > 0 {
				continue
			}
			name, err := model.SplitName(n.Element.Name)
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(name[2], "$") { // of a graph table
				continue
			}
			w := s.between(t, m, m)
			key := model.JoinName(name[2])
			if !m.CaseSensitive {
				key = strings.ToLower(key)
			}
			w.Changes = []ddl.Change{{Source: table, Target: table, Columns: map[string]ddl.Touch{key: ddl.Gone}}}
			around := w.Around()
			if len(around.Kept) > 0 {
				t.Logf("%s: %s", n.Element.Name, around.Kept)
				kept++
				continue
			}
			all, err := ddl.Migrate(w.Source, w.Target, w.Settle(around.Replace))
			if err != nil {
				t.Fatalf("%s: %v", n.Element.Name, err)
			}
			tx, err := c.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, x := range all {
				if x.Action != ddl.Drop && !strings.HasSuffix(x.SQL, "SET (SYSTEM_VERSIONING = OFF);") && !strings.HasSuffix(x.SQL, "DISABLE CHANGE_TRACKING;") {
					continue
				}
				if _, err := tx.ExecContext(t.Context(), x.SQL); err != nil {
					t.Errorf("%s: %v\n%s", n.Element.Name, err, x.SQL)
				}
			}
			_, err = tx.ExecContext(t.Context(), "ALTER TABLE "+table.Name+" DROP COLUMN "+model.JoinName(name[2]))
			switch {
			case err == nil:
				dropped++
			case ofTable.MatchString(err.Error()), strings.Contains(err.Error(), "The object '"+nameOnly(table)+"' is dependent"), // partitioned by it
				slices.ContainsFunc(m.Elements, func(e *model.Element) bool { // bound to the column, which has to be taken off it
					return (e.Type == "SqlDefault" || e.Type == "SqlRule") && strings.Contains(err.Error(), "The object '"+nameOnly(e)+"' is dependent")
				}),
				len(table.Relationship("TemporalSystemVersioningHistoryTable")) > 0:
				own++
			default:
				t.Errorf("%s is not free: %v\nafter %d are replaced", n.Element.Name, err, len(around.Replace))
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("%d columns dropped, %d held by the table, %d cannot be freed", dropped, own, kept)
}

func nameOnly(e *model.Element) string {
	p, err := model.SplitName(e.Name)
	if err != nil {
		return ""
	}
	return p[len(p)-1]
}

// toPlan makes a database of the corpus, or of a file of ddl/testdata, whose triggers on the database are disabled.
func (s *liveServer) toPlan(t *testing.T, name, database string) *sql.Conn {
	t.Helper()
	switch name {
	case "database", "order", "extra":
		batches, err := oracle.CorpusBatches("ddl/testdata/"+name+".sql", s.major)
		if err != nil {
			t.Fatal(err)
		}
		c := s.session(t, database, "")
		for _, b := range batches {
			if _, err := c.ExecContext(t.Context(), b); err != nil {
				t.Fatalf("%v\n%s", err, b)
			}
		}
	default:
		s.source(t, name, database)
	}
	c := s.use(t, database)
	if _, err := c.ExecContext(t.Context(), "DISABLE TRIGGER ALL ON DATABASE"); err != nil {
		t.Fatal(err)
	}
	return c
}

var planned = strings.Fields("names schema types attributes fulltext search memory database order extra")

// TestLivePlanAround plans changes that others are in the way of, and that modules have to be read again for. What only the
// target has, and is not to be dropped, has to be there afterwards: Microsoft's Publish loses it.
func TestLivePlanAround(t *testing.T) {
	t.Parallel()
	s := live(t)
	const both = `CREATE USER u WITHOUT LOGIN;
GO
CREATE TABLE dbo.t (id int NOT NULL CONSTRAINT %s PRIMARY KEY, k int NOT NULL CONSTRAINT uq UNIQUE);
CREATE TABLE dbo.c (id int NOT NULL CONSTRAINT fk REFERENCES dbo.t (id), k int CONSTRAINT fk_k REFERENCES dbo.t (k));
INSERT dbo.t VALUES (1, 1); INSERT dbo.c VALUES (1, 1);
GO
%s
GO
CREATE VIEW dbo.stars AS SELECT * FROM dbo.x;
GO
CREATE VIEW dbo.a_more AS SELECT * FROM dbo.stars;
GO
CREATE PROCEDURE dbo.a_reads AS SELECT * FROM dbo.a_more;
GO
GRANT SELECT ON dbo.v TO u;
EXEC sys.sp_addextendedproperty N'p', 1, N'SCHEMA', N'dbo', N'VIEW', N'v';
GO
`
	make := func(database, text string) {
		c := s.session(t, database, "")
		for _, b := range strings.Split(text, "\nGO\n") {
			if _, err := c.ExecContext(t.Context(), b); err != nil {
				t.Fatalf("%v\n%s", err, b)
			}
		}
	}
	const database = "gosmo_around"
	make(database, fmt.Sprintf(both, "pk_old", `CREATE VIEW dbo.x WITH SCHEMABINDING AS SELECT id, k AS one FROM dbo.t;
GO
CREATE VIEW dbo.v WITH SCHEMABINDING AS SELECT id FROM dbo.x;`)+`ALTER TABLE dbo.c ADD own int CONSTRAINT own_fk REFERENCES dbo.t (id);
GRANT UPDATE ON dbo.v TO u;
EXEC sys.sp_addextendedproperty N'own', 1, N'SCHEMA', N'dbo', N'VIEW', N'v';`)
	make(database+"_to", fmt.Sprintf(both, "pk_new", `CREATE TABLE dbo.x (id int NOT NULL, n int NULL, one int NULL);
CREATE INDEX ix ON dbo.x (id);
GO
CREATE VIEW dbo.v WITH SCHEMABINDING AS SELECT id, n FROM dbo.x;`)+`ALTER TABLE dbo.c ADD own int;`)

	source, target := s.model(t, database+"_to"), s.model(t, database)
	o := DefaultPublishOptions()
	o.BlockOnPossibleDataLoss = false
	o.DropObjectsNotInSource, o.DropConstraintsNotInSource, o.DropExtendedPropertiesNotInSource = true, false, false
	if _, err := NewPlan(t.Context(), source, target, o); !errors.Is(err, ddl.ErrInTheWay) || !strings.Contains(err.Error(), "pk_old") {
		t.Fatalf("the old key stays: %v", err)
	}
	o.DropConstraintsNotInSource = true
	p, err := NewPlan(t.Context(), source, target, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(statementsOf(p))
	s.migrate(t, s.use(t, database), p)

	after := s.model(t, database)
	d, err := compare.Compare(t.Context(), source, after, compare.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, x := range d.Changes {
		left = append(left, x.Kind.String()+" "+objectOf(x))
	}
	slices.Sort(left)
	want := []string{"Drop SqlExtendedProperty [SqlView].[dbo].[v].[own]", "Drop SqlPermissionStatement [Grant.Update.Object].[u].[dbo].[dbo].[v]"}
	if !slices.Equal(left, want) {
		t.Errorf("differs still: %q", left)
	}
	var columns int
	if err := s.use(t, database).QueryRowContext(t.Context(), "SELECT COUNT(*) FROM sys.columns WHERE object_id IN (OBJECT_ID('dbo.stars'), OBJECT_ID('dbo.a_more')) AND name = 'n'").Scan(&columns); err != nil || columns != 2 {
		t.Errorf("%d of 2 views have the new column, %v", columns, err)
	}
}
