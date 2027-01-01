package dac

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// PublishOptions is what a [Plan] may do. The fields have the names of the properties of
// Microsoft's Publish and Script, and cover what those do, as observed; [DefaultPublishOptions]
// has their defaults.
type PublishOptions struct {
	Compare compare.Options

	// What only the target has is dropped if the option of its type says so, and what it is on
	// is in the source too, or is dropped itself.
	DropObjectsNotInSource            bool // all that no other option is for
	DropConstraintsNotInSource        bool
	DropDmlTriggersNotInSource        bool
	DropExtendedPropertiesNotInSource bool
	DropIndexesNotInSource            bool // full-text indexes too
	DropPermissionsNotInSource        bool
	DropRoleMembersNotInSource        bool
	DropStatisticsNotInSource         bool

	// Names of types of objects, as Microsoft has them (Tables, StoredProcedures), in any case.
	DoNotDropObjectTypes []string // only with DropObjectsNotInSource
	ExcludeObjectTypes   []string // neither created, altered nor dropped, nor what is on them

	ScriptRefreshModule bool // has the server read the modules again that read what changes
	// ScriptDatabaseOptions alters the options of the database and its scoped configurations. Its collation and its
	// compatibility level stay all the same without the other two.
	ScriptDatabaseOptions, ScriptDatabaseCollation, ScriptDatabaseCompatibility bool

	// AllowTableRecreation is to make a table anew, with its rows copied, where the server has no ALTER for it. Without, that is an [ErrRebuild],
	// and so is one whose rows a security policy filters, unless AllowUnsafeRowLevelSecurityDataMovement: it is off as long as that takes.
	AllowTableRecreation, AllowUnsafeRowLevelSecurityDataMovement bool

	// BlockOnPossibleDataLoss has the plan begin with a guard for each table whose rows can lose something: an error if there is any, before
	// anything is changed. Plan.Alerts has them in any case.
	BlockOnPossibleDataLoss bool
	// GenerateSmartDefaults gives the rows that are there a 0, an empty text or the like in a column that is to take no NULL and has no default.
	GenerateSmartDefaults bool

	// LeftOut is that of the [ReadResult] of the target. What one of these is on is not dropped,
	// as that would go with it.
	LeftOut []ddl.Refused
}

// DefaultPublishOptions are the defaults of Microsoft's Publish and Script.
func DefaultPublishOptions() PublishOptions {
	return PublishOptions{Compare: compare.DefaultOptions(), DropConstraintsNotInSource: true, DropDmlTriggersNotInSource: true,
		DropExtendedPropertiesNotInSource: true, DropIndexesNotInSource: true, DropStatisticsNotInSource: true,
		ScriptRefreshModule: true, ScriptDatabaseOptions: true, AllowTableRecreation: true, BlockOnPossibleDataLoss: true}
}

// Plan is what makes a database like a source.
type Plan struct {
	// Changes is what it does: what is created or altered, in the order of the source, and what is
	// dropped, in that of the target. An index, permission or other part that goes with what is
	// dropped is not among them, unless it has a statement of its own.
	Changes    []compare.Change
	Statements []ddl.Statement // in the order in which [ddl.Run] runs them, the guards first
	// Alerts is what to know before it is run: what the rows can lose, tables and clustered indexes that are made anew, and the parts of
	// tables that are dropped without having been asked for by name.
	Alerts []ddl.Alert
	// Restored is what does not differ, but is in the way of a change or goes along with it: it is
	// dropped and created again. What only the target has comes back as it was. Of a table it is
	// only computed columns or the types of others, unless it is in Rebuilt too.
	Restored []*model.Element
	// Rebuilt is the tables of the target that are made anew, with their rows copied.
	Rebuilt []*model.Element
	// Kept is what the options would drop, and why it stays: something that stays needs it, or
	// it has something that is not known here. A table is here whose expressions are left as they are, as only their text
	// differs, and it would have to be made anew for them.
	Kept []ddl.Refused
}

// ErrRebuild is that a table would have to be made anew, which the options do not allow.
var ErrRebuild = errors.New("the table would have to be made anew")

// NewPlan compares two models and plans how to make a database, which target was read from, like
// source. It changes nothing. The model of the target has to have its permissions, whatever the options say of them: some
// changes take them away, and they are put back.
//
// What cannot be done is an error, before anything is planned: to create what
// [ddl.Generator.Create] refuses, or what has the name of something that stays. A table that carries something that is
// not known here is not made anew, nor is a graph table.
func NewPlan(ctx context.Context, source, target *model.Model, o PublishOptions) (*Plan, error) {
	p, err := newPlan(ctx, source, target, o)
	if err != nil {
		return nil, fmt.Errorf("dac: plan: %w", err)
	}
	return p, nil
}

func newPlan(ctx context.Context, source, target *model.Model, o PublishOptions) (*Plan, error) {
	platform, err := target.Platform()
	if err != nil {
		return nil, err
	}
	from, to := ddl.New(source, platform), ddl.New(target, platform)
	if o.Compare.IgnorePermissions {
		from.KeepGrants() // a new user keeps its CONNECT
	}
	w, err := o.work(ctx, source, target, from, to)
	if err != nil {
		return nil, err
	}
	if err := o.taken(w.Changes); err != nil {
		return nil, err
	}
	return w.plan(o)
}

// plan settles what makes way for the changes, and in which order all is done.
func (w *work) plan(o PublishOptions) (*Plan, error) {
	for {
		around := w.Around()
		if err := impossible(w, around.Kept); err != nil {
			return nil, err
		}
		changes := w.Settle(merge(w, around))
		if err := o.rebuilds(w, changes); err != nil {
			return nil, err
		}
		changes = append(changes, w.Refreshes(changes, o.ScriptRefreshModule)...)
		statements, err := ddl.Migrate(w.Source, w.Target, changes)
		if cycle, ok := errors.AsType[*ddl.CycleError](err); ok && replaceIn(w, cycle) {
			continue
		}
		if err != nil {
			return nil, err
		}
		alerts := w.Alerts(changes)
		if o.BlockOnPossibleDataLoss {
			statements = append(w.Guards(alerts), statements...)
		}
		p := w.planOf(around, statements)
		p.Alerts = alerts
		for _, c := range changes {
			if c.Rebuild {
				p.Rebuilt = append(p.Rebuilt, c.Target)
			}
		}
		return p, nil
	}
}

// rebuilds refuses the tables that are not to be made anew.
func (o *PublishOptions) rebuilds(w *work, changes []ddl.Change) error {
	var problems []error
	for _, c := range changes {
		switch {
		case !c.Rebuild:
		case !o.AllowTableRecreation:
			problems = append(problems, fmt.Errorf("%s: %w, and AllowTableRecreation is off", c.Target.Name, ErrRebuild))
		case !o.AllowUnsafeRowLevelSecurityDataMovement:
			for _, e := range w.Target.PoliciesOn(c.Target) {
				problems = append(problems, fmt.Errorf("%s: %w, and AllowUnsafeRowLevelSecurityDataMovement is off: the security policy %s would be too, as long as that takes", c.Target.Name, ErrRebuild, e.Name))
			}
		}
	}
	return errors.Join(problems...)
}

// work is the differences of two models, as far as the options are for them.
type work struct {
	ddl.Work
	differences []compare.Change // of Work.Changes, in the same order
	doubtful    []ddl.Refused    // tables, for what does not change as it may be no difference
}

// planOf is what it comes to.
func (w *work) planOf(around ddl.Around, statements []ddl.Statement) *Plan {
	p := &Plan{Changes: w.differences, Kept: slices.Concat(around.Kept, w.doubtful), Statements: statements}
	for _, e := range around.Drop {
		p.Changes = append(p.Changes, compare.Change{Kind: compare.Drop, Target: e})
	}
	for _, r := range around.Replace {
		if !slices.ContainsFunc(w.Changes, func(c ddl.Change) bool { return c.Target == r.Target }) {
			p.Restored = append(p.Restored, r.Target)
		}
	}
	for _, c := range around.Tables {
		if !slices.ContainsFunc(w.Changes, func(x ddl.Change) bool { return c.Target == x.Target }) {
			p.Restored = append(p.Restored, c.Target)
		}
	}
	return p
}

// merge is all that is to be done.
func merge(w *work, around ddl.Around) []ddl.Change {
	replaced := map[*model.Element]bool{}
	for _, r := range slices.Concat(around.Replace, around.Tables) {
		replaced[r.Target] = true
	}
	var out []ddl.Change
	for _, c := range w.Changes {
		if c.Target == nil || !replaced[c.Target] {
			out = append(out, c)
		}
	}
	out = append(append(out, around.Replace...), around.Tables...)
	for _, e := range around.Drop {
		out = append(out, ddl.Change{Target: e})
	}
	return out
}

// impossible is an error if an alteration is among what cannot be done.
func impossible(w *work, kept []ddl.Refused) error {
	var problems []error
	for _, k := range kept {
		if slices.ContainsFunc(w.Changes, func(c ddl.Change) bool { return c.Target == k.Element }) {
			problems = append(problems, fmt.Errorf("alter %s: %w", k, ddl.ErrUnsupported))
		}
	}
	return errors.Join(problems...)
}

// replaceIn has the alterations of a cycle done by dropping first what is there. It reports
// whether there was one that was not yet.
func replaceIn(w *work, cycle *ddl.CycleError) (found bool) {
	for _, x := range cycle.Changes {
		for i, c := range w.Changes {
			if !x.Refresh && x.Source != nil && x.Target != nil && c.Target == x.Target && !c.Replace && c.Target.Type != "SqlTable" {
				w.Changes[i].Replace, found = true, true
			}
		}
	}
	return found
}

// work is what o makes of the differences. The generators are of the two models.
func (o *PublishOptions) work(ctx context.Context, source, target *model.Model, from, to *ddl.Generator) (*work, error) {
	kept, excluded, err := o.types()
	if err != nil {
		return nil, err
	}
	unknown, whole := unknownOf(target)
	if len(whole) > 0 {
		return nil, &UnsupportedError{Refused: whole, ofDatabase: true}
	}
	diff, err := compare.Compare(ctx, source, target, o.Compare)
	if err != nil {
		return nil, err
	}
	w := &work{Work: ddl.Work{Source: from, Target: to, Pairs: diff.Pairs, Absent: map[*model.Element]bool{}, Refused: unknown, AnyOrder: o.Compare.IgnoreColumnOrder, SmartDefaults: o.GenerateSmartDefaults,
		Wanted: func(e *model.Element) bool { return o.drops(e.Type) && !kept[e.Type] }}}
	for _, c := range diff.Changes {
		if c = o.scripted(c); c.Kind == 0 {
			continue
		}
		switch {
		case c.Kind == compare.Drop:
			if !isIn(to, c.Target, excluded) {
				w.Gone = append(w.Gone, c.Target)
			}
		case !isIn(from, c.Source, excluded):
			w.differences = append(w.differences, c)
		case c.Kind == compare.Create:
			w.Absent[c.Source] = true
		default:
			delete(w.Pairs, c.Target) // should it have to come back, then as it is
		}
	}
	w.differences = append(w.differences, graphIndexes(source, from, w.differences)...)
	all := w.differences
	w.differences = nil
	for _, c := range all {
		if c.Kind != compare.Alter {
			w.differences = append(w.differences, c)
			w.Changes = append(w.Changes, ddl.Change{Source: c.Source, Target: c.Target})
			continue
		}
		change := w.Alteration(c.Source, c.Target, pathsOf(c.Properties))
		if change.Rebuild {
			// Not for what may be no difference.
			certain := slices.DeleteFunc(slices.Clone(c.Properties), func(p compare.PropertyChange) bool { return p.Uncertain != "" })
			if less := w.Alteration(c.Source, c.Target, pathsOf(certain)); !less.Rebuild {
				w.doubtful = append(w.doubtful, ddl.Refused{Element: c.Target, Err: fmt.Errorf("%w for an expression, of which only the text differs", ErrRebuild)})
				if len(certain) == 0 {
					continue
				}
				change, c.Properties = less, certain
			}
		}
		w.differences, w.Changes = append(w.differences, c), append(w.Changes, change)
	}
	for e, on := range leftOutOn(target, o.LeftOut) {
		for _, r := range on {
			unknown[e] = errors.Join(unknown[e], fmt.Errorf("%s, which would go with it", r))
		}
	}
	return w, nil
}

func pathsOf(properties []compare.PropertyChange) (out []string) {
	for _, p := range properties {
		out = append(out, p.Path)
	}
	return out
}

// scripted is c without the options of the database that are left alone, and without a Kind if that is all.
func (o *PublishOptions) scripted(c compare.Change) compare.Change {
	if c.Source == nil {
		return c
	}
	switch c.Source.Type {
	case "SqlGenericDatabaseScopedConfigurationOptions":
		if !o.ScriptDatabaseOptions {
			return compare.Change{}
		}
	case "SqlDatabaseOptions":
		if c.Kind != compare.Alter {
			return c
		}
		c.Properties = slices.DeleteFunc(slices.Clone(c.Properties), func(p compare.PropertyChange) bool {
			return !o.ScriptDatabaseOptions || p.Path == "Collation" && !o.ScriptDatabaseCollation || p.Path == "CompatibilityMode" && !o.ScriptDatabaseCompatibility
		})
		if len(c.Properties) == 0 {
			return compare.Change{}
		}
	}
	return c
}

// graphIndexes is the indexes that the server made for the graph tables among those created. It makes
// others for the new ones, so that they are no difference, but these can have options.
func graphIndexes(source *model.Model, g *ddl.Generator, changes []compare.Change) []compare.Change {
	created := map[*model.Element]bool{}
	for _, c := range changes {
		if c.Kind == compare.Create {
			created[c.Source] = true
		}
	}
	var out []compare.Change
	for _, e := range source.Elements {
		if e.Type == "SqlIndex" && !created[e] && slices.ContainsFunc(g.On(e), func(x *model.Element) bool { return created[x] }) {
			out = append(out, compare.Change{Kind: compare.Create, Source: e})
		}
	}
	return out
}

// taken refuses to create what is there, but was left out of the model of the target.
func (o *PublishOptions) taken(changes []ddl.Change) error {
	var problems []error
	for _, c := range changes {
		for _, r := range o.LeftOut {
			if c.Target == nil && r.Element != nil && r.Element.Name != "" && r.Element.Type == c.Source.Type && strings.EqualFold(r.Element.Name, c.Source.Name) {
				problems = append(problems, fmt.Errorf("create %s: %w, and cannot be compared: %s", c.Source.Name, ddl.ErrInTheWay, r))
			}
		}
	}
	return errors.Join(problems...)
}

// drops reports whether an element of a type goes when only the target has it.
func (o *PublishOptions) drops(typ string) bool {
	switch typ {
	case "SqlPrimaryKeyConstraint", "SqlUniqueConstraint", "SqlForeignKeyConstraint", "SqlCheckConstraint", "SqlDefaultConstraint", "SqlEdgeConstraint":
		return o.DropConstraintsNotInSource
	case "SqlIndex", "SqlColumnStoreIndex", "SqlXmlIndex", "SqlSpatialIndex", "SqlFullTextIndex":
		return o.DropIndexesNotInSource
	case "SqlStatistic":
		return o.DropStatisticsNotInSource
	case "SqlDmlTrigger":
		return o.DropDmlTriggersNotInSource
	case "SqlExtendedProperty":
		return o.DropExtendedPropertiesNotInSource
	case "SqlPermissionStatement":
		return o.DropPermissionsNotInSource
	case "SqlRoleMembership":
		return o.DropRoleMembersNotInSource
	case "SqlLogin", "SqlFilegroup", "SqlDatabaseOptions", "SqlGenericDatabaseScopedConfigurationOptions":
		return false // Microsoft's does not drop these either
	}
	return o.DropObjectsNotInSource
}

// objectTypes has the element types of each name that Microsoft's takes for a type of object.
// Those that we do not create have none.
var objectTypes = func() map[string][]string {
	m := map[string][]string{
		"DatabaseOptions": {"SqlDatabaseOptions", "SqlGenericDatabaseScopedConfigurationOptions"}, "DatabaseRoles": {"SqlRole"}, "DatabaseTriggers": {"SqlDatabaseDdlTrigger"},
		"Defaults": {"SqlDefault"}, "ExtendedProperties": {"SqlExtendedProperty"}, "Filegroups": {"SqlFilegroup"}, "FullTextCatalogs": {"SqlFullTextCatalog"},
		"FullTextStoplists": {"SqlFullTextStopList"}, "Logins": {"SqlLogin"}, "PartitionFunctions": {"SqlPartitionFunction"}, "PartitionSchemes": {"SqlPartitionScheme"},
		"Permissions": {"SqlPermissionStatement"}, "RoleMembership": {"SqlRoleMembership"}, "Rules": {"SqlRule"}, "ScalarValuedFunctions": {"SqlScalarFunction"},
		"SearchPropertyLists": {"SqlSearchPropertyList"}, "SecurityPolicies": {"SqlSecurityPolicy"}, "Sequences": {"SqlSequence"}, "StoredProcedures": {"SqlProcedure"},
		"Synonyms": {"SqlSynonym"}, "Tables": {"SqlTable"}, "TableValuedFunctions": {"SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction"},
		"UserDefinedDataTypes": {"SqlUserDefinedDataType"}, "UserDefinedTableTypes": {"SqlTableType"}, "Users": {"SqlUser"}, "Views": {"SqlView"},
		"XmlSchemaCollections": {"SqlXmlSchemaCollection"},
	}
	for _, name := range []string{"Aggregates", "ApplicationRoles", "Assemblies", "AssemblyFiles", "AsymmetricKeys", "Audits", "BrokerPriorities", "Certificates",
		"ClrUserDefinedTypes", "ColumnEncryptionKeys", "ColumnMasterKeys", "Contracts", "Credentials", "CryptographicProviders", "DatabaseAuditSpecifications",
		"DatabaseEncryptionKeys", "DatabaseScopedCredentials", "DatabaseWorkloadGroups", "Endpoints", "ErrorMessages", "EventNotifications", "EventSessions",
		"ExternalDataSources", "ExternalFileFormats", "ExternalLanguages", "ExternalLibraries", "ExternalModels", "ExternalStreamingJobs", "ExternalStreams",
		"ExternalTables", "Files", "FileTables", "LinkedServerLogins", "LinkedServers", "MasterKeys", "MessageTypes", "Queues", "RemoteServiceBindings", "Routes",
		"ServerAuditSpecifications", "ServerRoleMembership", "ServerRoles", "ServerTriggers", "Services", "Signatures", "SymmetricKeys", "WorkloadClassifiers"} {
		m[name] = nil
	}
	folded := make(map[string][]string, len(m))
	for name, types := range m {
		folded[strings.ToLower(name)] = types
	}
	return folded
}()

// ErrOptions is options that go against each other, or a name that is none.
var ErrOptions = errors.New("not valid options")

// types is the element types that are not to be dropped, and those that are left alone.
func (o *PublishOptions) types() (kept, excluded map[string]bool, err error) {
	set := func(option string, names []string) map[string]bool {
		m := map[string]bool{}
		for _, name := range names {
			types, ok := objectTypes[strings.ToLower(name)]
			if !ok {
				err = errors.Join(err, fmt.Errorf("%w: %s has no type %q", ErrOptions, option, name))
			}
			for _, t := range types {
				m[t] = true
			}
		}
		return m
	}
	kept, excluded = set("DoNotDropObjectTypes", o.DoNotDropObjectTypes), set("ExcludeObjectTypes", o.ExcludeObjectTypes)
	if len(o.DoNotDropObjectTypes) > 0 && !o.DropObjectsNotInSource {
		err = errors.Join(err, fmt.Errorf("%w: DoNotDropObjectTypes is only for DropObjectsNotInSource", ErrOptions))
	}
	for _, x := range []struct {
		typ, option string
		on          bool
	}{
		{"SqlExtendedProperty", "DropExtendedPropertiesNotInSource", o.DropExtendedPropertiesNotInSource},
		{"SqlPermissionStatement", "DropPermissionsNotInSource", o.DropPermissionsNotInSource},
		{"SqlRoleMembership", "DropRoleMembersNotInSource", o.DropRoleMembersNotInSource},
	} {
		if kept[x.typ] && x.on {
			err = errors.Join(err, fmt.Errorf("%w: DoNotDropObjectTypes goes against %s", ErrOptions, x.option))
		}
	}
	return kept, excluded, err
}

// isIn reports whether e is of one of types, or a part of something that is.
func isIn(g *ddl.Generator, e *model.Element, types map[string]bool) bool {
	return types[e.Type] || len(types) > 0 && slices.ContainsFunc(g.On(e), func(x *model.Element) bool { return isIn(g, x, types) })
}

// leftOutOn is, for the elements of m that would take along something that was left out of it,
// what that is.
func leftOutOn(m *model.Model, refused []ddl.Refused) map[*model.Element][]ddl.Refused {
	index := m.Index()
	out := map[*model.Element][]ddl.Refused{}
	isTable := func(e *model.Element) bool { return e.Type == "SqlTable" || e.Type == "SqlView" }
	for _, r := range refused {
		if r.Element == nil {
			continue
		}
		p, err := model.SplitName(r.Element.Name)
		if err != nil || len(p) < 2 {
			continue
		}
		schema := p[0]
		if r.Element.Type == "SqlPermissionStatement" { // [Grant.Select.Object].[grantee].[grantor].[schema]…
			schema = ""
			if len(p) > 3 {
				schema = p[3]
			}
		}
		for _, e := range index.Named(model.JoinName(schema)) {
			if e.Type == "SqlSchema" {
				out[e] = append(out[e], r)
			}
		}
		if r.Element.Type == "SqlDmlTrigger" {
			// It does not say on what it is, but that has the same schema.
			for _, e := range m.Elements {
				if q, err := model.SplitName(e.Name); isTable(e) && err == nil && q[0] == p[0] {
					out[e] = append(out[e], r)
				}
			}
			continue
		}
		for _, e := range index.Named(model.JoinName(p[:2]...)) {
			// A signature has the name of what it is on.
			if isTable(e) || len(p) == 2 && r.Element.Type == "SqlSignature" {
				out[e] = append(out[e], r)
			}
		}
	}
	return out
}
