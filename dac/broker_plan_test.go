package dac

import (
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/model"
)

// A route is created where there is none of its name, and is left alone otherwise, as by Microsoft's Publish.
func TestPlanRoutes(t *testing.T) {
	const file = "projects/broker"
	set := func(m *model.Model, name, property, value string) *model.Model {
		for _, e := range m.Elements {
			if e.Type == "SqlRoute" && e.Name == name {
				e.Property(property).Value = value
			}
		}
		return m
	}
	for _, c := range []struct {
		name           string
		source, target *model.Model
		want, kept     string
	}{
		{"missing", modelOf(t, file), without(t, file, "[local]"), "CREATE ROUTE [local] AUTHORIZATION [dbo] WITH ADDRESS = N'LOCAL';\nGRANT ALTER ON ROUTE::[local] TO [partner];", ""},
		{"with another address", modelOf(t, file), set(modelOf(t, file), "[full]", "Address", "TCP://else:1"), "", ""},
		{"only in the target, with what is on them", without(t, file, "SqlRoute", ".Route]"), modelOf(t, file), "", ""},
		{"without its permission and property", modelOf(t, file), without(t, file, ".Route]", "SqlExtendedProperty [SqlRoute]"), "GRANT ALTER ON ROUTE::[local] TO [partner];\n" +
			"EXEC sys.sp_addextendedproperty @name = N'p', @value = N'route', @level0type = N'ROUTE', @level0name = N'full';", ""},
		{"whose owner goes", without(t, file, "SqlRoute", ".Route]", "[partner]", "[rsb]", "[AsUser]", "[//p", "[bp]"), without(t, file, "[rsb]", "[AsUser]", "[//p", "[bp]"), "", "SqlUser [partner]: SqlRoute [full] stays, which needs it"},
	} {
		o := DefaultPublishOptions()
		dropAll(&o)
		p, err := NewPlan(t.Context(), c.source, c.target, o)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		var kept []string
		for _, k := range p.Kept {
			kept = append(kept, k.String())
		}
		if got := statementsOf(p); got != c.want || strings.Join(kept, "\n") != c.kept {
			t.Errorf("%s:\n got %s\nwant %s\nkept %s\nwant %s", c.name, got, c.want, strings.Join(kept, "\n"), c.kept)
		}
	}

	// Every new database has this one.
	m := modelOf(t, file)
	i := slices.IndexFunc(m.Elements, func(e *model.Element) bool { return e.Name == "[local]" && e.Type == "SqlRoute" })
	m.Elements[i].Name = "[AutoCreatedLocal]"
	m.Elements = slices.DeleteFunc(m.Elements, func(e *model.Element) bool { return strings.Contains(e.Name, ".Route]") })
	p, err := NewPlan(t.Context(), m, without(t, file, "[local]"), DefaultPublishOptions())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := statementsOf(p), "IF NOT EXISTS (SELECT 1 FROM sys.routes WHERE name = N'AutoCreatedLocal') CREATE ROUTE [AutoCreatedLocal] AUTHORIZATION [dbo] WITH ADDRESS = N'LOCAL';"; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

// What EXECUTE AS SELF means is known only to who publishes: dbo, as Microsoft's takes it.
func TestPlanQueueAsSelf(t *testing.T) {
	target := modelOf(t, "projects/broker")
	q := target.Index().Named("[dbo].[AsSelf]")[0]
	q.Properties = slices.DeleteFunc(q.Properties, func(p model.Property) bool { return p.Name == "IsSelf" })
	user := &model.Reference{Name: "[dbo]", External: "BuiltIns"}
	q.Relationships = append(q.Relationships, model.Relationship{Name: "User", Entries: []model.Entry{{Reference: user}}})
	plan := func() string {
		p, err := NewPlan(t.Context(), modelOf(t, "projects/broker"), target, DefaultPublishOptions())
		if err != nil {
			t.Fatal(err)
		}
		return statementsOf(p)
	}
	if got := plan(); got != "" {
		t.Errorf("for dbo: %s", got)
	}
	user.Name, user.External = "[partner]", ""
	if got := plan(); !strings.Contains(got, "EXECUTE AS SELF") {
		t.Errorf("for another: %s", got)
	}
}

// The server ends the conversations of a contract, a service or a queue that goes without a word.
func TestPlanAlertsOfConversations(t *testing.T) {
	alerts := func(source *model.Model) string {
		o := DefaultPublishOptions()
		dropAll(&o)
		p, err := NewPlan(t.Context(), source, modelOf(t, "projects/broker"), o)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range p.Alerts {
			out = append(out, string(a.Kind)+" "+a.Message)
		}
		slices.Sort(out)
		if err := p.Report(io.Discard); err != nil {
			t.Error(err)
		}
		return strings.Join(out, "\n")
	}
	m := modelOf(t, "projects/broker")
	c := m.Index().Named("[//p/c]")[0]
	for i := range c.Relationships {
		if r := &c.Relationships[i]; r.Name == "Messages" {
			r.Entries = r.Entries[:1]
		}
	}
	if got, want := alerts(m), "DataIssue The contract [//p/c] is made anew for other messages, and its conversations end, with the messages that wait."; got != want {
		t.Errorf("another message: %s", got)
	}
	got := alerts(without(t, "projects/broker", "SqlService", "SqlBrokerPriority", "[Grant.Send.Service]", "SqlQueue [dbo].[Plain]"))
	if want := "DataIssue The queue [dbo].[Plain] is dropped, and its conversations end, with the messages that wait.\n" +
		"DataIssue The service [//p/bare] is dropped, and its conversations end, with the messages that wait.\n" +
		"DataIssue The service [//p/s] is dropped, and its conversations end, with the messages that wait."; got != want {
		t.Errorf("dropped:\n%s", got)
	}
}
