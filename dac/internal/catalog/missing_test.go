package catalog

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/microsoft/go-mssqldb"

	"github.com/radix29/gosmo/gosmotest"

	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/model"
)

// serverErrors is what the driver gives for several errors of one batch.
func serverErrors(all ...mssql.Error) mssql.Error {
	e := all[len(all)-1]
	e.All = all
	return e
}

func TestMissingColumns(t *testing.T) {
	invalid := func(of, column string) mssql.Error {
		return mssql.Error{Number: 207, Class: 16, ProcName: of, Message: "Invalid column name '" + column + "'."}
	}
	incomplete := mssql.Error{Number: 2020, Class: 16, Message: "might not include all"}
	find := func(f *gosmotest.Fake) (map[string][]string, error) {
		return MissingColumns(t.Context(), f.Server().DatabaseRef("d"), 0)
	}

	f := gosmotest.New(t)
	f.On("CROSS APPLY sys.dm_sql_referenced_entities", gosmotest.Fail(serverErrors(invalid("it's", "b"), invalid("it's", "a"), invalid("it's", "b"), incomplete, invalid("Db", "c"), incomplete)))
	f.On("ORDER BY n.object_id", gosmotest.Rows([]any{"dbo", "it's", "OBJECT"}, []any{"o", "it's", "OBJECT"}, []any{"dbo", "fine", "OBJECT"}, []any{"", "Db", "DATABASE_DDL_TRIGGER"}))
	// The one in dbo is only broken by what it names.
	f.On("N'[dbo].[it''s]', N'OBJECT'", gosmotest.Fail(serverErrors(invalid("inner", "a"), incomplete)))
	f.On("N'[o].[it''s]', N'OBJECT'", gosmotest.Fail(serverErrors(invalid("it's", "b"), invalid("it's", "a"), invalid("it's", "b"), incomplete)))
	f.On("N'[Db]', N'DATABASE_DDL_TRIGGER'", gosmotest.Fail(serverErrors(invalid("Db", "c"), incomplete)))
	got, err := find(f)
	want := map[string][]string{"[o].[it's]": {"Invalid column name 'a'.", "Invalid column name 'b'."}, "[Db]": {"Invalid column name 'c'."}}
	if err != nil || !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("%q, %v", got, err)
	}

	// Only missing objects: there is nothing to ask for.
	f = gosmotest.New(t)
	f.On("CROSS APPLY", gosmotest.Fail(serverErrors(mssql.Error{Number: 208, Class: 16, ProcName: "v"}, incomplete)))
	if got, err := find(f); err != nil || len(got) > 0 {
		t.Errorf("%q, %v", got, err)
	}

	// What ends the query is not taken for an answer, behind others too.
	lost := errors.New("connection lost")
	for _, err := range []error{lost, serverErrors(mssql.Error{Number: 229, Class: 14}), serverErrors(invalid("v", "a"), incomplete, mssql.Error{Number: 1205, Class: 13}),
		serverErrors(invalid("v", "a"), incomplete, mssql.Error{Number: 1222, Class: 16}), serverErrors(mssql.Error{Number: 102, Class: 15})} {
		f := gosmotest.New(t)
		f.On("CROSS APPLY", gosmotest.Fail(err))
		if got, err := find(f); err == nil || got != nil {
			t.Errorf("%q, %v", got, err)
		}
	}
}

// The catalog does not have these names, and nothing else with so many parts is one.
func TestNamesOfOtherDatabases(t *testing.T) {
	r := &reader{m: &model.Model{}}
	body := `EXEC @r = master..xp_cmdshell 'x'; SELECT T.x.value('.', 'int'), dbo.T.a, z.DBO.fn(1), master.sys.databases.name, dbo.T.x.query('a') FROM [a b].SYS.objects, s.master.information_schema.TABLES, srv.m..v, sys.objects
		CROSS APPLY dbo.T.x.nodes('/a') n (c) CROSS APPLY t.x.nodes('/a') m (c); INSERT tempdb..#t SELECT 1 FROM other.sch.v; SELECT 'a.sys.b' /* a.sys.c */`
	var got []string
	for _, n := range module.Names(body, true) {
		if d, ok := r.ofOtherDatabase(n); ok {
			got = append(got, model.JoinName(d.server, d.database, d.schema, d.name))
		}
	}
	want := []string{"[].[master].[].[xp_cmdshell]", "[].[z].[DBO].[fn]", "[].[a b].[SYS].[objects]", "[s].[master].[information_schema].[TABLES]", "[srv].[m].[].[v]"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	m := &sqlModule{schema: "o"}
	for before, want := range map[string]string{"EXEC": "[d]|[].[x]", "FROM": "[d]|[dbo].[x]"} {
		n, ok := r.unresolved(m, dependency{database: "d", name: "x"}, []module.NameUse{{Parts: []string{"d", "", "x"}, Before: before}})
		if !ok || len(n.Unresolved) != 1 || n.Unresolved[0].Name != want {
			t.Errorf("%s: %+v", before, n)
		}
	}
}
