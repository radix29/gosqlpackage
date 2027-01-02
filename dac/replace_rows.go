package dac

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// PackageRows is the rows of a package, for [Plan.Run] to put in the place of those of the target.
type PackageRows struct {
	model *model.Model
	files []*tableFiles
}

// RowsOfPackage finds the rows of p, which has to stay open until they are loaded. m is its model, or the one in place of it, with all that it has. There are
// none, and no error, if p has no rows.
func RowsOfPackage(p *dacpac.Package, m *model.Model) (*PackageRows, error) {
	files, damage := filesOfTables(p, m)
	x := m.Index()
	for _, f := range files {
		if _, err := layoutOf(x, f.element); err != nil {
			damage = append(damage, fmt.Errorf("the rows of %s: %w", f.element.Name, err))
		}
	}
	if err := errors.Join(damage...); err != nil {
		return nil, fmt.Errorf("dac: %w", err)
	}
	if len(files) == 0 {
		return nil, nil
	}
	return &PackageRows{m, files}, nil
}

// ErrReferred is that rows of a table that the package has no rows for refer to one whose rows are to be replaced.
var ErrReferred = errors.New("rows of other tables refer to those that the package replaces")

// rowsPhase puts the rows of a package in the place of those of the target. Microsoft's Publish does the same steps, but each for itself: when it
// cannot empty a table, others are empty by then, with their constraints, triggers and versioning off.
type rowsPhase struct {
	im          *importer
	filled      map[int]*tableFiles // by object_id
	tables      []filledTable
	triggers    [][2]string // that were on: the trigger and its table, quoted
	temporal    []temporalTable
	constraints []constraint // of all tables, as they were
	replaced    bool         // the rows that were there are gone
	loaded      bool         // and the others there
}

// filledTable is a table that gets rows.
type filledTable struct {
	name             string // quoted
	inMemory, delete bool   // delete: the server does not truncate it
	hadRows          bool
	policies         []string // that are on, and hide rows from a DELETE
}

// temporalTable is a table with a period, whose columns take no values while it has one.
type temporalTable struct {
	name, history string // quoted; no history if it is not versioned
	start, end    string
	hidden        []string // of the two
	retention     string
	filled        bool // and not only its history
}

// rowsPhase prepares the one for the tables that the plan leaves in the database; nil if the package has no rows for any.
func (d *deployer) rowsPhase() *rowsPhase {
	if d.o.Rows == nil {
		return nil
	}
	has := map[string]bool{}
	for _, e := range d.p.source.Elements { // without what was left out
		if e.Type == "SqlTable" {
			has[e.Name] = true
		}
	}
	im := &importer{s: d.s, name: d.o.Database, model: d.o.Rows.model, target: d.p.platform, online: !d.o.OfflineIndexes, result: &ImportResult{index: map[*tableFiles]int{}, Phase: ImportRows},
		o: ImportOptions{MaxParallelism: d.o.MaxParallelism, KeepIndexes: d.o.KeepIndexes, SerialIndexes: d.o.SerialIndexes, PreserveIdentityLastValues: d.o.PreserveIdentityLastValues,
			CommandTimeout: d.o.CommandTimeout, LongCommandTimeout: d.o.LongCommandTimeout, Progress: func(p ImportProgress) { d.tell(RunProgress{Loaded: &p}) }}}
	if im.o.MaxParallelism <= 0 {
		im.o.MaxParallelism = 8
	}
	if d.there != nil {
		im.name = d.there.Name
	}
	for _, f := range d.o.Rows.files {
		if !has[f.element.Name] {
			continue
		}
		im.files = append(im.files, f)
		for _, part := range slices.Concat(f.data.Rows, f.data.Blobs) {
			im.total += part.Size
		}
	}
	if len(im.files) == 0 {
		return nil
	}
	return &rowsPhase{im: im}
}

// referred looks for rows in other tables that refer to those that are replaced: an [ErrReferred] if the server will not let these go. What it deletes or
// changes along with them is in notes. gone tells of a foreign key, or a table, that will not be there.
func (w *rowsPhase) referred(ctx context.Context, r *runner, filled map[int]*tableFiles, gone func(typ, name string) bool) (notes []string, err error) {
	type key struct {
		id, parent, referenced, action int
		name, table, to                string
		columns                        []string
	}
	var keys []*key
	if err := r.read(ctx, `SELECT f.object_id, f.parent_object_id, f.referenced_object_id, CONVERT(int, f.delete_referential_action), SCHEMA_NAME(f.schema_id), f.name, SCHEMA_NAME(t.schema_id), t.name, SCHEMA_NAME(u.schema_id), u.name, COL_NAME(c.parent_object_id, c.parent_column_id)
FROM sys.foreign_keys f JOIN sys.tables t ON t.object_id = f.parent_object_id JOIN sys.tables u ON u.object_id = f.referenced_object_id JOIN sys.foreign_key_columns c ON c.constraint_object_id = f.object_id
WHERE f.is_disabled = 0 ORDER BY f.object_id, c.constraint_column_id`, func(scan func(...any) error) error {
		var k key
		var schema, name, tableSchema, table, toSchema, to, column string
		if err := scan(&k.id, &k.parent, &k.referenced, &k.action, &schema, &name, &tableSchema, &table, &toSchema, &to, &column); err != nil {
			return err
		}
		if filled[k.referenced] == nil || filled[k.parent] != nil {
			return nil
		}
		if n := len(keys); n == 0 || keys[n-1].id != k.id {
			k.name, k.table, k.to = gosmo.QualifiedName(schema, name), gosmo.QualifiedName(tableSchema, table), gosmo.QualifiedName(toSchema, to)
			keys = append(keys, &k)
		}
		last := keys[len(keys)-1]
		last.columns = append(last.columns, gosmo.QuoteName(column)+" IS NOT NULL")
		return nil
	}); err != nil {
		return nil, fmt.Errorf("read the foreign keys: %w", err)
	}
	var stop []string
	for _, k := range keys {
		if gone("SqlForeignKeyConstraint", k.name) || gone("SqlTable", k.table) {
			continue
		}
		var has bool
		if err := r.read(ctx, "SELECT CONVERT(bit, IIF(EXISTS (SELECT 1 FROM "+k.table+" WHERE "+strings.Join(k.columns, " AND ")+"), 1, 0))", func(scan func(...any) error) error { return scan(&has) }); err != nil {
			return nil, fmt.Errorf("read %s: %w", k.table, err)
		}
		switch {
		case !has:
		case k.action == 0:
			stop = append(stop, fmt.Sprintf("%s to %s by %s", k.table, k.to, k.name))
		default:
			does := map[int]string{1: "deletes those that refer to one", 2: "sets what refers to one to NULL", 3: "sets what refers to one to its default"}[k.action]
			notes = append(notes, fmt.Sprintf("The rows of %s are replaced, and %s has rows that refer to them: the foreign key %s %s.", k.to, k.table, k.name, does))
		}
	}
	if len(stop) > 0 {
		return nil, fmt.Errorf("%w, and the package has none for them: %s", ErrReferred, strings.Join(stop, ", "))
	}
	return notes, nil
}

// before is the look at a database that is there, before anything is changed. What a script of the package, or the plan, may still settle counts
// only later.
func (w *rowsPhase) before(ctx context.Context, d *deployer) error {
	if len(d.pre)+len(d.post) > 0 {
		return nil
	}
	dropped := map[[2]string]bool{}
	for _, x := range d.p.Statements {
		if x.Action == ddl.Drop {
			dropped[[2]string{x.Element.Type, strings.ToLower(x.Element.Name)}] = true
		}
	}
	return w.im.session(ctx, w.im.name, func(ctx context.Context, r *runner) error {
		// A table can be new, or be there under another name still.
		filled := map[int]*tableFiles{}
		for _, f := range w.im.files {
			if err := r.read(ctx, "SELECT object_id FROM sys.tables WHERE object_id = OBJECT_ID("+gosmo.QuoteLiteral(gosmo.QualifiedName(f.schema, f.table))+")", func(scan func(...any) error) error {
				var id int
				err := scan(&id)
				filled[id] = f
				return err
			}); err != nil {
				return err
			}
		}
		_, err := w.referred(ctx, r, filled, func(typ, name string) bool { return dropped[[2]string{typ, strings.ToLower(name)}] })
		return err
	})
}

// run does all of it. After an error what was switched off is on again, as far as it can be, and the rows are as they were unless replaced is set.
func (w *rowsPhase) run(ctx context.Context, created bool) error {
	im := w.im
	err := im.session(ctx, im.name, func(ctx context.Context, r *runner) error {
		if err := w.read(ctx, r); err != nil {
			return err
		}
		notes, err := w.referred(ctx, r, w.filled, func(string, string) bool { return false })
		if err != nil {
			return err
		}
		im.result.Notes = append(im.result.Notes, notes...)
		return w.switchOff(ctx, r)
	})
	if err == nil {
		err = w.load(ctx)
	}
	if err == nil {
		w.loaded = true
		err = im.rebuildIndexes(ctx)
	}
	if err != nil {
		if ctx.Err() != nil { // whoever cancels does not wait for long
			late, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			ctx = late
		}
		w.giveBack(ctx)
		return err
	}
	return im.session(ctx, im.name, func(ctx context.Context, r *runner) error {
		var problems []error
		problems = append(problems, w.versioningOn(ctx, r))
		if err := r.restoreConstraints(ctx, w.constraints); err != nil {
			problems = append(problems, fmt.Errorf("check the constraints: %w", err))
		}
		if im.o.PreserveIdentityLastValues {
			var tables []*model.Element
			for _, f := range im.files {
				tables = append(tables, f.element)
			}
			if created {
				tables = im.model.Elements // also those without rows
			}
			problems = append(problems, r.identities(ctx, tables))
		}
		problems = append(problems, w.triggersOn(ctx, r))
		return errors.Join(problems...)
	})
}

// read reads what there is to switch off, and how the tables can be emptied: the server truncates no table that an edge constraint names either, and only
// from 2019 on there is a view that tells which.
func (w *rowsPhase) read(ctx context.Context, r *runner) error {
	var err error
	if w.filled, err = r.tableIDs(ctx, w.im.files); err != nil {
		return err
	}
	at := map[int]int{}
	if err := r.read(ctx, `SELECT t.object_id, SCHEMA_NAME(t.schema_id), t.name, t.is_memory_optimized, CONVERT(bit, CASE WHEN t.is_memory_optimized = 1 OR t.is_replicated = 1 OR t.is_merge_published = 1 OR t.is_tracked_by_cdc = 1
	OR EXISTS (SELECT 1 FROM sys.foreign_keys f WHERE f.referenced_object_id = t.object_id AND f.parent_object_id <> t.object_id)
	OR EXISTS (SELECT 1 FROM sys.objects c WHERE c.type = 'EC')
	OR EXISTS (SELECT 1 FROM sys.sql_expression_dependencies x JOIN sys.indexes i ON i.object_id = x.referencing_id JOIN sys.views v ON v.object_id = i.object_id WHERE x.referenced_id = t.object_id) THEN 1 ELSE 0 END)
FROM sys.tables t ORDER BY t.object_id`, func(scan func(...any) error) error {
		var id int
		var schema, name string
		var x filledTable
		if err := scan(&id, &schema, &name, &x.inMemory, &x.delete); err != nil {
			return err
		}
		if w.filled[id] != nil {
			x.name = gosmo.QualifiedName(schema, name)
			at[id] = len(w.tables)
			w.tables = append(w.tables, x)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("read the tables: %w", err)
	}
	for i := range w.tables {
		x := &w.tables[i]
		if err := r.read(ctx, "SELECT CONVERT(bit, IIF(EXISTS (SELECT 1 FROM "+x.name+"), 1, 0))", func(scan func(...any) error) error { return scan(&x.hadRows) }); err != nil {
			return fmt.Errorf("read %s: %w", x.name, err)
		}
	}
	if err := r.read(ctx, `SELECT DISTINCT p.target_object_id, SCHEMA_NAME(s.schema_id), s.name FROM sys.security_predicates p JOIN sys.security_policies s ON s.object_id = p.object_id WHERE s.is_enabled = 1`, func(scan func(...any) error) error {
		var id int
		var schema, name string
		err := scan(&id, &schema, &name)
		if i, ok := at[id]; ok {
			w.tables[i].policies = append(w.tables[i].policies, gosmo.QualifiedName(schema, name))
		}
		return err
	}); err != nil {
		return fmt.Errorf("read the security policies: %w", err)
	}
	if err := r.read(ctx, `SELECT t.object_id, SCHEMA_NAME(t.schema_id), t.name, g.name FROM sys.triggers g JOIN sys.tables t ON t.object_id = g.parent_id WHERE g.is_disabled = 0 AND g.is_ms_shipped = 0 ORDER BY g.object_id`, func(scan func(...any) error) error {
		var id int
		var schema, table, name string
		err := scan(&id, &schema, &table, &name)
		if w.filled[id] != nil {
			w.triggers = append(w.triggers, [2]string{gosmo.QualifiedName(schema, name), gosmo.QualifiedName(schema, table)})
		}
		return err
	}); err != nil {
		return fmt.Errorf("read the triggers: %w", err)
	}
	if err := w.readTemporal(ctx, r); err != nil {
		return err
	}
	w.constraints, err = r.constraints(ctx)
	return err
}

func (w *rowsPhase) readTemporal(ctx context.Context, r *runner) error {
	retention := "CONVERT(int, NULL), CONVERT(nvarchar(10), NULL)"
	if w.im.target.Azure || w.im.target.Major == 0 || w.im.target.Major >= 14 {
		retention = "t.history_retention_period, t.history_retention_period_unit_desc"
	}
	if err := r.read(ctx, `SELECT t.object_id, SCHEMA_NAME(t.schema_id), t.name, h.object_id, SCHEMA_NAME(h.schema_id), h.name, a.name, a.is_hidden, b.name, b.is_hidden, `+retention+`
FROM sys.tables t JOIN sys.periods p ON p.object_id = t.object_id JOIN sys.columns a ON a.object_id = t.object_id AND a.column_id = p.start_column_id JOIN sys.columns b ON b.object_id = t.object_id AND b.column_id = p.end_column_id
LEFT JOIN sys.tables h ON h.object_id = t.history_table_id ORDER BY t.object_id`, func(scan func(...any) error) error {
		var id int
		var history, keep sql.NullInt64
		var schema, name, start, end string
		var historySchema, historyName, unit sql.NullString
		var startHidden, endHidden bool
		var x temporalTable
		if err := scan(&id, &schema, &name, &history, &historySchema, &historyName, &start, &startHidden, &end, &endHidden, &keep, &unit); err != nil {
			return err
		}
		x.filled = w.filled[id] != nil
		if !x.filled && (!history.Valid || w.filled[int(history.Int64)] == nil) {
			return nil
		}
		x.name, x.start, x.end = gosmo.QualifiedName(schema, name), gosmo.QuoteName(start), gosmo.QuoteName(end)
		if startHidden {
			x.hidden = append(x.hidden, x.start)
		}
		if endHidden {
			x.hidden = append(x.hidden, x.end)
		}
		if history.Valid {
			x.history = gosmo.QualifiedName(historySchema.String, historyName.String)
		}
		if keep.Int64 > 0 {
			x.retention = fmt.Sprintf(", HISTORY_RETENTION_PERIOD = %d %s", keep.Int64, unit.String)
		}
		w.temporal = append(w.temporal, x)
		return nil
	}); err != nil {
		return fmt.Errorf("read the periods: %w", err)
	}
	return nil
}

// switchOff switches off what refuses the rows, or would do something with them: triggers, constraints and periods.
func (w *rowsPhase) switchOff(ctx context.Context, r *runner) error {
	do := func(q string) error { return r.exec(ctx, q, w.im.o.LongCommandTimeout) }
	for _, x := range w.triggers {
		if err := do("DISABLE TRIGGER " + x[0] + " ON " + x[1] + ";"); err != nil {
			return fmt.Errorf("switch off the trigger %s: %w", x[0], err)
		}
	}
	for _, c := range w.constraints {
		if w.filled[c.parent] == nil || c.disabled {
			continue
		}
		if err := do("ALTER TABLE " + c.table + " NOCHECK CONSTRAINT " + c.name); err != nil {
			return fmt.Errorf("switch off %s of %s: %w", c.name, c.table, err)
		}
	}
	for _, x := range w.temporal {
		if x.history != "" {
			if err := do("ALTER TABLE " + x.name + " SET (SYSTEM_VERSIONING = OFF)"); err != nil {
				return fmt.Errorf("switch off the versioning of %s: %w", x.name, err)
			}
		}
		if x.filled {
			if err := do("ALTER TABLE " + x.name + " DROP PERIOD FOR SYSTEM_TIME"); err != nil {
				return fmt.Errorf("take the period off %s: %w", x.name, err)
			}
		}
	}
	return nil
}

// load empties the tables, all or none, and loads the files. That a table cannot take its rows is mostly known before.
func (w *rowsPhase) load(ctx context.Context) error {
	im := w.im
	loaders, err := im.loaders(ctx)
	if err != nil {
		return err
	}
	if err := im.session(ctx, im.name, func(ctx context.Context, r *runner) error {
		if err := w.empty(ctx, r); err != nil || im.o.KeepIndexes {
			return err
		}
		var err error
		im.indexes, err = r.disableIndexes(ctx, w.filled)
		return err
	}); err != nil {
		return err
	}
	return im.load(ctx, loaders)
}

// empty deletes the rows in one transaction. A foreign key of another table that is on still counts, and does what it says.
func (w *rowsPhase) empty(ctx context.Context, r *runner) error {
	do := func(q string) error { return r.exec(ctx, q, w.im.o.LongCommandTimeout) }
	if err := do("SET XACT_ABORT ON;\nBEGIN TRANSACTION;"); err != nil {
		return err
	}
	for _, x := range w.tables {
		q := "TRUNCATE TABLE " + x.name
		if x.delete {
			hint := "TABLOCKX"
			if x.inMemory {
				hint = "SNAPSHOT"
			}
			q = "DELETE FROM " + x.name + " WITH (" + hint + ")"
			for _, p := range x.policies { // nobody sees it off: the lock on it stays until the end
				q = "ALTER SECURITY POLICY " + p + " WITH (STATE = OFF);\n" + q + ";\nALTER SECURITY POLICY " + p + " WITH (STATE = ON)"
			}
		}
		if err := do(q); err != nil { // which has ended the transaction; if not, the session does, as it is thrown away
			return fmt.Errorf("empty %s: %w", x.name, err)
		}
	}
	// The answer may be what gets lost: then the rows may be gone.
	w.replaced = true
	err := do("COMMIT TRANSACTION;\nSET XACT_ABORT OFF;")
	if refusedByServer(err) {
		w.replaced = false
	}
	if err != nil {
		return fmt.Errorf("empty the tables: %w", err)
	}
	return nil
}

func (w *rowsPhase) triggersOn(ctx context.Context, r *runner) error {
	var problems []error
	for _, x := range w.triggers {
		if err := r.exec(ctx, "ENABLE TRIGGER "+x[0]+" ON "+x[1]+";", w.im.o.LongCommandTimeout); err != nil {
			problems = append(problems, fmt.Errorf("switch on the trigger %s: %w", x[0], err))
		}
	}
	return errors.Join(problems...)
}

// versioningOn puts back the periods and the versioning that are not there.
func (w *rowsPhase) versioningOn(ctx context.Context, r *runner) error {
	var problems []error
	for _, x := range w.temporal {
		id := "OBJECT_ID(" + gosmo.QuoteLiteral(x.name) + ")"
		var steps []string
		// The server refuses a second period when it reads the batch, whatever the IF says.
		unless := func(is, q string) {
			steps = append(steps, "IF NOT EXISTS ("+is+")\n\tEXEC ("+gosmo.QuoteLiteral("ALTER TABLE "+x.name+" "+q)+")")
		}
		if x.filled {
			unless("SELECT 1 FROM sys.periods WHERE object_id = "+id, "ADD PERIOD FOR SYSTEM_TIME ("+x.start+", "+x.end+")")
			for _, column := range x.hidden {
				unless("SELECT 1 FROM sys.columns WHERE object_id = "+id+" AND name = "+gosmo.QuoteLiteral(gosmo.UnquoteName(column))+" AND is_hidden = 1", "ALTER COLUMN "+column+" ADD HIDDEN")
			}
		}
		if x.history != "" {
			unless("SELECT 1 FROM sys.tables WHERE object_id = "+id+" AND temporal_type = 2", "SET (SYSTEM_VERSIONING = ON (HISTORY_TABLE = "+x.history+", DATA_CONSISTENCY_CHECK = OFF"+x.retention+"))")
		}
		for _, q := range steps {
			if err := r.exec(ctx, q, w.im.o.LongCommandTimeout); err != nil {
				problems = append(problems, fmt.Errorf("the period of %s: %w", x.name, err))
				break
			}
		}
	}
	return errors.Join(problems...)
}

// giveBack switches everything on again after a failure, and notes what it could not. Once the rows are replaced the constraints are not trusted, as
// some rows are missing; a Publish afterwards sees to that.
func (w *rowsPhase) giveBack(ctx context.Context) {
	im := w.im
	note := func(err error) {
		if err != nil {
			im.result.Notes = append(im.result.Notes, "After the failure this could not be undone: "+strings.ReplaceAll(err.Error(), "\n", "; ")+".")
		}
	}
	in := func(f func(context.Context, *runner) error) { note(im.session(ctx, im.name, f)) }
	in(w.triggersOn)
	in(w.versioningOn)
	in(func(ctx context.Context, r *runner) error { // before the foreign keys to them
		var problems []error
		for _, indexes := range im.indexes {
			for _, x := range indexes {
				q := fmt.Sprintf("IF EXISTS (SELECT 1 FROM sys.indexes WHERE object_id = %d AND index_id = %d AND is_disabled = 1)\n\t%s", x.object, x.id, x.rebuild)
				if err := r.exec(ctx, q, im.o.LongCommandTimeout); err != nil {
					problems = append(problems, fmt.Errorf("an index of %s is disabled: %w", x.table, err))
				}
			}
		}
		return errors.Join(problems...)
	})
	if len(w.constraints) == 0 {
		return
	}
	were := slices.Clone(w.constraints)
	if w.replaced && !w.loaded {
		for i := range were {
			were[i].distrust = true
		}
	}
	in(func(ctx context.Context, r *runner) error { return r.restoreConstraints(ctx, were) })
}

// rows loads the rows of the package, and tells of it.
func (d *deployer) rows(ctx context.Context) error {
	w := d.toLoad
	err := w.run(ctx, d.o.Create)
	d.res.Tables = w.im.result.Tables
	d.res.Rows = w.im.result.Rows
	d.res.Notes = append(d.res.Notes, w.im.result.Notes...)
	if w.replaced {
		var names []string
		for _, x := range w.tables {
			if x.hadRows {
				names = append(names, x.name)
			}
		}
		const most = 10
		more := ""
		if n := len(names) - most; n > 0 {
			names, more = names[:most], fmt.Sprintf(" and %d more", n)
		}
		switch {
		case !w.loaded:
			d.note("The rows of the package are not all loaded, and those that its tables had are gone. Publish again loads them anew.")
		case len(names) > 0:
			d.note("The rows of the package are in the place of those that were in %s%s.", strings.Join(names, ", "), more)
		}
	}
	return err
}
