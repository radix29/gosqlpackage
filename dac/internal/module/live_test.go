//go:build livedb

// The heads of the modules of a server, those of its system databases included, say what
// its catalog does:
//
//	go test -tags livedb ./dac/internal/module -run TestLive -livedb '<dsn>'
//
// Creates and drops its own databases; reads master and msdb.
package module

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	_ "github.com/microsoft/go-mssqldb"

	"github.com/radix29/gosqlpackage/dac/internal/oracle"
)

var liveDSN = flag.String("livedb", "", "SQL Server DSN for the live tests")

// refusedByCompare is what the source of the corpus cannot have.
var refusedByCompare = []string{
	`CREATE FUNCTION dbo.X_Table () RETURNS @r TABLE (a int DEFAULT 1 CHECK (a>1), INDEX ix (a), b AS a+ 1 /* c */ , "c d" AS/**/-(a) PERSISTED UNIQUE,
	e AS (a * 2) PERSISTED NOT NULL, persisted int, g AS CASE a WHEN 1 THEN persisted ELSE 2 END PERSISTED, h AS persisted, i AS a + persisted PERSISTED) WITH SCHEMABINDING BEGIN RETURN END`,
	"CREATE PROC dbo.X_Replicated WITH RECOMPILE FOR REPLICATION AS SELECT 1 AS one",
	"CREATE PROC dbo.X_Numbered @a int AS SELECT 1 AS one",
	"CREATE PROC dbo.X_Numbered;2 @b int = 3 AS SELECT 1 AS one",
	"CREATE TABLE dbo.X (a int)",
	"CREATE TRIGGER dbo.X_1 ON gosmo_module_heads.dbo.X FOR INSERT AS RETURN",
	"CREATE TRIGGER dbo.X_2 ON gosmo_module_heads..X FOR UPDATE, INSERT AS RETURN",
}

func TestLive(t *testing.T) {
	if *liveDSN == "" {
		t.Skip("no -livedb DSN given")
	}
	db, err := sql.Open("sqlserver", *liveDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	var major int
	if err := db.QueryRowContext(t.Context(), "SELECT CONVERT(int, SERVERPROPERTY('ProductMajorVersion'))").Scan(&major); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"master", "msdb"} {
		t.Run(name, func(t *testing.T) { checkDatabase(t, db, name) })
	}
	for _, source := range []string{"heads", "names", "memory"} {
		t.Run(source, func(t *testing.T) {
			batches, err := oracle.CorpusBatches("../../testdata/corpus/"+source+".sql", major)
			if err != nil {
				t.Fatal(err)
			}
			if source == "heads" {
				batches = append(batches, refusedByCompare...)
			}
			name := "gosmo_module_" + source
			drop := func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				if _, err := db.ExecContext(ctx, "IF DB_ID('"+name+"') IS NOT NULL BEGIN ALTER DATABASE "+name+" SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE "+name+"; END"); err != nil {
					t.Errorf("drop %s: %v", name, err)
				}
			}
			drop()
			t.Cleanup(drop)
			c, err := db.Conn(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			for _, b := range append([]string{"CREATE DATABASE " + name, "USE " + name}, batches...) {
				if _, err := c.ExecContext(t.Context(), b); err != nil {
					t.Fatalf("%v\n%s", err, b)
				}
			}
			if _, err := c.ExecContext(t.Context(), "USE master"); err != nil {
				t.Fatal(err)
			}
			checkDatabase(t, db, name)
		})
	}
}

// lines runs a query of an object's id and a text, and joins the texts of each object.
func lines(t *testing.T, db *sql.DB, query string) map[int]string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatalf("%v\n%s", err, query)
	}
	defer rows.Close()
	out := map[int]string{}
	for rows.Next() {
		var id int
		var s string
		if err := rows.Scan(&id, &s); err != nil {
			t.Fatal(err)
		}
		out[id] += s + "\n"
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func checkDatabase(t *testing.T, db *sql.DB, name string) {
	// Three-part names, not USE: the pool has more than one session.
	in := func(query string) string { return strings.ReplaceAll(query, "sys.", name+".sys.") }
	parameters := lines(t, db, in(`SELECT p.object_id, CONCAT(p.name, ' ', t.name, ' ', p.is_output, p.is_readonly, p.is_cursor_ref)
FROM sys.all_parameters p JOIN sys.types t ON t.user_type_id = p.user_type_id WHERE p.parameter_id > 0 ORDER BY p.object_id, p.parameter_id`))
	returns := lines(t, db, in(`SELECT p.object_id, t.name FROM sys.all_parameters p JOIN sys.types t ON t.user_type_id = p.user_type_id WHERE p.parameter_id = 0`))
	columns := lines(t, db, in(`SELECT c.object_id, CONCAT(c.name, ' ', c.is_computed) FROM sys.all_columns c
JOIN sys.all_objects o ON o.object_id = c.object_id WHERE o.type = 'TF' ORDER BY c.object_id, c.column_id`))
	events := lines(t, db, in(`SELECT e.object_id, CONCAT(UPPER(e.type_desc), ' ', t.is_instead_of_trigger) FROM sys.trigger_events e
JOIN sys.triggers t ON t.object_id = e.object_id WHERE t.parent_class = 1 ORDER BY e.object_id, e.type`))
	checked := lines(t, db, in(`SELECT object_id, CONCAT(with_check_option, '') FROM sys.views`))
	numbered := lines(t, db, in(`SELECT object_id, definition FROM sys.numbered_procedures`))

	rows, err := db.QueryContext(t.Context(), in(`SELECT m.object_id, o.name, RTRIM(o.type), m.definition,
CONCAT(m.is_schema_bound, m.is_recompiled, m.null_on_null_input, m.uses_native_compilation, CASE m.execute_as_principal_id WHEN -2 THEN 'owner' ELSE IIF(m.execute_as_principal_id IS NULL, '', 'user') END)
FROM sys.all_sql_modules m JOIN (SELECT object_id, name, type FROM sys.all_objects
UNION SELECT object_id, name, type FROM sys.triggers WHERE parent_class = 0) o ON o.object_id = m.object_id WHERE m.definition IS NOT NULL`))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n, defaults := 0, 0
	for rows.Next() {
		var id int
		var object, kind, definition, flags string
		if err := rows.Scan(&id, &object, &kind, &definition, &flags); err != nil {
			t.Fatal(err)
		}
		n++
		h, err := Parse(definition)
		if err != nil {
			t.Errorf("%s: %v\n%.600s", object, err, definition)
			continue
		}
		equal := func(what, got, want string) {
			t.Helper()
			if got != want {
				t.Errorf("%s: %s: got\n%s\nwant\n%s", object, what, got, want)
			}
		}
		var b strings.Builder
		for _, p := range h.Parameters {
			fmt.Fprintf(&b, "%s %s %d%d%d\n", p.Name, catalogType(p.Type), bit(p.Output), bit(p.ReadOnly), bit(p.Varying))
			if p.Default != "" {
				defaults++
			}
		}
		equal("parameters", b.String(), parameters[id])
		equal("kind", map[Kind]string{View: "V", Procedure: "P", ScalarFunction: "FN", InlineFunction: "IF", TableFunction: "TF", Trigger: "TR", DatabaseTrigger: "TR", Rule: "R", Default: "D"}[h.Kind],
			strings.Replace(kind, "RF", "P", 1))
		equal("FOR REPLICATION", fmt.Sprint(h.ForReplication), fmt.Sprint(kind == "RF"))
		as := map[ExecuteAs]string{ExecuteAsOwner: "owner", ExecuteAsSelf: "user", ExecuteAsUser: "user"}[h.Options.ExecuteAs]
		if id < 0 { // the catalog does not have it of the functions in sys
			h.Options.ReturnsNullOnNullInput = false
		}
		if h.ForReplication { // nor RECOMPILE of these
			h.Options.Recompile = false
		}
		equal("options", fmt.Sprintf("%d%d%d%d%s", bit(h.Options.SchemaBinding), bit(h.Options.Recompile), bit(h.Options.ReturnsNullOnNullInput), bit(h.Options.NativeCompilation), as), flags)
		switch h.Kind {
		case ScalarFunction:
			equal("result", catalogType(h.Returns)+"\n", returns[id])
		case TableFunction:
			b.Reset()
			for _, c := range h.Table {
				fmt.Fprintf(&b, "%s %d\n", c.Name, bit(c.Expression != ""))
			}
			equal("table", b.String(), columns[id])
		case Trigger:
			var e []string
			for _, x := range []string{"INSERT", "UPDATE", "DELETE"} { // as sys.trigger_events numbers them
				if slices.Contains(h.Events, x) {
					e = append(e, fmt.Sprintf("%s %d\n", x, bit(h.Timing == InsteadOf)))
				}
			}
			equal("events", strings.Join(e, ""), events[id])
		case View:
			if want, ok := checked[id]; ok {
				equal("CHECK OPTION", fmt.Sprintln(bit(h.CheckOption)), want)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for id, text := range numbered {
		if h, err := Parse(text); err != nil || h.Number != 2 {
			t.Errorf("numbered procedure of %d: %v", id, err)
		}
	}
	t.Logf("%d modules, %d defaults", n, defaults)
	if n == 0 {
		t.Error("no modules")
	}
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// catalogType is the name in sys.types of a type as a module spells it.
func catalogType(s string) string {
	tokens, _ := tokens(s)
	name := strings.ToLower(tokens[0].text)
	if len(tokens) > 2 && tokens[1].is(".") {
		name = tokens[2].text
	}
	if tokens[0].kind == tokenWord {
		var words []string
		for _, t := range tokens {
			if t.kind != tokenWord {
				break
			}
			words = append(words, strings.ToLower(t.text))
		}
		switch strings.Join(words, " ") {
		case "national character varying", "national char varying", "ncharacter varying", "nchar varying":
			return "nvarchar"
		case "national text":
			return "ntext"
		case "character varying", "char varying":
			return "varchar"
		case "binary varying":
			return "varbinary"
		case "double precision":
			if len(tokens) > 2 { // (5)
				return "real"
			}
			return "float"
		case "character":
			return "char"
		case "dec":
			return "decimal"
		case "integer", "cursor": // the catalog has int for a cursor
			return "int"
		case "rowversion":
			return "timestamp"
		}
	}
	return name
}
