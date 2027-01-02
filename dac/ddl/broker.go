package ddl

import (
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

// brokerTypes are those of Service Broker.
var brokerTypes = []string{"SqlMessageType", "SqlContract", "SqlQueue", "SqlService", "SqlRemoteServiceBinding", "SqlBrokerPriority", "SqlRoute"}

func (b *builder) validation(t model.MessageType) string {
	s := " VALIDATION = " + keyword(b, "validation method", t.ValidationMethod, map[model.MessageValidation]string{
		model.ValidateNone: "NONE", model.ValidateEmpty: "EMPTY", model.WellFormedXML: "WELL_FORMED_XML", model.ValidXML: "VALID_XML"})
	if t.ValidationMethod == model.ValidXML != (t.XmlSchemaCollection != nil) {
		b.invalid("the validation method %d and a schema collection that do not belong together", int(t.ValidationMethod))
	} else if t.XmlSchemaCollection != nil {
		s += " WITH SCHEMA COLLECTION " + b.name(t.XmlSchemaCollection.Name, 2)
	}
	return s
}

func (b *builder) messageType(t model.MessageType) {
	b.add("CREATE MESSAGE TYPE " + b.name(t.Name, 1) + b.authorization(t.Authorizer) + b.validation(t) + ";")
}

// validate has message types let go of the schema collection e, or hold it again, as the statements of that.
func (g *Generator) validate(e *model.Element, types []*model.Element, off bool) ([]Statement, error) {
	if len(types) == 0 {
		return nil, nil
	}
	b := &builder{Generator: g, element: e}
	for _, x := range types {
		if t, ok := view[model.MessageType](b, x); ok {
			validation := " VALIDATION = NONE"
			if !off {
				validation = b.validation(t)
			}
			s := b.add("ALTER MESSAGE TYPE " + b.name(t.Name, 1) + validation + ";")
			if off {
				s.Action = Drop // as what it is for
			}
		}
	}
	return b.result("alter")
}

func (b *builder) contract(c model.Contract) {
	var messages []string
	for _, m := range c.Messages {
		messages = append(messages, b.name(m.MessageType.Name, 1)+" SENT BY "+keyword(b, "sender", m.SentBy, map[model.MessageSender]string{
			model.SentByInitiator: "INITIATOR", model.SentByTarget: "TARGET", model.SentByAny: "ANY"}))
	}
	b.add("CREATE CONTRACT " + b.name(c.Name, 1) + b.authorization(c.Authorizer) + " (" + strings.Join(messages, ", ") + ");")
}

// activation is the option ACTIVATION; dropped for a queue that has no procedure, which a new one need not say.
func (b *builder) activation(q model.Queue) string {
	name := q.ActivationProcedure.Name()
	switch {
	case name == "":
		return "ACTIVATION (DROP)"
	case q.ActivationProcedure.Reference == nil: // it was dropped, and the server takes only one that is there
		b.unsupported("the activation procedure %s, which is not there", name)
	}
	var user string
	switch {
	case q.User != nil:
		user = tsql.QuoteLiteral(b.lastName(q.User.Name))
	case q.IsOwner:
		user = "OWNER"
	case q.IsSelf:
		user = "SELF"
	default:
		b.invalid("an activation procedure without a user that runs it")
	}
	readers := 0
	if q.MaxQueueReaders != nil {
		readers = *q.MaxQueueReaders
	}
	return fmt.Sprintf("ACTIVATION (STATUS = %s, PROCEDURE_NAME = %s, MAX_QUEUE_READERS = %d, EXECUTE AS %s)",
		onOff(q.IsActivationOn == nil || *q.IsActivationOn), b.name(name, 2), readers, user)
}

// queue takes messages at once, but has its procedure run only when the rows are there.
func (b *builder) queue(q model.Queue) {
	var options []string
	if !q.IsStatusOn {
		options = append(options, "STATUS = OFF")
	}
	if q.IsRetentionOn {
		options = append(options, "RETENTION = ON")
	}
	if !q.IsPoisonMessageHandlingEnabled {
		options = append(options, "POISON_MESSAGE_HANDLING (STATUS = OFF)")
	}
	on := ""
	if q.Filegroup != nil {
		b.checkFilegroup(q.Filegroup.Name)
		on = " ON " + b.name(q.Filegroup.Name, 1)
	}
	name := b.name(q.Name, 2)
	b.add("CREATE QUEUE " + name + withPlain(options) + on + ";")
	if a := b.activation(q); q.ActivationProcedure.Name() != "" {
		b.add("ALTER QUEUE " + name + " WITH " + a + ";").AfterRows = true
	}
}

// alterQueue changes what differs: each option that is not given stays.
func (b *builder) alterQueue(q model.Queue, d map[string]bool) {
	var options []string
	if d["IsStatusOn"] {
		options = append(options, "STATUS = "+onOff(q.IsStatusOn))
	}
	if d["IsRetentionOn"] {
		options = append(options, "RETENTION = "+onOff(q.IsRetentionOn))
	}
	if d["IsPoisonMessageHandlingEnabled"] {
		options = append(options, "POISON_MESSAGE_HANDLING (STATUS = "+onOff(q.IsPoisonMessageHandlingEnabled)+")")
	}
	name := b.name(q.Name, 2)
	if len(options) > 0 {
		b.add("ALTER QUEUE " + name + withPlain(options) + ";")
	}
	if slices.ContainsFunc([]string{"IsActivationOn", "ActivationProcedure", "MaxQueueReaders", "IsOwner", "IsSelf", "User"}, func(s string) bool { return d[s] }) {
		b.add("ALTER QUEUE " + name + " WITH " + b.activation(q) + ";").AfterRows = true
	}
	if d["Filegroup"] {
		to := "[default]"
		if q.Filegroup != nil {
			b.checkFilegroup(q.Filegroup.Name)
			to = b.name(q.Filegroup.Name, 1)
		}
		b.add("ALTER QUEUE " + name + " MOVE TO " + to + ";")
	}
}

// contractsOf are the contracts of a service as a statement has them.
func (b *builder) contractsOf(s model.Service) []string {
	var out []string
	for _, c := range s.Contracts {
		out = append(out, b.name(c.Name, 1))
	}
	if s.UseDefaultContract {
		out = append(out, "[DEFAULT]")
	}
	return out
}

func (b *builder) service(s model.Service) {
	contracts := ""
	if all := b.contractsOf(s); len(all) > 0 {
		contracts = " (" + strings.Join(all, ", ") + ")"
	}
	b.add("CREATE SERVICE " + b.name(s.Name, 1) + b.authorization(s.Authorizer) + " ON QUEUE " + b.name(s.Queue.Name, 2) + contracts + ";")
}

// alterService keeps the service, which Microsoft's Publish drops for another contract: its conversations would end.
func (b *builder) alterService(s model.Service, target *model.Element, d map[string]bool) {
	was, ok := view[model.Service](b, target)
	if !ok {
		return
	}
	sql := "ALTER SERVICE " + b.name(s.Name, 1)
	if d["Queue"] {
		sql += " ON QUEUE " + b.name(s.Queue.Name, 2)
	}
	if d["Contracts"] || d["UseDefaultContract"] {
		is, had := b.contractsOf(s), b.contractsOf(was)
		has := func(all []string, name string) bool {
			return slices.ContainsFunc(all, func(x string) bool { return b.lexicon.key(x) == b.lexicon.key(name) })
		}
		var parts []string
		for _, c := range is {
			if !has(had, c) {
				parts = append(parts, "ADD CONTRACT "+c)
			}
		}
		for _, c := range had {
			if !has(is, c) {
				parts = append(parts, "DROP CONTRACT "+c)
			}
		}
		sql += " (" + strings.Join(parts, ", ") + ")"
	}
	b.add(sql + ";")
}

func (b *builder) remoteServiceBinding(r model.RemoteServiceBinding) {
	b.add("CREATE REMOTE SERVICE BINDING " + b.name(r.Name, 1) + b.authorization(r.Authorizer) + " TO SERVICE " + tsql.QuoteLiteral(r.Service) + b.boundUser(r) + ";")
}

func (b *builder) boundUser(r model.RemoteServiceBinding) string {
	return " WITH USER = " + b.name(r.WithUser.Name, 1) + ", ANONYMOUS = " + onOff(r.IsAnonymousOn)
}

func (b *builder) brokerPriority(p model.BrokerPriority) {
	contract, local, remote := "ANY", "ANY", "ANY"
	if p.Contract != nil {
		contract = b.name(p.Contract.Name, 1)
	}
	if p.LocalService != nil {
		local = b.name(p.LocalService.Name, 1)
	}
	if p.RemoteService != "" {
		remote = tsql.QuoteLiteral(p.RemoteService)
	}
	b.add(fmt.Sprintf("CREATE BROKER PRIORITY %s FOR CONVERSATION SET (CONTRACT_NAME = %s, LOCAL_SERVICE_NAME = %s, REMOTE_SERVICE_NAME = %s, PRIORITY_LEVEL = %d);",
		b.name(p.Name, 1), contract, local, remote, p.PriorityLevel))
}

// route is only created: as Microsoft's Publish does, one that is there stays as it is (docs/decisions.md).
func (b *builder) route(r model.Route) {
	options := []string{}
	if r.Service != "" {
		options = append(options, "SERVICE_NAME = "+tsql.QuoteLiteral(r.Service))
	}
	if r.BrokerInstanceIdentifier != "" {
		options = append(options, "BROKER_INSTANCE = "+tsql.QuoteLiteral(r.BrokerInstanceIdentifier))
	}
	if r.Lifetime > 0 {
		options = append(options, fmt.Sprintf("LIFETIME = %d", r.Lifetime))
	}
	options = append(options, "ADDRESS = "+tsql.QuoteLiteral(r.Address))
	if r.MirrorAddress != "" {
		options = append(options, "MIRROR_ADDRESS = "+tsql.QuoteLiteral(r.MirrorAddress))
	}
	sql := "CREATE ROUTE " + b.name(r.Name, 1) + b.authorization(r.Authorizer) + withPlain(options) + ";"
	if r.Name == "[AutoCreatedLocal]" { // which every new database has
		sql = "IF NOT EXISTS (SELECT 1 FROM sys.routes WHERE name = N'AutoCreatedLocal') " + sql
	}
	b.add(sql)
}

// replaceContract makes a contract anew with other messages, which the server has no ALTER for. The services that have it let go of it
// meanwhile, and so do not lose their other conversations; those of the contract end ([Work.Alerts]). What goes along with it, but stays, comes back as it was.
func (b *builder) replaceContract(target *Generator, c Change, isDropped func(*model.Element) bool) {
	old := &builder{Generator: target, element: b.element}
	name := old.name(c.Target.Name, 1)
	var before, after []string
	again := func(e *model.Element) {
		x := target.build(e)
		b.problems = append(b.problems, x.problems...)
		for _, s := range x.out {
			after = append(after, s.SQL)
		}
	}
	for _, e := range target.elements {
		if isDropped(e) {
			continue
		}
		refers := func(relationship string) bool {
			return slices.ContainsFunc(e.Relationship(relationship), func(n model.Entry) bool { return slices.Contains(target.targets(relationship, n), c.Target) })
		}
		switch {
		case e.Type == "SqlService" && refers("Contracts"):
			alter := "ALTER SERVICE " + old.name(e.Name, 1)
			before, after = append(before, alter+" (DROP CONTRACT "+name+");"), append(after, alter+" (ADD CONTRACT "+name+");")
		case e.Type == "SqlBrokerPriority" && refers("Contract"):
			before = append(before, "DROP BROKER PRIORITY "+old.name(e.Name, 1)+";")
			again(e)
		case e.Type == "SqlPermissionStatement" && (target.changesOwner(c) || slices.ContainsFunc(target.goesWith(e), isDropped)): // ownerPermissions, or it goes along
		case (e.Type == "SqlPermissionStatement" || e.Type == "SqlExtendedProperty") && slices.Contains(target.On(e), c.Target):
			again(e)
		}
	}
	for _, sql := range append(before, "DROP CONTRACT "+name+";") {
		b.add(sql)
	}
	b.create()
	for _, sql := range after {
		b.add(sql)
	}
	b.problems = append(b.problems, old.problems...)
}

// selectiveIndex writes a selective XML index, or a secondary one on a path of that.
func (b *builder) selectiveIndex(x model.SelectiveXMLIndex) {
	table, ok := b.owner(x.IndexedObject)
	if !ok {
		return
	}
	on := "XML INDEX " + b.quotedLast(x.Name) + " ON " + table + " (" + b.quotedLast(x.Column.Name) + ")"
	options := with(b.indexOptions(indexOptions{fillFactor: x.FillFactor, padded: x.IsPadded, rowLocks: x.DoAllowRowLocks, pageLocks: x.DoAllowPageLocks, recompute: true}))
	if !x.IsPrimary {
		if x.UsingPrimarySelectiveXmlIndex == nil || x.ForPrimaryPromotedPath == nil {
			b.invalid("a secondary selective XML index without its primary one or its path")
			return
		}
		b.add("CREATE " + on + " USING XML INDEX " + b.quotedLast(x.UsingPrimarySelectiveXmlIndex.Name) + " FOR (" + b.quotedLast(x.ForPrimaryPromotedPath.Name) + ")" + options + ";")
		b.disable(table, x.Name, x.IsDisabled)
		return
	}
	namespaces := ""
	if len(x.XmlNamespaces) > 0 {
		var all []string
		for _, n := range x.XmlNamespaces {
			if n.Prefix == "" {
				all = append(all, "DEFAULT "+tsql.QuoteLiteral(n.NamespaceUri))
			} else {
				all = append(all, tsql.QuoteLiteral(n.NamespaceUri)+" AS "+tsql.QuoteName(n.Prefix))
			}
		}
		namespaces = " WITH XMLNAMESPACES (" + strings.Join(all, ", ") + ")"
	}
	var paths []string
	for _, e := range x.PromotedPaths {
		paths = append(paths, b.promotedPath(e))
	}
	b.add("CREATE SELECTIVE " + on + namespaces + " FOR (\n\t" + strings.Join(paths, ",\n\t") + "\n)" + options + ";")
	b.disable(table, x.Name, x.IsDisabled)
}

func (b *builder) promotedPath(e *model.Element) string {
	path, as, single := "", "", false
	switch e.Type {
	case "SqlPromotedNodePathForSqlType":
		p, _ := view[model.PromotedSQLPath](b, e)
		path, as, single = p.NodePath, " AS SQL "+b.dataType(p.Type), p.IsSingleton
	case "SqlPromotedNodePathForXQueryType":
		p, _ := view[model.PromotedXQueryPath](b, e)
		if path, single = p.NodePath, p.IsSingleton; p.Type != "" {
			as = " AS XQUERY " + tsql.QuoteLiteral(p.Type)
		}
		if p.MaxLength > 0 {
			as += fmt.Sprintf(" MAXLENGTH(%d)", p.MaxLength)
		}
	default:
		b.unsupported("a path of type %s", e.Type)
	}
	if single {
		as += " SINGLETON"
	}
	return b.quotedLast(e.Name) + " = " + tsql.QuoteLiteral(path) + as
}

// sensitivity are the properties of a column that are its classification.
var sensitivity = []string{"SensitivityLabel", "SensitivityLabelId", "SensitivityInformationType", "SensitivityInformationTypeId", "SensitivityRank"}

func isClassified(column *model.Element) bool {
	return slices.ContainsFunc(sensitivity, func(p string) bool { return column.Property(p) != nil })
}

// classify adds the classification of a column, which takes the place of one that is there, or takes that away.
func (b *builder) classify(table string, c model.Column) {
	name := table + "." + b.quotedLast(c.Name)
	if !isClassified(c.Element) {
		b.add("DROP SENSITIVITY CLASSIFICATION FROM " + name + ";")
		return
	}
	b.since(15, "2019", "the sensitivity classification of "+b.quotedLast(c.Name))
	var options []string
	for _, x := range [][2]string{{"LABEL", c.SensitivityLabel}, {"LABEL_ID", c.SensitivityLabelId}, {"INFORMATION_TYPE", c.SensitivityInformationType}, {"INFORMATION_TYPE_ID", c.SensitivityInformationTypeId}} {
		if x[1] != "" {
			options = append(options, x[0]+" = "+tsql.QuoteLiteral(x[1]))
		}
	}
	if c.SensitivityRank != nil {
		options = append(options, "RANK = "+keyword(b, "sensitivity rank", *c.SensitivityRank, map[int]string{0: "NONE", 10: "LOW", 20: "MEDIUM", 30: "HIGH", 40: "CRITICAL"}))
	}
	b.add("ADD SENSITIVITY CLASSIFICATION TO " + name + with(options) + ";")
}

// classifyAll adds those of new columns.
func (b *builder) classifyAll(table string, columns []*model.Element) {
	for _, e := range columns {
		if e.Type != "SqlSimpleColumn" || !isClassified(e) {
			continue
		}
		if c, ok := view[model.Column](b, e); ok {
			b.classify(table, c)
		}
	}
}
