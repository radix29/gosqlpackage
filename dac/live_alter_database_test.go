//go:build livedb

package dac

import (
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/model"
)

// TestLiveAlterDatabase takes the options of a new database to others and back: nothing may differ, and only what differs is set.
func TestLiveAlterDatabase(t *testing.T) {
	t.Parallel()
	s := live(t)
	options := []string{
		"ALTER DATABASE CURRENT SET COMPATIBILITY_LEVEL = 120",
		"ALTER DATABASE CURRENT COLLATE Latin1_General_BIN2",
		"ALTER DATABASE CURRENT MODIFY FILEGROUP one DEFAULT",
		"ALTER DATABASE CURRENT MODIFY FILEGROUP two READ_ONLY",
		"ALTER DATABASE CURRENT SET READ_COMMITTED_SNAPSHOT ON",
		"ALTER DATABASE CURRENT SET ALLOW_SNAPSHOT_ISOLATION ON",
		"ALTER DATABASE CURRENT SET DATE_CORRELATION_OPTIMIZATION ON",
		"ALTER DATABASE CURRENT SET DISABLE_BROKER",
		"ALTER DATABASE CURRENT SET PAGE_VERIFY NONE",
		"ALTER DATABASE CURRENT SET CHANGE_TRACKING = ON (AUTO_CLEANUP = OFF, CHANGE_RETENTION = 5 DAYS)",
		"ALTER DATABASE SCOPED CONFIGURATION SET MAXDOP = 3; ALTER DATABASE SCOPED CONFIGURATION FOR SECONDARY SET MAXDOP = 5",
		"ALTER DATABASE SCOPED CONFIGURATION FOR SECONDARY SET LEGACY_CARDINALITY_ESTIMATION = ON; ALTER DATABASE SCOPED CONFIGURATION SET PARAMETER_SNIFFING = OFF",
		"ALTER DATABASE SCOPED CONFIGURATION SET QUERY_OPTIMIZER_HOTFIXES = ON",
		"ALTER DATABASE CURRENT SET ANSI_NULL_DEFAULT ON, ANSI_NULLS ON, ANSI_WARNINGS ON, ARITHABORT ON, CONCAT_NULL_YIELDS_NULL ON, NUMERIC_ROUNDABORT ON, QUOTED_IDENTIFIER ON, RECURSIVE_TRIGGERS ON, " +
			"CURSOR_CLOSE_ON_COMMIT ON, CURSOR_DEFAULT LOCAL, PARAMETERIZATION FORCED, AUTO_CREATE_STATISTICS ON (INCREMENTAL = ON), AUTO_UPDATE_STATISTICS OFF, AUTO_UPDATE_STATISTICS_ASYNC ON, " +
			"MEMORY_OPTIMIZED_ELEVATE_TO_SNAPSHOT = ON, DELAYED_DURABILITY = ALLOWED",
		"ALTER DATABASE CURRENT SET TARGET_RECOVERY_TIME = 90 SECONDS",
		"ALTER DATABASE CURRENT SET QUERY_STORE = ON (OPERATION_MODE = READ_ONLY, QUERY_CAPTURE_MODE = NONE, MAX_STORAGE_SIZE_MB = 77, MAX_PLANS_PER_QUERY = 50)",
		"ALTER DATABASE CURRENT SET AUTO_SHRINK ON", "ALTER DATABASE CURRENT SET RECOVERY BULK_LOGGED",
		"ALTER DATABASE CURRENT SET TRUSTWORTHY ON", "ALTER DATABASE CURRENT SET DB_CHAINING ON", "ALTER DATABASE CURRENT SET HONOR_BROKER_PRIORITY ON", "ALTER DATABASE CURRENT SET AUTO_CLOSE ON",
	}
	if s.major >= 14 {
		options = append(options, "ALTER DATABASE CURRENT SET TEMPORAL_HISTORY_RETENTION OFF")
	}
	if s.major >= 15 {
		options = append(options, "ALTER DATABASE CURRENT SET ACCELERATED_DATABASE_RECOVERY = ON")
	}
	if s.major >= 17 {
		options = append(options, "ALTER DATABASE CURRENT SET OPTIMIZED_LOCKING = ON")
	}
	const database = "gosmo_alter_options"
	var models [2]*model.Model
	read := func(name string) *model.Model {
		m := *s.model(t, name)
		m.Elements = slices.DeleteFunc(slices.Clone(m.Elements), func(e *model.Element) bool {
			// A scoped configuration that only the target has is not dropped.
			return e.Type != "SqlDatabaseOptions" && e.Type != "SqlFilegroup"
		})
		for _, e := range m.Elements {
			e.Relationships = slices.DeleteFunc(e.Relationships, func(r model.Relationship) bool { return r.Name == "GenericDatabaseScopedConfigurationOptions" })
		}
		return &m
	}
	for j := range 2 {
		name := database + strings.Repeat("_to", j)
		c := s.session(t, name, "")
		all := []string{"ALTER DATABASE CURRENT ADD FILEGROUP one", "ALTER DATABASE CURRENT ADD FILEGROUP two", addFile("one"), addFile("two")}
		if j == 1 {
			all = append(all, options...)
		}
		for _, q := range all {
			if _, err := c.ExecContext(t.Context(), q); err != nil {
				t.Fatalf("%v\n%s", err, q)
			}
		}
		c.Close() // which READ_COMMITTED_SNAPSHOT would wait for
		models[j] = read(name)
	}
	o := DefaultPublishOptions()
	o.BlockOnPossibleDataLoss, o.VerifyCollationCompatibility = false, false // the collation goes there and back
	o.Compare = compare.Options{}
	o.ScriptDatabaseCollation, o.ScriptDatabaseCompatibility = true, true
	c := s.use(t, database)
	now := models[0]
	for way, next := range []*model.Model{models[1], models[0]} {
		p, err := NewPlan(t.Context(), next, now, o)
		if err != nil {
			t.Fatal(err)
		}
		t.Log(statementsOf(p))
		if s.migrate(t, c, p); t.Failed() {
			return
		}
		now = read(database)
		d, err := compare.Compare(t.Context(), next, now, o.Compare)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range d.Changes {
			for _, y := range x.Properties {
				t.Errorf("way %d: %s is %s, not %s", way, y.Path, y.TargetValue, y.SourceValue)
			}
		}
	}
	p, err := NewPlan(t.Context(), now, now, o)
	if err != nil || len(p.Statements) > 0 {
		t.Errorf("the same again: %v, %s", err, statementsOf(p))
	}
}

// TestLiveAlterKept alters what the target has more on than the source, which is not to be dropped: the server would take
// that away without a word.
func TestLiveAlterKept(t *testing.T) {
	t.Parallel()
	s := live(t)
	const both = `CREATE USER u WITHOUT LOGIN; CREATE USER v WITHOUT LOGIN; CREATE USER w WITHOUT LOGIN; CREATE USER z WITHOUT LOGIN;
GO
CREATE SCHEMA s AUTHORIZATION %OWNER
GO
CREATE SCHEMA e AUTHORIZATION %OWNER2
GO
CREATE TABLE s.t (a int NULL, b int NULL); CREATE TABLE dbo.t (a int NULL);
CREATE SEQUENCE dbo.unused AS int START WITH %START; CREATE SEQUENCE dbo.once AS int START WITH %START;
GO
CREATE RULE dbo.r AS @x > %RULE
GO
CREATE VIEW dbo.x WITH SCHEMABINDING AS SELECT a AS %COLUMN, COUNT_BIG(*) AS n FROM dbo.t GROUP BY a
GO
CREATE UNIQUE CLUSTERED INDEX cx ON dbo.x (%COLUMN);
GO
`
	const own = `CREATE TABLE dbo.own (a int NULL); EXEC sys.sp_bindrule N'dbo.r', N'dbo.own.a';
GRANT SELECT ON s.t TO v; DENY SELECT (b) ON s.t TO w; GRANT UPDATE ON s.t TO v WITH GRANT OPTION; GRANT UPDATE ON s.t TO w AS v; GRANT EXECUTE ON SCHEMA::s TO w; GRANT CONTROL ON SCHEMA::e TO w;
GRANT SELECT ON dbo.x TO v; GRANT SELECT (n) ON dbo.x TO w; GRANT SELECT (one) ON dbo.x TO w;
EXEC sys.sp_addextendedproperty N'p', 1, N'SCHEMA', N'dbo', N'VIEW', N'x', N'COLUMN', N'one';
DECLARE @i int = NEXT VALUE FOR dbo.once;`
	const database = "gosmo_alter_kept"
	make := func(name string, more string, with ...string) {
		c := s.session(t, name, "")
		for _, b := range strings.Split(strings.NewReplacer(with...).Replace(both)+more, "\nGO\n") {
			if _, err := c.ExecContext(t.Context(), b); err != nil {
				t.Fatalf("%v\n%s", err, b)
			}
		}
	}
	make(database, own, "%OWNER2", "dbo", "%OWNER", "u", "%START", "1", "%RULE", "0", "%COLUMN", "one")
	make(database+"_to", "", "%OWNER2", "u", "%OWNER", "z", "%START", "0", "%RULE", "5", "%COLUMN", "two")
	p, err := NewPlan(t.Context(), s.model(t, database+"_to"), s.model(t, database), func() PublishOptions {
		o := DefaultPublishOptions()
		o.BlockOnPossibleDataLoss = false
		o.Compare = compare.Options{}
		return o
	}())
	if err != nil {
		t.Fatal(err)
	}
	t.Log(statementsOf(p))
	c := s.use(t, database)
	s.migrate(t, c, p)
	for _, x := range []struct {
		query string
		want  []string
	}{
		{"SELECT OBJECT_NAME(rule_object_id) FROM sys.columns WHERE object_id = OBJECT_ID('dbo.own')", []string{"r"}},
		{`SELECT CONCAT(USER_NAME(p.grantee_principal_id), ' ', p.state_desc, ' ', p.permission_name, ' ', IIF(p.class = 3, SCHEMA_NAME(p.major_id), OBJECT_NAME(p.major_id)), ' ', p.minor_id, ' by ', USER_NAME(p.grantor_principal_id)) COLLATE Latin1_General_BIN2
FROM sys.database_permissions p WHERE p.class IN (1, 3) AND p.major_id > 0 AND USER_NAME(p.grantee_principal_id) IN ('u', 'v', 'w', 'z') ORDER BY 1`, []string{"v GRANT SELECT t 0 by z", "v GRANT SELECT x 0 by dbo", "v GRANT_WITH_GRANT_OPTION UPDATE t 0 by z", "w DENY SELECT t 2 by z",
			"w GRANT CONTROL e 0 by u", "w GRANT EXECUTE s 0 by z", "w GRANT SELECT x 2 by dbo", "w GRANT UPDATE t 0 by v"}},
	} {
		if got := checkOf(t, c, x.query); !slices.Equal(got, x.want) {
			t.Errorf("%q, want %q", got, x.want)
		}
	}
	// On 2016 nobody can tell that the unused one is.
	first := "0"
	if s.major == 13 {
		first = "2"
	}
	if got := checkOf(t, c, "SELECT CONCAT(NEXT VALUE FOR dbo.unused, ' ', NEXT VALUE FOR dbo.once)"); got[0] != first+" 2" {
		t.Errorf("the next values are %s", got[0])
	}
}
