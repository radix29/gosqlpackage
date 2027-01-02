//go:build livedb

package dac

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/internal/oracle"
)

// rowsSchema has what is in the way of other rows: triggers, constraints, a foreign key to a key that is disabled meanwhile, a period with hidden columns,
// an indexed view, and a security policy that hides a row of a table that cannot be truncated.
var rowsSchema = []string{
	`CREATE TABLE dbo.Log (id int IDENTITY, what varchar(100))`,
	`CREATE TABLE dbo.Parent (id int NOT NULL CONSTRAINT PK_Parent PRIMARY KEY, v varchar(20) NOT NULL CONSTRAINT UQ_Parent UNIQUE, w int NOT NULL CONSTRAINT CK_w CHECK (w > 0))`,
	`CREATE TABLE dbo.Child (id int NOT NULL CONSTRAINT PK_Child PRIMARY KEY, p int NULL CONSTRAINT FK_Child REFERENCES dbo.Parent (id), v varchar(20) NULL CONSTRAINT FK_Child_v REFERENCES dbo.Parent (v))`,
	`CREATE TABLE dbo.Self (id int NOT NULL CONSTRAINT PK_Self PRIMARY KEY, p int NULL CONSTRAINT FK_Self REFERENCES dbo.Self (id), q int NULL CONSTRAINT FK_off REFERENCES dbo.Parent (id))`,
	`ALTER TABLE dbo.Self NOCHECK CONSTRAINT FK_off`,
	`CREATE TABLE dbo.Other (id int NOT NULL CONSTRAINT PK_Other PRIMARY KEY, p int NULL CONSTRAINT FK_Other REFERENCES dbo.Parent (id))`,
	`CREATE TABLE dbo.Ident (id int IDENTITY NOT NULL CONSTRAINT PK_Ident PRIMARY KEY, x int)`,
	`CREATE INDEX IX_x ON dbo.Ident (x) WITH (DATA_COMPRESSION = PAGE)`,
	`CREATE TABLE dbo.Again (id int IDENTITY NOT NULL CONSTRAINT PK_Again PRIMARY KEY, x int)`,
	`CREATE TABLE dbo.Temporal (id int NOT NULL CONSTRAINT PK_Temporal PRIMARY KEY, x int, f datetime2 GENERATED ALWAYS AS ROW START HIDDEN NOT NULL, t datetime2 GENERATED ALWAYS AS ROW END NOT NULL, PERIOD FOR SYSTEM_TIME (f, t))
WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = dbo.History))`,
	`CREATE TRIGGER dbo.trP ON dbo.Parent AFTER INSERT, DELETE AS INSERT dbo.Log (what) VALUES ('fired')`,
	`CREATE TRIGGER dbo.trOff ON dbo.Parent AFTER INSERT AS INSERT dbo.Log (what) VALUES ('off')`,
	`DISABLE TRIGGER dbo.trOff ON dbo.Parent`,
	`CREATE VIEW dbo.V WITH SCHEMABINDING AS SELECT x, COUNT_BIG(*) n FROM dbo.Ident GROUP BY x`,
	`CREATE UNIQUE CLUSTERED INDEX CV ON dbo.V (x)`,
	`CREATE FUNCTION dbo.seen (@w int) RETURNS TABLE WITH SCHEMABINDING AS RETURN SELECT 1 AS ok WHERE @w < 100`,
	`CREATE SECURITY POLICY dbo.pol ADD FILTER PREDICATE dbo.seen (w) ON dbo.Parent WITH (STATE = ON)`,
}

// The rows of the two databases.
var (
	rowsOfSource = []string{
		`INSERT dbo.Parent VALUES (1, 's1', 1), (2, 's2', 2), (3, 's3', 3); INSERT dbo.Child VALUES (1, 1, 's2'), (2, 3, NULL); INSERT dbo.Self VALUES (1, NULL, 77), (2, 1, 1);`,
		`INSERT dbo.Ident (x) VALUES (10), (20), (30); INSERT dbo.Again (x) VALUES (1), (1), (3); DELETE dbo.Again WHERE id = 3;`,
		`INSERT dbo.Temporal (id, x) VALUES (1, 1), (2, 2); UPDATE dbo.Temporal SET x = 5 WHERE id = 1;`, `DELETE dbo.Log`,
	}
	rowsOfTarget = []string{
		`INSERT dbo.Parent VALUES (1, 't1', 1), (2, 't2', 2), (9, 's3', 900); INSERT dbo.Child VALUES (7, 1, 't1'); INSERT dbo.Self VALUES (5, NULL, 1), (6, 5, 1);`,
		`INSERT dbo.Ident (x) VALUES (99), (99), (99), (99), (99);`,
		`INSERT dbo.Temporal (id, x) VALUES (1, 7), (5, 5); UPDATE dbo.Temporal SET x = 8 WHERE id = 1;`, `DELETE dbo.Log`,
	}
)

// rowsState is all that is switched off meanwhile, and how it should be.
const rowsState = `SELECT CONCAT('trigger ', name) COLLATE DATABASE_DEFAULT FROM sys.triggers WHERE parent_class = 1 AND is_disabled = 1
UNION ALL SELECT CONCAT('constraint ', name, OBJECTPROPERTY(object_id, 'CnstIsDisabled'), OBJECTPROPERTY(object_id, 'CnstIsNotTrusted')) FROM sys.objects WHERE type IN ('C', 'F') AND 1 IN (OBJECTPROPERTY(object_id, 'CnstIsDisabled'), OBJECTPROPERTY(object_id, 'CnstIsNotTrusted'))
UNION ALL SELECT CONCAT('index ', i.name) FROM sys.indexes i JOIN sys.tables t ON t.object_id = i.object_id WHERE i.is_disabled = 1
UNION ALL SELECT CONCAT('compressed ', i.name) FROM sys.indexes i JOIN sys.partitions p ON p.object_id = i.object_id AND p.index_id = i.index_id WHERE p.data_compression = 2 AND i.name LIKE 'IX[_]x%'
UNION ALL SELECT CONCAT('versioned ', name) FROM sys.tables WHERE temporal_type = 2
UNION ALL SELECT CONCAT('hidden ', c.name) FROM sys.columns c JOIN sys.periods p ON p.object_id = c.object_id WHERE c.is_hidden = 1
UNION ALL SELECT CONCAT('policy ', name) FROM sys.security_policies WHERE is_enabled = 1
UNION ALL SELECT 'log' FROM dbo.Log ORDER BY 1`

var rowsStateWant = []string{"compressed IX_x", "constraint FK_off11", "hidden f", "policy pol", "trigger trOff", "versioned Temporal"}

// rowsSource is the database that the package is of.
const rowsSource = "gosmo_rows_from"

// toReplace makes a database with the schema and rows of its own, and plans it to be as rowsSource, whose package file is.
func (s *liveServer) toReplace(t *testing.T, file, database string, more ...string) (*Plan, *PackageRows) {
	t.Helper()
	s.session(t, database, "").Close()
	s.do(t, database, slices.Concat(rowsSchema, rowsOfTarget, more)...)
	p, m := openPackage(t, file)
	rows, err := RowsOfPackage(p, m)
	if err != nil || len(rows.files) != 7 {
		t.Fatalf("%+v, %v", rows, err)
	}
	return s.planTo(t, rowsSource, database, func(o *PublishOptions) { o.DropObjectsNotInSource, o.DropIndexesNotInSource = false, false }), rows
}

// counted is what a query gives, as one text for each row.
func (s *liveServer) counted(t *testing.T, database, q string) []string {
	t.Helper()
	c := s.use(t, database)
	defer c.Close()
	return checkOf(t, c, q)
}

// allRows is the number of rows in the tables that the package has rows for.
const allRows = "SELECT CONVERT(varchar(20), SUM(p.rows)) FROM sys.partitions p JOIN sys.tables t ON t.object_id = p.object_id WHERE p.index_id < 2 AND t.name IN ('Parent', 'Child', 'Self', 'Ident', 'Again', 'Temporal', 'History')"

// TestLiveRunRows puts the rows of a package in the place of others.
func TestLiveRunRows(t *testing.T) {
	t.Parallel()
	s := live(t)
	s.session(t, rowsSource, "").Close()
	s.do(t, rowsSource, slices.Concat(rowsSchema, rowsOfSource)...)
	file, whole := filepath.Join(t.TempDir(), "from.dacpac"), filepath.Join(t.TempDir(), "from.bacpac")
	if err := s.tool.Extract(t.Context(), s.Server, rowsSource, file, "ExtractAllTableData=True", "IgnorePermissions=False"); err != nil {
		t.Fatal(err)
	}
	if err := s.tool.Export(t.Context(), s.Server, rowsSource, whole); err != nil {
		t.Fatal(err)
	}
	s.rowsStop(t, file)
	for i, o := range []RunOptions{
		{PreserveIdentityLastValues: true, ScriptOptions: ScriptOptions{SingleUser: true, Transaction: true}},
		{KeepIndexes: true, MaxParallelism: 1},
		{OfflineIndexes: true, SerialIndexes: true},
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			database := fmt.Sprintf("gosmo_rows%d", i)
			// The one foreign key does something with the rows that refer, the other is off. Both are only in the target.
			p, rows := s.toReplace(t, file, database, "CREATE TABLE dbo.Along (id int, p int CONSTRAINT FK_Along REFERENCES dbo.Parent (id) ON DELETE CASCADE); INSERT dbo.Along VALUES (1, 1), (2, NULL)",
				"CREATE TABLE dbo.Loose (p int CONSTRAINT FK_Loose REFERENCES dbo.Parent (id)); INSERT dbo.Loose VALUES (9); ALTER TABLE dbo.Loose NOCHECK CONSTRAINT FK_Loose")
			o.Database, o.Rows = database, rows
			res, err := p.Run(t.Context(), s.smo, o)
			if err != nil {
				t.Fatalf("%v\n%+v", err, res)
			}
			if res.Phase != RunDone || res.Rows != 3+2+2+3+2+2+1 || len(res.Tables) != 7 || len(res.Notes) != 2 || !strings.Contains(res.Notes[0], "[dbo].[FK_Along] deletes") || strings.Contains(res.Notes[1], "Again") {
				t.Errorf("%+v", res)
			}
			want := slices.Insert(slices.Clone(rowsStateWant), 1, "constraint FK_Loose11")
			if got := s.counted(t, database, rowsState); !slices.Equal(got, want) {
				t.Errorf("state %q", got)
			}
			if got := s.counted(t, database, "SELECT CONCAT(id, p) FROM dbo.Along UNION ALL SELECT CONCAT('loose', p) FROM dbo.Loose ORDER BY 1"); !slices.Equal(got, []string{"2", "loose9"}) {
				t.Errorf("rows of the other tables %q", got)
			}
			last := map[bool]string{false: "2", true: "3"}[o.PreserveIdentityLastValues]
			if got := s.counted(t, database, "SELECT CONVERT(varchar(20), last_value) FROM sys.identity_columns WHERE object_id IN (OBJECT_ID('dbo.Ident'), OBJECT_ID('dbo.Again')) ORDER BY OBJECT_NAME(object_id)"); !slices.Equal(got, []string{last, "5"}) {
				t.Errorf("last values %q", got)
			}
			s.do(t, database, "DROP TABLE dbo.Along, dbo.Loose")
			again := filepath.Join(t.TempDir(), "again.bacpac")
			if err := s.tool.Export(t.Context(), s.Server, database, again); err != nil {
				t.Fatal(err)
			}
			if diff, err := oracle.RowsDiff(whole, again, oracle.RowsOptions{}); err != nil || len(diff) > 0 {
				t.Errorf("%v, %.2000s", err, diff)
			}
		})
	}
}

// rowsStop has the rows refused, before and after the schema is changed, and the load fail and be cancelled.
func (s *liveServer) rowsStop(t *testing.T, file string) {
	t.Run("referred", func(t *testing.T) {
		t.Parallel()
		const database = "gosmo_rows_referred"
		p, rows := s.toReplace(t, file, database, "INSERT dbo.Other VALUES (1, 2)")
		before := s.counted(t, database, allRows)
		res, err := p.Run(t.Context(), s.smo, RunOptions{Rows: rows, ScriptOptions: ScriptOptions{Database: database}})
		if res != nil || !errors.Is(err, ErrReferred) || !strings.Contains(err.Error(), "[dbo].[Other] to [dbo].[Parent] by [dbo].[FK_Other]") {
			t.Errorf("%+v, %v", res, err)
		}
		// A script may see to them, so that only what it leaves counts.
		res, err = p.Run(t.Context(), s.smo, RunOptions{Rows: rows, ScriptOptions: ScriptOptions{Database: database, PreDeploy: "PRINT 1", SingleUser: true}})
		if res == nil || !errors.Is(err, ErrReferred) || res.Phase != RunRows || res.Rows > 0 || len(res.Notes) > 0 {
			t.Errorf("%+v, %v", res, err)
		}
		if got := s.counted(t, database, rowsState); !slices.Equal(got, rowsStateWant) {
			t.Errorf("state %q", got)
		}
		if got := s.counted(t, database, allRows); !slices.Equal(got, before) {
			t.Errorf("%q rows, %q before", got, before)
		}
		s.freed(t, database)
		if res, err = p.Run(t.Context(), s.smo, RunOptions{Rows: rows, ScriptOptions: ScriptOptions{Database: database, PostDeploy: "DELETE dbo.Other"}}); err != nil || res.Rows != 15 {
			t.Errorf("%+v, %v", res, err)
		}
	})
	t.Run("not emptied", func(t *testing.T) {
		t.Parallel()
		// Along goes with Parent, and the server sees only then that Third refers to it.
		const database = "gosmo_rows_emptied"
		p, rows := s.toReplace(t, file, database, "CREATE TABLE dbo.Along (id int PRIMARY KEY, p int CONSTRAINT FK_Along REFERENCES dbo.Parent (id) ON DELETE CASCADE); CREATE TABLE dbo.Third (a int CONSTRAINT FK_Third REFERENCES dbo.Along (id)); INSERT dbo.Along VALUES (1, 1); INSERT dbo.Third VALUES (1)")
		before := s.counted(t, database, allRows)
		res, err := p.Run(t.Context(), s.smo, RunOptions{Rows: rows, ScriptOptions: ScriptOptions{Database: database}})
		if res == nil || err == nil || !strings.Contains(err.Error(), "empty [dbo].[Parent]") || len(res.Notes) != 1 {
			t.Errorf("%+v, %v", res, err)
		}
		if got := s.counted(t, database, rowsState); !slices.Equal(got, rowsStateWant) {
			t.Errorf("state %q", got)
		}
		if got := s.counted(t, database, allRows); !slices.Equal(got, before) {
			t.Errorf("%q rows, %q before", got, before)
		}
	})
	t.Run("index", func(t *testing.T) {
		t.Parallel()
		// Only the target has it, and the rows do not fit. All else is in order, and its index is the only one that stays off.
		const database = "gosmo_rows_index"
		p, rows := s.toReplace(t, file, database, "CREATE UNIQUE INDEX UQ_only ON dbo.Again (x)")
		res, err := p.Run(t.Context(), s.smo, RunOptions{Rows: rows, ScriptOptions: ScriptOptions{Database: database}})
		if res == nil || err == nil || !strings.Contains(err.Error(), "an index of [dbo].[Again]") || res.Rows != 15 || len(res.Notes) != 2 || !strings.Contains(res.Notes[0], "an index of [dbo].[Again] is disabled") {
			t.Errorf("%+v, %v", res, err)
		}
		if got := s.counted(t, database, rowsState); !slices.Equal(got, slices.Insert(slices.Clone(rowsStateWant), 3, "index UQ_only")) {
			t.Errorf("state %q", got)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		t.Parallel()
		const database = "gosmo_rows_cancelled"
		p, rows := s.toReplace(t, file, database)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		res, err := p.Run(ctx, s.smo, RunOptions{Rows: rows, MaxParallelism: 1, ScriptOptions: ScriptOptions{Database: database, SingleUser: true}, Progress: func(p RunProgress) {
			if p.Loaded != nil {
				cancel()
			}
		}})
		if res == nil || !errors.Is(err, context.Canceled) || res.Phase != RunRows || res.Rows == 0 || res.Rows == 15 || len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "not all loaded") {
			t.Fatalf("%+v, %v", res, err)
		}
		// All is on again, but not trusted.
		got := slices.DeleteFunc(s.counted(t, database, rowsState), func(x string) bool { return strings.HasPrefix(x, "constraint") && strings.HasSuffix(x, "01") })
		if !slices.Equal(got, rowsStateWant) {
			t.Errorf("state %q", got)
		}
		s.freed(t, database)
		p = s.planTo(t, rowsSource, database, nil)
		if res, err = p.Run(t.Context(), s.smo, RunOptions{Rows: rows, ScriptOptions: ScriptOptions{Database: database}}); err != nil || res.Rows != 15 {
			t.Errorf("again: %+v, %v", res, err)
		}
		if got := s.counted(t, database, rowsState); !slices.Equal(got, rowsStateWant) {
			t.Errorf("state %q", got)
		}
	})
}

// TestLiveRunRowsCorpus loads the rows of the corpus over themselves, those of memory-optimized and graph tables and of tables that go through a
// temporary one among them.
func TestLiveRunRowsCorpus(t *testing.T) {
	t.Parallel()
	s := live(t)
	for _, name := range []string{"names", "schema", "types", "attributes", "memory"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			file := fmt.Sprintf("testdata/packages/%d/%s", s.major, name)
			_, m := openPackage(t, file+".bacpac")
			s.dropLogins(t, m)
			database := "gosmo_rows_" + name
			if _, err := s.importInto(t, file+".bacpac", database, ImportOptions{}); err != nil {
				t.Fatal(err)
			}
			pack, source := openPackage(t, file+".bacpac") // which has the same files as a DACPAC with rows
			rows, err := RowsOfPackage(pack, source)
			if err != nil {
				t.Fatal(err)
			}
			// Nothing empties a table in a read-only filegroup.
			rows.files = slices.DeleteFunc(rows.files, func(f *tableFiles) bool { return f.table == "OnStill" })
			p := s.planTo(t, database, database, nil)
			if len(p.Statements) > 0 {
				t.Fatalf("%s", statementsOf(p))
			}
			res, err := p.Run(t.Context(), s.smo, RunOptions{Rows: rows, ScriptOptions: ScriptOptions{Database: database}})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Tables) != len(rows.files) {
				t.Errorf("%d tables of %d", len(res.Tables), len(rows.files))
			}
			s.same(t, file+".dacpac", file+".bacpac", database)
		})
	}
}
