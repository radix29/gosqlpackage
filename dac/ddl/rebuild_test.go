package ddl

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/model"
)

// rebuiltWork is the work to get a column [new] between the two of the table [dbo].[t] of aroundModel.
func rebuiltWork(t *testing.T, edit func(source, target *model.Element)) (w Work, table *model.Element) {
	t.Helper()
	from, on := aroundModel(), aroundModel()
	source, table := elementNamed(t, from, "[dbo].[t]"), elementNamed(t, on, "[dbo].[t]")
	x := *source.Relationships[0].Entries[0].Element
	for _, e := range []*model.Element{source, table} {
		for i, n := range e.Relationships[0].Entries {
			n.Element.Name = []string{"[dbo].[t].[a]", "[dbo].[t].[b]"}[i]
		}
	}
	x.Name = "[dbo].[t].[new]"
	r := &source.Relationships[0]
	r.Entries = slices.Insert(r.Entries, 1, model.Entry{Element: &x})
	if edit != nil {
		edit(source, table)
	}
	w = pairOf(&model.Model{Elements: from}, &model.Model{Elements: on}, 17)
	w.Changes = []Change{w.Alteration(source, table, nil)}
	return w, table
}

// What is on the table goes with the old one, what refers to it before, and all of that comes back.
func TestRebuildTable(t *testing.T) {
	w, _ := rebuiltWork(t, nil)
	a := w.Around()
	if len(a.Kept) > 0 {
		t.Fatal(a.Kept)
	}
	all, err := Migrate(w.Source, w.Target, w.Settle(slices.Concat(w.Changes, a.Replace)))
	if err != nil {
		t.Fatal(err)
	}
	const want = `DROP VIEW [dbo].[on];
DROP VIEW [dbo].[bound];
ALTER TABLE [dbo].[u] DROP CONSTRAINT [fk];
ANSI_NULLS OFF: DECLARE @abort bit = IIF(@@OPTIONS & 16384 = 0, 0, 1);
SET XACT_ABORT ON;
BEGIN TRANSACTION;
CREATE TABLE [dbo].[gosqlpackage_rebuild] (
	[a] int NULL,
	[new] int NULL,
	[b] int NULL
);
DECLARE @locked int = (SELECT TOP (1) 1 FROM [dbo].[t] WITH (TABLOCKX, HOLDLOCK));
INSERT INTO [dbo].[gosqlpackage_rebuild] WITH (TABLOCK) ([a], [b])
SELECT [a], [b] FROM [dbo].[t];
IF (SELECT COUNT_BIG(*) FROM [dbo].[t]) <> (SELECT COUNT_BIG(*) FROM [dbo].[gosqlpackage_rebuild]) THROW 50000, N'Not all rows of [dbo].[t] were copied.', 1;
DROP TABLE [dbo].[t];
EXEC sys.sp_rename N'[dbo].[gosqlpackage_rebuild]', N't', N'OBJECT';
COMMIT TRANSACTION;
IF @abort = 0 SET XACT_ABORT OFF;
ALTER TABLE [dbo].[t] ADD CONSTRAINT [pk] PRIMARY KEY CLUSTERED`
	got := text(all)
	if !strings.HasPrefix(got, want) {
		t.Errorf("got %s", got)
	}
	for _, part := range []string{"CREATE NONCLUSTERED INDEX [ix]", "ADD CONSTRAINT [fk]", "CREATE VIEW dbo.bound", "CREATE VIEW dbo.[on]"} {
		if strings.Count(got, part) != 1 {
			t.Errorf("%s is there %d times: %s", part, strings.Count(got, part), got)
		}
	}
	if w.Changes[0].Source.Name != "[dbo].[t]" {
		t.Errorf("the element of the source is now %s", w.Changes[0].Source.Name)
	}
}

// Nothing that is not known may go with the old table, nor the rows of one that cannot be copied.
func TestRebuildRefuses(t *testing.T) {
	w, table := rebuiltWork(t, nil)
	elements := w.Target.elements
	for _, name := range []string{"[dbo].[t].[ix]", "[dbo].[on]", "[dbo].[t]"} {
		w.Refused = map[*model.Element]error{elementNamed(t, elements, name): errors.New("not known")}
		if kept := w.Around().Kept; len(kept) != 1 || kept[0].Element != table || !strings.Contains(kept[0].Err.Error(), "not known") {
			t.Errorf("%s: %v", name, kept)
		}
	}
	w.Refused = map[*model.Element]error{elementNamed(t, elements, "[dbo].[u]"): errors.New("not known")}
	if kept := w.Around().Kept; len(kept) > 0 {
		t.Errorf("another table: %v", kept)
	}

	w, _ = rebuiltWork(t, func(source, target *model.Element) {
		for _, e := range []*model.Element{source, target} {
			setProperty(e, "IsNode", "True")
		}
	})
	if _, err := Migrate(w.Source, w.Target, w.Changes); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "graph table anew") {
		t.Errorf("a graph table: %v", err)
	}

	w, _ = rebuiltWork(t, nil)
	key := elementNamed(t, w.Target.elements, "[dbo].[pk]")
	setProperty(key, "IsDisabled", "True")
	if _, err := Migrate(w.Source, w.Target, w.Changes); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("with a disabled key: %v", err)
	}
}

// Masks are not copied in place of the values.
func TestRebuildMasked(t *testing.T) {
	w, _ := rebuiltWork(t, func(_, target *model.Element) {
		setProperty(target.Relationships[0].Entries[1].Element, "MaskingFunction", "default()")
	})
	all, err := Migrate(w.Source, w.Target, w.Changes)
	if err != nil {
		t.Fatal(err)
	}
	if got := text(all); !strings.Contains(got, "N'UNMASK'), 0) = 0 THROW") || strings.Index(got, "N'UNMASK'") > strings.Index(got, "INSERT INTO") {
		t.Errorf("got %s", got)
	}
}
