package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/model"
)

// UnreadableTables finds the tables of db whose rows the server does not give, as their clustered index is
// disabled, and gives the name of the index by that of the table's element. Of a key the model does not say it.
func UnreadableTables(ctx context.Context, db *gosmo.Database, limit time.Duration) (map[string]string, error) {
	out := map[string]string{}
	err := db.InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
		r := &reader{ctx: ctx, conn: conn, o: Options{Timeout: limit}}
		return r.query("disabled indexes", `
SELECT SCHEMA_NAME(t.schema_id), t.name, i.name FROM sys.indexes i JOIN sys.tables t ON t.object_id = i.object_id
WHERE i.is_disabled = 1 AND i.type IN (1, 5) AND t.is_ms_shipped = 0 AND `+strings.ReplaceAll(notOfTools, "o.object_id", "t.object_id"), func(scan func(...any) error) error {
			var schema, table, index string
			if err := scan(&schema, &table, &index); err != nil {
				return err
			}
			out[model.JoinName(schema, table)] = index
			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("look for tables that cannot be read in %s: %w", db.Name, err)
	}
	return out, nil
}
