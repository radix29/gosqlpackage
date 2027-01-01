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
		if s, ok := b.predicate("ADD", x); ok {
			predicates = append(predicates, s)
			scripts = append(scripts, x.BodyScript)
		}
	}
	sql := "CREATE SECURITY POLICY " + b.name(p.Name, 2) + strings.Join(predicates, ",") +
		"\n\tWITH (STATE = " + onOff(p.Enabled) + ", SCHEMABINDING = " + onOff(p.IsSchemaBound) + ")"
	if p.NotForReplication {
		sql += " NOT FOR REPLICATION"
	}
	b.add(sql+";", scripts...).AfterRows = true
}

// predicate is the clause that adds or alters one.
func (b *builder) predicate(action string, x model.SecurityPredicate) (string, bool) {
	table, ok := b.owner(x.TargetObject)
	if !ok {
		b.unsupported("a predicate on %s", x.TargetObject)
		return "", false
	}
	kind, operation := b.predicateWords(x)
	return "\n\t" + action + " " + kind + " PREDICATE " + b.expression(x.BodyScript) + " ON " + table + operation, true
}

func (b *builder) predicateWords(x model.SecurityPredicate) (kind, operation string) {
	kind = keyword(b, "predicate type", x.PredicateType, map[model.PredicateType]string{model.FilterPredicate: "FILTER", model.BlockPredicate: "BLOCK"})
	if x.Operation == model.BlockAll {
		return kind, ""
	}
	if x.PredicateType != model.BlockPredicate {
		b.invalid("a filter predicate with operation %d", int(x.Operation))
	}
	return kind, " " + keyword(b, "predicate operation", x.Operation, map[model.PredicateOperation]string{
		model.AfterInsert: "AFTER INSERT", model.AfterUpdate: "AFTER UPDATE", model.BeforeUpdate: "BEFORE UPDATE", model.BeforeDelete: "BEFORE DELETE"})
}
