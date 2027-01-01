package ddl

import (
	"fmt"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// module adds the statement of a view, procedure, function or trigger as its
// author wrote it. All else that the element says is in that text. Extract puts
// the present name into the text of a module that was renamed or moved to another
// schema; a name without a schema is one in dbo.
func (b *builder) module(body model.Script, quotedIdentifiers, ansiNulls bool) *Statement {
	text, ok := b.element.ModuleText()
	if !ok {
		b.unsupported("a module without its whole text")
	}
	own := model.ScriptSettings{QuotedIdentifiers: quotedIdentifiers, AnsiNulls: ansiNulls}
	if body.Settings != nil && *body.Settings != own {
		b.invalid("the settings of its text are %+v, its own %+v", *body.Settings, own)
	}
	s := b.add(text)
	s.Settings = own
	return s
}

func (b *builder) view(v model.SQLView) {
	b.module(v.QueryScript, v.IsQuotedIdentifierOn, v.IsAnsiNullsOn)
}

func (b *builder) procedure(p model.Procedure) {
	b.module(p.BodyScript, p.IsQuotedIdentifierOn, p.IsAnsiNullsOn)
}

func (b *builder) scalarFunction(f model.ScalarFunction) {
	b.module(f.FunctionBody.BodyScript, f.IsQuotedIdentifierOn, f.IsAnsiNullsOn)
}

func (b *builder) inlineFunction(f model.InlineFunction) {
	b.module(f.FunctionBody.BodyScript, f.IsQuotedIdentifierOn, f.IsAnsiNullsOn)
}

func (b *builder) tableFunction(f model.TableFunction) {
	b.module(f.FunctionBody.BodyScript, f.IsQuotedIdentifierOn, f.IsAnsiNullsOn)
}

// trigger is for when the rows are there: loading them through a staging table
// would fire it.
func (b *builder) trigger(t model.Trigger) {
	parent, ok := b.owner(t.Parent)
	if !ok {
		b.unsupported("a trigger on %s", t.Parent)
	}
	b.module(t.BodyScript, t.IsQuotedIdentifierOn, t.IsAnsiNullsOn).AfterRows = true
	name := b.name(t.Name, 2)
	for _, x := range []struct {
		event string
		order model.TriggerOrder
	}{{"INSERT", t.InsertOrderRestriction}, {"UPDATE", t.UpdateOrderRestriction}, {"DELETE", t.DeleteOrderRestriction}} {
		if x.order != model.OrderNone {
			b.add("EXEC sys.sp_settriggerorder " + tsql.QuoteLiteral(name) + ", " + b.order(x.order) + ", N'" + x.event + "';").AfterRows = true
		}
	}
	if t.IsDisabled {
		b.add("DISABLE TRIGGER " + name + " ON " + parent + ";").AfterRows = true
	}
}

func (b *builder) order(o model.TriggerOrder) string {
	return keyword(b, "trigger order", o, map[model.TriggerOrder]string{model.OrderFirst: "N'First'", model.OrderLast: "N'Last'"})
}

// databaseTrigger switches the trigger off at once, and on in a batch marked
// Last. CREATE and sp_settriggerorder fire the triggers that are on; ENABLE and
// DISABLE fire none.
func (b *builder) databaseTrigger(t model.DatabaseTrigger) {
	b.module(t.BodyScript, t.IsQuotedIdentifierOn, t.IsAnsiNullsOn).AfterRows = true
	name := b.name(t.Name, 1)
	b.add("DISABLE TRIGGER " + name + " ON DATABASE;").AfterRows = true
	for _, x := range t.EventType {
		if x.Order != model.OrderNone {
			b.add(eventOrder(name, x.EventType, b.order(x.Order))).AfterRows = true
		}
	}
	if !t.IsDisabled {
		s := b.add("ENABLE TRIGGER " + name + " ON DATABASE;")
		s.AfterRows, s.Last = true, true
	}
}

// eventOrder sets the order of a trigger of the database for an event. The file has the server's number of that. One that the
// server does not know gives NULL, which the procedure refuses.
func eventOrder(name string, event int, order string) string {
	return fmt.Sprintf(`DECLARE @event sysname = (SELECT type_name FROM sys.trigger_event_types WHERE type = %d);
EXEC sys.sp_settriggerorder %s, %s, @event, N'DATABASE';`, event, tsql.QuoteLiteral(name), order)
}
