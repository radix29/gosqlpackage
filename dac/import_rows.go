package dac

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/model"
)

// loaders prepares the load of each of the files of rows.
func (im *importer) loaders(ctx context.Context) ([]*tableLoader, error) {
	db, x := im.s.DatabaseRef(im.name), im.model.Index()
	loaders := make([]*tableLoader, len(im.files))
	for i, f := range im.files {
		var err error
		if loaders[i], err = newTableLoader(ctx, db, x, f.element, f.data); err != nil {
			return nil, err
		}
	}
	return loaders, nil
}

// load loads the files of rows, as many at a time as the options say.
func (im *importer) load(ctx context.Context, loaders []*tableLoader) error {
	most := 0
	for _, f := range im.files {
		most = max(most, len(f.data.Rows))
	}
	// The first file of a table is loaded alone, so those of all tables come first.
	var jobs []func(context.Context) error
	for n := range most {
		for i, f := range im.files {
			if n >= len(f.data.Rows) {
				continue
			}
			part := f.data.Rows[n]
			jobs = append(jobs, func(ctx context.Context) error {
				rows, err := im.loadPart(ctx, loaders[i], part)
				if err == nil {
					im.loaded(f, part, rows)
				}
				return err
			})
		}
	}
	if err := parallel(ctx, im.o.MaxParallelism, jobs); err != nil {
		return err
	}
	for _, l := range loaders {
		if err := l.finish(ctx); err != nil {
			return err
		}
	}
	return nil
}

// loadPart loads one file, again when another load was in its way: nothing of it is
// there then.
func (im *importer) loadPart(ctx context.Context, l *tableLoader, part *dacpac.Part) (int64, error) {
	const tries = 5
	for try := 1; ; try++ {
		limited, cancel := within(ctx, im.o.LongCommandTimeout)
		n, err := l.load(limited, part)
		cancel()
		if err == nil || try == tries || !collided(err) {
			return n, err
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(time.Duration(try) * 200 * time.Millisecond):
		}
	}
}

// collided reports whether the server ended a load for another one: a deadlock (1205),
// which two loads of tables under one indexed view can come to, or a change of the table
// (4891).
func collided(err error) bool {
	e, ok := gosmo.AsSQLError(err)
	number := func(e gosmo.SQLError) bool { return e.Number == 1205 || e.Number == 4891 }
	return ok && (number(*e) || slices.ContainsFunc(e.All, number))
}

// parallel runs jobs, at most n at a time and in their order. The first error ends the
// others, and is the one given.
func parallel(ctx context.Context, n int, jobs []func(context.Context) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	next := make(chan func(context.Context) error)
	var wg sync.WaitGroup
	for range min(n, len(jobs)) {
		wg.Go(func() {
			for job := range next {
				if err := job(ctx); err != nil {
					cancel(err) // only the first counts
				}
			}
		})
	}
	for _, job := range jobs {
		select {
		case next <- job:
			continue
		case <-ctx.Done():
		}
		break
	}
	close(next)
	wg.Wait()
	return context.Cause(ctx)
}

// disabledIndex is one that is to be rebuilt.
type disabledIndex struct {
	object, id     int
	table, rebuild string
	online         string // the same with the table open to others, which not every index and edition takes
}

// tableIDs is the object_id of each table that gets rows. The server looks the names up, as their case can differ.
func (r *runner) tableIDs(ctx context.Context, files []*tableFiles) (map[int]*tableFiles, error) {
	var names []string
	for i, f := range files {
		names = append(names, fmt.Sprintf("(%d, %s)", i, gosmo.QuoteLiteral(gosmo.QualifiedName(f.schema, f.table))))
	}
	out := map[int]*tableFiles{}
	err := r.read(ctx, "SELECT v.n, t.object_id FROM (VALUES "+strings.Join(names, ", ")+") v (n, name) LEFT JOIN sys.tables t ON t.object_id = OBJECT_ID(v.name) ORDER BY v.n", func(scan func(...any) error) error {
		var i int
		var id *int
		if err := scan(&i, &id); err != nil {
			return err
		}
		name := gosmo.QualifiedName(files[i].schema, files[i].table)
		switch {
		case id == nil:
			return fmt.Errorf("the database has no table %s", name)
		case out[*id] != nil:
			return fmt.Errorf("the package has rows for %s and %s, which are one table in the database", gosmo.QualifiedName(out[*id].schema, out[*id].table), name)
		}
		out[*id] = files[i]
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("find the tables of the rows: %w", err)
	}
	return out, nil
}

// disableIndexes disables the nonclustered indexes of the tables that get rows, but for memory-optimized ones,
// whose indexes the server neither disables nor writes. The
// server forgets the compression of a disabled index, so that a rebuild has to name it:
// Microsoft's Import loses it. A foreign key to a disabled one is disabled with it;
// restoreConstraints sees to that. Change tracking and replication need the primary key of their tables. With an error the
// indexes are given that may be disabled already.
func (r *runner) disableIndexes(ctx context.Context, filled map[int]*tableFiles) (map[int][]disabledIndex, error) {
	out := map[int][]disabledIndex{}
	fail := func(err error) (map[int][]disabledIndex, error) {
		return out, fmt.Errorf("disable the indexes: %w", err)
	}
	type index struct {
		object, id  int
		table, name string
		partitioned bool
		compression []string // by partition
	}
	var all []*index
	if err := r.read(ctx, `SELECT t.object_id, i.index_id, s.name, t.name, i.name, CONVERT(bit, CASE d.type WHEN 'PS' THEN 1 ELSE 0 END), p.data_compression_desc
FROM sys.indexes i JOIN sys.tables t ON t.object_id = i.object_id JOIN sys.schemas s ON s.schema_id = t.schema_id
JOIN sys.data_spaces d ON d.data_space_id = i.data_space_id JOIN sys.partitions p ON p.object_id = i.object_id AND p.index_id = i.index_id
WHERE i.type IN (2, 6) AND i.is_disabled = 0 AND i.is_hypothetical = 0 AND t.is_ms_shipped = 0 AND t.is_memory_optimized = 0
	AND NOT (i.is_primary_key = 1 AND (t.is_replicated = 1 OR t.is_tracked_by_cdc = 1 OR EXISTS (SELECT 1 FROM sys.change_tracking_tables c WHERE c.object_id = t.object_id)))
ORDER BY t.object_id, i.index_id, p.partition_number`, func(scan func(...any) error) error {
		var x index
		var schema, table, compression string
		if err := scan(&x.object, &x.id, &schema, &table, &x.name, &x.partitioned, &compression); err != nil {
			return err
		}
		if filled[x.object] == nil {
			return nil
		}
		if n := len(all); n == 0 || all[n-1].object != x.object || all[n-1].id != x.id {
			x.table = gosmo.QualifiedName(schema, table)
			all = append(all, &x)
		}
		last := all[len(all)-1]
		last.compression = append(last.compression, compression)
		return nil
	}); err != nil {
		return fail(err)
	}
	for _, x := range all {
		var options []string
		if r.im.o.SerialIndexes {
			options = append(options, "MAXDOP = 1")
		}
		for i, c := range x.compression {
			switch {
			case c == "NONE" || c == "COLUMNSTORE": // what it gets without
			case x.partitioned:
				options = append(options, fmt.Sprintf("DATA_COMPRESSION = %s ON PARTITIONS (%d)", c, i+1))
			default:
				options = append(options, "DATA_COMPRESSION = "+c)
			}
		}
		alter := "ALTER INDEX " + gosmo.QuoteName(x.name) + " ON " + x.table
		rebuild := alter + " REBUILD"
		if x.partitioned {
			rebuild += " PARTITION = ALL"
		}
		online := rebuild + " WITH (" + strings.Join(append([]string{"ONLINE = ON"}, options...), ", ") + ")"
		if len(options) > 0 {
			rebuild += " WITH (" + strings.Join(options, ", ") + ")"
		}
		out[x.object] = append(out[x.object], disabledIndex{x.object, x.id, x.table, rebuild, online})
		if err := r.exec(ctx, alter+" DISABLE", r.im.o.CommandTimeout); err != nil {
			return fail(fmt.Errorf("%s of %s: %w", gosmo.QuoteName(x.name), x.table, err))
		}
	}
	return out, nil
}

// rebuildIndexes rebuilds those of several tables at a time, and of one table one after
// another, since each locks its table. It is offline, unless others may use the database.
func (im *importer) rebuildIndexes(ctx context.Context) error {
	var jobs []func(context.Context) error
	for _, indexes := range im.indexes {
		jobs = append(jobs, func(ctx context.Context) error {
			return im.session(ctx, im.name, func(ctx context.Context, r *runner) error {
				for _, x := range indexes {
					if im.online {
						err := r.exec(ctx, x.online, im.o.LongCommandTimeout)
						if err == nil {
							continue
						}
						if !refusedByServer(err) || ctx.Err() != nil {
							return fmt.Errorf("an index of %s: %w", x.table, err)
						}
					}
					if err := r.exec(ctx, x.rebuild, im.o.LongCommandTimeout); err != nil {
						return fmt.Errorf("an index of %s: %w", x.table, err)
					}
				}
				return nil
			})
		})
	}
	return parallel(ctx, im.o.MaxParallelism, jobs)
}

// constraint is a check, foreign key or edge constraint of a table.
type constraint struct {
	id, parent         int
	table, name        string // quoted
	disabled, distrust bool
}

func (r *runner) constraints(ctx context.Context) ([]constraint, error) {
	var out []constraint
	err := r.read(ctx, `SELECT c.object_id, t.object_id, s.name, t.name, c.name, CONVERT(bit, OBJECTPROPERTY(c.object_id, 'CnstIsDisabled')), CONVERT(bit, OBJECTPROPERTY(c.object_id, 'CnstIsNotTrusted'))
FROM sys.objects c JOIN sys.tables t ON t.object_id = c.parent_object_id JOIN sys.schemas s ON s.schema_id = t.schema_id
WHERE c.type IN ('C', 'F', 'EC') AND t.is_ms_shipped = 0
ORDER BY t.object_id, c.object_id`, func(scan func(...any) error) error {
		var c constraint
		var schema, table string
		err := scan(&c.id, &c.parent, &schema, &table, &c.name, &c.disabled, &c.distrust)
		c.table, c.name = gosmo.QualifiedName(schema, table), gosmo.QuoteName(c.name)
		out = append(out, c)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read the constraints: %w", err)
	}
	return out, nil
}

// restoreConstraints gives the constraints the state that they were created in, which is
// the one of the source: the load took the trust, and a disabled index the foreign keys to
// it. A trusted one is checked against the rows. The error has every one that they break.
func (r *runner) restoreConstraints(ctx context.Context, created []constraint) error {
	now, err := r.constraints(ctx)
	if err != nil {
		return err
	}
	is := map[int]constraint{}
	for _, c := range now {
		is[c.id] = c
	}
	type group struct {
		parent  int
		trusted bool
	}
	groups := map[group][]constraint{}
	var order []group
	for _, c := range created {
		if c.disabled || !is[c.id].disabled && (c.distrust || !is[c.id].distrust) {
			continue
		}
		g := group{c.parent, !c.distrust}
		if groups[g] == nil {
			order = append(order, g)
		}
		groups[g] = append(groups[g], c)
	}
	var broken []error
	for _, g := range order {
		with := "WITH NOCHECK"
		if g.trusted {
			with = "WITH CHECK"
		}
		check := func(some []constraint) error {
			var names []string
			for _, c := range some {
				names = append(names, c.name)
			}
			err := r.exec(ctx, "ALTER TABLE "+some[0].table+" "+with+" CHECK CONSTRAINT "+strings.Join(names, ", "), r.im.o.LongCommandTimeout)
			if err != nil {
				return fmt.Errorf("%s of %s: %w", strings.Join(names, ", "), some[0].table, err)
			}
			return nil
		}
		all := groups[g] // at once the rows are read once
		err := check(all)
		if err == nil {
			continue
		}
		if !conflict(err) {
			return err
		}
		if len(all) == 1 {
			broken = append(broken, err)
			continue
		}
		for i := range all {
			if err := check(all[i : i+1]); err != nil {
				if broken = append(broken, err); !conflict(err) {
					return errors.Join(broken...)
				}
			}
		}
	}
	return errors.Join(broken...)
}

// conflict reports whether rows break a constraint (547).
func conflict(err error) bool {
	e, ok := gosmo.AsSQLError(err)
	number := func(e gosmo.SQLError) bool { return e.Number == 547 }
	return ok && (number(*e) || slices.ContainsFunc(e.All, number))
}

// identities has the identity columns go on after the last value that they gave in the
// source. Microsoft's Import sets that value as the last one, but a table that had no row
// yet gives it to its first one, a second time.
func (r *runner) identities(ctx context.Context, elements []*model.Element) error {
	for _, e := range elements {
		if e.Type != "SqlTable" {
			continue
		}
		table, err := model.View[model.Table](e)
		if err != nil {
			return err
		}
		for _, c := range table.Columns {
			if c.Type != "SqlSimpleColumn" {
				continue
			}
			column, err := model.View[model.Column](c)
			if err != nil {
				return err
			}
			last, ok := c.CurrentValue()
			if !ok {
				last = column.IdentitySeed // the file leaves it out when it is the seed
			}
			if !column.IsIdentity || last == "0" {
				continue // 0 is that of a column that gave none
			}
			parts, err := model.SplitName(e.Name)
			if err != nil {
				return err
			}
			if isInMemory(e) {
				if err := r.identityInMemory(ctx, e.Name, last); err != nil {
					return fmt.Errorf("the identity of %s: %w", e.Name, err)
				}
				continue
			}
			if err := r.exec(ctx, reseed(gosmo.QualifiedName(parts[0], parts[1]), last), r.im.o.CommandTimeout); err != nil {
				return fmt.Errorf("the identity of %s: %w", e.Name, err)
			}
		}
	}
	return nil
}

// identityInMemory notes that an identity column of a memory-optimized table does not go on after last. DBCC CHECKIDENT
// does not take such a table, whose identities all are IDENTITY(1,1). Microsoft's Import says nothing.
func (r *runner) identityInMemory(ctx context.Context, table string, last model.Number) error {
	var behind bool
	err := r.read(ctx, "SELECT CONVERT(bit, IIF(CONVERT(decimal(38, 0), ISNULL(last_value, 0)) < "+string(last)+", 1, 0)) FROM sys.identity_columns WHERE object_id = OBJECT_ID("+gosmo.QuoteLiteral(table)+")",
		func(scan func(...any) error) error { return scan(&behind) })
	if behind {
		r.im.result.Notes = append(r.im.result.Notes, fmt.Sprintf("The identity of %s goes on after its last row, not after %s: the server cannot set that of a memory-optimized table.", table, last))
	}
	return err
}

// reseed never goes back: rows can have come between the model and the data. The last value
// of all has none after it, which DBCC refuses.
func reseed(table string, last model.Number) string {
	name := gosmo.QuoteLiteral(table)
	return `DECLARE @last decimal(38, 0) = ` + string(last) + `, @step decimal(38, 0), @now decimal(38, 0), @unused int;
SELECT @step = CONVERT(decimal(38, 0), increment_value), @now = CONVERT(decimal(38, 0), ISNULL(last_value, seed_value)), @unused = CASE WHEN last_value IS NULL THEN 1 ELSE 0 END
FROM sys.identity_columns WHERE object_id = OBJECT_ID(` + name + `);
IF (@last - @now) * SIGN(@step) + @unused > 0
BEGIN
	SET @step = @last + @unused * @step;
	BEGIN TRY DBCC CHECKIDENT (` + name + `, RESEED, @step) WITH NO_INFOMSGS; END TRY
	BEGIN CATCH DBCC CHECKIDENT (` + name + `, RESEED, @last) WITH NO_INFOMSGS; END CATCH
END`
}

// read calls row for each row of q.
func (r *runner) read(ctx context.Context, q string, row func(scan func(...any) error) error) error {
	ctx, cancel := within(ctx, r.im.o.CommandTimeout)
	defer cancel()
	rows, err := r.conn.QueryContext(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := row(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}
