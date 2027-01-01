package catalog

import (
	"strings"

	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/model"
)

func (r *reader) securityPolicies() error {
	policies := map[int]*model.Element{}
	err := r.query("security policies", `
SELECT object_id, schema_id, name, is_enabled, is_not_for_replication, is_schema_bound FROM sys.security_policies WHERE is_ms_shipped = 0 ORDER BY object_id`,
		func(scan func(...any) error) error {
			var id, schema int
			var name string
			var enabled, notForReplication, bound bool
			if err := scan(&id, &schema, &name, &enabled, &notForReplication, &bound); err != nil {
				return err
			}
			e := r.add("SqlSecurityPolicy", model.JoinName(r.schemaNames[schema], name))
			setBool(e, "Enabled", enabled, true)
			setBool(e, "NotForReplication", notForReplication, false)
			setBool(e, "IsSchemaBound", bound, true)
			relate(e, "Schema", r.schema(schema))
			policies[id] = e
			return nil
		})
	if err != nil {
		return err
	}
	predicates := map[int][]*model.Element{}
	err = r.query("security predicates", `
SELECT object_id, security_predicate_id, target_object_id, predicate_definition, predicate_type, ISNULL(operation, 0) FROM sys.security_predicates ORDER BY object_id, security_predicate_id`,
		func(scan func(...any) error) error {
			var id, number, target, typ, operation int
			var text string
			if err := scan(&id, &number, &target, &text, &typ, &operation); err != nil {
				return err
			}
			if policies[id] == nil {
				return nil
			}
			o := r.objects[target]
			if o == nil {
				return changed("the table of a predicate, object", target)
			}
			if inner, ok := strings.CutPrefix(text, "("); ok { // the server's own pair
				text = strings.TrimSuffix(inner, ")")
			}
			e := &model.Element{Type: "SqlSecurityPredicate"}
			setScript(e, "BodyScript", text)
			setInt(e, "Operation", operation, 0)
			setInt(e, "PredicateType", typ, 0)
			var to entries
			names := module.Names(text, true)
			for _, d := range r.needs[dependent{ofObject, id, number}] {
				if d.path == "" || d.id == target && d.column == 0 {
					continue
				}
				if err := r.addBound(&to, d); err != nil {
					return err
				}
			}
			// The catalog has nothing of a policy that is not bound to its schema.
			for _, n := range names {
				if n.Call {
					for _, m := range r.modulesRead {
						if len(n.Parts) == 2 && r.same(n.Parts[0], m.schema) && r.same(n.Parts[1], m.name) {
							to.add(refer(m.path()))
						}
					}
					continue
				}
				for _, c := range r.columnsNamed(o, n.Parts[len(n.Parts)-1]) {
					to.add(refer(c.path))
				}
			}
			relate(e, "BodyDependencies", to.all...)
			relate(e, "TargetObject", refer(o.path()))
			predicates[id] = append(predicates[id], e)
			return nil
		})
	for id, parts := range predicates {
		relateParts(policies[id], "Predicates", parts)
	}
	return err
}
