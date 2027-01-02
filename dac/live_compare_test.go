//go:build livedb

package dac

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/model"
)

func (s *liveServer) model(t *testing.T, database string) *model.Model {
	t.Helper()
	got, err := ReadModel(t.Context(), s.smo.DatabaseRef(database), ReadOptions{Permissions: true})
	if err != nil {
		t.Fatal(err)
	}
	return got.Model
}

// TestLiveCompare finds each database of the corpus equal to the packages that Microsoft's tool made of it.
func TestLiveCompare(t *testing.T) {
	t.Parallel()
	s := live(t)
	for _, name := range []string{"empty", "names", "schema", "types", "attributes", "heads", "fulltext", "search", "memory", "broker"} {
		t.Run(name, func(t *testing.T) {
			s.skipWithout(t, name)
			t.Parallel()
			database := "gosmo_compare_" + name
			s.source(t, name, database)
			m := s.model(t, database)
			p, err := dacpac.Open(fmt.Sprintf("testdata/packages/%d/%s.dacpac", s.major, name), dacpac.Limits{})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			theirs, err := ReadPackageModel(t.Context(), p)
			if err != nil {
				t.Fatal(err)
			}
			for what, pair := range map[string][2]*model.Model{"the package as source": {theirs, m}, "the database as source": {m, theirs}} {
				if d, err := compare.Compare(t.Context(), pair[0], pair[1], compare.Options{Normalize: s.db}); err != nil || len(d.Changes) > 0 {
					t.Errorf("%s: %v, %+v", what, err, d)
				}
			}
		})
	}
}

// TestLiveCompareSeeded makes one change after the other to a database, and finds each and nothing else.
func TestLiveCompareSeeded(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database = "gosmo_compare_seeded"
	c := s.session(t, database, "")
	run := func(q string) {
		t.Helper()
		if _, err := c.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	for _, q := range []string{
		"CREATE TABLE dbo.P (id int NOT NULL CONSTRAINT PK_P PRIMARY KEY, name nvarchar(50) NULL, n int NOT NULL CONSTRAINT CK_n CHECK (n BETWEEN 1 AND 9), total AS n * 2)",
		"CREATE TABLE dbo.C (id int NOT NULL PRIMARY KEY, p int NOT NULL CONSTRAINT FK_C REFERENCES dbo.P, d date NOT NULL DEFAULT GETDATE())",
		"CREATE INDEX ix_name ON dbo.P (name)",
		"CREATE VIEW dbo.V AS SELECT id, name FROM dbo.P",
		"CREATE PROCEDURE dbo.Q @a int AS SELECT @a AS a",
		"CREATE SEQUENCE dbo.S AS int START WITH 1 INCREMENT BY 1",
		"CREATE ROLE r; CREATE USER u WITHOUT LOGIN",
	} {
		run(q)
	}
	before := s.model(t, database)
	for _, tc := range []struct{ change, want string }{
		{"ALTER TABLE dbo.P ALTER COLUMN name nvarchar(60) NULL", "Alter [dbo].[P] Columns.[dbo].[P].[name].TypeSpecifier.Length 60 50"},
		{"ALTER TABLE dbo.P ADD extra bit NULL", "Alter [dbo].[P] Columns.[dbo].[P].[extra]"},
		{"ALTER TABLE dbo.P DROP COLUMN total", "Alter [dbo].[P] Columns.[dbo].[P].[total]"},
		{"ALTER TABLE dbo.P DROP CONSTRAINT CK_n; ALTER TABLE dbo.P ADD CONSTRAINT CK_n CHECK (n >= 1 AND n <= 9)", ""},
		{"ALTER TABLE dbo.P DROP CONSTRAINT CK_n; ALTER TABLE dbo.P ADD CONSTRAINT CK_n CHECK (n >= 1 AND n <= 8)",
			"Alter [dbo].[CK_n] CheckExpressionScript [n]>=(1) AND [n]<=(8) [n]>=(1) AND [n]<=(9)"},
		{"ALTER TABLE dbo.C NOCHECK CONSTRAINT FK_C", "Alter [dbo].[FK_C] IsDisabled True False; Alter [dbo].[FK_C] IsNotTrusted True False"},
		{"CREATE INDEX ix_name ON dbo.P (name) INCLUDE (n) WITH (DROP_EXISTING = ON)", "Alter [dbo].[P].[ix_name] IncludedColumns"},
		{"CREATE UNIQUE INDEX ix_p ON dbo.C (p)", "Create [dbo].[C].[ix_p]"},
		{"ALTER VIEW dbo.V AS SELECT id FROM dbo.P", "Alter [dbo].[V] ModuleText"},
		{"ALTER PROCEDURE dbo.Q @a int AS\n  select @a AS a;", ""}, // white space, case of keywords, a semicolon
		{"ALTER PROCEDURE dbo.Q @a bigint AS SELECT @a AS a", "Alter [dbo].[Q] ModuleText; Alter [dbo].[Q] Parameters.[dbo].[Q].[@a].Type.Type [bigint] [int]"},
		{"DROP PROCEDURE dbo.Q", "Drop [dbo].[Q]"},
		{"ALTER SEQUENCE dbo.S INCREMENT BY 5", "Alter [dbo].[S] Increment 5 1"},
		{"GRANT SELECT ON dbo.P TO r", "Create [Grant.Select.Object].[r].[dbo].[dbo].[P]"},
		{"ALTER ROLE r ADD MEMBER u", "Create "},
		{"EXEC sp_addextendedproperty 'note', 'x', 'SCHEMA', 'dbo', 'TABLE', 'P'", "Create [SqlTableBase].[dbo].[P].[note]"},
		{"ALTER DATABASE CURRENT SET RECURSIVE_TRIGGERS ON", "Alter  IsRecursiveTriggersOn True False"},
	} {
		run(tc.change)
		after := s.model(t, database)
		o := compare.DefaultOptions()
		o.Normalize = s.db
		d, err := compare.Compare(t.Context(), after, before, o)
		if err != nil {
			t.Fatal(err)
		}
		before = after
		var got []string
		for _, x := range d.Changes {
			e := x.Source
			if e == nil {
				e = x.Target
			}
			if x.Kind != compare.Alter {
				got = append(got, x.Kind.String()+" "+e.Name)
			}
			for _, p := range x.Properties {
				got = append(got, fmt.Sprintf("%s %s %s %s %s", x.Kind, e.Name, p.Path, p.SourceValue, p.TargetValue))
				if p.Uncertain != "" {
					t.Errorf("%s: uncertain: %+v", tc.change, p)
				}
			}
		}
		want := strings.Split(tc.want, "; ")
		if tc.want == "" {
			want = nil
		}
		if !slices.EqualFunc(got, want, strings.HasPrefix) {
			t.Errorf("%s:\n got %q\nwant %q", tc.change, got, want)
		}
	}
}
