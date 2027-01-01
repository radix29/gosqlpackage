package ddl

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/model"
)

func named(t *testing.T, m *model.Model, typ, name string) *model.Element {
	t.Helper()
	for _, e := range m.Elements {
		if e.Type == typ && e.Name == name {
			return e
		}
	}
	t.Fatalf("no %s %s", typ, name)
	return nil
}

// The server takes no memory-optimized table without its keys and indexes.
func TestMemoryOptimized(t *testing.T) {
	m := corpusModel(t, "17/memory")
	for _, c := range []struct{ typ, name, want string }{
		{"SqlTable", "[dbo].[MemParent]", `CREATE TABLE [dbo].[MemParent] (
	[id] int IDENTITY(1, 1) NOT NULL,
	[code] varchar(20) COLLATE Cyrillic_General_100_CI_AS NULL,
	[n] int NULL,
	[o] int NULL,
	[doc] nvarchar(max) NULL,
	[bin] varbinary(max) NULL,
	UNIQUE NONCLUSTERED ([o], [id]),
	CONSTRAINT [A_Key] PRIMARY KEY NONCLUSTERED ([id] DESC),
	INDEX [ux] UNIQUE NONCLUSTERED ([code], [id] DESC),
	CONSTRAINT [UQ_MemParent] UNIQUE NONCLUSTERED HASH ([n], [id]) WITH (BUCKET_COUNT = 128)
) WITH (MEMORY_OPTIMIZED = ON, DURABILITY = SCHEMA_AND_DATA);`},
		{"SqlTable", "[dbo].[MemStore]", `CREATE TABLE [dbo].[MemStore] (
	[id] int NOT NULL,
	[a] int NOT NULL,
	[b] nvarchar(20) NULL,
	PRIMARY KEY NONCLUSTERED ([id]),
	INDEX [cci] CLUSTERED COLUMNSTORE WITH (COMPRESSION_DELAY = 60)
) WITH (MEMORY_OPTIMIZED = ON, DURABILITY = SCHEMA_AND_DATA);`},
		{"SqlTable", "[dbo].[MemOnly]", `CREATE TABLE [dbo].[MemOnly] (
	[a] int NOT NULL,
	[b] int NULL,
	INDEX [ix_only] NONCLUSTERED ([a])
) WITH (MEMORY_OPTIMIZED = ON, DURABILITY = SCHEMA_ONLY);`},
		{"SqlTableType", "[dbo].[MemKeys]", `CREATE TYPE [dbo].[MemKeys] AS TABLE (
	[id] int NOT NULL,
	[a] int NOT NULL,
	UNIQUE NONCLUSTERED HASH ([a]) WITH (BUCKET_COUNT = 32),
	PRIMARY KEY NONCLUSTERED HASH ([id]) WITH (BUCKET_COUNT = 64)
) WITH (MEMORY_OPTIMIZED = ON);`},
		{"SqlPrimaryKeyConstraint", "[dbo].[A_Key]", ""},
		{"SqlColumnStoreIndex", "[dbo].[MemStore].[cci]", ""},
	} {
		if got := strings.TrimSpace(created(t, m, model.Platform{Major: 17}, named(t, m, c.typ, c.name))); got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, got, c.want)
		}
	}
	group := named(t, m, "SqlFilegroup", "[mo]")
	if got := created(t, m, model.Platform{Major: 17}, group); !strings.Contains(got, "ADD FILEGROUP [mo] CONTAINS MEMORY_OPTIMIZED_DATA;") || strings.Contains(got, ".ndf") {
		t.Error(got)
	}
	if got := created(t, m, model.Platform{Azure: true}, group); got != "" {
		t.Errorf("a database of Azure has no filegroup to add: %s", got)
	}
}

// What the server does not take in memory is refused at the table, and a table whose index is refused
// is not made without it.
func TestMemoryOptimizedRefuses(t *testing.T) {
	for _, c := range []struct {
		typ, name, property, value, says string
	}{
		{"SqlIndex", "[dbo].[MemParent].[ux]", "FillFactor", "50", "FILLFACTOR = 50 on a memory-optimized table"},
		{"SqlIndex", "[dbo].[MemParent].[ux]", "IsClustered", "True", "a clustered index"},
		{"SqlIndex", "[dbo].[MemParent].[ux]", "IsDisabled", "True", "a disabled index"},
		{"SqlIndex", "[dbo].[MemParent].[ux]", "BucketCount", "8", "no hash index"},
		{"SqlUniqueConstraint", "[dbo].[UQ_MemParent]", "BucketCount", "0", "0 buckets"},
		{"SqlTable", "[dbo].[MemTemporalHistory]", "Durability", "1", "DURABILITY"},
	} {
		m := corpusModel(t, "17/memory")
		e := named(t, m, c.typ, c.name)
		setProperty(e, c.property, c.value)
		g := New(m, model.Platform{Major: 17})
		if _, err := g.Create(e); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s %s: %v", c.name, c.property, err)
		}
		kept, _ := g.Supported(m.Elements, nil)
		if table := g.inlineIn(e); table != nil && slices.Contains(kept, table) {
			t.Errorf("%s %s: the table is made without it", c.name, c.property)
		}
	}
	m := corpusModel(t, "17/memory")
	key, table := named(t, m, "SqlPrimaryKeyConstraint", "[dbo].[A_Key]"), named(t, m, "SqlTable", "[dbo].[MemParent]")
	kept, _ := New(m, model.Platform{Major: 17}).Supported(m.Elements, map[*model.Element]error{key: errors.New("not known")})
	if slices.Contains(kept, table) {
		t.Error("the table is made without the key that the caller refuses")
	}
}
