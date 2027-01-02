//go:build livedb

package dac

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/internal/oracle"
)

// unregister takes the registration of a database of a test away, now and when t ends: dropping the database does not.
func (s *liveServer) unregister(t *testing.T, database string) {
	t.Helper()
	do := func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, err := s.db.ExecContext(ctx, `DECLARE @id uniqueidentifier = (SELECT instance_id FROM msdb.dbo.sysdac_instances WHERE instance_name = @p1);
IF @id IS NOT NULL EXEC msdb.dbo.sp_sysdac_delete_instance @instance_id = @id;`, database); err != nil {
			t.Errorf("unregister %s: %v", database, err)
		}
	}
	do()
	t.Cleanup(do)
}

// drift is ours, as the oracle lists it, and what it comes from.
func (s *liveServer) drift(t *testing.T, database string) ([]string, *compare.Diff) {
	t.Helper()
	registered, err := ReadRegistration(t.Context(), s.smo, database, 0)
	if err != nil {
		t.Fatal(err)
	}
	now, err := ReadTarget(t.Context(), s.smo.DatabaseRef(database), 0)
	if err != nil {
		t.Fatal(err)
	}
	d, err := FindDrift(t.Context(), registered.Model, now.Model, s.db)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := d.Report(&b); err != nil {
		t.Fatal(err)
	}
	items, err := oracle.DriftItems(b.Bytes())
	if err != nil || d.IsDrifted() != (len(items) > 0) {
		t.Fatalf("%d items, drifted %v: %v", len(items), d.IsDrifted(), err)
	}
	diff, err := compare.Compare(t.Context(), registered.Model, now.Model, compare.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	return items, diff
}

var (
	queueColumn = regexp.MustCompile(`^(\w+) Object Name=\S+ Parent=(\S+)\.\[q\] Type=SqlSimpleColumn$`)
	viewColumn  = regexp.MustCompile(` Parent=\S+\.\[v\] Type=SqlComputedColumn$`)
)

// driftNoise takes away what one of the two reports only (docs/format.md § Registration and drift): parts without a name and the columns of a view,
// and for the columns of a queue, which are named [q] there, it has the queue. Of a columnstore index theirs has only such parts.
func driftNoise(items []string) (out []string) {
	for _, x := range items {
		if m := queueColumn.FindStringSubmatch(x); m != nil {
			x = m[1] + " Object Name=[q] Parent=" + m[2] + " Type=SqlQueue"
		}
		if viewColumn.MatchString(x) || slices.Contains(out, x) || slices.ContainsFunc([]string{"SqlIndexedColumnSpecification", "SqlFullTextIndexColumnSpecifier", "SqlColumnStoreIndex"},
			func(typ string) bool { return strings.HasSuffix(x, " Type="+typ) }) {
			continue
		}
		out = append(out, x)
	}
	return out
}

// lostClause is of a view FOR SYSTEM_TIME, whose text Microsoft's packages have without that: each tool sees a difference in what the other registered.
func lostClause(items []string) []string {
	return slices.DeleteFunc(slices.Clone(items), func(x string) bool {
		return strings.HasPrefix(x, "Modifications Object Name=[old] ") && strings.HasSuffix(x, " Type=SqlView")
	})
}

// TestLiveDrift takes databases from the first schemas of alter.sql to the second, registered by Microsoft's Publish and by us, and compares the reports.
func TestLiveDrift(t *testing.T) {
	t.Parallel()
	s := live(t)
	info, err := s.smo.FullTextInfo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cases := slices.DeleteFunc(alterCases(t, "alter.sql", s.major, info.Installed), func(x alterCase) bool { return x.refused })
	const to = "gosmo_drift_to"
	s.make(t, to, cases, 1)
	for _, by := range []string{"theirs", "ours"} {
		t.Run(by, func(t *testing.T) {
			database := "gosmo_drift_" + by
			s.unregister(t, database)
			s.make(t, database, cases, 0)
			if _, err := ReadRegistration(t.Context(), s.smo, database, 0); !errors.Is(err, ErrNotRegistered) {
				t.Errorf("not registered: %v", err)
			}
			if by == "theirs" {
				file := filepath.Join(t.TempDir(), "from.dacpac")
				if err := s.tool.Extract(t.Context(), s.Server, database, file); err != nil {
					t.Fatal(err)
				}
				if err := s.tool.Publish(t.Context(), s.Server, file, database, "RegisterDataTierApplication=True"); err != nil {
					t.Fatal(err)
				}
			} else {
				for _, version := range []string{"1.0", "2.5"} { // a second time in the place of the first
					if err := MayRegister(t.Context(), s.smo, database, false, 0); err != nil {
						t.Fatal(err)
					}
					notes, err := Register(t.Context(), s.smo, database, RegisterOptions{Metadata: dacpac.Metadata{Name: "app", Version: version, Description: "it's"}})
					if err != nil || len(notes) > 0 {
						t.Fatal(err, notes)
					}
				}
				got, err := ReadRegistration(t.Context(), s.smo, database, 0)
				if err != nil || got.Metadata != (dacpac.Metadata{Name: "app", Version: "2.5", Description: "it's"}) {
					t.Errorf("registered: %+v, %v", got, err)
				}
				if items, err := s.tool.DriftReport(t.Context(), s.Server, database); err != nil || len(lostClause(items)) > 0 {
					t.Errorf("sqlpackage, without a change: %v\n%s", err, strings.Join(items, "\n"))
				}
			}
			if items, _ := s.drift(t, database); by == "ours" && len(items) > 0 || len(lostClause(items)) > 0 {
				t.Errorf("without a change:\n%s", strings.Join(items, "\n"))
			}
			if _, err := s.planTo(t, to, database, nil).Run(t.Context(), s.smo, RunOptions{ScriptOptions: ScriptOptions{Database: database}}); err != nil {
				t.Fatal(err)
			}
			theirs, err := s.tool.DriftReport(t.Context(), s.Server, database)
			if err != nil {
				t.Fatal(err)
			}
			theirs = lostClause(driftNoise(theirs))
			ours, _ := s.drift(t, database)
			ours = lostClause(driftNoise(ours))
			for _, x := range ours {
				if !slices.Contains(theirs, x) {
					t.Errorf("only ours: %s", x)
				}
			}
			for _, x := range theirs {
				if !slices.Contains(ours, x) {
					t.Errorf("only sqlpackage: %s", x)
				}
			}
			if len(ours) < 200 {
				t.Errorf("only %d differences", len(ours))
			}
		})
	}
}

// TestLiveDriftNone has Microsoft's Publish make and register a database of each package of the corpus, in which we then see no drift, nor it in what we register.
func TestLiveDriftNone(t *testing.T) {
	t.Parallel()
	s := live(t)
	for _, name := range []string{"schema", "attributes", "options", "types", "names", "heads", "memory", "fulltext", "broker", "server"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s.skipWithout(t, name)
			file := fmt.Sprintf("testdata/packages/%d/%s.dacpac", s.major, name)
			if _, err := os.Stat(file); err != nil {
				t.Skip(err)
			}
			_, m := openPackage(t, file)
			s.dropLogins(t, m)
			database := "gosmo_drift_" + name
			s.unregister(t, database)
			s.session(t, database, "").Close()
			if err := s.tool.Publish(t.Context(), s.Server, file, database, "RegisterDataTierApplication=True", "IgnorePermissions=False", "ScriptDatabaseCollation=True"); err != nil {
				t.Skip(err) // what its Publish cannot do is not ours to judge
			}
			if items, diff := s.drift(t, database); len(items) > 0 {
				t.Error(strings.Join(items, "\n"))
				for _, c := range diff.Changes {
					for _, p := range c.Properties {
						t.Logf("%s %s %s: registered %q, now %q", c.Source.Type, c.Source.Name, p.Path, p.SourceValue, p.TargetValue)
					}
				}
			}
			if _, err := Register(t.Context(), s.smo, database, RegisterOptions{ProductName: "gosqlpackage"}); err != nil {
				t.Fatal(err)
			}
			if items, _ := s.drift(t, database); len(items) > 0 {
				t.Errorf("registered by us:\n%s", strings.Join(items, "\n"))
			}
			if items, err := s.tool.DriftReport(t.Context(), s.Server, database); err != nil || len(items) > 0 {
				t.Errorf("sqlpackage, registered by us: %v\n%s", err, strings.Join(items, "\n"))
			}
		})
	}
}
