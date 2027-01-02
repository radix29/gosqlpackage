package dac

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// existing refuses a database with objects, as Microsoft's Import does, which counts
// neither users nor schemas nor types, and plans how to make one without them like the package.
func (im *importer) existing(ctx context.Context, db *gosmo.Database) error {
	switch {
	case db.IsSystem() || db.IsDistributor || db.IsSnapshot():
		return fmt.Errorf("%w: %s belongs to the server, or is a snapshot", ErrNotEmpty, im.name)
	case db.IsReadOnly:
		return fmt.Errorf("%w: %s is read-only", gosmo.ErrUnsupported, im.name)
	}
	im.name = db.Name // the case can differ
	limited, cancel := within(ctx, im.o.CommandTimeout)
	defer cancel()
	if err := db.InSession(limited, func(ctx context.Context, conn *sql.Conn) error {
		var n int
		var first sql.NullString
		var ignoresCase bool
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*), MIN(QUOTENAME(SCHEMA_NAME(o.schema_id)) + N'.' + QUOTENAME(o.name)), CONVERT(bit, CASE WHEN N'a' = N'A' THEN 1 ELSE 0 END)
FROM sys.objects o WHERE o.is_ms_shipped = 0 AND NOT EXISTS (SELECT 1 FROM sys.extended_properties p
	WHERE p.class = 1 AND p.major_id = o.object_id AND p.minor_id = 0 AND p.name = N'microsoft_database_tools_support')`).Scan(&n, &first, &ignoresCase); err != nil {
			return fmt.Errorf("read the database: %w", err)
		}
		if n > 0 {
			return fmt.Errorf("%w: %s has %d objects, among them %s", ErrNotEmpty, im.name, n, first.String)
		}
		if !ignoresCase && !im.model.CaseSensitive {
			// Microsoft's refuses it too (SQL72030).
			return fmt.Errorf("%w: %s is case-sensitive (%s), and the database of the package is not (%s)", gosmo.ErrUnsupported, im.name, db.Collation, im.collation)
		}
		if ignoresCase && im.model.CaseSensitive {
			if a, b, ok := differInCase(im.elements); ok {
				return fmt.Errorf("%w: %s ignores case (%s), and the package has both %s and %s", gosmo.ErrUnsupported, im.name, db.Collation, a, b)
			}
		}
		if im.collation != "" && !strings.EqualFold(db.Collation, im.collation) {
			im.result.Notes = append(im.result.Notes, fmt.Sprintf("The database was there and keeps its collation, %s; that of the package is %s.", db.Collation, im.collation))
		}
		return nil
	}); err != nil {
		return err
	}
	there, err := ReadTarget(ctx, db, im.o.CommandTimeout)
	if err != nil {
		return err
	}
	return im.adapt(ctx, there)
}

// differInCase finds two names, of elements or of their parts, that are one where case does
// not count.
func differInCase(elements []*model.Element) (a, b string, ok bool) {
	seen := map[[2]string]string{}
	var walk func(all []*model.Element)
	walk = func(all []*model.Element) {
		for _, e := range all {
			if ok {
				return
			}
			key := [2]string{e.Type, strings.ToLower(e.Name)}
			if other := seen[key]; other != "" && other != e.Name {
				a, b, ok = other, e.Name, true
				return
			}
			seen[key] = e.Name
			for _, r := range e.Relationships {
				for _, n := range r.Entries {
					if n.Element != nil {
						walk([]*model.Element{n.Element})
					}
				}
			}
		}
	}
	walk(elements)
	return a, b, ok
}

// adapt plans the schema for a database without objects, of which there is what was read: what differs is altered, and what the package
// does not have is dropped, as with Microsoft's Import.
func (im *importer) adapt(ctx context.Context, there *ReadResult) error {
	if err := im.memoryThere(there.Model); err != nil {
		return err
	}
	g := ddl.New(there.Model, im.target)
	target := *there.Model
	target.Elements = nil
	var triggers []*model.Element
	for _, e := range there.Model.Elements {
		switch {
		case e.Type == "SqlDatabaseDdlTrigger":
			triggers = append(triggers, e)
		case isIn(g, e, map[string]bool{"SqlDatabaseDdlTrigger": true}): // goes with it
		case e.Type == "SqlLogin": // one that the server has stays as it is, which is how a new one is created
		default:
			target.Elements = append(target.Elements, e)
		}
	}
	// The triggers go first, also those that the package has: they are for after the rows, and would see all that is done before.
	var statements []ddl.Statement
	for _, e := range triggers {
		s, err := g.Drop(e)
		if err != nil {
			return err
		}
		statements = append(statements, s...)
	}
	open, closed, err := im.readOnly(there.Model, g)
	if err != nil {
		return err
	}
	statements = append(statements, open...)

	o := DefaultPublishOptions()
	o.Compare = compare.Options{} // all counts, as in a new database
	o.DropObjectsNotInSource, o.DropPermissionsNotInSource, o.DropRoleMembersNotInSource = true, true, true
	o.ScriptDatabaseCompatibility, o.AllowIncompatiblePlatform = true, true
	o.BlockOnPossibleDataLoss, o.ScriptRefreshModule = false, false // without rows, and without modules
	o.LeftOut = there.LeftOut
	source := *im.model
	source.Elements = im.elements
	p, err := newPlan(ctx, &source, &target, o)
	if err != nil {
		return fmt.Errorf("make %s, which is there, like the package: %w", im.name, err)
	}
	im.place(slices.Concat(statements, p.Statements, closed))

	for _, e := range triggers {
		if !hasNamed(im.elements, e) {
			im.result.Dropped = append(im.result.Dropped, e)
		}
	}
	for _, c := range p.Changes {
		if c.Kind == compare.Drop {
			im.result.Dropped = append(im.result.Dropped, c.Target)
		}
	}
	for _, x := range []struct {
		refused []ddl.Refused
		why     string
	}{{there.LeftOut, "are not supported"}, {p.Kept, "cannot be dropped"}} {
		if len(x.refused) == 0 {
			continue
		}
		const most = 5
		var names []string
		for _, r := range x.refused[:min(len(x.refused), most)] {
			names = append(names, strings.ReplaceAll(r.String(), "\n", "; "))
		}
		if n := len(x.refused) - most; n > 0 {
			names = append(names, fmt.Sprintf("and %d more", n))
		}
		im.result.Notes = append(im.result.Notes, fmt.Sprintf("The database was there, and %d things of it %s and stay: %s.", len(x.refused), x.why, strings.Join(names, "; ")))
	}
	return nil
}

// readOnly is for the filegroups that are read-only there and in the package: they have to take the tables and rows first. The plan does not see that.
func (im *importer) readOnly(there *model.Model, g *ddl.Generator) (open, closed []ddl.Statement, err error) {
	for _, e := range there.Elements {
		if e.Type != "SqlFilegroup" || e.Property("IsReadOnly") == nil || !slices.ContainsFunc(im.elements, func(x *model.Element) bool {
			return x.Type == e.Type && strings.EqualFold(x.Name, e.Name) && x.Property("IsReadOnly") != nil
		}) {
			continue
		}
		writable := *e
		writable.Properties = slices.DeleteFunc(slices.Clone(e.Properties), func(p model.Property) bool { return p.Name == "IsReadOnly" })
		w := ddl.New(&model.Model{Elements: []*model.Element{&writable}}, im.target)
		for _, x := range []struct {
			from, to *ddl.Generator
			change   ddl.Change
			out      *[]ddl.Statement
		}{{g, w, ddl.Change{Target: e, Source: &writable}, &open}, {w, g, ddl.Change{Target: &writable, Source: e}, &closed}} {
			x.change.Differs = []string{"IsReadOnly"}
			s, err := ddl.Migrate(x.to, x.from, []ddl.Change{x.change})
			if err != nil {
				return nil, nil, err
			}
			*x.out = append(*x.out, s...)
		}
	}
	return open, closed, nil
}

// hasNamed reports whether there is one of the type and the name of e among elements.
func hasNamed(elements []*model.Element, e *model.Element) bool {
	for _, x := range elements {
		if x.Type == e.Type && strings.EqualFold(x.Name, e.Name) {
			return true
		}
	}
	return false
}

// memoryThere looks for a filegroup for memory-optimized data in the database that is there, which can have one at most.
func (im *importer) memoryThere(there *model.Model) error {
	isMemory := func(e *model.Element) bool {
		return e.Type == "SqlFilegroup" && e.Property("ContainsMemoryOptimizedData") != nil
	}
	for _, e := range there.Elements {
		if !isMemory(e) {
			continue
		}
		im.memory = nil
		for _, x := range im.elements {
			if isMemory(x) && !strings.EqualFold(x.Name, e.Name) {
				return fmt.Errorf("%w: %s has the filegroup %s for memory-optimized data already, and the package has %s", ErrNotEmpty, im.name, e.Name, x.Name)
			}
		}
	}
	return nil
}
