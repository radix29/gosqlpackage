//go:build livedb

package dac

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/radix29/gosqlpackage/dac/compare"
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
	for name, verified := range map[string]bool{"empty": true, "names": true, "schema": true, "types": true, "attributes": true, "heads": false, "fulltext": true, "search": false, "memory": true, "broker": true} {
		t.Run(name, func(t *testing.T) {
			s.skipWithout(t, name)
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
			_, want := openPackage(t, theirs)
			p, m := openPackage(t, ours)
			if d, err := compare.Compare(t.Context(), want, m, compare.Options{}); err != nil || len(d.Changes) > 0 {
				t.Errorf("compared with Microsoft's: %v, %+v", err, d)
			}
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
