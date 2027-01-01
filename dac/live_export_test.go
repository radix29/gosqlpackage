//go:build livedb

package dac

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/internal/oracle"
)

func (s *liveServer) exportTo(t *testing.T, database, file string, o ExportOptions) (*ExportResult, error) {
	t.Helper()
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	o.ProductName, o.ProductVersion = "gosqlpackage", "test"
	return Export(t.Context(), s.smo.DatabaseRef(database), f, o)
}

// TestLiveExport has our Import make the source again from our package, and Microsoft's Import
// make of it what it makes of one of its own.
func TestLiveExport(t *testing.T) {
	t.Parallel()
	s := live(t)
	for _, name := range []string{"empty", "names", "schema", "types", "attributes", "fulltext", "memory"} {
		t.Run(name, func(t *testing.T) {
			s.skipWithout(t, name)
			t.Parallel()
			database := "gosmo_export_" + name
			s.source(t, name, database)
			dir := t.TempDir()
			theirs, ours := fmt.Sprintf("testdata/packages/%d/%s", s.major, name), filepath.Join(dir, "ours.bacpac")
			got, err := s.exportTo(t, database, ours, ExportOptions{})
			if err != nil {
				t.Fatal(err)
			}
			notes := 0
			if name == "memory" {
				notes = 1 // of the rows that its security policy filters
			}
			if len(got.LeftOut) > 0 || len(got.Notes) != notes {
				t.Errorf("%v, %q", got.LeftOut, got.Notes)
			}
			p, _ := openPackage(t, ours)
			if in, err := Inspect(t.Context(), p); err != nil || len(in.Damage)+len(in.Problems) > 0 || in.Rows != got.Rows || !p.Origin.ContainsExportedData || p.Metadata.Version != "0.0.0.0" {
				t.Errorf("%v, %+v, %+v", err, in, p.Origin)
			}
			if _, err := s.importInto(t, ours, database+"_copy", ImportOptions{}); err != nil {
				t.Fatal(err)
			}
			s.same(t, theirs+".dacpac", theirs+".bacpac", database+"_copy")
			if name == "attributes" || name == "names" {
				return // the one as in TestLiveExtract; of the other Microsoft's Import cannot take its own package (docs/format.md § Import, as Microsoft does it)
			}
			imported := func(file, database string) []string {
				s.session(t, database, "").Close() // which sees to the drop
				if _, err := s.db.ExecContext(t.Context(), "DROP DATABASE "+database); err != nil {
					t.Fatal(err)
				}
				if err := s.tool.Import(t.Context(), s.Server, file, database); err != nil {
					t.Fatal(err)
				}
				diff, err := s.tool.SchemaDiff(t.Context(), s.Server, theirs+".dacpac", database)
				if err != nil {
					t.Fatal(err)
				}
				return diff
			}
			want := imported(theirs+".bacpac", database+"_theirs")
			for _, d := range imported(ours, database+"_ms") {
				if !slices.Contains(want, d) {
					t.Errorf("Microsoft's Import: %.1000s", d)
				}
			}
			again := filepath.Join(dir, "again.bacpac")
			if err := s.tool.Export(t.Context(), s.Server, database+"_ms", again); err != nil {
				t.Fatal(err)
			}
			if diff, err := oracle.RowsDiff(theirs+".bacpac", again, oracle.RowsOptions{LooseVariants: true}); err != nil || len(diff) > 0 {
				t.Errorf("rows by Microsoft's Import: %v, %.2000s", err, diff)
			}
		})
	}
}

// TestLiveExportLeavesOut exports with AllowUnsupportedObjects what no BACPAC can hold, and Microsoft's Import takes it.
func TestLiveExportLeavesOut(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database = "gosmo_export_leaves"
	s.toVerify(t, database, "gosmo_export_leaves_gone")
	file := filepath.Join(t.TempDir(), "x.bacpac")
	if _, err := s.exportTo(t, database, file, ExportOptions{SkipVerify: true}); err == nil {
		t.Fatal("nothing is refused")
	} else if _, ok := errors.AsType[*NotExportableError](err); !ok {
		t.Fatal(err)
	}
	if info, err := os.Stat(file); err != nil || info.Size() != 0 {
		t.Errorf("something was written: %v", err)
	}
	got, err := s.exportTo(t, database, file, ExportOptions{SkipVerify: true, AllowUnsupportedObjects: true})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, x := range got.LeftOut {
		out = append(out, x.String())
	}
	all := strings.Join(out, "\n")
	for _, part := range []string{"[windows]", "[P_replicated]", "[T_event]", "CONNECT for guest", "property of a security policy"} {
		if !strings.Contains(all, part) {
			t.Errorf("%s is not listed:\n%s", part, all)
		}
	}
	if left := notInBacpac(got.Model); len(left) > 0 {
		t.Errorf("%q", texts(left))
	}
	if _, err := s.exportTo(t, database, file, ExportOptions{AllowUnsupportedObjects: true}); err == nil {
		t.Error("names that stand for nothing are taken")
	}
}

// TestLiveTableData refuses and takes the tables that Microsoft's tool does, and has its Publish load the rows of a DACPAC.
func TestLiveTableData(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database = "gosmo_table_data"
	c := s.session(t, database, "")
	for _, q := range []string{
		`CREATE TABLE dbo.P (i int PRIMARY KEY, x nvarchar(20) NULL); INSERT dbo.P VALUES (1, N'a'), (2, N'b');
CREATE TABLE dbo.C (i int PRIMARY KEY, p int NULL CONSTRAINT FK REFERENCES dbo.P); INSERT dbo.C VALUES (1, 1);
CREATE TABLE dbo.Aside (i int PRIMARY KEY, p int NULL CONSTRAINT FK_off REFERENCES dbo.P); ALTER TABLE dbo.Aside NOCHECK CONSTRAINT FK_off;
CREATE TABLE dbo.Tree (i int PRIMARY KEY, up int NULL REFERENCES dbo.Tree); INSERT dbo.Tree VALUES (1, 1);
CREATE TABLE dbo.Masked (i int PRIMARY KEY, x nvarchar(20) MASKED WITH (FUNCTION = 'default()') NULL); INSERT dbo.Masked VALUES (1, N'secret');
CREATE TABLE dbo.Filtered (i int PRIMARY KEY); INSERT dbo.Filtered VALUES (1), (2);
CREATE TABLE dbo.Broken (i int NOT NULL CONSTRAINT PK_Broken PRIMARY KEY); ALTER INDEX PK_Broken ON dbo.Broken DISABLE`,
		"CREATE FUNCTION dbo.Pred (@i int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS ok WHERE @i = 1",
		"CREATE SECURITY POLICY dbo.Pol ADD FILTER PREDICATE dbo.Pred(i) ON dbo.Filtered WITH (STATE = ON)",
	} {
		if _, err := c.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	dir := t.TempDir()
	ours, theirs := filepath.Join(dir, "ours"), filepath.Join(dir, "theirs")
	for _, tables := range [][]string{{"P"}, {"C"}, {"Aside"}, {"Tree"}, {"P", "C"}, {"P", "C", "Aside"}, {"Broken"}, {"Filtered", "Masked"}} {
		var names []TableName
		var properties []string
		for _, n := range tables {
			names = append(names, TableName{"dbo", n})
			properties = append(properties, "TableData=dbo."+n)
		}
		_, want := errors.AsType[*oracle.RefusedError](s.tool.Export(t.Context(), s.Server, database, theirs+".bacpac", properties...))
		got, err := s.exportTo(t, database, ours+".bacpac", ExportOptions{DataOptions: DataOptions{Tables: names}})
		if (err != nil) != want {
			t.Errorf("Export of %s: %v, Microsoft's refuses %t", tables, err, want)
		}
		if err == nil && !want {
			if diff, err := oracle.RowsDiff(theirs+".bacpac", ours+".bacpac", oracle.RowsOptions{}); err != nil || len(diff) > 0 {
				t.Errorf("%s: %v, %.1000s", tables, err, diff)
			}
			if len(got.Tables) != len(tables) || tables[0] == "Filtered" && (len(got.Notes) != 1 || !strings.Contains(got.Notes[0], "[dbo].[Filtered]") || got.Rows != 2) {
				t.Errorf("%s: %+v, %q", tables, got.Tables, got.Notes)
			}
		}
		_, want = errors.AsType[*oracle.RefusedError](s.tool.Extract(t.Context(), s.Server, database, theirs+".dacpac", properties...))
		if _, err := s.extractTo(t, database, ours+".dacpac", ExtractOptions{DataOptions: DataOptions{Tables: names}}); (err != nil) != want {
			t.Errorf("Extract of %s: %v, Microsoft's refuses %t", tables, err, want)
		}
	}

	// The last DACPAC that was taken has the rows of two tables, and Microsoft's Publish loads them.
	s.session(t, database+"_copy", "").Close()
	if err := s.tool.Publish(t.Context(), s.Server, ours+".dacpac", database+"_copy"); err != nil {
		t.Fatal(err)
	}
	var secret string
	if err := s.use(t, database+"_copy").QueryRowContext(t.Context(), "SELECT x FROM dbo.Masked").Scan(&secret); err != nil || secret != "secret" {
		t.Errorf("published: %q, %v", secret, err)
	}
}

// The login of the connection that Export reads with cannot see what is masked.
func TestLiveMasked(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database = "gosmo_masked"
	c := s.session(t, database, "")
	for _, q := range []string{"CREATE TABLE dbo.Masked (i int, x int MASKED WITH (FUNCTION = 'default()'))", "CREATE TABLE dbo.Plain (i int)",
		"CREATE USER low WITHOUT LOGIN", "GRANT SELECT TO low"} {
		if _, err := c.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := maskedTables(t.Context(), s.smo.DatabaseRef(database), 0); err != nil || len(got) > 0 {
		t.Errorf("sysadmin: %q, %v", got, err)
	}
	query := maskedQuery
	var schema, table string
	if _, err := c.ExecContext(t.Context(), "EXECUTE AS USER = 'low'"); err != nil {
		t.Fatal(err)
	}
	err := c.QueryRowContext(t.Context(), query).Scan(&schema, &table)
	if err != nil || table != "Masked" {
		t.Errorf("without UNMASK: %s, %v", table, err)
	}
	if _, err := c.ExecContext(t.Context(), "REVERT; GRANT UNMASK TO low; EXECUTE AS USER = 'low'"); err != nil {
		t.Fatal(err)
	}
	if err := c.QueryRowContext(t.Context(), query).Scan(&schema, &table); err == nil {
		t.Errorf("with UNMASK: %s", table)
	}
	if _, err := c.ExecContext(t.Context(), "REVERT"); err != nil {
		t.Fatal(err)
	}
}
