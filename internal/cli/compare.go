package cli

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/gosmo"
	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
	"github.com/radix29/gosqlpackage/internal/output"
)

// schemaSide is what Compare has of one side.
type schemaSide struct {
	name string        // Source or Target
	conn *connection   // nil for a package
	s    *gosmo.Server // open, for a database
	dac.ReadResult
}

// compareSchema is /Action:Compare: what would have to change in the target to make it like the
// source. That there is something is no error.
func compareSchema(ctx context.Context, r *Request) (*output.Result, error) {
	sides := []*schemaSide{{name: "Source"}, {name: "Target"}}
	for _, x := range sides { // before a server is asked for anything
		if r.Value(x.name+"File") != "" {
			continue
		}
		if r.connections[x.name] == nil {
			return nil, usage(helpHint, "the Compare action needs /%sFile: or /%sServerName:", x.name, x.name)
		}
		var err error
		if x.conn, err = r.database(x.name); err != nil {
			return nil, err
		}
	}
	o := r.compareOptions()
	server := &limitedServer{limit: r.timeouts.command}
	defer server.release()
	for _, x := range sides {
		res, err := x.read(ctx, r, o)
		if x.s != nil {
			defer x.s.Close()
			server.db = x.s.DB() // of two, the target's
		}
		if err != nil {
			return res, err
		}
	}
	if server.db != nil {
		o.Normalize = server
	}
	source, target := sides[0], sides[1]
	start := time.Now()
	d, err := compare.Compare(ctx, source.Model, target.Model, o)
	if err != nil {
		return nil, err
	}
	slog.Info("compared", "changes", len(d.Changes), "elapsed", time.Since(start))
	d.Changes = slices.DeleteFunc(d.Changes, func(c compare.Change) bool {
		// What one side had to leave out is not known to differ.
		return c.Kind == compare.Create && target.leftOut(c.Source) || c.Kind == compare.Drop && source.leftOut(c.Target)
	})
	return r.compared(source, target, d), nil
}

func (r *Request) compareOptions() compare.Options {
	var o compare.Options
	for f, v := range reflect.ValueOf(&o).Elem().Fields() {
		if f.Type.Kind() == reflect.Bool { // TestCompareOptions: each is a property
			v.SetBool(r.property(f.Name) == "True")
		}
	}
	return o
}

// read reads the schema. The result explains an error.
func (x *schemaSide) read(ctx context.Context, r *Request, o compare.Options) (*output.Result, error) {
	start := time.Now()
	if x.conn == nil {
		p, err := openPackage(x.name+"File", r.Value(x.name+"File"))
		if err != nil {
			return nil, err
		}
		defer p.Close()
		if x.Model, err = dac.ReadPackageModel(ctx, p); err != nil {
			return nil, x.fail(err)
		}
	} else {
		var err error
		if x.s, err = x.conn.open(ctx); err != nil {
			return nil, x.fail(err)
		}
		got, err := dac.ReadModel(ctx, x.s.DatabaseRef(x.conn.options.Database), dac.ReadOptions{
			AllowUnsupportedObjects: r.property("AllowUnsupportedObjects") == "True", Permissions: !o.IgnorePermissions,
			IgnoreExtendedProperties: o.IgnoreExtendedProperties, Routes: x.name == "Target", CommandTimeout: r.timeouts.command})
		if err != nil {
			res, err := refusal(err, "Nothing was compared.")
			return res, x.fail(err)
		}
		x.ReadResult = *got
	}
	slog.Info("schema read", "side", x.name, "objects", len(x.Model.Elements), "elapsed", time.Since(start))
	return nil, nil
}

// fail says which side it was.
func (x *schemaSide) fail(err error) error {
	e := *failure(err)
	e.Message = "the " + strings.ToLower(x.name) + ": " + e.Message
	return &e
}

// wholes are the relationships of a part, such as an index or a permission, to what it goes with when that is left out.
// The list of what is left out does not have the part (catalog.needsGone).
var wholes = []string{"DefiningTable", "IndexedObject", "Subject", "Parent", "ParentProc", "SecuredObject", "Grantee", "Host", "Member", "Role"}

// leftOut reports whether e, of the other side, is or belongs to what this side has left out.
func (x *schemaSide) leftOut(e *model.Element) bool {
	same := func(a, b string) bool {
		if x.Model.CaseSensitive {
			return a == b
		}
		return strings.EqualFold(a, b)
	}
	return slices.ContainsFunc(x.LeftOut, func(out ddl.Refused) bool {
		name := out.Element.Name
		if name == "" {
			return false
		}
		if e.Type == out.Element.Type && same(label(e), name) {
			return true
		}
		return slices.ContainsFunc(wholes, func(w string) bool {
			return slices.ContainsFunc(e.Relationship(w), func(n model.Entry) bool {
				parts, err := model.SplitName(n.Name())
				return same(n.Name(), name) || err == nil && len(parts) > 2 && same(model.JoinName(parts[:2]...), name)
			})
		})
	})
}

func (r *Request) compared(source, target *schemaSide, d *compare.Diff) *output.Result {
	res := &output.Result{}
	add := func(key, value string, known bool) {
		res.Fields = append(res.Fields, output.Field{Key: key, Value: value, Null: !known})
	}
	for _, x := range []*schemaSide{source, target} {
		key := strings.ToLower(x.name)
		if x.conn == nil {
			add(key, r.Value(x.name+"File"), true)
			add(key+"Server", "", false)
		} else {
			add(key, x.conn.options.Database, true)
			add(key+"Server", x.conn.options.Server, true)
		}
		add(key+"Platform", platformName(x.Model), true)
	}
	kinds, doubts := map[compare.ChangeKind]int{}, 0
	changes := newSet("changes", textual("change"), textual("type"), textual("object"), textual("uncertain"))
	properties := newSet("properties", textual("type"), textual("object"), textual("property"), textual("source"), textual("target"), textual("uncertain"))
	for _, c := range d.Changes {
		kinds[c.Kind]++
		if c.Uncertain != "" {
			doubts++
		}
		e := c.Source
		if e == nil {
			e = c.Target
		}
		typ, name := strings.TrimPrefix(e.Type, "Sql"), label(e)
		changes.add(c.Kind.String(), typ, name, c.Uncertain)
		for _, p := range c.Properties {
			from, to := p.SourceValue, p.TargetValue
			if r.Format() == output.FormatText {
				from, to = excerpts(from, to)
			}
			properties.Rows = append(properties.Rows, []*string{&typ, &name, &p.Path, valueOf(p.Source, p.Target, from), valueOf(p.Target, p.Source, to), &p.Uncertain})
		}
	}
	add("equal", strconv.FormatBool(len(d.Changes) == 0), true)
	for _, k := range []compare.ChangeKind{compare.Create, compare.Alter, compare.Drop} {
		add(map[compare.ChangeKind]string{compare.Create: "creates", compare.Alter: "alters", compare.Drop: "drops"}[k], strconv.Itoa(kinds[k]), true)
	}
	add("uncertain", strconv.Itoa(doubts), true)
	res.Sets = append(res.Sets, changes.done(), properties.done())

	var refused []ddl.Refused
	for _, x := range []*schemaSide{source, target} {
		refused = append(refused, x.LeftOut...)
		for _, l := range x.Lost {
			res.Warnings = append(res.Warnings, fmt.Sprintf("Not compared, as no package has it (%s): %s", strings.ToLower(x.name), lostText(l)))
		}
	}
	if len(refused) > 0 {
		res.Sets = append(res.Sets, refusedSet(refused))
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d objects or attributes are not supported and were not compared: see unsupported.", len(refused)))
	}
	return res
}

// valueOf is the value on the side of e, and for a part that only this side has, its type; nil is
// that the side does not have it.
func valueOf(e, other *model.Element, value string) *string {
	switch {
	case e == nil:
		return nil
	case other == nil:
		value = strings.TrimPrefix(e.Type, "Sql")
	}
	return &value
}

// label is the name of an object, or what tells one without from others.
func label(e *model.Element) string {
	if e.Name != "" {
		return e.Name
	}
	name, _ := e.InlineName()
	for _, x := range [][2]string{{"DefiningTable", "on "}, {"Member", ""}, {"Role", "in "}} {
		if n := e.Relationship(x[0]); len(n) == 1 {
			name = strings.TrimSpace(name + " " + x[1] + n[0].Name())
		}
	}
	return name
}

// excerpts cuts two long values to where they begin to differ, for a table that is read by eye.
func excerpts(a, b string) (string, string) {
	const most, before = 60, 15
	x, y := []rune(a), []rune(b)
	if len(x) <= most && len(y) <= most {
		return a, b
	}
	at := 0
	for at < len(x) && at < len(y) && x[at] == y[at] {
		at++
	}
	from := max(at-before, 0)
	cut := func(s []rune) string {
		from := min(from, len(s))
		to := min(from+most, len(s))
		out := string(s[from:to])
		if from > 0 {
			out = "…" + out
		}
		if to < len(s) {
			out += "…"
		}
		return out
	}
	return cut(x), cut(y)
}

// limitedServer is a [compare.Normalizer] that gives each query the time that /p:CommandTimeout= says.
type limitedServer struct {
	db      *sql.DB
	limit   time.Duration
	cancels []context.CancelFunc
}

// QueryContext leaves the limit on for the rows, which are read after it: release ends it.
func (l *limitedServer) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	ctx, cancel := withLimit(ctx, l.limit)
	l.cancels = append(l.cancels, cancel)
	return l.db.QueryContext(ctx, query, args...)
}

func (l *limitedServer) release() {
	for _, cancel := range l.cancels {
		cancel()
	}
}
