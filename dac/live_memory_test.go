//go:build livedb

package dac

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

// A package from Azure has no filegroup for its memory-optimized tables, and a database takes only one.
func TestLiveMemoryFilegroup(t *testing.T) {
	t.Parallel()
	s := live(t)
	file := fmt.Sprintf("testdata/packages/%d/memory.bacpac", s.major)
	_, without := openPackage(t, file)
	without.Elements = slices.DeleteFunc(without.Elements, func(e *model.Element) bool { return e.Type == "SqlFilegroup" })
	for _, e := range without.Elements {
		e.Relationships = slices.DeleteFunc(e.Relationships, func(r model.Relationship) bool { return r.Name == "FilegroupForTextImage" })
		if e.Name != "[dbo].[Mem]" {
			continue
		}
		for _, c := range e.Relationship("Columns") {
			if a := c.Element.Annotation("OnlinePropertyAnnotation"); a != nil {
				a.Properties[0].Value = "9"
			}
		}
	}
	filegroups := func(database string) (names string) {
		if err := s.use(t, database).QueryRowContext(t.Context(), "SELECT (SELECT name + ' ' FROM sys.filegroups WHERE type = 'FX' FOR XML PATH(''))").Scan(&names); err != nil {
			t.Fatal(err)
		}
		return names
	}
	t.Run("new", func(t *testing.T) {
		const database = "gosmo_memory_new"
		got, err := s.importInto(t, file, database, ImportOptions{Model: without, PreserveIdentityLastValues: true})
		if err != nil {
			t.Fatal(err)
		}
		if names := filegroups(database); names != "memory_optimized " {
			t.Errorf("filegroups %q", names)
		}
		if len(got.Notes) != 1 || !strings.Contains(got.Notes[0], "[dbo].[Mem] goes on after its last row, not after 9") {
			t.Errorf("%q", got.Notes)
		}
	})
	t.Run("there", func(t *testing.T) {
		const database = "gosmo_memory_there"
		c := s.session(t, database, "")
		if _, err := c.ExecContext(t.Context(), `ALTER DATABASE CURRENT ADD FILEGROUP other CONTAINS MEMORY_OPTIMIZED_DATA;
DECLARE @s nvarchar(max) = N'ALTER DATABASE CURRENT ADD FILE (NAME = N''other'', FILENAME = N''' + CONVERT(nvarchar(400), SERVERPROPERTY('InstanceDefaultDataPath')) + DB_NAME() + N'_other'') TO FILEGROUP other';
EXEC (@s)`); err != nil {
			t.Fatal(err)
		}
		c.Close()
		p, _ := openPackage(t, file)
		if got, err := Import(t.Context(), s.smo, p, database, ImportOptions{}); got != nil || !errors.Is(err, ErrNotEmpty) || !strings.Contains(err.Error(), "the filegroup [other]") {
			t.Errorf("%+v, %v", got, err)
		}
		if _, err := Import(t.Context(), s.smo, p, database, ImportOptions{Model: without}); err != nil {
			t.Fatal(err)
		}
		if names := filegroups(database); names != "other " {
			t.Errorf("filegroups %q", names)
		}
	})
}

// The server refuses a memory-optimized table to a session in snapshot isolation.
func TestLiveMemorySnapshot(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database = "gosmo_memory_snapshot"
	s.source(t, "memory", database)
	if _, err := s.db.ExecContext(t.Context(), "ALTER DATABASE "+database+" SET ALLOW_SNAPSHOT_ISOLATION ON"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "x.bacpac")
	if _, err := s.exportTo(t, database, file, ExportOptions{SnapshotIsolation: true, DataOptions: DataOptions{MaxParallelism: 1}}); err != nil {
		t.Fatal(err)
	}
	if diff, err := oracle.RowsDiff(fmt.Sprintf("testdata/packages/%d/memory.bacpac", s.major), file, oracle.RowsOptions{}); err != nil || len(diff) > 0 {
		t.Errorf("%v, %.1000s", err, diff)
	}
}
