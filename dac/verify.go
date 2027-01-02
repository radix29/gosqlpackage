package dac

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/internal/catalog"
	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/internal/permission"
	"github.com/radix29/gosqlpackage/dac/model"
)

// UnresolvedError is that [ExtractOptions.Verify] found names that stand for nothing in the database.
type UnresolvedError struct{ Problems []model.Problem }

func (e *UnresolvedError) Error() string {
	return fmt.Sprintf("%d names in the database stand for nothing in it, the first in %s", len(e.Problems), e.Problems[0])
}

// NotExportableError is that a database has what cannot be in a BACPAC, or in a DACPAC with rows.
type NotExportableError struct{ Problems []model.Problem }

func (e *NotExportableError) Error() string {
	return fmt.Sprintf("the database has %d things that cannot be in a package with rows, the first is %s", len(e.Problems), e.Problems[0])
}

// checkExport refuses, with a [NotExportableError], the model m of db when it cannot be in a BACPAC with the rows of tables.
// Without verify it leaves out what Microsoft's VerifyExtraction=False does: what the names in it stand for.
func checkExport(ctx context.Context, db *gosmo.Database, m *model.Model, tables []*model.Element, verify bool, limit time.Duration) error {
	rows, err := checkRows(ctx, db, m, tables, false, limit)
	if err != nil {
		return err
	}
	problems := append(notInBacpac(m), rows...)
	if verify {
		columns, err := catalog.MissingColumns(ctx, db, limit)
		if err != nil {
			return err
		}
		problems = append(problems, unresolvedInBacpac(m, columns)...)
	}
	if len(problems) > 0 {
		return &NotExportableError{problems}
	}
	return nil
}

// checkRows finds why a package of m cannot have the rows of tables and of no others.
func checkRows(ctx context.Context, db *gosmo.Database, m *model.Model, tables []*model.Element, inDacpac bool, limit time.Duration) ([]model.Problem, error) {
	disabled, err := catalog.UnreadableTables(ctx, db, limit)
	if err != nil {
		return nil, err
	}
	hidden, err := maskedFor(ctx, db, tables, limit)
	if err != nil {
		return nil, err
	}
	return slices.Concat(unreadable(tables, disabled), hidden, cutKeys(m, tables, inDacpac)), nil
}

// maskedFor finds those of tables with a column that the login sees masked. They cannot be read as Microsoft's Export does, which
// warns and has the masks in the package: the server masks what tableReader converts a column to, which then is no value of its type.
func maskedFor(ctx context.Context, db *gosmo.Database, tables []*model.Element, limit time.Duration) ([]model.Problem, error) {
	if !slices.ContainsFunc(tables, func(e *model.Element) bool {
		return slices.ContainsFunc(e.Relationship("Columns"), func(c model.Entry) bool { return c.Element != nil && c.Element.Property("MaskingFunction") != nil })
	}) {
		return nil, nil
	}
	names, err := maskedTables(ctx, db, limit)
	if err != nil {
		return nil, err
	}
	var out []model.Problem
	for _, e := range tables {
		if slices.Contains(names, e.Name) {
			out = append(out, model.Problem{Element: e, Text: "the login sees masks in place of its values: it needs the permission UNMASK"})
		}
	}
	return out, nil
}

// cutKeys finds the foreign keys between a table whose rows are in the package and one whose rows are not. Microsoft's Export
// takes one to a table that is in it, its Extract neither.
func cutKeys(m *model.Model, tables []*model.Element, inDacpac bool) []model.Problem {
	in := map[string]bool{}
	for _, e := range tables {
		in[e.Name] = true
	}
	var out []model.Problem
	for _, e := range m.Elements {
		if e.Type != "SqlForeignKeyConstraint" {
			continue
		}
		from, to := e.Relationship("DefiningTable"), e.Relationship("ForeignTable")
		if len(from) != 1 || len(to) != 1 {
			continue
		}
		switch a, b := from[0].Name(), to[0].Name(); {
		case in[a] && !in[b]:
			out = append(out, model.Problem{Element: e, Text: "the rows of " + a + " are to be in the package without those of " + b + ", which it refers to"})
		case inDacpac && in[b] && !in[a]:
			out = append(out, model.Problem{Element: e, Text: "the rows of " + b + " are to be in the package without those of " + a + ", which refers to it"})
		}
	}
	return out
}

// unreadable finds those of tables that the server refuses to read, as their clustered index is disabled.
// Microsoft's Export fails only when it comes to their rows, also when there are none. disabled is
// of [catalog.UnreadableTables].
func unreadable(tables []*model.Element, disabled map[string]string) []model.Problem {
	var out []model.Problem
	for _, e := range tables {
		if index, ok := disabled[e.Name]; ok {
			out = append(out, model.Problem{Element: e, Text: "its rows cannot be read, as its clustered index " + gosmo.QuoteName(index) + " is disabled"})
		}
	}
	return out
}

// isBoundEarly tells of a view and an inline function. The server binds what any other module names only when it runs.
func isBoundEarly(e *model.Element) bool {
	return e.Type == "SqlView" || e.Type == "SqlInlineTableValuedFunction"
}

func isModule(e *model.Element) bool {
	return isBoundEarly(e) || slices.Contains([]string{"SqlProcedure", "SqlScalarFunction", "SqlMultiStatementTableValuedFunction", "SqlDmlTrigger", "SqlDatabaseDdlTrigger"}, e.Type)
}

// unresolved finds what Microsoft's VerifyExtraction does. Missing objects in a module that is bound late
// are none of it, but missing columns are. columns is of [catalog.MissingColumns].
func unresolved(m *model.Model, columns map[string][]string) []model.Problem {
	x := m.Index()
	var out []model.Problem
	for _, e := range m.Elements {
		if isBoundEarly(e) {
			out = append(out, unresolvedNames(x, e, func(model.Entry) bool { return true })...)
		}
		if isModule(e) {
			out = append(out, missingColumns(e, columns)...)
		}
		out = append(out, orphaned(e)...)
	}
	return out
}

// unresolvedInBacpac is what Microsoft's Export finds more and less than that: names of another database
// in anything, but for tempdb, and missing columns only in what is bound early.
func unresolvedInBacpac(m *model.Model, columns map[string][]string) []model.Problem {
	x := m.Index()
	var out []model.Problem
	for _, e := range m.Elements {
		switch {
		case isBoundEarly(e):
			out = append(out, unresolvedNames(x, e, func(n model.Entry) bool { return !isOfTempdb(n) })...)
			out = append(out, missingColumns(e, columns)...)
		case isModule(e):
			for _, n := range dependencies(e) {
				if isOfOtherDatabase(n) {
					out = append(out, notThere(e, nameSought(n)))
				}
			}
		case e.Type == "SqlSynonym":
			if n := e.Relationship("ForObject"); len(n) == 1 && isOfOtherDatabase(n[0]) {
				out = append(out, model.Problem{Element: e, Text: "it is for " + nameSought(n[0]) + ", which is not in the database"})
			}
		}
		out = append(out, orphaned(e)...)
	}
	return out
}

func notThere(e *model.Element, name string) model.Problem {
	return model.Problem{Element: e, Text: "it names " + name + ", which is not in the database"}
}

func dependencies(e *model.Element) []model.Entry {
	return slices.Concat(e.Relationship("QueryDependencies"), e.Relationship("BodyDependencies"))
}

// unresolvedNames are those in e that stand for nothing and that counts takes, and those of synonyms for nothing.
func unresolvedNames(x *model.Index, e *model.Element, counts func(model.Entry) bool) []model.Problem {
	var out []model.Problem
	for _, n := range dependencies(e) {
		if len(n.Unresolved) > 0 && counts(n) {
			out = append(out, notThere(e, nameSought(n)))
		}
		if n.Reference == nil || n.Reference.External != "" {
			continue
		}
		for _, to := range x.Find(*n.Reference) {
			if to.Type != "SqlSynonym" {
				continue
			}
			if target := to.Relationship("ForObject"); len(target) == 1 && len(target[0].Unresolved) > 0 { // of tempdb too
				out = append(out, notThere(e, "the synonym "+to.Name+" of "+nameSought(target[0])))
			}
		}
	}
	return out
}

func missingColumns(e *model.Element, columns map[string][]string) []model.Problem {
	if texts := columns[e.Name]; len(texts) > 0 {
		return []model.Problem{{Element: e, Text: "it names a column that is not there: " + strings.Join(texts, " ")}}
	}
	return nil
}

func orphaned(e *model.Element) []model.Problem {
	if e.Type == "SqlUser" && e.Annotation("UndeployableElementAnnotation") != nil {
		return []model.Problem{{Element: e, Text: "its login is not there"}}
	}
	return nil
}

// nameSought is the name behind an entry that stands for nothing. One of another database has
// it before a bar.
func nameSought(n model.Entry) string {
	return strings.ReplaceAll(n.Unresolved[0].Name, "]|[", "].[")
}

func isOfOtherDatabase(n model.Entry) bool {
	return len(n.Unresolved) > 0 && strings.Contains(n.Unresolved[0].Name, "]|[") && !isOfTempdb(n)
}

// isOfTempdb tells of a name in the tempdb of the same server.
func isOfTempdb(n model.Entry) bool {
	database, _, ok := strings.Cut(n.Unresolved[0].Name, "]|[")
	return ok && strings.EqualFold(database, "[tempdb")
}

// notInBacpac finds what Microsoft's Export refuses whatever the options are, as Azure SQL Database does
// not have it. Of what catalog.Read refuses there is nothing here.
func notInBacpac(m *model.Model) []model.Problem {
	x := m.Index()
	var out []model.Problem
	for _, e := range m.Elements {
		is := func(property, value string) bool {
			p := e.Property(property)
			return p != nil && p.Value == value
		}
		add := func(text string) { out = append(out, model.Problem{Element: e, Text: text}) }
		switch e.Type {
		case "SqlLogin":
			if is("IsMappedToWindowsLogin", "True") {
				add("it is a Windows login")
			}
		case "SqlUser":
			if is("AuthenticationType", fmt.Sprint(int(model.AuthenticationWindows))) {
				add("it is a user of a Windows account")
			}
		case "SqlMessageType", "SqlContract", "SqlQueue", "SqlService", "SqlRemoteServiceBinding", "SqlBrokerPriority":
			add("Azure SQL Database has no Service Broker")
		case "SqlSearchPropertyList", "SqlSearchProperty":
			add("Azure SQL Database has no search property lists")
		case "SqlFullTextIndex":
			for _, c := range e.Relationship("Columns") {
				if c.Element != nil && c.Element.Property("IsPartOfStatisticalSemanticAnalysis") != nil {
					add("it has STATISTICAL_SEMANTICS")
					break
				}
			}
		case "SqlProcedure":
			if is("IsForReplication", "True") {
				add("it is FOR REPLICATION")
			}
		case "SqlPermissionStatement":
			if to := e.Relationship("Grantee"); is("Permission", fmt.Sprint(permission.Number("CONNECT"))) && len(to) == 1 && to[0].Name() == "[guest]" {
				add("it is CONNECT for guest")
			}
		case "SqlExtendedProperty":
			for _, n := range e.Relationship("Host") {
				if n.Reference != nil && slices.ContainsFunc(x.Find(*n.Reference), func(e *model.Element) bool { return e.Type == "SqlSecurityPolicy" }) {
					add("it is a property of a security policy")
				}
			}
		case "SqlStatistic":
			for _, n := range e.Relationship("Columns") {
				if parts, err := model.SplitName(n.Name()); err == nil && slices.Contains([]string{"$node_id", "$edge_id", "$from_id", "$to_id"}, parts[len(parts)-1]) {
					add("it is on the column " + n.Name() + " of a graph")
				}
			}
		case "SqlDatabaseDdlTrigger":
			text, _ := e.ModuleText()
			if h, err := module.Parse(text); err == nil {
				for _, event := range h.Events {
					if slices.Contains(eventsNotInBacpac, event) {
						add("it is for the event " + event)
					}
				}
			}
		}
	}
	return out
}

// eventsNotInBacpac are the events of a database that Microsoft's Export refuses a trigger for, of all
// that SQL Server 2025 has.
var eventsNotInBacpac = []string{
	"ADD_INFORMATION_PROTECTION", "ADD_SENSITIVITY_CLASSIFICATION", "ALTER_EXTERNAL_LANGUAGE", "ALTER_EXTERNAL_LIBRARY", "CREATE_EXTERNAL_LANGUAGE",
	"CREATE_EXTERNAL_LIBRARY", "CREATE_EXTERNAL_STREAM", "CREATE_JSON_INDEX", "CREATE_VECTOR_INDEX", "DDL_COLUMN_ENCRYPTION_KEY_EVENTS",
	"DDL_COLUMN_MASTER_KEY_EVENTS", "DDL_EXTERNAL_LANGUAGE_EVENTS", "DDL_EXTERNAL_STREAM_EVENTS", "DDL_FIDO_EVENTS", "DDL_LIBRARY_EVENTS",
	"DDL_SENSITIVITY_EVENTS", "DROP_EXTERNAL_LANGUAGE", "DROP_EXTERNAL_LIBRARY", "DROP_EXTERNAL_STREAM", "DROP_INFORMATION_PROTECTION",
	"DROP_SENSITIVITY_CLASSIFICATION", "UNDO_DROP",
}
