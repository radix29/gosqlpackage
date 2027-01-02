//go:build livedb

package dac

import (
	"context"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

var guarded = regexp.MustCompile(`(?i)EXISTS \(select top \(?1\)? 1 from (\[\w+\]\.\[\w+\])\)`)

// tablesOf is the tables that the guards among statements are for.
func tablesOf(statements []string) []string {
	found := map[string]bool{}
	for _, s := range statements {
		if m := guarded.FindStringSubmatch(s); m != nil && strings.Contains(s, "RAISERROR") {
			found[m[1]] = true
		}
	}
	return slices.Sorted(maps.Keys(found))
}

// TestLiveGuards compares the tables that get a guard with those of Microsoft's Script, for the pairs of testdata/guards.sql and
// alter.sql, and the rows that GenerateSmartDefaults leaves with those of its Publish. A guard ends the plan before anything has changed.
func TestLiveGuards(t *testing.T) {
	t.Parallel()
	s := live(t)
	for _, name := range []string{"alter", "guards"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cases := alterCases(t, name+".sql", s.major, false)
			cases = slices.DeleteFunc(cases, func(x alterCase) bool {
				// Another edge constraint ends sqlpackage with an exception, and between packages so does another order of triggers. Neither has to do with rows.
				text := strings.Join(x.batches[0], "")
				return x.refused || strings.Contains(text, "AS EDGE") || strings.Contains(text, "sp_settriggerorder")
			})
			database, dir := "gosmo_guard_"+name, t.TempDir()
			databases := [2]string{database, database + "_to"}
			var files [2]string
			c := s.make(t, databases[0], cases, 0)
			s.make(t, databases[1], cases, 1)
			extracted := make(chan error, 2)
			for j, d := range databases {
				files[j] = filepath.Join(dir, d+".dacpac")
				go func() { extracted <- s.tool.Extract(t.Context(), s.Server, d, files[j]) }()
			}
			for range databases {
				if err := <-extracted; err != nil {
					t.Fatal(err)
				}
			}
			from, to := s.model(t, databases[0]), s.model(t, databases[1])
			o := DefaultPublishOptions()
			o.Compare = compare.Options{Normalize: s.db}
			dropAll(&o)
			o.AllowUnsafeRowLevelSecurityDataMovement = true

			for way := range 2 {
				source, target := to, from
				if way == 1 {
					source, target = from, to
				}
				diff, err := s.tool.PackageDiff(t.Context(), files[1-way], files[way], "BlockOnPossibleDataLoss=True")
				if err != nil {
					t.Fatal(err)
				}
				theirs := tablesOf(diff)
				var ours []string
				for _, x := range cases {
					p, err := NewPlan(t.Context(), only(source, x.schema), only(target, x.schema), o)
					if err != nil {
						t.Fatalf("%s: %v", x.name, err)
					}
					var sql []string
					for _, g := range p.Statements {
						if g.Guard {
							sql = append(sql, g.SQL)
						}
					}
					ours = append(ours, tablesOf(sql)...)
					if way == 0 && name == "guards" && len(sql) > 0 {
						s.stopsAtGuard(t, x, p)
					}
				}
				slices.Sort(ours)
				if len(theirs) == 0 {
					t.Error("sqlpackage has no guard")
				}
				for _, table := range slices.Compact(slices.Sorted(slices.Values(slices.Concat(ours, theirs)))) {
					if a, b := slices.Contains(ours, table), slices.Contains(theirs, table); a != b {
						x := slices.IndexFunc(cases, func(x alterCase) bool { return strings.HasPrefix(table, "["+x.schema+"]") })
						switch cases[x].name {
						case "versioning on", "versioning off": // ours gives the columns of a new period their values
							if b {
								continue
							}
						case "rowversion": // becomes an int: Microsoft's has a guard only for one that takes NULL
							if a {
								continue
							}
						}
						t.Errorf("way %d, %s of %q: guard %v, of sqlpackage %v", way, table, cases[x].name, a, b)
					}
				}
			}
			if name != "guards" {
				return
			}

			// Microsoft's Publish of the same.
			theirs, file := database+"_ms", filepath.Join(dir, "able.dacpac")
			able := slices.DeleteFunc(slices.Clone(cases), func(x alterCase) bool { return x.ours != nil })
			d := s.make(t, theirs, able, 0)
			_, less := openPackage(t, files[1])
			for _, x := range cases {
				if x.ours != nil {
					those := only(less, x.schema).Elements
					less.Elements = slices.DeleteFunc(less.Elements, func(e *model.Element) bool {
						return e.Type != "SqlFilegroup" && e.Type != "SqlDatabaseOptions" && slices.Contains(those, e)
					})
				}
			}
			writeModel(t, files[1], file, less)
			if err := s.tool.Publish(t.Context(), s.Server, file, theirs, "BlockOnPossibleDataLoss=False", "GenerateSmartDefaults=True", "DropObjectsNotInSource=True",
				"AllowUnsafeRowLevelSecurityDataMovement=True", "IgnoreColumnOrder=False"); err != nil {
				t.Fatal(err)
			}
			o.BlockOnPossibleDataLoss, o.GenerateSmartDefaults = false, true
			for _, x := range cases {
				p, err := NewPlan(t.Context(), only(to, x.schema), only(from, x.schema), o)
				if err != nil {
					t.Fatalf("%s: %v", x.name, err)
				}
				if x.anew[0] != (len(p.Rebuilt) > 0) {
					t.Errorf("%s: %d tables made anew", x.name, len(p.Rebuilt))
				}
				t.Logf("%s\n%s", x.name, statementsOf(p))
				s.migrate(t, c, p)
				if x.ours != nil {
					if is := checkOf(t, c, x.check); !slices.Equal(is, x.ours) {
						t.Errorf("%s: %q, want %q", x.name, is, x.ours)
					}
					continue
				}
				got, want := rowsOf(t, c, x.schema), rowsOf(t, d, x.schema)
				if len(want) == 0 {
					t.Errorf("%s: no rows", x.name)
				}
				for table, columns := range want {
					for column, values := range columns {
						if !slices.Equal(got[table][column], values) {
							t.Errorf("%s: %s.%s has %q, by sqlpackage %q", x.name, table, column, got[table][column], values)
						}
					}
				}
			}
			left, err := compare.Compare(t.Context(), to, s.model(t, database), o.Compare)
			if err != nil {
				t.Fatal(err)
			}
			for _, y := range left.Changes {
				t.Errorf("still %s %s", y.Kind, objectOf(y))
			}
		})
	}
}

// stopsAtGuard runs a plan, which has to end at its first guard.
func (s *liveServer) stopsAtGuard(t *testing.T, x alterCase, p *Plan) {
	t.Helper()
	conn := s.use(t, "gosmo_guard_guards")
	ran := 0
	err := ddl.Run(t.Context(), p.Statements, func(ctx context.Context, x ddl.Statement) error {
		ran++
		_, err := conn.ExecContext(ctx, x.SQL)
		return err
	})
	if err == nil || ran != 1 || !strings.Contains(err.Error(), "data loss might occur") {
		t.Errorf("%s: %d statements ran: %v", x.name, ran, err)
	}
}
