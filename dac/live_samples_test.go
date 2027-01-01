//go:build livedb

package dac

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/radix29/gosqlpackage/dac/internal/oracle"
)

// TestLiveSamples takes Microsoft's sample databases there and back with our tool, with Microsoft's, and with one
// after the other. It only reads the databases themselves, and skips one that the server does not have.
func TestLiveSamples(t *testing.T) {
	s := live(t)
	for _, name := range []string{"AdventureWorks", "WideWorldImporters"} {
		t.Run(name, func(t *testing.T) {
			var there bool
			if err := s.db.QueryRowContext(t.Context(), "SELECT CONVERT(bit, IIF(DB_ID(@p1) IS NULL, 0, 1))", name).Scan(&there); err != nil {
				t.Fatal(err)
			}
			if !there {
				t.Skip("the server does not have it")
			}
			dir := t.TempDir()
			theirs, ours := filepath.Join(dir, "theirs"), filepath.Join(dir, "ours.bacpac")
			step := func(what string, f func() error) {
				t.Helper()
				began := time.Now()
				if err := f(); err != nil {
					t.Fatalf("%s: %v", what, err)
				}
				t.Logf("%s: %.1f s", what, time.Since(began).Seconds())
			}
			step("Microsoft's Extract", func() error { return s.tool.Extract(t.Context(), s.Server, name, theirs+".dacpac") })
			step("Microsoft's Export", func() error { return s.tool.Export(t.Context(), s.Server, name, theirs+".bacpac") })
			step("our Export", func() error { _, err := s.exportTo(t, name, ours, ExportOptions{}); return err })
			if diff, err := oracle.RowsDiff(theirs+".bacpac", ours, oracle.RowsOptions{}); err != nil || len(diff) > 0 {
				t.Errorf("rows of our Export: %v, %.2000s", err, diff)
			}
			// It switches the trigger of a database off and on again even in a script for its own package.
			self, err := s.tool.SchemaDiff(t.Context(), s.Server, theirs+".dacpac", name)
			if err != nil {
				t.Fatal(err)
			}
			for what, file := range map[string]string{"ours": ours, "theirs": theirs + ".bacpac"} {
				t.Run("our Import of "+what, func(t *testing.T) {
					database := "gosmo_sample_" + what
					step("our Import of "+what, func() error { _, err := s.importInto(t, file, database, ImportOptions{}); return err })
					s.same(t, theirs+".dacpac", theirs+".bacpac", database, self...)
				})
			}
			t.Run("their Import", func(t *testing.T) {
				imported := func(what, file string) (database string, diff []string) {
					database = "gosmo_sample_ms_" + what
					s.session(t, database, "").Close() // which sees to the drop
					if _, err := s.db.ExecContext(t.Context(), "DROP DATABASE "+database); err != nil {
						t.Fatal(err)
					}
					step("Microsoft's Import of "+what, func() error { return s.tool.Import(t.Context(), s.Server, file, database) })
					diff, err := s.tool.SchemaDiff(t.Context(), s.Server, theirs+".dacpac", database)
					if err != nil {
						t.Fatal(err)
					}
					return database, diff
				}
				_, want := imported("theirs", theirs+".bacpac")
				database, got := imported("ours", ours)
				for _, d := range got {
					if !slices.Contains(want, d) {
						t.Errorf("Microsoft's Import of ours: %.1000s", d)
					}
				}
				again := filepath.Join(dir, "again.bacpac")
				if err := s.tool.Export(t.Context(), s.Server, database, again); err != nil {
					t.Fatal(err)
				}
				if diff, err := oracle.RowsDiff(theirs+".bacpac", again, oracle.RowsOptions{LooseVariants: true}); err != nil || len(diff) > 0 {
					t.Errorf("rows by Microsoft's Import: %v, %.2000s", err, diff)
				}
			})
		})
	}
}
