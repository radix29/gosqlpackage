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

	// Variables is the values of SQLCMD variables: $(Name) in the source stands for its value, in any case of the name. The statements have the
	// values, and the script of the plan the names again.
	Variables map[string]string
	// Refactorings is the rename log of the source ([RefactorLog]), and Deployed the keys of those that the target has in dbo.__RefactorLog.
	Refactorings []Refactoring
	Deployed     []string

	// AllowIncompatiblePlatform is to take a source that is made for a newer version than the target is, as long as it uses nothing of that.
	AllowIncompatiblePlatform bool
	// VerifyCollationCompatibility refuses a source that ignores the case of names for a target that does not.
	VerifyCollationCompatibility bool
	// DeferConstraintChecks creates new checks and foreign keys without a look at the rows that are there, which Plan.Checks is for: a script of
	// the package may have to put the rows right first. Without ScriptNewConstraintValidation there are no such checks, and the server
	// does not trust the constraints, which is no difference then.
	DeferConstraintChecks, ScriptNewConstraintValidation bool
	// RestoreSequenceCurrentValue has a new sequence go on after the value that it had in the source.
	RestoreSequenceCurrentValue bool
	// PerformIndexOperationsOnline creates indexes online, which not every edition takes.
	PerformIndexOperationsOnline bool
	// PopulateFilesOnFileGroups gives a new filegroup a file.
	PopulateFilesOnFileGroups bool

	// LeftOut is that of the [ReadResult] of the target. What one of these is on is not dropped,
	// as that would go with it.
	LeftOut []ddl.Refused
}

// DefaultPublishOptions are the defaults of Microsoft's Publish and Script.
func DefaultPublishOptions() PublishOptions {
	return PublishOptions{Compare: compare.DefaultOptions(), DropConstraintsNotInSource: true, DropDmlTriggersNotInSource: true,
		DropExtendedPropertiesNotInSource: true, DropIndexesNotInSource: true, DropStatisticsNotInSource: true,
		ScriptRefreshModule: true, ScriptDatabaseOptions: true, AllowTableRecreation: true, BlockOnPossibleDataLoss: true,
		VerifyCollationCompatibility: true, ScriptNewConstraintValidation: true, RestoreSequenceCurrentValue: true, PopulateFilesOnFileGroups: true}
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
	// Checks has the server look at the rows for the constraints that it was not to look at: see PublishOptions.DeferConstraintChecks.
	Checks []ddl.Statement
	// Renames is what the rename log does, before all else but the guards, and Skipped what of it cannot be or need not. Both are to be noted in
	// dbo.__RefactorLog: see [Plan.RefactorKeys].
	Renames []Renamed
	Skipped []SkippedRefactoring
	// Refreshed is the modules that do not differ, but that the server reads again.
	Refreshed []*model.Element
	// Triggers is the triggers of the database that are on, and which of them stay so: who switches them off for the plan has to switch those on
	// again. One that was left out of the target's model is not here.
	Triggers []*model.Element
	Stays    map[*model.Element]bool

	source    *model.Model // as it was given
	target    *model.Model // the same, with what was left out of it
	leftOut   []ddl.Refused
	deployed  []string
	platform  model.Platform
	variables map[string]string
	written   map[*model.Element][][2]string // see model.Substitute
}

// RefactorKeys is the keys of the rename log that are done with the plan.
func (p *Plan) RefactorKeys() []string {
	var out []string
	for _, r := range p.Renames {
		out = append(out, r.Key)
	}
	for _, r := range p.Skipped {
		out = append(out, r.Key)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ErrRebuild is that a table would have to be made anew, which the options do not allow.
var ErrRebuild = errors.New("the table would have to be made anew")

// ErrPlatform is that the source is for another version than the target, and ErrCollation that it takes names for the same that the
// target does not.
var (
	ErrPlatform  = errors.New("the source is for another platform than the target")
	ErrCollation = errors.New("the source ignores the case of names, and the target does not")
)

// NewDatabase is the model of a database that is still to be created for source, with its collation, on a server of a platform.
func NewDatabase(source *model.Model, platform model.Platform) *model.Model {
	version := "AzureV12"
	if !platform.Azure {
		version = fmt.Sprint(platform.Major * 10)
	}
	return &model.Model{SchemaVersion: source.SchemaVersion, Provider: "Microsoft.Data.Tools.Schema.Sql.Sql" + version + "DatabaseSchemaProvider",
		CollationLCID: source.CollationLCID, CaseSensitive: source.CaseSensitive}
}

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
	if err := o.compatible(source, target, platform); err != nil {
		return nil, err
	}
	kept, excluded, err := o.types()
	if err != nil {
		return nil, err
	}
	given, was := source, target
	source, written := source.Substitute(o.Variables)
	target = withoutRefactorLog(source, target)
	refused, whole := unknownOf(target)
	if len(whole) > 0 {
		return nil, &UnsupportedError{Refused: whole, ofDatabase: true}
	}
	o.leftOut(target, refused)
	renames, err := o.rename(source, target, platform, excluded, refused)
	if err != nil {
		return nil, err
	}
	if renames.target != nil {
		target = renames.target
	}
	diff, err := compare.Compare(ctx, source, target, o.Compare)
	if err != nil {
		return nil, err
	}
	if renames.target != nil {
		if source, err = renames.settle(&o, diff, source, ddl.New(target, platform), kept, excluded); err != nil {
			return nil, err
		}
	}
	from, to := ddl.New(source, platform), ddl.New(target, platform)
	if o.Compare.IgnorePermissions {
		from.KeepGrants() // a new user keeps its CONNECT
	}
	if !o.PopulateFilesOnFileGroups {
		from.WithoutFiles()
	}
	if o.PerformIndexOperationsOnline {
		from.IndexesOnline()
		to.IndexesOnline()
	}
	w, err := o.work(source, target, from, to, diff, renames, kept, excluded)
	if err != nil {
		return nil, err
	}
	if err := o.taken(w.Changes); err != nil {
		return nil, err
	}
	p, err := w.plan(o)
	if err != nil {
		return nil, err
	}
	p.source, p.platform, p.written, p.variables = given, platform, written, o.Variables
	p.target, p.leftOut, p.deployed = was, o.LeftOut, o.Deployed
	return p, nil
}

// compatible refuses a source for another kind of server, or another kind of names.
func (o *PublishOptions) compatible(source, target *model.Model, platform model.Platform) error {
	from, err := source.Platform()
	if err != nil {
		return err
	}
	name := func(p model.Platform) string {
		if p.Azure {
			return "Azure SQL Database"
		}
		return fmt.Sprintf("version %d of SQL Server", p.Major)
	}
	// Microsoft's takes one for Azure on any SQL Server.
	if !o.AllowIncompatiblePlatform && !from.Azure && (platform.Azure || from.Major > platform.Major) {
		return fmt.Errorf("%w: it is for %s, and the target is of %s", ErrPlatform, name(from), name(platform))
	}
	if o.VerifyCollationCompatibility && !source.CaseSensitive && target.CaseSensitive {
		return ErrCollation
	}
	return nil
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
		checks, err := o.deferChecks(w, changes)
		if err != nil {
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
		var guards []ddl.Statement
		if o.BlockOnPossibleDataLoss {
			guards = w.Guards(alerts)
		}
		if w.renames.way != nil {
			guards = append(guards, w.renames.way.Statements...)
		}
		statements = append(guards, statements...)
		p := w.planOf(around, statements)
		p.Alerts, p.Checks = alerts, checks
		p.Triggers, p.Stays = w.triggers(changes)
		for _, c := range changes {
			if c.Rebuild {
				p.Rebuilt = append(p.Rebuilt, c.Target)
			}
			if c.Refresh {
				p.Refreshed = append(p.Refreshed, c.Source)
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
	target      *model.Model
	differences []compare.Change // of Work.Changes, in the same order
	doubtful    []ddl.Refused    // tables, for what does not change as it may be no difference

	renames  *renames
	shown    []compare.Change // what differs of what made way for the renames
	restored []*model.Element // the rest of that
	paired   map[*model.Element]bool
}

// deferChecks marks the new constraints, on tables that are there, whose rows are looked at later, and gives the statements for that.
func (o *PublishOptions) deferChecks(w *work, changes []ddl.Change) (checks []ddl.Statement, err error) {
	for i, c := range changes {
		if c.Target == nil && c.Source.Type == "SqlSequence" {
			changes[i].Advance = o.RestoreSequenceCurrentValue
		}
		isNew := c.Source != nil && c.Source != c.Target && (c.Target == nil || c.Replace) && !slices.Contains(w.renames.again, c.Source) &&
			slices.ContainsFunc(w.Changes, func(x ddl.Change) bool { return x.Source == c.Source })
		if !o.DeferConstraintChecks || !isNew || !w.Source.CanValidate(c.Source) || !slices.ContainsFunc(w.Source.On(c.Source), func(t *model.Element) bool { return w.paired[t] }) {
			continue
		}
		changes[i].Unchecked = true
		if !o.ScriptNewConstraintValidation {
			continue
		}
		s, err := w.Source.Validation(c.Source)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(checks, func(x ddl.Statement) bool { return x.SQL == s[0].SQL }) {
			checks = append(checks, s...)
		}
	}
	return checks, nil
}

// triggers is the triggers of the database that are on before the changes, and those of them that are on after them too.
func (w *work) triggers(changes []ddl.Change) (on []*model.Element, stays map[*model.Element]bool) {
	stays = map[*model.Element]bool{}
	off := func(e *model.Element) bool {
		p := e.Property("IsDisabled")
		return p != nil && p.Value == "True"
	}
	for _, e := range w.target.Elements {
		if e.Type != "SqlDatabaseDdlTrigger" || off(e) {
			continue
		}
		on = append(on, e)
		if !slices.ContainsFunc(changes, func(c ddl.Change) bool { return c.Target == e && (c.Source == nil || off(c.Source)) }) {
			stays[e] = true
		}
	}
	return on, stays
}

// planOf is what it comes to.
func (w *work) planOf(around ddl.Around, statements []ddl.Statement) *Plan {
	p := &Plan{Changes: slices.Concat(w.differences, w.shown), Restored: slices.Clone(w.restored), Renames: w.renames.done, Skipped: w.renames.skipped, Kept: slices.Concat(around.Kept, w.doubtful), Statements: statements}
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
func (o *PublishOptions) work(source, target *model.Model, from, to *ddl.Generator, diff *compare.Diff, renames *renames, kept, excluded map[string]bool) (*work, error) {
	unknown, _ := unknownOf(target)
	w := &work{target: target, renames: renames, paired: map[*model.Element]bool{}, Work: ddl.Work{Source: from, Target: to, Pairs: diff.Pairs, Absent: map[*model.Element]bool{}, Refused: unknown, AnyOrder: o.Compare.IgnoreColumnOrder, SmartDefaults: o.GenerateSmartDefaults, Former: renames.former,
		Wanted: func(e *model.Element) bool { return o.drops(e.Type) && !kept[e.Type] }}}
	for _, e := range diff.Pairs {
		w.paired[e] = true
	}
	differs := map[*model.Element]bool{}
	for _, c := range diff.Changes {
		if c = o.scripted(c); c.Kind == 0 {
			continue
		}
		if renames.dropped[c.Target] {
			if c.Kind == compare.Alter || renames.gone[c.Target] {
				w.shown, differs[c.Target] = append(w.shown, c), true
			}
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
		differs[c.Target] = true
		if change.Rebuild && renames.columns[c.Target] == nil {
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
	for _, e := range renames.again {
		w.Changes = append(w.Changes, ddl.Change{Source: e})
	}
	if renames.way != nil {
		for _, e := range renames.way.Drop {
			if e := renames.now[e]; !differs[e] {
				w.restored = append(w.restored, e)
			}
		}
	}
	for _, t := range renames.tables() {
		if !differs[t] {
			w.Changes, w.restored = append(w.Changes, w.Alteration(diff.Pairs[t], t, nil)), append(w.restored, t)
		}
	}
	o.leftOut(target, unknown)
	return w, nil
}

// leftOut adds to unknown, what of the target cannot go, what was left out of its model is on.
func (o *PublishOptions) leftOut(target *model.Model, unknown map[*model.Element]error) {
	for e, on := range leftOutOn(target, o.LeftOut) {
		for _, r := range on {
			unknown[e] = errors.Join(unknown[e], fmt.Errorf("%s, which would go with it", r))
		}
	}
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
	case "SqlCheckConstraint", "SqlForeignKeyConstraint":
		if c.Kind == compare.Alter && !o.ScriptNewConstraintValidation && !slices.ContainsFunc(c.Properties, func(p compare.PropertyChange) bool { return p.Path != "IsNotTrusted" }) {
			return compare.Change{}
		}
	case "SqlGenericDatabaseScopedConfigurationOptions":
		if !o.ScriptDatabaseOptions {
			return compare.Change{}
		}
	case "SqlDatabaseOptions":
		if c.Kind != compare.Alter {
			if !o.ScriptDatabaseOptions {
				return compare.Change{}
			}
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
	case "SqlIndex", "SqlColumnStoreIndex", "SqlXmlIndex", "SqlSelectiveXmlIndex", "SqlSpatialIndex", "SqlFullTextIndex":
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
	case "SqlLogin", "SqlFilegroup", "SqlRoute", "SqlDatabaseOptions", "SqlGenericDatabaseScopedConfigurationOptions":
		return false // Microsoft's does not drop these either
	}
	return o.DropObjectsNotInSource
}

// objectTypes has the element types of each name that Microsoft's takes for a type of object.
// Those that we do not create have none.
var objectTypes = func() map[string][]string {
	m := map[string][]string{
		"ApplicationRoles": {"SqlApplicationRole"}, "BrokerPriorities": {"SqlBrokerPriority"}, "Contracts": {"SqlContract"}, "MessageTypes": {"SqlMessageType"},
		"Queues": {"SqlQueue"}, "RemoteServiceBindings": {"SqlRemoteServiceBinding"}, "Routes": {"SqlRoute"}, "Services": {"SqlService"},
		"DatabaseOptions": {"SqlDatabaseOptions", "SqlGenericDatabaseScopedConfigurationOptions"}, "DatabaseRoles": {"SqlRole"}, "DatabaseTriggers": {"SqlDatabaseDdlTrigger"},
		"Defaults": {"SqlDefault"}, "ExtendedProperties": {"SqlExtendedProperty"}, "Filegroups": {"SqlFilegroup"}, "FullTextCatalogs": {"SqlFullTextCatalog"},
		"FullTextStoplists": {"SqlFullTextStopList"}, "Logins": {"SqlLogin"}, "PartitionFunctions": {"SqlPartitionFunction"}, "PartitionSchemes": {"SqlPartitionScheme"},
		"Permissions": {"SqlPermissionStatement"}, "RoleMembership": {"SqlRoleMembership"}, "Rules": {"SqlRule"}, "ScalarValuedFunctions": {"SqlScalarFunction"},
		"SearchPropertyLists": {"SqlSearchPropertyList"}, "SecurityPolicies": {"SqlSecurityPolicy"}, "Sequences": {"SqlSequence"}, "StoredProcedures": {"SqlProcedure"},
		"Synonyms": {"SqlSynonym"}, "Tables": {"SqlTable"}, "TableValuedFunctions": {"SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction"},
		"UserDefinedDataTypes": {"SqlUserDefinedDataType"}, "UserDefinedTableTypes": {"SqlTableType"}, "Users": {"SqlUser"}, "Views": {"SqlView"},
		"XmlSchemaCollections": {"SqlXmlSchemaCollection"},
	}
	for _, name := range []string{"Aggregates", "Assemblies", "AssemblyFiles", "AsymmetricKeys", "Audits", "Certificates",
		"ClrUserDefinedTypes", "ColumnEncryptionKeys", "ColumnMasterKeys", "Credentials", "CryptographicProviders", "DatabaseAuditSpecifications",
		"DatabaseEncryptionKeys", "DatabaseScopedCredentials", "DatabaseWorkloadGroups", "Endpoints", "ErrorMessages", "EventNotifications", "EventSessions",
		"ExternalDataSources", "ExternalFileFormats", "ExternalLanguages", "ExternalLibraries", "ExternalModels", "ExternalStreamingJobs", "ExternalStreams",
		"ExternalTables", "Files", "FileTables", "LinkedServerLogins", "LinkedServers", "MasterKeys",
		"ServerAuditSpecifications", "ServerRoleMembership", "ServerRoles", "ServerTriggers", "Signatures", "SymmetricKeys", "WorkloadClassifiers"} {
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
