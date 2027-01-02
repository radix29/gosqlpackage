package ddl

import (
	"maps"
	"slices"
	"strings"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/internal/permission"
	"github.com/radix29/gosqlpackage/dac/model"
)

// differing is the names of the properties and relationships of the element itself that differ, or that have a part that does.
func (c Change) differing() map[string]bool {
	out := map[string]bool{}
	for _, path := range c.Differs {
		name, _, _ := strings.Cut(path, ".")
		out[name] = true
	}
	return out
}

// replacesObject reports whether an alteration of something other than a table, a constraint or an index is a drop and a
// creation: the server has no ALTER for it, or none as long as something rests on it.
func replacesObject(source, target *Generator, c Change) bool {
	d := c.differing()
	switch c.Source.Type {
	case "SqlView", "SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction":
		// ALTER VIEW drops the indexes without a word, and what is bound to a module refuses its ALTER (3729).
		_, resting := target.relations()
		return len(resting[c.Target]) > 0 || len(target.clustered[c.Target]) > 0
	case "SqlDmlTrigger":
		return d["Parent"] // 2110
	case "SqlSynonym", "SqlTableType", "SqlUserDefinedDataType", "SqlXmlSchemaCollection", "SqlSearchProperty":
		return true
	case "SqlRule", "SqlDefault":
		return d["ExpressionScript"]
	case "SqlSequence":
		return d["TypeSpecifier"] || d["StartValue"] && firstValue(c.Source) == ""
	case "SqlSecurityPolicy":
		return d["IsSchemaBound"] || d["NotForReplication"]
	case "SqlUser":
		return d["IsWithoutLogin"] || d["AuthenticationType"] // 33016
	case "SqlFullTextCatalog":
		// It is the default until another is.
		return d["IsDefault"] && !isTrue(c.Source, "IsDefault") && !slices.ContainsFunc(source.elements, func(e *model.Element) bool {
			return e.Type == "SqlFullTextCatalog" && isTrue(e, "IsDefault")
		})
	case "SqlRemoteServiceBinding":
		return d["Service"]
	case "SqlBrokerPriority": // two cannot be for the same conversations, not even for a moment
		return true
	case "SqlPermissionStatement":
		// What was granted by it goes along, and is in the way if it is to stay.
		return !isTrue(c.Source, "IsWithGrantOption") && len(target.grantedBy(c.Target)) > 0 || hasOther(d, "IsWithGrantOption")
	case "SqlPartitionFunction":
		return d["Range"] || d["ParameterType"]
	case "SqlPartitionScheme":
		return !samePartitions(source, target, c)
	}
	return false
}

// alterObject gives the batches that alter what is no table, constraint or index.
func alterObject(source, target *Generator, c Change, isDropped func(*model.Element) bool) ([]Statement, error) {
	b := &builder{Generator: source, element: c.Source, afterRows: source.late[c.Source]}
	d := c.differing()
	// known refuses what else differs, as of something that came with a newer version.
	known := func(names ...string) {
		for _, n := range slices.Sorted(maps.Keys(d)) {
			if !slices.Contains(names, n) {
				b.unsupported("another %s", n)
			}
		}
	}
	switch c.Source.Type {
	case "SqlView", "SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction":
		b.create()
		b.asAlter(0)
	case "SqlDmlTrigger":
		create(b, func(t model.Trigger) { b.alterTrigger(t, c.Target, d) })
	case "SqlDatabaseDdlTrigger":
		create(b, func(t model.DatabaseTrigger) { b.alterDatabaseTrigger(t, c.Target, d) })
	case "SqlSequence":
		known("StartValue", "Increment", "HasNoMinValue", "HasNoMaxValue", "MinValue", "MaxValue", "IsCycling", "IsCached", "CacheSize")
		create(b, func(s model.Sequence) { b.alterSequence(s, c.Target, d) })
	case "SqlRule", "SqlDefault":
		known("BoundTargets")
		b.rebind(target, c, isDropped)
	case "SqlSecurityPolicy":
		known("Predicates", "Enabled")
		create(b, func(p model.SecurityPolicy) { b.alterPolicy(p, c.Target, d) })
	case "SqlExtendedProperty":
		known("Value")
		b.afterRows = true
		create(b, func(p model.ExtendedProperty) {
			if name, levels, ok := b.property(p); ok {
				b.add("EXEC sys.sp_updateextendedproperty @name = "+name+", @value = "+b.expression(p.Value)+levels+";", p.Value)
			}
		})
	case "SqlPermissionStatement":
		known("IsWithGrantOption")
		if isTrue(c.Source, "IsWithGrantOption") {
			b.create()
		} else {
			create(b, b.revokeOption)
		}
	case "SqlUser":
		known("Login", "DefaultSchema", "DefaultLanguage")
		create(b, func(u model.User) { b.alterUser(u, d) })
	case "SqlApplicationRole":
		known("DefaultSchema")
		create(b, func(r model.ApplicationRole) {
			schema := "[dbo]" // which the file leaves out
			if s := r.DefaultSchema.Name(); s != "" {
				schema = b.name(s, 1)
			}
			b.add("ALTER APPLICATION ROLE " + b.name(r.Name, 1) + " WITH DEFAULT_SCHEMA = " + schema + ";")
		})
	case "SqlMessageType":
		known("Authorizer", "ValidationMethod", "XmlSchemaCollection")
		b.authorize(target, c)
		if d["ValidationMethod"] || d["XmlSchemaCollection"] {
			create(b, func(t model.MessageType) { b.add("ALTER MESSAGE TYPE " + b.name(t.Name, 1) + b.validation(t) + ";") })
		}
	case "SqlContract":
		known("Authorizer", "Messages")
		if d["Messages"] { // with its owner
			b.replaceContract(target, c, isDropped)
		} else {
			b.authorize(target, c)
		}
	case "SqlQueue":
		known("IsStatusOn", "IsRetentionOn", "IsPoisonMessageHandlingEnabled", "IsActivationOn", "ActivationProcedure", "MaxQueueReaders", "IsOwner", "IsSelf", "User", "Filegroup")
		create(b, func(q model.Queue) { b.alterQueue(q, d) })
	case "SqlService":
		known("Authorizer", "Queue", "Contracts", "UseDefaultContract")
		b.authorize(target, c)
		if d["Queue"] || d["Contracts"] || d["UseDefaultContract"] {
			create(b, func(s model.Service) { b.alterService(s, c.Target, d) })
		}
	case "SqlRemoteServiceBinding":
		known("Authorizer", "WithUser", "IsAnonymousOn")
		b.authorize(target, c)
		if d["WithUser"] || d["IsAnonymousOn"] {
			create(b, func(r model.RemoteServiceBinding) {
				b.add("ALTER REMOTE SERVICE BINDING " + b.name(r.Name, 1) + b.boundUser(r) + ";")
			})
		}
	case "SqlLogin":
		known("IsDisabled") // the SID cannot be altered, and a new login would lose its rights on the server
		create(b, func(l model.Login) {
			b.add("ALTER LOGIN " + b.name(l.Name, 1) + map[bool]string{true: " DISABLE;", false: " ENABLE;"}[l.IsDisabled]).Master = b.target.Azure
		})
	case "SqlSchema", "SqlRole", "SqlFullTextStopList", "SqlSearchPropertyList":
		known("Authorizer")
		b.authorize(target, c)
	case "SqlFullTextCatalog":
		known("Authorizer", "IsAccentSensitive", "IsDefault")
		b.authorize(target, c)
		create(b, func(x model.FullTextCatalog) {
			alter := "ALTER FULLTEXT CATALOG " + b.name(x.Name, 1)
			if d["IsAccentSensitive"] {
				b.add(alter + " REBUILD WITH ACCENT_SENSITIVITY = " + onOff(x.IsAccentSensitive) + ";")
			}
			if d["IsDefault"] && x.IsDefault {
				b.add(alter + " AS DEFAULT;")
			}
		})
	case "SqlFilegroup":
		known("IsReadOnly")
		create(b, func(f model.Filegroup) {
			b.checkFilegroup(f.Name)
			mode := map[bool]string{true: "READ_ONLY", false: "READ_WRITE"}[f.IsReadOnly]
			s := b.add("ALTER DATABASE CURRENT MODIFY FILEGROUP " + b.name(f.Name, 1) + " " + mode + ";")
			s.AfterRows, s.Last = f.IsReadOnly, f.IsReadOnly
		})
	case "SqlPartitionFunction":
		known("BoundaryValues")
		b.alterPartitions(target, c.Target, isDropped)
	case "SqlPartitionScheme":
		known("Filegroups")
		b.alterScheme(target, c)
	case "SqlDatabaseOptions":
		b.only = d
		b.refuse(d["Annotations"], "another annotation")
		create(b, func(o model.DatabaseOptions) { b.alterOptions(target, o, d, isDropped) })
	case "SqlGenericDatabaseScopedConfigurationOptions":
		known("GenericValueType", "GenericValue", "GenericSecondaryValue")
		b.only = d
		b.create()
	default:
		b.unsupported("to alter an object of this type")
	}
	for i := range b.out {
		b.out[i].Action = Alter
	}
	return b.result("alter")
}

// asAlter makes the batch at i, which creates a module, one that alters it.
func (b *builder) asAlter(i int) {
	if i >= len(b.out) {
		return // it has no text, and that is among the problems
	}
	sql, err := module.Alter(b.out[i].SQL)
	if err != nil {
		b.problems = append(b.problems, err)
	}
	b.out[i].SQL = sql
}

// alterTrigger keeps what does not differ, or is not to count, as it is in the target: ALTER TRIGGER
// takes the order away, but leaves a disabled trigger so.
func (b *builder) alterTrigger(t model.Trigger, target *model.Element, d map[string]bool) {
	was, ok := view[model.Trigger](b, target)
	parent, ok2 := b.owner(t.Parent)
	if !ok || !ok2 {
		return
	}
	name := b.name(t.Name, 2)
	type order struct {
		path, event string
		is, was     model.TriggerOrder
	}
	orders := []order{{"InsertOrderRestriction", "INSERT", t.InsertOrderRestriction, was.InsertOrderRestriction},
		{"UpdateOrderRestriction", "UPDATE", t.UpdateOrderRestriction, was.UpdateOrderRestriction}, {"DeleteOrderRestriction", "DELETE", t.DeleteOrderRestriction, was.DeleteOrderRestriction}}
	state := []string{"IsDisabled"}
	for i, x := range orders {
		state = append(state, x.path)
		if !d[x.path] {
			orders[i].is = x.was
		} else if x.was != model.OrderNone {
			// Early, as another trigger can only be the first once this one is not (15130).
			b.add("EXEC sys.sp_settriggerorder " + tsql.QuoteLiteral(name) + ", N'None', N'" + x.event + "';").AfterRows = false
		}
	}
	text := hasOther(d, state...)
	if text {
		b.module(t.BodyScript, t.IsQuotedIdentifierOn, t.IsAnsiNullsOn).AfterRows = true
		b.asAlter(len(b.out) - 1)
	}
	for _, x := range orders {
		if x.is != model.OrderNone && (text || d[x.path]) {
			b.add("EXEC sys.sp_settriggerorder " + tsql.QuoteLiteral(name) + ", " + b.order(x.is) + ", N'" + x.event + "';").AfterRows = true
		}
	}
	if d["IsDisabled"] {
		b.add(map[bool]string{true: "DISABLE", false: "ENABLE"}[t.IsDisabled] + " TRIGGER " + name + " ON " + parent + ";").AfterRows = true
	}
}

// hasOther reports whether something else than names differs.
func hasOther(d map[string]bool, names ...string) bool {
	for n := range d {
		if !slices.Contains(names, n) {
			return true
		}
	}
	return false
}

// alterDatabaseTrigger has the trigger off while it changes, as it would fire, and on at the end: see databaseTrigger.
func (b *builder) alterDatabaseTrigger(t model.DatabaseTrigger, target *model.Element, d map[string]bool) {
	was, ok := view[model.DatabaseTrigger](b, target)
	if !ok {
		return
	}
	name := b.name(t.Name, 1)
	isDisabled := was.IsDisabled
	if d["IsDisabled"] {
		isDisabled = t.IsDisabled
	}
	text := hasOther(d, "IsDisabled", "EventType")
	if !was.IsDisabled && (isDisabled || text || d["EventType"]) {
		b.add("DISABLE TRIGGER " + name + " ON DATABASE;").AfterRows = true
	}
	events := was.EventType
	if d["EventType"] {
		events = t.EventType
		for _, x := range was.EventType {
			if x.Order != model.OrderNone {
				b.add(eventOrder(name, x.EventType, "N'None'")).AfterRows = false
			}
		}
	}
	if text {
		b.module(t.BodyScript, t.IsQuotedIdentifierOn, t.IsAnsiNullsOn).AfterRows = true
		b.asAlter(len(b.out) - 1)
	}
	for _, x := range events {
		if x.Order != model.OrderNone && (text || d["EventType"]) {
			b.add(eventOrder(name, x.EventType, b.order(x.Order))).AfterRows = true
		}
	}
	if !isDisabled {
		s := b.add("ENABLE TRIGGER " + name + " ON DATABASE;")
		s.AfterRows, s.Last = true, true
	}
}

// rebind takes a rule or default off what has it no longer, and binds it to what has it from now on. What
// only the target has and keeps, such as a table, keeps that too.
func (b *builder) rebind(target *Generator, c Change, isDropped func(*model.Element) bool) {
	b.afterRows = true
	is, was := c.Source.Relationship("BoundTargets"), c.Target.Relationship("BoundTargets")
	in := func(all []model.Entry, name string) bool {
		return slices.ContainsFunc(all, func(n model.Entry) bool { return target.lexicon.key(n.Name()) == target.lexicon.key(name) })
	}
	p := legacyProcedures[c.Target.Type]
	for _, n := range was {
		if in(is, n.Name()) || slices.Contains(keptBindings(b.Generator, target, c.Target, isDropped), n.Name()) {
			continue
		}
		name, err := model.SplitName(n.Name())
		if err != nil || len(name) != 2 && len(name) != 3 {
			b.invalid("the name %q", n.Name())
			continue
		}
		// It can have another one by now, or be gone.
		of := " AND " + p.column + " = OBJECT_ID(" + tsql.QuoteLiteral(b.name(c.Target.Name, 2)) + ")) EXEC " + p.unbind + " " + tsql.QuoteLiteral(model.JoinName(name...))
		if len(name) == 2 {
			b.add("IF EXISTS (SELECT 1 FROM sys.types WHERE user_type_id = TYPE_ID(" + tsql.QuoteLiteral(model.JoinName(name...)) + ")" + of + ", N'futureonly';")
		} else {
			b.add("IF EXISTS (SELECT 1 FROM sys.columns WHERE object_id = OBJECT_ID(" + tsql.QuoteLiteral(model.JoinName(name[:2]...)) + ") AND name = " + tsql.QuoteLiteral(name[2]) + of + ";")
		}
	}
	for _, n := range is {
		if !in(was, n.Name()) {
			b.add(b.bind(c.Source, n.Name()))
		}
	}
}

// keptBindings is what has a rule or default of the target that the source knows nothing of, and that stays.
func keptBindings(source, target *Generator, e *model.Element, isDropped func(*model.Element) bool) (out []string) {
	for _, n := range e.Relationship("BoundTargets") {
		if n.Reference == nil || source.hasLike(target.top(*n.Reference)) || slices.ContainsFunc(target.top(*n.Reference), isDropped) {
			continue
		}
		out = append(out, n.Name())
	}
	return out
}

// hasLike reports whether the model of g has one of elements, of another model.
func (g *Generator) hasLike(elements []*model.Element) bool {
	return slices.ContainsFunc(elements, func(e *model.Element) bool { return g.like(e) != nil })
}

// like is the element of the model of g with the type and name of e, which is of another.
func (g *Generator) like(e *model.Element) *model.Element {
	for _, x := range g.index.Named(e.Name) {
		if x.Type == e.Type && g.isTop[x] {
			return x
		}
	}
	for _, x := range g.elements {
		if x.Type == e.Type && g.lexicon.key(x.Name) == g.lexicon.key(e.Name) {
			return x
		}
	}
	return nil
}

// boundAgain binds again what a replacement took off without a word: the rules and defaults of a type that stay, and a
// rule or default that is replaced itself to what only the target has.
func boundAgain(source, target *Generator, c Change, isDropped func(*model.Element) bool) ([]Statement, error) {
	b := &builder{Generator: source, element: c.Source, afterRows: true}
	switch c.replaces.Type {
	case "SqlRule", "SqlDefault":
		if !c.isOwn() {
			for _, name := range keptBindings(source, target, c.replaces, isDropped) {
				b.add(b.bind(c.Source, name))
			}
		}
	case "SqlUserDefinedDataType":
		for _, d := range target.elements {
			if legacyProcedures[d.Type].bind == "" || isDropped(d) {
				continue
			}
			is := d
			if s := source.like(d); s != nil {
				is = s
			}
			for _, n := range is.Relationship("BoundTargets") {
				if target.lexicon.key(n.Name()) == target.lexicon.key(c.replaces.Name) {
					b.add(b.bind(d, n.Name())).Element = d
				}
			}
		}
	}
	return b.result("create")
}

// alterPolicy changes the predicates in one statement, so that the rows are not open to all meanwhile.
func (b *builder) alterPolicy(p model.SecurityPolicy, target *model.Element, d map[string]bool) {
	b.afterRows = true
	was, ok := view[model.SecurityPolicy](b, target)
	if !ok {
		return
	}
	type key struct {
		model.PredicateType
		model.PredicateOperation
		table string
	}
	of := func(x model.SecurityPredicate) key {
		return key{x.PredicateType, x.Operation, b.lexicon.key(x.TargetObject.Name)}
	}
	var parts []string
	var scripts []model.Script
	if d["Predicates"] {
		there := map[key]model.SecurityPredicate{}
		for _, x := range was.Predicates {
			there[of(x)] = x
		}
		var changed []string
		for _, x := range p.Predicates {
			action := "ADD"
			if y, ok := there[of(x)]; ok {
				delete(there, of(x))
				if x.BodyScript.Text == y.BodyScript.Text {
					continue
				}
				action = "ALTER"
			}
			if s, ok := b.predicate(action, x); ok {
				changed, scripts = append(changed, s), append(scripts, x.BodyScript)
			}
		}
		for _, x := range was.Predicates {
			if _, left := there[of(x)]; left {
				kind, operation := b.predicateWords(x)
				parts = append(parts, "\n\tDROP "+kind+" PREDICATE ON "+b.name(x.TargetObject.Name, 2)+operation)
			}
		}
		parts = append(parts, changed...)
	}
	name := b.name(p.Name, 2)
	if len(parts) > 0 {
		b.add("ALTER SECURITY POLICY "+name+strings.Join(parts, ",")+";", scripts...)
	}
	if d["Enabled"] {
		b.add("ALTER SECURITY POLICY " + name + " WITH (STATE = " + onOff(p.Enabled) + ");")
	}
}

// revokeOption takes the grant option away and leaves the permission: a GRANT without it changes nothing.
func (b *builder) revokeOption(p model.Permission) {
	b.afterRows = true
	class, grantor, ok := b.permissionName(p)
	if !ok {
		return
	}
	name := permission.Name(p.Permission)
	if name == "" {
		b.unsupported("permission %d", p.Permission)
	}
	b.add("REVOKE GRANT OPTION FOR " + name + b.securable(class, p.SecuredObject) + " FROM " + b.name(p.Grantee.Name, 1) + " CASCADE" + grantor + ";")
}

func (b *builder) alterUser(u model.User, d map[string]bool) {
	var options []string
	if d["Login"] {
		if u.Login.Name() == "" {
			b.unsupported("a user whose login is not known")
		} else {
			options = append(options, "LOGIN = "+b.name(u.Login.Name(), 1))
		}
	}
	if d["DefaultSchema"] {
		schema := "[dbo]" // which the file leaves out
		if s := u.DefaultSchema.Name(); s != "" {
			schema = b.name(s, 1)
		}
		options = append(options, "DEFAULT_SCHEMA = "+schema)
	}
	if d["DefaultLanguage"] {
		language := "NONE"
		if u.DefaultLanguage != "" {
			language = tsql.QuoteName(u.DefaultLanguage)
		}
		options = append(options, "DEFAULT_LANGUAGE = "+language)
	}
	if len(options) > 0 {
		b.add("ALTER USER " + b.name(u.Name, 1) + withPlain(options) + ";")
	}
}

// alterOptions writes the options that differ.
func (b *builder) alterOptions(target *Generator, o model.DatabaseOptions, d map[string]bool, isDropped func(*model.Element) bool) {
	if d["Collation"] {
		// The server refuses it while something is bound to the schema (5075).
		if !configurationWord.MatchString(o.Collation) {
			b.invalid("the collation %q", o.Collation)
		}
		b.add("ALTER DATABASE CURRENT COLLATE " + o.Collation + ";")
	}
	if d["IsChangeTrackingOn"] && !o.IsChangeTrackingOn {
		for _, t := range target.elements {
			if t.Type == "SqlTable" && isTrue(t, "IsChangeTrackingOn") && !isDropped(t) && b.like(t) == nil {
				b.unsupported("to end the change tracking that %s, which stays, has", t.Name)
			}
		}
	}
	b.databaseOptions(o)
}
