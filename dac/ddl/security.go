package ddl

import (
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// securityPolicy is for when the rows are there: a block predicate could refuse them,
// and a filter hide them from what checks them.
func (b *builder) securityPolicy(p model.SecurityPolicy) {
	var predicates []string
	var scripts []model.Script
	for _, x := range p.Predicates {
		table, ok := b.owner(x.TargetObject)
		if !ok {
			b.unsupported("a predicate on %s", x.TargetObject)
			continue
		}
		s := "\n\tADD " + keyword(b, "predicate type", x.PredicateType, map[model.PredicateType]string{model.FilterPredicate: "FILTER", model.BlockPredicate: "BLOCK"}) +
			" PREDICATE " + b.expression(x.BodyScript) + " ON " + table
		if x.Operation != model.BlockAll {
			if x.PredicateType != model.BlockPredicate {
				b.invalid("a filter predicate with operation %d", int(x.Operation))
			}
			s += " " + keyword(b, "predicate operation", x.Operation, map[model.PredicateOperation]string{
				model.AfterInsert: "AFTER INSERT", model.AfterUpdate: "AFTER UPDATE", model.BeforeUpdate: "BEFORE UPDATE", model.BeforeDelete: "BEFORE DELETE"})
		}
		predicates = append(predicates, s)
		scripts = append(scripts, x.BodyScript)
	}
	onOff := map[bool]string{true: "ON", false: "OFF"}
	sql := "CREATE SECURITY POLICY " + b.name(p.Name, 2) + strings.Join(predicates, ",") +
		"\n\tWITH (STATE = " + onOff[p.Enabled] + ", SCHEMABINDING = " + onOff[p.IsSchemaBound] + ")"
	if p.NotForReplication {
		sql += " NOT FOR REPLICATION"
	}
	b.add(sql+";", scripts...).AfterRows = true
}
