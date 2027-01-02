//go:build livedb

package dac

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// alterCase is a pair of schemas of testdata/alter.sql, guards.sql or rename.sql.
type alterCase struct {
	name, schema string
	batches      [2][]string
	check        string   // a query whose rows are not to change
	ours         []string // of guards.sql: what check gives afterwards, where sqlpackage fails
	refused      bool     // both ways
	log          []string // of rename.sql, as are the next two
	renames      int
	rows         int
	anew         [2]bool // a table has to be made anew: to get to the second, and back
}

func alterCases(t *testing.T, file string, major int, fullText bool) (out []alterCase) {
	t.Helper()
	text, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range strings.Split(string(text), "\n-- @case ")[1:] {
		c := alterCase{schema: fmt.Sprintf("c%02d", i+1)}
		c.name, s, _ = strings.Cut(s, "\n")
		skip := false
		for strings.HasPrefix(s, "-- @") && !strings.HasPrefix(s, "-- @to\n") {
			var line string
			line, s, _ = strings.Cut(s, "\n")
			switch word, rest, _ := strings.Cut(strings.TrimPrefix(line, "-- @"), " "); word {
			case "since":
				n, err := strconv.Atoi(rest)
				if err != nil {
					t.Fatal(err)
				}
				skip = major < n
			case "anew":
				c.anew = [2]bool{rest != "back", rest != ""}
			case "memory":
			case "fulltext":
				skip = !fullText
			case "refused":
				c.refused = true
			case "check":
				c.check = rest
			case "log":
				c.log = append(c.log, strings.NewReplacer("$", c.schema, "_@", "_"+c.schema).Replace(rest))
			case "renames":
				c.renames, _ = strconv.Atoi(rest)
			case "rows":
				c.rows, _ = strconv.Atoi(rest)
			case "ours":
				c.ours = strings.Split(rest, ";")
			default:
				t.Fatalf("%s: %s", c.name, line)
			}
		}
		c.check = strings.NewReplacer("_@", "_"+c.schema, "$.", c.schema+".", "'$'", "'"+c.schema+"'", "[$]", "["+c.schema+"]").Replace(c.check)
		if skip {
			continue
		}
		if c.renames == 0 {
			c.renames = len(c.log)
		}
		from, to, ok := strings.Cut(s, "-- @to\n")
		if !ok {
			t.Fatalf("%s is no pair", c.name)
		}
		for j, x := range []string{from, to} {
			x = strings.NewReplacer("$.", c.schema+".", "'$'", "'"+c.schema+"'", "[$]", "["+c.schema+"]", "_@", "_"+c.schema).Replace(x)
			c.batches[j] = append([]string{"CREATE SCHEMA " + c.schema}, strings.Split(x, "\nGO\n")...)
		}
		out = append(out, c)
	}
	return out
}

// only is the elements of m that are of a schema, or have its name in theirs.
func only(m *model.Model, schema string) *model.Model {
	out := *m
	out.Elements = nil
	part := regexp.MustCompile(`\b(\w+_)?` + schema + `\b`)
	for _, e := range m.Elements {
		name := e.Name
		for _, r := range []string{"DefiningTable", "Host"} {
			if n := e.Relationship(r); len(n) == 1 {
				name += n[0].Name()
			}
		}
		if part.MatchString(name) || e.Type == "SqlFilegroup" || e.Type == "SqlDatabaseOptions" { // CONNECT is on the latter
			out.Elements = append(out.Elements, e)
		}
	}
	return &out
}

// rowsOf is the rows of each table of a schema, as text, in the columns that are stored.
func rowsOf(t *testing.T, c *sql.Conn, schema string) map[string]map[string][]string {
	t.Helper()
	out := map[string]map[string][]string{}
	rows, err := c.QueryContext(t.Context(), "SELECT t.name, c.name FROM sys.tables AS t JOIN sys.columns AS c ON c.object_id = t.object_id WHERE SCHEMA_NAME(t.schema_id) = @p1 AND c.is_computed = 0 AND c.generated_always_type = 0 AND c.name NOT LIKE '%[_]id[_]%' AND c.name NOT LIKE '$%'", schema)
	if err != nil {
		t.Fatal(err)
	}
	var columns [][2]string
	for rows.Next() {
		var x [2]string
		if err := rows.Scan(&x[0], &x[1]); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, x)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, x := range columns {
		rows, err := c.QueryContext(t.Context(), fmt.Sprintf("SELECT ISNULL(CONVERT(nvarchar(max), [%s]), N'NULL') FROM %s.[%s] ORDER BY 1", x[1], schema, x[0]))
		if err != nil {
			continue // the types without a text have no rows
		}
		values := []string{}
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			values = append(values, v)
		}
		rows.Close()
		if out[x[0]] == nil {
			out[x[0]] = map[string][]string{}
		}
		out[x[0]][x[1]] = values
	}
	return out
}

// addFile gives a filegroup a file, or the folder of memory-optimized tables.
func addFile(filegroup string) string {
	return "DECLARE @s nvarchar(max) = N'ALTER DATABASE CURRENT ADD FILE (NAME = " + filegroup + ", FILENAME = ''' + CONVERT(nvarchar(400), SERVERPROPERTY('InstanceDefaultDataPath')) + DB_NAME() + N'_" +
		filegroup + "'') TO FILEGROUP " + filegroup + "'; EXEC (@s)"
}

// checkOf is the rows, of one column, of the query of a case.
func checkOf(t *testing.T, c *sql.Conn, query string) (out []string) {
	t.Helper()
	if query == "" {
		return nil
	}
	rows, err := c.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil || len(out) == 0 {
		t.Fatalf("%d rows, %v: %s", len(out), err, query)
	}
	return out
}

// make is a new database with the first or the second schemas of cases.
func (s *liveServer) make(t *testing.T, name string, cases []alterCase, j int) *sql.Conn {
	t.Helper()
	c := s.session(t, name, "")
	for _, q := range []string{"ALTER DATABASE CURRENT SET CHANGE_TRACKING = ON", "ALTER DATABASE CURRENT ADD FILEGROUP m CONTAINS MEMORY_OPTIMIZED_DATA",
		"ALTER DATABASE CURRENT ADD FILEGROUP one", "ALTER DATABASE CURRENT ADD FILEGROUP two", addFile("m"), addFile("one"), addFile("two")} {
		if _, err := c.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range cases {
		for _, b := range x.batches[j] {
			if _, err := c.ExecContext(t.Context(), b); err != nil {
				t.Fatalf("%s: %v\n%s", x.name, err, b)
			}
		}
	}
	return c
}

// TestLiveAlter takes each pair of testdata/alter.sql from the first schema to the second and back. Each statement has to
// do at once, the rows have to be there still, and nothing may differ afterwards.
func TestLiveAlter(t *testing.T) {
	t.Parallel()
	s := live(t)
	info, err := s.smo.FullTextInfo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cases := alterCases(t, "alter.sql", s.major, info.Installed)
	const database = "gosmo_alter"
	o := DefaultPublishOptions()
	o.Compare = compare.Options{IgnoreFillFactor: false, Normalize: s.db}
	dropAll(&o)
	o.AllowUnsafeRowLevelSecurityDataMovement, o.BlockOnPossibleDataLoss = true, false // TestLiveGuards has the guards
	var models [2]*model.Model
	for j := range 2 {
		name := database + strings.Repeat("_to", j)
		s.make(t, name, cases, j)
		models[j] = s.model(t, name)
	}
	file := filepath.Join(t.TempDir(), "to.dacpac")
	extracted := make(chan error, 1)
	go func() { extracted <- s.tool.Extract(t.Context(), s.Server, database+"_to", file) }()
	c := s.use(t, database)
	now := models[0]
	done := map[string]bool{} // went to the second
	for way := range 2 {
		next := models[1-way]
		for _, x := range cases {
			if way == 1 && !done[x.schema] {
				continue
			}
			t.Run([]string{"", "back from "}[way]+x.name, func(t *testing.T) {
				p, err := NewPlan(t.Context(), only(next, x.schema), only(now, x.schema), o)
				if x.refused {
					if !errors.Is(err, ddl.ErrUnsupported) {
						t.Errorf("not refused: %v", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if x.anew[way] != (len(p.Rebuilt) > 0) {
					t.Errorf("made anew: %d tables", len(p.Rebuilt))
				}
				for _, k := range p.Kept {
					t.Errorf("kept %s", k)
				}
				before, was := rowsOf(t, c, x.schema), checkOf(t, c, x.check)
				t.Log(statementsOf(p))
				if s.migrate(t, c, p); t.Failed() {
					return
				}
				if is := checkOf(t, c, x.check); !slices.Equal(is, was) {
					t.Errorf("was %q, is %q", was, is)
				}
				after := rowsOf(t, c, x.schema)
				for table, columns := range before {
					for column, values := range columns {
						if got, ok := after[table][column]; ok && !slices.Equal(got, values) {
							t.Errorf("%s.%s had %q, has %q", table, column, values, got)
						}
					}
				}
				done[x.schema] = true
			})
		}
		now = s.model(t, database)
		for _, x := range cases {
			if !done[x.schema] {
				continue
			}
			d, err := compare.Compare(context.Background(), only(next, x.schema), only(now, x.schema), o.Compare)
			if err != nil {
				t.Fatal(err)
			}
			for _, y := range d.Changes {
				var what []string
				for _, p := range y.Properties {
					what = append(what, p.Path+" "+p.SourceValue+" > "+p.TargetValue)
				}
				t.Errorf("%s, way %d: still %s %s %s", x.name, way, y.Kind, objectOf(y), what)
			}
		}
		if way == 1 {
			break
		}
		// Microsoft's Script does not find any either.
		if err := <-extracted; err != nil {
			t.Fatal(err)
		}
		diff, err := s.tool.SchemaDiff(t.Context(), s.Server, file, database)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range diff {
			if strings.Contains(d, "ABLE TRIGGER ") && strings.HasSuffix(d, "ON DATABASE") { // around all that it does
				continue
			}
			if x := regexp.MustCompile(`\bc\d\d+\b`).FindString(d); x == "" || done[x] {
				t.Errorf("sqlpackage: %s", d)
			}
		}
	}
}

// TestLiveRebuildLarge makes a table anew that has so many rows that the server copies them in parallel.
func TestLiveRebuildLarge(t *testing.T) {
	t.Parallel()
	s := live(t)
	const database, rows = "gosmo_rebuild_large", 1000000
	make := func(name, table string) *sql.Conn {
		c := s.session(t, name, "")
		if _, err := c.ExecContext(t.Context(), "CREATE TABLE dbo.t ("+table+"); CREATE INDEX ix ON dbo.t (a)"); err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := make(database, "id int IDENTITY NOT NULL CONSTRAINT pk PRIMARY KEY, a int NULL, b varchar(50) NULL")
	if _, err := c.ExecContext(t.Context(), fmt.Sprintf("INSERT dbo.t WITH (TABLOCK) (a, b) SELECT TOP (%d) x.column_id, CONVERT(varchar(36), NEWID()) FROM sys.all_columns AS x CROSS JOIN sys.all_columns AS y", rows)); err != nil {
		t.Fatal(err)
	}
	make(database+"_to", "id int IDENTITY NOT NULL CONSTRAINT pk PRIMARY KEY, n int NULL, a int NULL, b varchar(50) NULL")
	const sum = "SELECT CONCAT(COUNT_BIG(*), ' ', SUM(CONVERT(bigint, a)), ' ', CHECKSUM_AGG(CHECKSUM(id, a, b)), ' ', IDENT_CURRENT('dbo.t')) FROM dbo.t"
	was := checkOf(t, c, sum)
	o := DefaultPublishOptions()
	o.BlockOnPossibleDataLoss = false // a column that is added in the middle has none, but the rest of the plan is the same
	p, err := NewPlan(t.Context(), s.model(t, database+"_to"), s.model(t, database), o)
	if err != nil || len(p.Rebuilt) != 1 {
		t.Fatalf("%v, %v", err, p)
	}
	s.migrate(t, s.use(t, database), p)
	if is := checkOf(t, c, sum); !slices.Equal(is, was) || !strings.HasPrefix(is[0], fmt.Sprint(rows)) {
		t.Errorf("was %q, is %q", was, is)
	}
}
