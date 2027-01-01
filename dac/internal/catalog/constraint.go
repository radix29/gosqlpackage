package catalog

import (
	"database/sql"
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// nameConstraint gives a constraint of o its name. One that the server made up is in a note
// that is tied to the element to, and is the name too of a constraint that is disabled, as
// NOCHECK needs one.
func (r *reader) nameConstraint(e *model.Element, o *object, name string, systemNamed, disabled bool, to *model.Element) {
	name = model.JoinName(o.schema, name)
	if !systemNamed || disabled {
		e.Name = name
	}
	if systemNamed {
		r.annotate(e, annInlineConstraint, name, to)
		r.unnamed[name] = e
	}
}

// turnNote puts the note of a key that is on the key and tied to its table on the table, and
// ties it to the key. Extract has it on the one of the two that comes first by name, when the key
// has one.
func (r *reader) turnNote(key, table *model.Element) {
	if strings.ToLower(key.Name) < strings.ToLower(table.Name) {
		return
	}
	i := slices.IndexFunc(key.Annotations, func(a *model.Annotation) bool { return a.Type == annInlineConstraint })
	if i < 0 {
		return
	}
	a := key.Annotations[i]
	key.Annotations = slices.Delete(key.Annotations, i, i+1)
	table.Attached = slices.DeleteFunc(table.Attached, func(id int) bool { return id == a.ID })
	table.Annotations = append(table.Annotations, a)
	key.Attached = append(key.Attached, a.ID)
}

// noteInline notes that a constraint with a name of its own is written inside its table, as Extract does for a
// key or a default of one in memory. to is the table, or the column of the default.
func (r *reader) noteInline(constraint, to *model.Element) {
	first, second := constraint, to
	if strings.ToLower(to.Name) < strings.ToLower(constraint.Name) {
		first, second = to, constraint
	}
	r.annotate(first, annInlineConstraint, "", second)
}

func notTrusted(e *model.Element) {
	e.Annotations = append(e.Annotations, &model.Annotation{Type: annNotTrusted})
}

func (r *reader) defaults() error {
	return r.query("default constraints", `
SELECT d.object_id, d.parent_object_id, d.parent_column_id, d.name, d.is_system_named, d.definition FROM sys.default_constraints d ORDER BY d.parent_object_id, d.object_id`,
		func(scan func(...any) error) error {
			var constraint, parent, id int
			var name string
			var systemNamed bool
			var text sql.NullString
			if err := scan(&constraint, &parent, &id, &name, &systemNamed, &text); err != nil {
				return err
			}
			o := r.objects[parent]
			if o == nil || o.kind == tableFunction {
				return nil
			}
			c := o.columns[id]
			if c == nil || c.Element == nil {
				return changed("column", id)
			}
			sql, err := definition(text, name)
			if err != nil {
				return err
			}
			var e *model.Element
			if o.kind == tableType { // the note is on the column, the other way round
				e = &model.Element{Type: "SqlTableTypeDefaultConstraint"}
				o.defaults = append(o.defaults, e)
				r.annotate(c.Element, annInlineConstraint, model.JoinName(o.schema, name), e)
			} else {
				e = r.add("SqlDefaultConstraint", "")
				r.nameConstraint(e, o, name, systemNamed, false, c.Element)
				if o.inMemory && !systemNamed {
					r.noteInline(e, c.Element)
				}
				relate(e, "DefiningTable", refer(o.path()))
			}
			setScript(e, "DefaultExpressionScript", sql)
			if o.kind == table {
				r.dependOn(e, "ExpressionDependencies", dependent{ofObject, constraint, 0})
			}
			relateColumns(e, "ForColumn", []*column{c})
			return nil
		})
}

func (r *reader) checks() error {
	return r.query("check constraints", `
SELECT c.object_id, c.parent_object_id, c.name, c.is_system_named, c.definition, c.is_disabled, c.is_not_for_replication, c.is_not_trusted
FROM sys.check_constraints c ORDER BY c.parent_object_id, c.object_id`, func(scan func(...any) error) error {
		var constraint, parent int
		var name string
		var text sql.NullString
		var systemNamed, disabled, notForReplication, untrusted bool
		if err := scan(&constraint, &parent, &name, &systemNamed, &text, &disabled, &notForReplication, &untrusted); err != nil {
			return err
		}
		o := r.objects[parent]
		if o == nil || o.kind == tableFunction {
			return nil
		}
		sql, err := definition(text, name)
		if err != nil {
			return err
		}
		// The server puts it in parentheses, which Extract takes off.
		if s, ok := strings.CutPrefix(sql, "("); ok {
			sql = strings.TrimSuffix(s, ")")
		}
		if o.kind == tableType {
			e := &model.Element{Type: "SqlTableTypeCheckConstraint"}
			o.check = append(o.check, e)
			e.Annotations = append(e.Annotations, &model.Annotation{Type: annInlineConstraint, Name: model.JoinName(o.schema, name)})
			setScript(e, "CheckExpressionScript", sql)
			return nil
		}
		e := r.add("SqlCheckConstraint", "")
		r.nameConstraint(e, o, name, systemNamed, disabled, o.Element)
		setScript(e, "CheckExpressionScript", sql)
		r.dependOn(e, "CheckExpressionDependencies", dependent{ofObject, constraint, 0})
		setBool(e, "IsDisabled", disabled, false)
		setBool(e, "IsNotForReplication", notForReplication, false)
		relate(e, "DefiningTable", refer(o.path()))
		if untrusted {
			notTrusted(e)
		}
		return nil
	})
}

func (r *reader) foreignKeys() error {
	from, to := map[int][]*column{}, map[int][]*column{}
	err := r.query("columns of foreign keys", `
SELECT constraint_object_id, parent_object_id, parent_column_id, referenced_object_id, referenced_column_id
FROM sys.foreign_key_columns ORDER BY constraint_object_id, constraint_column_id`, func(scan func(...any) error) error {
		var id, parent, column, referenced, referencedColumn int
		if err := scan(&id, &parent, &column, &referenced, &referencedColumn); err != nil {
			return err
		}
		o, target := r.objects[parent], r.objects[referenced]
		if o == nil {
			return nil
		}
		if target == nil {
			return changed("table", referenced)
		}
		c, f := o.columns[column], target.columns[referencedColumn]
		if c == nil || f == nil {
			return changed("column of the foreign key", id)
		}
		from[id], to[id] = append(from[id], c), append(to[id], f)
		return nil
	})
	if err != nil {
		return err
	}
	return r.query("foreign keys", `
SELECT f.object_id, f.parent_object_id, f.referenced_object_id, f.name, f.is_system_named, f.is_disabled, f.is_not_for_replication, f.is_not_trusted,
	f.delete_referential_action, f.update_referential_action
FROM sys.foreign_keys f ORDER BY f.object_id`, func(scan func(...any) error) error {
		var id, parent, referenced, onDelete, onUpdate int
		var name string
		var systemNamed, disabled, notForReplication, untrusted bool
		if err := scan(&id, &parent, &referenced, &name, &systemNamed, &disabled, &notForReplication, &untrusted, &onDelete, &onUpdate); err != nil {
			return err
		}
		o, target := r.objects[parent], r.objects[referenced]
		if o == nil {
			return nil
		}
		if target == nil {
			return changed("table", referenced)
		}
		e := r.add("SqlForeignKeyConstraint", "")
		r.nameConstraint(e, o, name, systemNamed, disabled, o.Element)
		setInt(e, "OnDeleteAction", onDelete, 0)
		setInt(e, "OnUpdateAction", onUpdate, 0)
		setBool(e, "IsDisabled", disabled, false)
		setBool(e, "IsNotForReplication", notForReplication, false)
		relateColumns(e, "Columns", from[id])
		relate(e, "DefiningTable", refer(o.path()))
		relateColumns(e, "ForeignColumns", to[id])
		relate(e, "ForeignTable", refer(target.path()))
		if untrusted {
			notTrusted(e)
		}
		return nil
	})
}

func (r *reader) edgeConstraints() error {
	if r.major < 15 {
		return nil
	}
	clauses := map[int][]*model.Element{}
	err := r.query("clauses of edge constraints", `
SELECT object_id, from_object_id, to_object_id FROM sys.edge_constraint_clauses ORDER BY object_id, clause_number`, func(scan func(...any) error) error {
		var id, from, to int
		if err := scan(&id, &from, &to); err != nil {
			return err
		}
		if r.objects[from] == nil || r.objects[to] == nil {
			return changed("table of the edge constraint", id)
		}
		e := &model.Element{Type: "SqlEdgeConstraintClause"}
		relate(e, "FromTable", refer(r.objects[from].path()))
		relate(e, "ToTable", refer(r.objects[to].path()))
		clauses[id] = append(clauses[id], e)
		return nil
	})
	if err != nil {
		return err
	}
	return r.query("edge constraints", `
SELECT object_id, parent_object_id, name, is_system_named, is_disabled, is_not_trusted, delete_referential_action FROM sys.edge_constraints ORDER BY object_id`,
		func(scan func(...any) error) error {
			var id, parent, onDelete int
			var name string
			var systemNamed, disabled, untrusted bool
			if err := scan(&id, &parent, &name, &systemNamed, &disabled, &untrusted, &onDelete); err != nil {
				return err
			}
			o := r.objects[parent]
			if o == nil {
				return nil
			}
			e := r.add("SqlEdgeConstraint", "")
			if systemNamed { // tied to nothing, and without a name also when it is disabled
				r.unnamed[model.JoinName(o.schema, name)] = e
				e.Annotations = append(e.Annotations, &model.Annotation{Type: annInlineConstraint, Name: model.JoinName(o.schema, name)})
			} else {
				e.Name = model.JoinName(o.schema, name)
			}
			setInt(e, "OnDeleteAction", onDelete, 0)
			setBool(e, "IsDisabled", disabled, false)
			relateParts(e, "Clauses", clauses[id])
			relate(e, "DefiningTable", refer(o.path()))
			if untrusted {
				notTrusted(e)
			}
			return nil
		})
}
