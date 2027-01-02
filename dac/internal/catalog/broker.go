package catalog

import (
	"database/sql"
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/model"
)

// Objects of Service Broker with a lower number are in every database: the message type and the
// contract DEFAULT, and those of the server's own.
const firstOfBroker = 65536

// defaultOfBroker refers to the message type or the contract DEFAULT.
func defaultOfBroker() model.Entry { return builtIn("DEFAULT") }

// brokerObject adds an object of Service Broker. They have no schema, and each kind has names of its own.
func (r *reader) brokerObject(typ, name string, owner int) (*model.Element, error) {
	e := r.add(typ, model.JoinName(name))
	p, err := r.principal(owner)
	if err != nil {
		return nil, err
	}
	relate(e, "Authorizer", p.entry())
	r.inBodies[thing{r.fold(e.Name), typ}] = true
	return e, nil
}

func (r *reader) messageTypes() error {
	return r.query("message types", `
SELECT m.name, m.principal_id, RTRIM(m.validation), x.schema_id, x.name FROM sys.service_message_types m LEFT JOIN sys.xml_schema_collections x ON x.xml_collection_id = m.xml_collection_id
WHERE m.message_type_id >= 65536 ORDER BY m.message_type_id`, func(scan func(...any) error) error {
		var name, validation string
		var owner int
		var schema sql.NullInt64
		var collection sql.NullString
		if err := scan(&name, &owner, &validation, &schema, &collection); err != nil {
			return err
		}
		e, err := r.brokerObject("SqlMessageType", name, owner)
		if err != nil {
			return err
		}
		method := map[string]model.MessageValidation{"E": model.ValidateEmpty, "X": model.WellFormedXML}[validation]
		if collection.Valid {
			method = model.ValidXML
			relate(e, "XmlSchemaCollection", refer(model.JoinName(r.schemaNames[int(schema.Int64)], collection.String)))
		}
		setInt(e, "ValidationMethod", int(method), 0)
		return nil
	})
}

func (r *reader) contracts() error {
	messages := map[int][]*model.Element{}
	err := r.query("messages of contracts", `
SELECT u.service_contract_id, t.message_type_id, t.name, u.is_sent_by_initiator, u.is_sent_by_target FROM sys.service_contract_message_usages u JOIN sys.service_message_types t ON t.message_type_id = u.message_type_id
WHERE u.service_contract_id >= 65536 ORDER BY u.service_contract_id, u.message_type_id`, func(scan func(...any) error) error {
		var contract, id int
		var name string
		var initiator, target bool
		if err := scan(&contract, &id, &name, &initiator, &target); err != nil {
			return err
		}
		e := &model.Element{Type: "SqlContractMessageSpecifier"}
		sender := model.SentByAny
		switch {
		case !target:
			sender = model.SentByInitiator
		case !initiator:
			sender = model.SentByTarget
		}
		setInt(e, "SentBy", int(sender), 0)
		if id < firstOfBroker {
			set(e, "IsDefault", "True")
			relate(e, "MessageType", defaultOfBroker())
		} else {
			relate(e, "MessageType", refer(model.JoinName(name)))
		}
		messages[contract] = append(messages[contract], e)
		return nil
	})
	if err != nil {
		return err
	}
	return r.query("contracts", "SELECT service_contract_id, name, principal_id FROM sys.service_contracts WHERE service_contract_id >= 65536 ORDER BY service_contract_id", func(scan func(...any) error) error {
		var id, owner int
		var name string
		if err := scan(&id, &name, &owner); err != nil {
			return err
		}
		e, err := r.brokerObject("SqlContract", name, owner)
		if err != nil {
			return err
		}
		relateParts(e, "Messages", messages[id])
		return nil
	})
}

// queueColumns are those of every queue, with their types as Extract has them: the last one is a datetime on the server.
var queueColumns = []struct {
	name, base string
	length     int
	isMax      bool
}{
	{"status", "tinyint", 0, false}, {"priority", "tinyint", 0, false}, {"queuing_order", "bigint", 0, false}, {"conversation_group_id", "uniqueidentifier", 0, false},
	{"conversation_handle", "uniqueidentifier", 0, false}, {"message_sequence_number", "bigint", 0, false}, {"service_name", "nvarchar", 512, false}, {"service_id", "int", 0, false},
	{"service_contract_name", "nvarchar", 256, false}, {"service_contract_id", "int", 0, false}, {"message_type_name", "nvarchar", 256, false}, {"message_type_id", "int", 0, false},
	{"validation", "nchar", 2, false}, {"message_body", "varbinary", 0, true}, {"message_enqueue_time", "date", 0, true},
}

// queues reads them as objects with columns, which a text can name.
func (r *reader) queues() error {
	return r.query("queues", `
SELECT q.object_id, q.schema_id, q.name, q.is_receive_enabled, q.is_retention_enabled, q.is_activation_enabled, ISNULL(q.max_readers, 0), q.is_poison_message_handling_enabled,
	ISNULL(q.execute_as_principal_id, 0), PARSENAME(q.activation_procedure, 2), PARSENAME(q.activation_procedure, 1), p.schema_id, p.name, ISNULL(i.data_space_id, 0)
FROM sys.service_queues q LEFT JOIN sys.objects p ON p.object_id = OBJECT_ID(q.activation_procedure) AND p.type IN ('P', 'PC')
LEFT JOIN sys.internal_tables t ON t.parent_object_id = q.object_id AND t.internal_type_desc = N'QUEUE_MESSAGES' LEFT JOIN sys.indexes i ON i.object_id = t.object_id AND i.index_id = 1
WHERE q.is_ms_shipped = 0 ORDER BY q.object_id`, func(scan func(...any) error) error {
		var id, schema, readers, user, space int
		var name string
		var status, retention, activation, poison bool
		var procedureSchema, procedure, foundName sql.NullString
		var foundSchema sql.NullInt64
		if err := scan(&id, &schema, &name, &status, &retention, &activation, &readers, &poison, &user, &procedureSchema, &procedure, &foundSchema, &foundName, &space); err != nil {
			return err
		}
		o, err := r.object(id, schema, name, queue)
		if err != nil {
			return err
		}
		e := o.Element
		setBool(e, "IsStatusOn", status, true)
		setBool(e, "IsRetentionOn", retention, false)
		setBool(e, "IsPoisonMessageHandlingEnabled", poison, true)
		if procedure.Valid {
			setBool(e, "IsActivationOn", activation, !activation)
			setInt(e, "MaxQueueReaders", readers, -1)
			if foundName.Valid {
				relate(e, "ActivationProcedure", refer(model.JoinName(r.schemaNames[int(foundSchema.Int64)], foundName.String)))
			} else {
				relate(e, "ActivationProcedure", missing(model.JoinName(procedureSchema.String, procedure.String), "SqlProcedure"))
			}
			const owner = -2
			if setBool(e, "IsOwner", user == owner, false); user > 0 {
				p, err := r.principal(user)
				if err != nil {
					return err
				}
				relate(e, "User", p.entry())
			}
		}
		var columns []*model.Element
		for i, c := range queueColumns {
			x := &model.Element{Type: "SqlSimpleColumn", Name: o.path(c.name)}
			typ := &model.Element{Type: "SqlTypeSpecifier"}
			setInt(typ, "Length", c.length, 0)
			setBool(typ, "IsMax", c.isMax, false)
			relate(typ, "Type", builtIn(c.base))
			relateParts(x, "TypeSpecifier", []*model.Element{typ})
			o.columns[i+1] = &column{Element: x, name: c.name, path: x.Name}
			columns = append(columns, x)
		}
		relateParts(e, "Columns", columns)
		if space != 0 && space != r.defaultFilegroup {
			relate(e, "Filegroup", r.filegroup(space))
		}
		return nil
	})
}

func (r *reader) services() error {
	contracts := map[int][]model.Entry{}
	isDefault := map[int]bool{}
	err := r.query("contracts of services", `
SELECT u.service_id, c.service_contract_id, c.name FROM sys.service_contract_usages u JOIN sys.service_contracts c ON c.service_contract_id = u.service_contract_id
WHERE u.service_id >= 65536 ORDER BY u.service_id, u.service_contract_id`, func(scan func(...any) error) error {
		var service, id int
		var name string
		if err := scan(&service, &id, &name); err != nil {
			return err
		}
		if id < firstOfBroker {
			isDefault[service] = true
		} else {
			contracts[service] = append(contracts[service], refer(model.JoinName(name)))
		}
		return nil
	})
	if err != nil {
		return err
	}
	return r.query("services", "SELECT service_id, name, principal_id, service_queue_id FROM sys.services WHERE service_id >= 65536 ORDER BY service_id", func(scan func(...any) error) error {
		var id, owner, queueID int
		var name string
		if err := scan(&id, &name, &owner, &queueID); err != nil {
			return err
		}
		e, err := r.brokerObject("SqlService", name, owner)
		if err != nil {
			return err
		}
		q := r.objects[queueID]
		if q == nil {
			return changed("queue", queueID)
		}
		setBool(e, "UseDefaultContract", isDefault[id], false)
		relate(e, "Contracts", contracts[id]...)
		relate(e, "Queue", refer(q.path()))
		return nil
	})
}

func (r *reader) remoteServiceBindings() error {
	return r.query("remote service bindings", "SELECT name, principal_id, remote_service_name, remote_principal_id, is_anonymous_on FROM sys.remote_service_bindings ORDER BY remote_service_binding_id", func(scan func(...any) error) error {
		var name, service string
		var owner, user int
		var anonymous bool
		if err := scan(&name, &owner, &service, &user, &anonymous); err != nil {
			return err
		}
		e, err := r.brokerObject("SqlRemoteServiceBinding", name, owner)
		if err != nil {
			return err
		}
		p, err := r.principal(user)
		if err != nil {
			return err
		}
		set(e, "Service", service)
		setBool(e, "IsAnonymousOn", anonymous, false)
		relate(e, "WithUser", p.entry())
		return nil
	})
}

func (r *reader) brokerPriorities() error {
	return r.query("broker priorities", `
SELECT p.name, ISNULL(p.service_contract_id, 0), c.name, s.name, ISNULL(p.remote_service_name, N''), p.priority FROM sys.conversation_priorities p
LEFT JOIN sys.service_contracts c ON c.service_contract_id = p.service_contract_id LEFT JOIN sys.services s ON s.service_id = p.local_service_id ORDER BY p.priority_id`, func(scan func(...any) error) error {
		var name, remote string
		var contractID, level int
		var contract, local sql.NullString
		if err := scan(&name, &contractID, &contract, &local, &remote, &level); err != nil {
			return err
		}
		e := r.add("SqlBrokerPriority", model.JoinName(name))
		if remote != "" {
			set(e, "RemoteService", remote)
		}
		setInt(e, "PriorityLevel", level, 5)
		switch {
		case !contract.Valid:
		case contractID < firstOfBroker:
			relate(e, "Contract", defaultOfBroker())
		default:
			relate(e, "Contract", refer(model.JoinName(contract.String)))
		}
		if local.Valid {
			relate(e, "LocalService", refer(model.JoinName(local.String)))
		}
		return nil
	})
}

// routes reads them only if Options has Routes.
func (r *reader) routes() error {
	if !r.o.Routes {
		return nil
	}
	return r.query("routes", `
SELECT name, principal_id, ISNULL(remote_service_name, N''), ISNULL(broker_instance, N''), ISNULL(DATEDIFF(second, GETUTCDATE(), lifetime), 0), ISNULL(address, N''), ISNULL(mirror_address, N'')
FROM sys.routes ORDER BY route_id`, func(scan func(...any) error) error {
		var name, service, broker, address, mirror string
		var owner, lifetime int
		if err := scan(&name, &owner, &service, &broker, &lifetime, &address, &mirror); err != nil {
			return err
		}
		e, err := r.brokerObject("SqlRoute", name, owner)
		if err != nil {
			return err
		}
		for _, p := range [][2]string{{"Service", service}, {"BrokerInstanceIdentifier", broker}, {"Address", address}, {"MirrorAddress", mirror}} {
			if p[1] != "" {
				set(e, p[0], p[1])
			}
		}
		setInt(e, "Lifetime", lifetime, 0)
		return nil
	})
}

// brokerNamed gives the objects of Service Broker that a text names, of which the catalog does not tell.
func (r *reader) brokerNamed(names []module.NameUse, add func(n model.Entry, kind string)) {
	for _, n := range names {
		kind := map[string]string{"SERVICE": "SqlService", "CONTRACT": "SqlContract", "TYPE": "SqlMessageType"}[n.Before]
		if name := model.JoinName(n.Parts...); kind != "" && len(n.Parts) == 1 && r.inBodies[thing{r.fold(name), kind}] {
			add(refer(name), kind)
		}
	}
}

// isOnlyReceived reports whether a module takes messages from a queue but does not SELECT from it: Extract then
// has the queue among what the module depends on, and none of its columns.
func (r *reader) isOnlyReceived(names []module.NameUse, queue string) bool {
	is, verb := false, ""
	for _, n := range names {
		switch word := strings.ToUpper(n.Parts[0]); {
		case len(n.Parts) == 1 && (word == "SELECT" || word == "RECEIVE" || word == "GET"):
			verb = word
		case n.Before == "FROM" && r.same(n.Parts[len(n.Parts)-1], queue):
			if verb == "SELECT" {
				return false
			}
			is = true
		}
	}
	return is
}

// notReceived leaves out the columns that RECEIVE takes from a queue, which Extract does not have.
func notReceived(names []module.NameUse) []module.NameUse {
	receives := false
	return slices.DeleteFunc(slices.Clone(names), func(n module.NameUse) bool {
		switch {
		case n.Before == "FROM":
			receives = false
		case len(n.Parts) == 1 && strings.EqualFold(n.Parts[0], "RECEIVE"):
			receives = true
		}
		return receives && !strings.HasPrefix(n.Parts[0], "@")
	})
}
