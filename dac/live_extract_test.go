//go:build livedb

package dac

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

// source makes a database of a file of the corpus, with the logins that it has users for.
func (s *liveServer) source(t *testing.T, name, database string) {
	t.Helper()
	_, m := openPackage(t, fmt.Sprintf("testdata/packages/%d/%s.dacpac", s.major, name))
	s.dropLogins(t, m)
	batches, err := oracle.CorpusBatches("testdata/corpus/"+name+".sql", s.major)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []string{"gosmo_dac_login", "gosmo_dac_disabled"} {
		if slices.ContainsFunc(m.Elements, func(e *model.Element) bool { return e.Type == "SqlLogin" && e.Name == "["+l+"]" }) {
			batches = slices.Insert(batches, 0, "BEGIN TRY CREATE LOGIN "+l+" WITH PASSWORD = 'Gosmo-dac-1!' END TRY BEGIN CATCH IF SUSER_ID('"+l+"') IS NULL THROW END CATCH")
		}
	}
	c := s.session(t, database, "")
	for _, b := range batches {
		if _, err := c.ExecContext(t.Context(), b); err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
	}
	c.Close()
}

func (s *liveServer) extractTo(t *testing.T, database, file string, o ExtractOptions) (*ExtractResult, error) {
	t.Helper()
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return Extract(t.Context(), s.smo.DatabaseRef(database), f, o)
}

// TestLiveExtract has Microsoft's tool find no difference between our packages and their
// sources, and make an empty database into an equal one.
func TestLiveExtract(t *testing.T) {
	t.Parallel()
	s := live(t)
	// Those with a bacpac passed the same check of their names by Microsoft's Export.
	for name, verified := range map[string]bool{"empty": true, "names": true, "schema": true, "types": true, "attributes": true, "heads": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			database := "gosmo_extract_" + name
			s.source(t, name, database)
			theirs, ours := fmt.Sprintf("testdata/packages/%d/%s.dacpac", s.major, name), filepath.Join(t.TempDir(), "ours.dacpac")
			got, err := s.extractTo(t, database, ours, ExtractOptions{Permissions: true, Verify: verified, ProductName: "gosqlpackage", ProductVersion: "test"})
			if err != nil {
				t.Fatal(err)
			}
			for _, x := range got.Lost {
				t.Log(x)
			}
			p, _ := openPackage(t, ours)
			if in, err := Inspect(t.Context(), p); err != nil || len(in.Damage)+len(in.Problems) > 0 {
				t.Errorf("%v, %+v", err, in)
			}
			q, _ := openPackage(t, theirs)
			if rows := q.Origin.Statistics; rows != nil && rows.TableRowCount != p.Origin.Statistics.TableRowCount {
				t.Errorf("%+v, want %+v", p.Origin.Statistics, rows)
			}
			// Script finds some things in a package of its own source too.
			self, err := s.tool.SchemaDiff(t.Context(), s.Server, theirs, database)
			if err != nil {
				t.Fatal(err)
			}
			check := func(what, database string) {
				diff, err := s.tool.SchemaDiff(t.Context(), s.Server, ours, database)
				if err != nil {
					t.Fatal(err)
				}
				for _, d := range diff {
					if !slices.Contains(self, d) {
						t.Errorf("%s: %.1000s", what, d)
					}
				}
			}
			check("source", database)
			if name == "attributes" {
				return // Microsoft's Publish cannot make it: it declares a float16 vector without PREVIEW_FEATURES
			}
			s.session(t, database+"_copy", "").Close()
			if err := s.tool.Publish(t.Context(), s.Server, ours, database+"_copy", "ScriptDatabaseCollation=True", "ScriptDatabaseCompatibility=True"); err != nil {
				t.Fatal(err)
			}
			check("published", database+"_copy")
		})
	}
}

// TestLiveExtractVerify refuses what Microsoft's tool refuses with VerifyExtraction.
func TestLiveExtractVerify(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database = "gosmo_extract_verify"
	c := s.session(t, database, "")
	for _, q := range []string{
		"CREATE TABLE dbo.Gone (a int)", "CREATE TABLE dbo.Kept (a int)", "CREATE SYNONYM dbo.Far FOR msdb.dbo.sysjobs", "CREATE SYNONYM dbo.Near FOR dbo.Kept",
		"CREATE VIEW dbo.V_gone AS SELECT a FROM dbo.Gone", "CREATE VIEW dbo.V_other AS SELECT name FROM msdb.dbo.sysjobs",
		"CREATE VIEW dbo.V_self AS SELECT a FROM " + database + ".dbo.Kept", "CREATE VIEW dbo.V_far AS SELECT name FROM dbo.Far",
		"CREATE VIEW dbo.V_near AS SELECT a FROM dbo.Near", "CREATE VIEW dbo.V_system AS SELECT name FROM sys.objects",
		"CREATE VIEW dbo.V_over AS SELECT a FROM dbo.V_gone", "CREATE VIEW dbo.V_method AS SELECT x.c.value('.', 'int') AS v FROM (SELECT CONVERT(xml, '<a>1</a>') AS d) t CROSS APPLY t.d.nodes('/a') x (c)",
		"CREATE FUNCTION dbo.F_gone () RETURNS TABLE AS RETURN SELECT a FROM dbo.Gone",
		"CREATE FUNCTION dbo.F_late () RETURNS int AS BEGIN RETURN (SELECT COUNT(*) FROM dbo.Never) END",
		"CREATE PROCEDURE dbo.P_late AS SELECT * FROM dbo.Never; EXEC dbo.NoProc; SELECT * FROM msdb.dbo.sysjobs",
		"DROP TABLE dbo.Gone",
	} {
		if _, err := c.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	file := filepath.Join(t.TempDir(), "x.dacpac")
	err := s.tool.Extract(t.Context(), s.Server, database, file, "VerifyExtraction=True")
	refusal, ok := errors.AsType[*oracle.RefusedError](err)
	if !ok {
		t.Fatalf("Microsoft's: %v", err)
	}
	var want, got []string
	for _, x := range regexp.MustCompile(`Error validating element (\[dbo\]\.\[\w+\]):`).FindAllStringSubmatch(refusal.Output, -1) {
		want = append(want, x[1])
	}
	_, err = s.extractTo(t, database, file, ExtractOptions{Verify: true})
	e, ok := errors.AsType[*UnresolvedError](err)
	if !ok {
		t.Fatal(err)
	}
	for _, x := range e.Problems {
		t.Log(x)
		got = append(got, x.Element.Name)
	}
	for _, names := range []*[]string{&want, &got} {
		slices.Sort(*names)
		*names = slices.Compact(*names)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s, want %s\n%s", strings.Join(got, " "), strings.Join(want, " "), refusal.Output)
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
