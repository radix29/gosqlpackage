//go:build livedb

package dac

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"maps"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

// relies reports whether a reference makes its element impossible without what it is to. For a
// module that is not bound to the schema only creating it does.
func relies(e *model.Element, relationship string, create bool) bool {
	switch {
	case relationship == "DefaultSchema" || relationship == "GenericDatabaseScopedConfigurationOptions":
		return false
	case !strings.HasSuffix(relationship, "Dependencies") && relationship != "ForObject" || create:
		return true
	case relationship == "ForObject":
		return false
	}
	switch e.Type {
	case "SqlView", "SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction", "SqlDmlTrigger", "SqlDatabaseDdlTrigger":
		p := e.Property("IsSchemaBound")
		return p != nil && p.Value == "True"
	}
	return true
}

func namesOf(e *model.Element, f func(relationship, name string)) {
	for _, r := range e.Relationships {
		for _, n := range r.Entries {
			if n.Element != nil {
				namesOf(n.Element, f)
			}
			if n.Reference != nil && n.Reference.External == "" {
				f(r.Name, n.Reference.Name)
			}
		}
	}
}

// without one column of each table for which pick gives its place, where the table can do without it, and what refers to it.
func lessColumns(m *model.Model, pick func(table *model.Element, columns int) int) *model.Model {
	isHistory := map[string]bool{}
	for _, e := range m.Elements {
		for _, n := range e.Relationship("TemporalSystemVersioningHistoryTable") {
			isHistory[n.Name()] = true
		}
	}
	out := *m
	out.Elements = slices.Clone(m.Elements)
	var gone []string
	for i, e := range out.Elements {
		columns := e.Relationship("Columns")
		if e.Type != "SqlTable" || len(columns) < 2 || isHistory[e.Name] || len(e.Relationship("TemporalSystemVersioningHistoryTable")) > 0 {
			continue
		}
		at := pick(e, len(columns))
		if at < 0 {
			continue
		}
		last := columns[at].Element
		left := slices.Delete(slices.Clone(columns), at, at+1)
		used := false
		less := *e
		less.Relationships = slices.Clone(e.Relationships)
		for j, r := range less.Relationships {
			if r.Name == "Columns" {
				less.Relationships[j].Entries = left
			}
		}
		namesOf(&less, func(_, name string) { used = used || name == last.Name })
		stored := slices.ContainsFunc(left, func(n model.Entry) bool {
			return n.Element.Type == "SqlSimpleColumn" && n.Element.Property("GraphType") == nil
		})
		// A period goes as a whole, and a column set does not come back over sparse columns.
		if used || !stored || last.Property("GeneratedAlwaysType") != nil || last.Property("GraphType") != nil || last.Type == "SqlColumnSet" {
			continue
		}
		out.Elements[i] = &less
		gone = append(gone, last.Name)
	}
	return some(&out, true, func(*model.Element) bool { return false }, gone...)
}

// some is a part of m: without the elements that pick takes, and those that cannot be without these or the columns.
func some(m *model.Model, create bool, pick func(*model.Element) bool, columns ...string) *model.Model {
	out := *m
	out.Elements = nil
	top := map[string]bool{}
	for _, e := range m.Elements {
		top[e.Name] = true
	}
	// What the file does not say: on which key a foreign key, a temporal or an XML index rests.
	keys := map[string][]*model.Element{}
	for _, e := range m.Elements {
		for _, r := range []string{"DefiningTable", "IndexedObject"} {
			if n := e.Relationship(r); len(n) == 1 && (r == "DefiningTable" && (e.Type == "SqlPrimaryKeyConstraint" || e.Type == "SqlUniqueConstraint") || e.Type == "SqlIndex") {
				keys[n[0].Name()] = append(keys[n[0].Name()], e)
			}
		}
	}
	gone, goneKeys := map[string]bool{}, map[*model.Element]bool{}
	for _, name := range columns {
		gone[name] = true
	}
	left := slices.Clone(m.Elements)
	first := true
	for again := true; again; first = false {
		again = false
		left = slices.DeleteFunc(left, func(e *model.Element) bool {
			goes := first && pick(e)
			namesOf(e, func(relationship, name string) {
				if !relies(e, relationship, create) {
					return
				}
				if p, err := model.SplitName(name); err == nil && !top[name] && !gone[name] && len(p) > 2 {
					name = model.JoinName(p[:2]...)
				}
				goes = goes || gone[name]
			})
			if p, err := model.SplitName(e.Name); e.Type == "SqlPermissionStatement" && err == nil {
				// Without who granted it, or what gave them the right to.
				rights, left := 0, 0
				for _, x := range m.Elements {
					if q, err := model.SplitName(x.Name); x.Property("IsWithGrantOption") != nil && err == nil && q[0] == p[0] && q[1] == p[2] && slices.Equal(q[3:], p[3:]) {
						if rights++; !gone[x.Name] {
							left++
						}
					}
				}
				goes = goes || gone[model.JoinName(p[2])] || rights > 0 && left == 0
			}
			table := ""
			switch {
			case e.Type == "SqlForeignKeyConstraint":
				table = e.Relationship("ForeignTable")[0].Name()
			case e.Type == "SqlXmlIndex", e.Type == "SqlSelectiveXmlIndex", e.Type == "SqlSpatialIndex", e.Type == "SqlIndex" && slices.ContainsFunc(m.Elements, func(x *model.Element) bool {
				return x.Type == "SqlView" && x.Name == e.Relationship("IndexedObject")[0].Name()
			}):
				table = e.Relationship("IndexedObject")[0].Name()
			case e.Type == "SqlTable":
				for _, p := range []string{"IsMemoryOptimized", "IsChangeTrackingOn"} {
					if e.Property(p) != nil {
						table = e.Name
					}
				}
				if len(e.Relationship("TemporalSystemVersioningHistoryTable")) > 0 {
					table = e.Name
				}
			}
			onView := e.Type == "SqlIndex" && table != "" // where only the clustered one takes the others along
			goes = goes || slices.ContainsFunc(keys[table], func(k *model.Element) bool { return goneKeys[k] && (!onView || k.Property("IsClustered") != nil) })
			if goes {
				again, goneKeys[e] = true, true
				if e.Name != "" {
					gone[e.Name] = true
				}
			}
			return goes
		})
	}
	out.Elements = left
	return &out
}

func (s *liveServer) migrate(t *testing.T, c *sql.Conn, p *Plan) {
	t.Helper()
	err := ddl.Run(t.Context(), p.Statements, func(ctx context.Context, x ddl.Statement) error {
		onOff := map[bool]string{true: "ON", false: "OFF"}
		if _, err := c.ExecContext(ctx, "SET QUOTED_IDENTIFIER "+onOff[x.Settings.QuotedIdentifiers]+"; SET ANSI_NULLS "+onOff[x.Settings.AnsiNulls]); err != nil {
			return err
		}
		_, err := c.ExecContext(ctx, x.SQL)
		if err != nil {
			t.Errorf("not in its place: %v\n%s", err, x.SQL)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestLivePlan takes databases from one part of their objects to another, chosen at random, to all of them and
// to none, which leaves no rows for what comes after. Each statement has to do at once, and nothing may differ afterwards.
func TestLivePlan(t *testing.T) {
	t.Parallel()
	s := live(t)
	for _, name := range planned {
		t.Run(name, func(t *testing.T) {
			s.skipWithout(t, name)
			t.Parallel()
			database := "gosmo_plan_" + name
			c := s.toPlan(t, name, database)
			disable := func() {
				if _, err := c.ExecContext(t.Context(), "DISABLE TRIGGER ALL ON DATABASE"); err != nil {
					t.Fatal(err)
				}
			}
			o := DefaultPublishOptions()
			o.BlockOnPossibleDataLoss = false
			// These are disabled, since one that is there refuses what the others do.
			o.Compare = compare.Options{Normalize: s.db, IgnoreDdlTriggerState: true}
			o.AllowUnsafeRowLevelSecurityDataMovement = true
			dropAll(&o)
			now := s.model(t, database)
			all := now
			g := ddl.New(all, model.Platform{Major: s.major})
			_, refused := g.Supported(all.Elements, nil)
			not := map[*model.Element]bool{}
			for _, r := range refused {
				t.Logf("left out: %s", r)
				not[r.Element] = true
			}
			all = some(all, true, func(e *model.Element) bool { return not[e] })

			functions, hints := map[string]bool{}, map[string]bool{"[dbo].[b_indexed].[z_cx]": true, "[dbo].[z_parent].[z_ux]": true, "[dbo].[OwnIndex].[ux]": true}
			off := map[string]bool{} // tables with a disabled clustered index, which take no other
			for _, e := range all.Elements {
				if p, q := e.Property("IsClustered"), e.Property("IsDisabled"); e.Type == "SqlIndex" && p != nil && q != nil {
					off[e.Relationship("IndexedObject")[0].Name()] = true
				}
				functions[e.Name] = functions[e.Name] || e.Type == "SqlMultiStatementTableValuedFunction"
			}
			retains := map[string]bool{}
			for _, e := range all.Elements {
				if n := e.Relationship("TemporalSystemVersioningHistoryTable"); len(n) == 1 && e.Property("RetentionValue") != nil {
					retains[n[0].Name()] = true
				}
			}
			nameOn := func(e *model.Element) string {
				if n := e.Relationship("IndexedObject"); len(n) == 1 {
					return n[0].Name()
				}
				return ""
			}
			random := rand.New(rand.NewPCG(1, uint64(s.major)))
			part := func(create bool, odds int) *model.Model {
				return some(all, create, func(e *model.Element) bool {
					switch {
					case e.Property("IsWithGrantOption") != nil: // what rests on it would go too
						return false
					case strings.Contains(e.Name, "GRAPH_UNIQUE_INDEX"): // the server makes it
						return false
					case strings.Contains(e.Name, "OnStill"): // in a read-only filegroup
						return false
					case retains[nameOn(e)]: // by which the server deletes old rows
						return false
					case hints[e.Name]: // a module names it, or the table needs it
						return false
					case e.Type == "SqlIndex" && off[e.Relationship("IndexedObject")[0].Name()]:
						return false
					}
					if on := e.Relationship("DefiningTable"); len(on) == 1 && functions[on[0].Name()] { // in its text
						return false
					}
					return o.drops(e.Type) && random.IntN(100) < odds
				})
			}
			steps := []*model.Model{part(true, 100), all, part(true, 15), part(true, 30), all, part(true, 50), part(true, 100), all}
			columns := func(m *model.Model, odds int, last bool) *model.Model {
				return lessColumns(m, func(e *model.Element, n int) int {
					switch {
					case off[e.Name] || strings.Contains(e.Name, "OnStill") || random.IntN(100) >= odds: // with a disabled clustered index, or in a read-only filegroup
						return -1
					case last || e.Property("IsNode") != nil || e.Property("IsEdge") != nil: // which are not made anew
						return n - 1
					}
					return random.IntN(n)
				})
			}
			steps = append(steps, columns(all, 50, true), all, columns(part(true, 30), 100, true), all, columns(all, 70, false), all, part(false, 12))
			if name == "memory" {
				steps = append(steps[:4], steps[len(steps)-3:len(steps)-1]...) // these take 8 s each
			}
			for i, next := range steps {
				p, err := NewPlan(t.Context(), next, now, o)
				if err != nil {
					t.Fatalf("step %d: %v", i, err)
				}
				for _, k := range p.Kept {
					t.Errorf("step %d: kept %s", i, k)
				}
				s.migrate(t, c, p)
				disable()
				now = s.model(t, database)
				d, err := compare.Compare(t.Context(), next, now, o.Compare)
				if err != nil {
					t.Fatal(err)
				}
				for _, x := range d.Changes {
					if objectOf(x)[:8] == "SqlLogin" {
						continue // one without a user is not read
					}
					if slices.ContainsFunc(d.Changes, func(y compare.Change) bool { return y.Kind != x.Kind && objectOf(x) == objectOf(y) }) {
						continue // disabled, with the name that the server made up: it was made as one of its own
					}
					var what []string
					for _, p := range x.Properties {
						what = append(what, p.Path)
					}
					t.Errorf("step %d: still %s %s %s", i, x.Kind, objectOf(x), what)
				}
				t.Logf("step %d: %d of %d elements, %d tables made anew, %d statements", i, len(next.Elements), len(all.Elements), len(p.Rebuilt), len(p.Statements))
				if t.Failed() {
					return
				}
			}
		})
	}
}

func objectOf(c compare.Change) string {
	e := c.Source
	if e == nil {
		e = c.Target
	}
	return e.Type + " " + e.Name
}

// writeModel makes a package of m, like another.
func writeModel(t *testing.T, like, file string, m *model.Model) {
	t.Helper()
	there := map[int]bool{}
	var each func(es []*model.Element, f func(*model.Element))
	each = func(es []*model.Element, f func(*model.Element)) {
		for _, e := range es {
			f(e)
			for _, r := range e.Relationships {
				for _, n := range r.Entries {
					if n.Element != nil {
						each([]*model.Element{n.Element}, f)
					}
				}
			}
		}
	}
	each(m.Elements, func(e *model.Element) {
		there[e.ID] = true
		for _, a := range e.Annotations {
			there[a.ID] = true
		}
	})
	each(m.Elements, func(e *model.Element) {
		e.Attached = slices.DeleteFunc(e.Attached, func(id int) bool { return !there[id] })
	})
	var b bytes.Buffer
	if err := m.Write(&b); err != nil {
		t.Fatal(err)
	}
	if err := oracle.WriteWithModel(like, file, b.Bytes()); err != nil {
		t.Fatal(err)
	}
}

// TestLiveDropOptions compares what each option drops, and each type of object leaves alone, with what
// Microsoft's Script does between two packages. It needs no server.
func TestLiveDropOptions(t *testing.T) {
	t.Parallel()
	tool, err := oracle.FindTool()
	if err != nil {
		t.Skip(err)
	}
	set := map[string]func(*PublishOptions, bool){
		"Objects": func(o *PublishOptions, on bool) { o.DropObjectsNotInSource = on }, "Constraints": func(o *PublishOptions, on bool) { o.DropConstraintsNotInSource = on },
		"DmlTriggers": func(o *PublishOptions, on bool) { o.DropDmlTriggersNotInSource = on }, "ExtendedProperties": func(o *PublishOptions, on bool) { o.DropExtendedPropertiesNotInSource = on },
		"Indexes": func(o *PublishOptions, on bool) { o.DropIndexesNotInSource = on }, "Permissions": func(o *PublishOptions, on bool) { o.DropPermissionsNotInSource = on },
		"RoleMembers": func(o *PublishOptions, on bool) { o.DropRoleMembersNotInSource = on }, "Statistics": func(o *PublishOptions, on bool) { o.DropStatisticsNotInSource = on },
	}
	// What is on something, and nothing rests on.
	const onSome = "SqlForeignKeyConstraint SqlCheckConstraint SqlDefaultConstraint SqlIndex SqlStatistic SqlDmlTrigger SqlDatabaseDdlTrigger SqlExtendedProperty SqlPermissionStatement SqlRoleMembership SqlFullTextIndex"
	type job struct {
		file, cut string
		drop      []string
		exclude   string
		create    bool // the other way round
	}
	var jobs []job
	for name := range set {
		jobs = append(jobs, job{"schema", onSome, []string{name}, "", false})
		if name != "Objects" {
			jobs = append(jobs, job{"fulltext", onSome, []string{name}, "", false})
		}
	}
	jobs = append(jobs, job{"schema", "all", nil, "", false}, job{"schema", "all", []string{"Objects"}, "", false}, job{"fulltext", "all", []string{"Objects"}, "", false}, job{"search", "all", []string{"Objects"}, "", false},
		job{"memory", "all", []string{"Objects"}, "", false}, job{"types", "all", []string{"Objects"}, "", false}, job{"broker", "all", []string{"Objects"}, "", false}, job{"broker", onSome, []string{"Indexes"}, "", false})
	// Not Permissions and RoleMembership: the strict options of the oracle, IgnorePermissions=False and
	// IgnoreRoleMembership=False, win over these. Without them sqlpackage leaves both alone.
	for _, name := range strings.Fields("Tables Views ScalarValuedFunctions TableValuedFunctions StoredProcedures DatabaseTriggers ExtendedProperties Users DatabaseRoles " +
		"Sequences Synonyms SecurityPolicies UserDefinedDataTypes UserDefinedTableTypes XmlSchemaCollections PartitionFunctions PartitionSchemes Logins DatabaseOptions") {
		jobs = append(jobs, job{"schema", "all", nil, name, true})
	}
	for _, name := range strings.Fields("FullTextCatalogs FullTextStoplists Filegroups") {
		jobs = append(jobs, job{"fulltext", "all", nil, name, true})
	}
	jobs = append(jobs, job{"search", "all", nil, "SearchPropertyLists", true})
	for _, name := range strings.Fields("ApplicationRoles BrokerPriorities Contracts MessageTypes Queues RemoteServiceBindings Services") {
		jobs = append(jobs, job{"broker", "all", nil, name, true})
	}
	for _, j := range jobs {
		t.Run(fmt.Sprintf("%s/%s %s%s", j.file, strings.Fields(j.cut)[0], strings.Join(j.drop, " "), j.exclude), func(t *testing.T) {
			t.Parallel()
			like := "testdata/packages/17/" + j.file + ".dacpac"
			_, full := openPackage(t, like)
			_, less := openPackage(t, like)
			if j.cut == "all" {
				_, less = openPackage(t, "testdata/packages/17/empty.dacpac")
			} else {
				less.Elements = slices.DeleteFunc(less.Elements, func(e *model.Element) bool { return slices.Contains(strings.Fields(j.cut), e.Type) })
			}
			for _, m := range []*model.Model{full, less} { // these are not altered yet
				m.Elements = slices.DeleteFunc(m.Elements, func(e *model.Element) bool { return e.Type == "SqlGenericDatabaseScopedConfigurationOptions" })
				for _, e := range m.Elements {
					if e.Type == "SqlDatabaseOptions" {
						e.Relationships = slices.DeleteFunc(e.Relationships, func(r model.Relationship) bool { return r.Name == "GenericDatabaseScopedConfigurationOptions" })
					}
				}
			}
			source, target := less, full
			if j.create {
				source, target = full, less
			}
			dir := t.TempDir()
			files := [2]string{filepath.Join(dir, "a.dacpac"), filepath.Join(dir, "b.dacpac")}
			writeModel(t, like, files[0], source)
			writeModel(t, like, files[1], target)
			o := PublishOptions{}
			var properties []string
			for name, f := range set {
				on := slices.Contains(j.drop, name)
				f(&o, on)
				properties = append(properties, fmt.Sprintf("Drop%sNotInSource=%v", name, map[bool]string{true: "True", false: "False"}[on]))
			}
			if j.exclude != "" {
				o.ExcludeObjectTypes = []string{j.exclude}
				properties = append(properties, "ExcludeObjectTypes="+j.exclude)
			}
			diff, err := tool.PackageDiff(t.Context(), files[0], files[1], properties...)
			if err != nil {
				t.Fatal(err)
			}
			theirs := map[string]int{}
			for _, d := range diff {
				if f := strings.Fields(d); len(f) > 1 && (f[0] == "Drop" || f[0] == "Create") && strings.HasPrefix(f[1], "Sql") {
					theirs[f[0]+" "+f[1]]++
				}
			}
			// The options of the database, and alterations, are not planned yet.
			ours := map[string]int{}
			for _, c := range changesOf(t, source, target, o) {
				ours[c.Kind.String()+" "+objectOf(c)[:strings.Index(objectOf(c), " ")]]++
			}
			for _, k := range slices.Sorted(maps.Keys(ours)) {
				theirs[k] -= ours[k]
			}
			for k, n := range theirs {
				switch {
				case n == 0:
				case j.create && strings.HasSuffix(k, "KeyConstraint") && !strings.Contains(k, "Foreign"), k == "Create SqlUniqueConstraint": // in CREATE TABLE
				case j.cut == "all" && !j.create && (strings.HasSuffix(k, "Constraint") || k == "Drop SqlSearchProperty" || k == "Drop SqlIndex"): // go with the table, the list or the view
				case j.create && j.file == "schema" && k == "Create SqlIndex" && n == -3: // those of graph tables
				case n == -1 && k == "Create SqlDefaultConstraint": // in the table that a function returns
				case j.exclude == "DatabaseRoles" && k == "Create SqlRoleMembership": // that of a role in a role of the server
				case j.file == "broker" && (k == "Drop SqlPermissionStatement" || k == "Drop SqlExtendedProperty"): // go with the message type, the service and the like
				case slices.Contains(j.drop, "Objects") && k == "Drop SqlPermissionStatement" && n == -1: // on a user, which the server would not drop
				case slices.Contains(j.drop, "Indexes") && j.file == "schema" && j.cut != "all" && k != "Drop SqlStatistic": // it makes the table anew for a clustered index
				default:
					t.Errorf("%s: sqlpackage has %d more", k, n)
				}
			}
		})
	}
}

// changesOf is the changes of a plan but for alterations.
func changesOf(t *testing.T, source, target *model.Model, o PublishOptions) []compare.Change {
	t.Helper()
	w, err := o.workOf(t, source, target, model.Platform{Major: 17})
	if err != nil {
		t.Fatal(err)
	}
	changes := w.planOf(w.Around(), nil).Changes
	return slices.DeleteFunc(changes, func(c compare.Change) bool { return c.Kind == compare.Alter })
}
