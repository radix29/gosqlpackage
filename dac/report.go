package dac

import (
	"encoding/xml"
	"fmt"
	"io"
	"slices"

	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

const reportNamespace = "http://schemas.microsoft.com/sqlserver/dac/DeployReport/2012/02"

type reportIssue struct {
	Value string `xml:",attr,omitempty"`
	ID    int    `xml:"Id,attr,omitempty"`
}

type reportAlert struct {
	Name   string        `xml:",attr"`
	Issues []reportIssue `xml:"Issue"`
}

type reportItem struct {
	Value  string        `xml:",attr"`
	Type   string        `xml:",attr"`
	Issues []reportIssue `xml:"Issue"`
}

type reportOperation struct {
	Name  string       `xml:",attr"`
	Items []reportItem `xml:"Item"`
}

// Report writes the plan as a DeployReport, in the form of Microsoft's: what becomes of each object, and the alerts. As there, an
// option of the database that changes is not in it. The texts of the alerts are ours, and so is the name DroppedPart.
func (p *Plan) Report(w io.Writer) error {
	var report struct {
		XMLName    xml.Name `xml:"DeploymentReport"`
		Namespace  string   `xml:"xmlns,attr"`
		Alerts     struct{ Alert []*reportAlert }
		Operations struct{ Operation []*reportOperation }
	}
	report.Namespace = reportNamespace
	issues := map[string][]reportIssue{} // by table
	n := 0
	for _, a := range p.Alerts {
		i := slices.IndexFunc(report.Alerts.Alert, func(x *reportAlert) bool { return x.Name == string(a.Kind) })
		if i < 0 {
			i = len(report.Alerts.Alert)
			report.Alerts.Alert = append(report.Alerts.Alert, &reportAlert{Name: string(a.Kind)})
		}
		x := reportIssue{Value: a.Message}
		switch a.Kind {
		case ddl.DataMotion:
			x.Value = a.Element.Name
		case ddl.CreateClusteredIndex, ddl.DropClusteredIndex:
			x.Value = itemName(a.Element)
			for _, r := range []string{"IndexedObject", "DefiningTable"} {
				if n := a.Element.Relationship(r); len(n) == 1 {
					x.Value += " on " + n[0].Name()
				}
			}
		case ddl.DataIssue:
			n++
			x.ID = n
			if a.Table != nil {
				issues[a.Table.Name] = append(issues[a.Table.Name], reportIssue{ID: n})
			}
		}
		report.Alerts.Alert[i].Issues = append(report.Alerts.Alert[i].Issues, x)
	}

	type done struct {
		operation string
		*model.Element
	}
	seen := map[done]bool{}
	add := func(operation string, item reportItem) {
		i := slices.IndexFunc(report.Operations.Operation, func(x *reportOperation) bool { return x.Name == operation })
		if i < 0 {
			i = len(report.Operations.Operation)
			report.Operations.Operation = append(report.Operations.Operation, &reportOperation{Name: operation})
		}
		report.Operations.Operation[i].Items = append(report.Operations.Operation[i].Items, item)
	}
	for _, r := range p.Renames {
		operation := "Rename"
		if r.NewSchema != "" {
			operation = "MoveSchema"
		}
		add(operation, reportItem{Value: r.To, Type: r.Type})
	}
	rebuilt := map[string]bool{}
	for _, e := range p.Rebuilt {
		rebuilt[e.Name] = true
	}
	for _, s := range p.Statements {
		e := s.Element
		if s.Guard || s.Rename || e.Type == "SqlDatabaseOptions" || e.Type == "SqlGenericDatabaseScopedConfigurationOptions" {
			continue
		}
		operation := map[ddl.Action]string{ddl.Create: "Create", ddl.Alter: "Alter", ddl.Drop: "Drop"}[s.Action]
		switch {
		case slices.Contains(p.Refreshed, e):
			operation = "Refresh"
		case s.Action == ddl.Alter && e.Type == "SqlTable" && rebuilt[e.Name]:
			operation = "TableRebuild"
		}
		if seen[done{operation, e}] {
			continue
		}
		seen[done{operation, e}] = true
		item := reportItem{Value: itemName(e), Type: e.Type}
		if e.Name == "" && s.Action == ddl.Create { // and not if it goes, as observed
			if kind := unnamed[e.Type]; kind != "" {
				item.Value = kind + ": " + item.Value
			}
		}
		if e.Type == "SqlTable" {
			item.Issues = issues[e.Name]
		}
		add(operation, item)
	}

	if _, err := io.WriteString(w, xml.Header); err != nil {
		return fmt.Errorf("dac: report: %w", err)
	}
	x := xml.NewEncoder(w)
	x.Indent("", "  ")
	if err := x.Encode(report); err != nil {
		return fmt.Errorf("dac: report: %w", err)
	}
	return nil
}

// unnamed is what stands before a new constraint without a name.
var unnamed = map[string]string{"SqlCheckConstraint": "Check Constraint", "SqlDefaultConstraint": "Default Constraint", "SqlForeignKeyConstraint": "Foreign Key"}

// itemName is how the report names an object, as Microsoft's does where the file has no name for it, or one that nobody knows.
func itemName(e *model.Element) string {
	to := func(relationship string) string {
		if n := e.Relationship(relationship); len(n) == 1 {
			return n[0].Name()
		}
		return ""
	}
	switch e.Type {
	case "SqlPermissionStatement":
		return "Permission"
	case "SqlRoleMembership":
		return to("Role") + " for " + to("Member")
	case "SqlFullTextIndex":
		return "Full-text Index on " + to("IndexedObject")
	case "SqlExtendedProperty":
		if p, err := model.SplitName(e.Name); err == nil && len(p) > 1 {
			return model.JoinName(p[1:]...)
		}
	}
	if _, inline := e.InlineName(); inline && e.Name == "" {
		return "unnamed constraint on " + to("DefiningTable")
	}
	return e.Name
}
