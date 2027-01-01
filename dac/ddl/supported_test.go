package ddl

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/model"
)

// A login of Azure SQL Database is made in master, by a batch that has nothing else.
func TestLoginInAzure(t *testing.T) {
	m := corpusModel(t, "17/schema")
	e := slices.DeleteFunc(m.Index().Named("[gosmo_dac_login]"), func(e *model.Element) bool { return e.Type != "SqlLogin" })
	e[0].Properties = []model.Property{{Name: "Password", Value: "a'b"}, {Name: "IsDisabled", Value: "True"}}
	out, err := New(m, model.Platform{Azure: true}).Create(e[0])
	if err != nil || len(out) != 1 {
		t.Fatal(out, err)
	}
	want := `IF NOT EXISTS (SELECT 1 FROM sys.sql_logins WHERE name = N'gosmo_dac_login')
BEGIN
	EXEC (N'CREATE LOGIN [gosmo_dac_login] WITH PASSWORD = N''a''''b'';');
	EXEC (N'ALTER LOGIN [gosmo_dac_login] DISABLE;');
END;`
	if out[0].SQL != want || !out[0].Master || !out[0].Secret {
		t.Errorf("%+v", out[0])
	}
}

// What needs a refused object is refused with it, a procedure that reads one is not, and
// CreateAll takes all the rest.
func TestSupported(t *testing.T) {
	m := corpusModel(t, "17/schema")
	g := New(m, model.Platform{Major: 17})
	kept, refused := g.Supported(m.Elements, nil)
	if len(refused) > 0 || len(kept) != len(m.Elements) {
		t.Fatalf("all of it is supported: %v", refused)
	}
	bad := map[*model.Element]error{}
	for _, e := range m.Elements {
		if e.Name == "[sales].[Customer]" && e.Type == "SqlTable" {
			bad[e] = errors.New("a reason")
		}
	}
	kept, refused = g.Supported(m.Elements, bad)
	if len(kept)+len(refused) != len(m.Elements) {
		t.Errorf("%d kept, %d refused, of %d", len(kept), len(refused), len(m.Elements))
	}
	var names []string
	for _, r := range refused {
		names = append(names, r.String())
	}
	all := strings.Join(names, "\n")
	for _, want := range []string{"SqlTable [sales].[Customer]: a reason", "SqlPrimaryKeyConstraint [sales].[PK_Customer]: not supported: it needs SqlTable [sales].[Customer]",
		"SqlForeignKeyConstraint [sales].[FK_Order_Customer]: ", "SqlPermissionStatement [Grant.Select.Object].[app_role].[app_owner].[sales].[Customer]: "} {
		if !strings.Contains(all, want) {
			t.Errorf("not refused: %s", want)
		}
	}
	if strings.Contains(all, "SqlTable [sales].[Order]") || strings.Contains(all, "SqlProcedure") || strings.Contains(all, "SqlSchema") {
		t.Errorf("refused too much")
	}
	if _, err := g.CreateAll(kept); err != nil {
		t.Error(err)
	}
	t.Logf("\n%s", all)
}
