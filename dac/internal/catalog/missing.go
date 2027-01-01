package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/model"
)

// Errors of the server.
const (
	errInvalidColumn = 207
	errIncomplete    = 2020 // ends the others about one module in sys.dm_sql_referenced_entities
	errLockTimeout   = 1222
)

// boundModules has each module that [Read] reads, and the names that the server takes for it. The
// class is that of sys.dm_sql_referenced_entities.
const boundModules = `
FROM (SELECT o.object_id, SCHEMA_NAME(o.schema_id) AS sch, o.name, N'OBJECT' AS class FROM sys.objects o WHERE o.is_ms_shipped = 0 AND ` + notOfTools + `
	UNION ALL SELECT g.object_id, NULL, g.name, N'DATABASE_DDL_TRIGGER' FROM sys.triggers g WHERE g.parent_class = 0 AND g.is_ms_shipped = 0) n
JOIN sys.sql_modules m ON m.object_id = n.object_id`

// MissingColumns finds the modules of db that name a column that an object does not have, and
// gives what the server says of each, by the name of the module's element. The catalog does not have it
// and we have no parser of T-SQL, but the server binds a module to list what it depends on, with error 207
// for each of these. The is_all_columns_found of that list is no good: it is 0 for a
// statement with a temporary table too, and for a procedure called with a parameter that it does not have. As with
// Microsoft's tool, a view over a broken one is not broken itself.
func MissingColumns(ctx context.Context, db *gosmo.Database, limit time.Duration) (map[string][]string, error) {
	out := map[string][]string{}
	err := db.InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
		r := &reader{ctx: ctx, conn: conn, o: Options{Timeout: limit}}
		// All at once, a millisecond or two for each. An error has only the last part of the name.
		found, err := r.bindingErrors(`
SELECT COUNT(e.referenced_id)` + boundModules + `
CROSS APPLY sys.dm_sql_referenced_entities(ISNULL(QUOTENAME(n.sch) + N'.', N'') + QUOTENAME(n.name), n.class) e`)
		if err != nil || len(found) == 0 {
			return err
		}
		type candidate struct{ schema, name, class string }
		var candidates []candidate
		err = r.query("modules", `
SELECT ISNULL(n.sch, N''), n.name, n.class`+boundModules+` ORDER BY n.object_id`, func(scan func(...any) error) error {
			var c candidate
			if err := scan(&c.schema, &c.name, &c.class); err != nil {
				return err
			}
			if found[c.name] != nil {
				candidates = append(candidates, c)
			}
			return nil
		})
		if err != nil {
			return err
		}
		for _, c := range candidates {
			path := []string{c.name}
			if c.schema != "" {
				path = []string{c.schema, c.name}
			}
			name := model.JoinName(path...)
			found, err := r.bindingErrors(`
SELECT COUNT(e.referenced_id) FROM sys.dm_sql_referenced_entities(` + literal(name, true) + `, N'` + c.class + `') e`)
			if err != nil {
				return err
			}
			if texts := found[c.name]; texts != nil { // others are of the modules in it
				out[name] = slices.Sorted(maps.Keys(texts))
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("look for missing columns in %s: %w", db.Name, err)
	}
	return out, nil
}

// bindingErrors runs a query that binds modules, and gives what the server says of missing columns, by
// the name of the module without its schema.
func (r *reader) bindingErrors(query string) (map[string]map[string]bool, error) {
	err := r.query("columns that modules name", query, func(scan func(...any) error) error { return scan(new(int64)) })
	if err == nil {
		return nil, nil
	}
	e, ok := gosmo.AsSQLError(err)
	if !ok {
		return nil, err
	}
	all := e.All
	if len(all) == 0 {
		all = []gosmo.SQLError{*e}
	}
	out := map[string]map[string]bool{}
	bound := false
	for _, x := range all {
		switch {
		case x.Class != 15 && x.Class != 16, x.Number == errLockTimeout:
			return nil, err // not of a module: it ended the query
		case x.Number == errIncomplete:
			bound = true
		case x.Number == errInvalidColumn:
			if out[x.ProcName] == nil {
				out[x.ProcName] = map[string]bool{}
			}
			out[x.ProcName][x.Message] = true
		}
	}
	if !bound {
		return nil, err
	}
	return out, nil
}
