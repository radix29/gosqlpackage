package dac

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosmo/gosmotest"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/model"
)

func TestRowsOfPackage(t *testing.T) {
	p, m := openPackage(t, "testdata/packages/17/types.bacpac")
	if rows, err := RowsOfPackage(p, m); err != nil || len(rows.files) != len(p.Tables) {
		t.Errorf("%+v, %v", rows, err)
	}
	if _, err := RowsOfPackage(p, &model.Model{}); !errors.Is(err, dacpac.ErrFormat) {
		t.Errorf("rows of no table: %v", err)
	}
	p, m = openPackage(t, "testdata/packages/17/empty.dacpac")
	if rows, err := RowsOfPackage(p, m); err != nil || rows != nil {
		t.Errorf("no rows: %+v, %v", rows, err)
	}
}

// inPhase runs f with a rowsPhase for the table of object_id 1, on a server that answers as f says.
func inPhase(t *testing.T, f *gosmotest.Fake, w *rowsPhase, run func(context.Context, *runner) error) error {
	t.Helper()
	w.im = &importer{s: f.Server(), name: "d", result: &ImportResult{}}
	w.filled = map[int]*tableFiles{1: {schema: "dbo", table: "P"}}
	return w.im.session(t.Context(), "d", run)
}

// A foreign key of another table stops it if a row refers by it, unless the key does something with that row, or is gone by then.
func TestRowsReferred(t *testing.T) {
	key := func(parent, action int64, name string) []any {
		return []any{parent * 10, parent, int64(1), action, "dbo", name, "dbo", "T" + name, "dbo", "P", "c]"}
	}
	for _, c := range []struct {
		name        string
		key         []any
		has, gone   bool
		stops, note bool
	}{
		{"refers", key(2, 0, "F"), true, false, true, false},
		{"without rows", key(2, 0, "F"), false, false, false, false},
		{"dropped", key(2, 0, "F"), true, true, false, false},
		{"cascades", key(2, 1, "F"), true, false, false, true},
		{"of a table with rows in the package", key(1, 0, "F"), true, false, false, false},
	} {
		f := gosmotest.New(t).On("FROM sys.foreign_keys", gosmotest.Rows(c.key)).On("FROM [dbo].[TF] WHERE [c]]] IS NOT NULL", gosmotest.Rows([]any{c.has}))
		w := &rowsPhase{}
		var notes []string
		err := inPhase(t, f, w, func(ctx context.Context, r *runner) (err error) {
			notes, err = w.referred(ctx, r, w.filled, func(typ, name string) bool { return c.gone && typ == "SqlForeignKeyConstraint" && name == "[dbo].[F]" })
			return err
		})
		if errors.Is(err, ErrReferred) != c.stops || err != nil && !c.stops || len(notes) > 0 != c.note {
			t.Errorf("%s: %q, %v", c.name, notes, err)
		}
	}
}

// The rows go in one transaction, and a policy is off for no longer than a DELETE needs.
func TestRowsEmpty(t *testing.T) {
	f := gosmotest.New(t)
	w := &rowsPhase{tables: []filledTable{{name: "[a]"}, {name: "[b]", delete: true, policies: []string{"[p]"}}, {name: "[c]", delete: true, inMemory: true}}}
	if err := inPhase(t, f, w, w.empty); err != nil || !w.replaced {
		t.Fatal(err)
	}
	want := []string{"SET XACT_ABORT ON;\nBEGIN TRANSACTION;", "TRUNCATE TABLE [a]",
		"ALTER SECURITY POLICY [p] WITH (STATE = OFF);\nDELETE FROM [b] WITH (TABLOCKX);\nALTER SECURITY POLICY [p] WITH (STATE = ON)",
		"DELETE FROM [c] WITH (SNAPSHOT)", "COMMIT TRANSACTION;\nSET XACT_ABORT OFF;"}
	if got := writes(f); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}

	f = gosmotest.New(t)
	f.OnExec("DELETE FROM [b]", gosmotest.Fail(errors.New("no")))
	w = &rowsPhase{tables: w.tables}
	if err := inPhase(t, f, w, w.empty); err == nil || w.replaced || slices.ContainsFunc(writes(f), func(q string) bool { return strings.Contains(q, "COMMIT") }) {
		t.Errorf("replaced %v, %v, %q", w.replaced, err, writes(f))
	}
}

// What a history table is kept for, and for how long, comes back as it was.
func TestRowsVersioningOn(t *testing.T) {
	f := gosmotest.New(t)
	w := &rowsPhase{temporal: []temporalTable{{name: "[t]", history: "[h]", start: "[f]", end: "[t'o]", hidden: []string{"[t'o]"}, retention: ", HISTORY_RETENTION_PERIOD = 3 MONTH", filled: true}, {name: "[u]", history: "[v]"}}}
	if err := inPhase(t, f, w, w.versioningOn); err != nil {
		t.Fatal(err)
	}
	want := []string{"ALTER TABLE [t] ADD PERIOD FOR SYSTEM_TIME ([f], [t''o])", "ALTER TABLE [t] ALTER COLUMN [t''o] ADD HIDDEN",
		"ALTER TABLE [t] SET (SYSTEM_VERSIONING = ON (HISTORY_TABLE = [h], DATA_CONSISTENCY_CHECK = OFF, HISTORY_RETENTION_PERIOD = 3 MONTH))", "ALTER TABLE [u] SET (SYSTEM_VERSIONING = ON (HISTORY_TABLE = [v], DATA_CONSISTENCY_CHECK = OFF))"}
	got := writes(f)
	if len(got) != len(want) {
		t.Fatalf("%q", got)
	}
	for i := range want {
		if !strings.Contains(got[i], want[i]) {
			t.Errorf("%q, want %q", got[i], want[i])
		}
	}
}
