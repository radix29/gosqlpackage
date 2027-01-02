package compare

import (
	"slices"
	"strconv"
	"strings"

	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/model"
)

// sets are the relationships whose order says nothing. That of the Columns of a table and
// its like, which have names, is compared apart.
var sets = []string{"BoundTargets", "Contracts", "Messages", "Clauses", "Predicates", "EventType", "Constraints", "Indexes", "PromotedPaths", "XmlNamespaces",
	"IncludedColumns", "OrderedColumns", // Extract has the latter in the order of the table, whatever the index has
	"DataCompressionOptions", "XmlCompressionOptions"}

// literals are the scripts that the server keeps as they are: a difference is one.
var literals = []what{{"SqlExtendedProperty", "Value"}, {"SqlSynonym", "ForObjectScript"}, {"SqlSubroutineParameter", "DefaultExpressionScript"}}

// moduleText is the name of the text of a module among the property changes.
const moduleText = "ModuleText"

// element lists what differs in two elements of one type, path before each.
func (c *comparer) element(path string, a, b *model.Element) (out []PropertyChange) {
	if c.ignored(a.Type, "") {
		return nil
	}
	add := func(name, x, y, uncertain string) {
		out = append(out, PropertyChange{Path: path + name, Source: a, Target: b, SourceValue: x, TargetValue: y, Uncertain: uncertain})
	}
	hasText := false
	if slices.Contains(modules, a.Type) {
		x, ok := a.ModuleText()
		y, ok2 := b.ModuleText()
		if hasText = ok && ok2; hasText && !module.Same(x, y, c.text()) {
			add(moduleText, x, y, "")
		}
	}
	for _, name := range union(a.Properties, b.Properties, func(p model.Property) string { return p.Name }) {
		if c.ignored(a.Type, name) || hasText && (name == "BodyScript" || name == "QueryScript") {
			continue
		}
		p, q := a.Property(name), b.Property(name)
		x, known := c.value(c.source, a, name)
		y, known2 := c.value(c.target, b, name)
		if !known || !known2 || x == y {
			continue
		}
		if p != nil && p.Script || q != nil && q.Script {
			body := name == "BodyScript" && a.Type != "SqlSecurityPredicate" || name == "QueryScript"
			if body && module.Same(x, y, c.text()) || !body && (c.sameExpression(x, y) || c.sameNormal(a, b, name)) {
				continue
			}
			doubt := ""
			if !body && x != "" && y != "" && !slices.Contains(literals, what{a.Type, name}) {
				doubt = c.doubt(a, b, name)
			}
			add(name, x, y, doubt)
			continue
		}
		add(name, x, y, "")
	}
	for _, name := range union(a.Relationships, b.Relationships, func(r model.Relationship) string { return r.Name }) {
		if !c.ignored(a.Type, name) && !(hasText && name == "FunctionBody") {
			out = append(out, c.relationship(path, name, a, b)...)
		}
	}
	return append(out, c.annotations(path, a, b)...)
}

func (c *comparer) text() module.TextOptions {
	return module.TextOptions{Space: c.IgnoreWhitespace, Comments: c.IgnoreComments, KeywordCase: c.IgnoreKeywordCasing,
		Semicolons: c.IgnoreSemicolonBetweenStatements, FoldNames: c.fold}
}

func (c *comparer) sameExpression(a, b string) bool {
	if c.IgnoreWhitespace || c.IgnoreComments || c.IgnoreKeywordCasing || c.IgnoreSemicolonBetweenStatements {
		return module.Canonical(a, c.fold) == module.Canonical(b, c.fold)
	}
	return a == b
}

// union is the names in a and then those only in b.
func union[T any](a, b []T, name func(T) string) []string {
	var out []string
	for _, x := range slices.Concat(a, b) {
		if n := name(x); !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// value is that of a property, with its default. It is false when the file does not say what
// it is and nothing can be told from that.
func (c *comparer) value(s *side, e *model.Element, name string) (string, bool) {
	p := e.Property(name)
	if p != nil && !p.Script && (strings.EqualFold(p.Value, "true") || strings.EqualFold(p.Value, "false")) {
		return strings.ToUpper(p.Value[:1]) + strings.ToLower(p.Value[1:]), !meaningless(e, name)
	}
	switch {
	case meaningless(e, name), p == nil && e.Type == "SqlLogin" && name == "Sid":
		return "", false
	case name == "Precision" && typeName(e) == "[float]":
		if isReal(e) {
			return "0", true
		}
		return "53", true // as the server takes 25 to 53, and none
	case p == nil && name == "IsPersistedNullable":
		return "True", true // PERSISTED alone, as a project writes it
	case name == "Collation" && e.Type != "SqlDatabaseOptions" && p != nil && strings.EqualFold(p.Value, s.option("Collation")):
		return "", true // that of the database, as when it is left out
	case e.Type == "SqlDatabaseOptions" && name == "CompatibilityMode" && (p == nil || p.Value == "0"):
		return strconv.Itoa(s.platform.Major * 10), true
	case name == "RetentionUnit" && p != nil && p.Value == "-1":
		return "0", true // infinite, which 2016 does not say
	case p != nil && e.Type == "SqlXmlSchemaCollection" && name == "SchemaExpression":
		// Microsoft's Extract ends the lines as its system does: CR LF on Windows. The server takes both for one.
		return strings.ReplaceAll(p.Value, "\r\n", "\n"), true
	case p != nil:
		return p.Value, true
	case e.Type == "SqlDatabaseOptions" && s.platform.Major > 0:
		// What the server does without a word of it (docs/format.md).
		switch name {
		case "QueryStoreDesiredState":
			if s.platform.Major >= 16 {
				return "2", true
			}
			return "0", true
		case "QueryStoreCaptureMode":
			return "1", true
		case "QueryStoreMaxStorageSize":
			return "100", true
		case "IsAcceleratedDatabaseRecoveryOn":
			return "False", true
		}
	}
	v, _ := model.DefaultValue(e.Type, name)
	return v, true
}

// meaningless is the IsMax that some packages have on a date.
func meaningless(e *model.Element, name string) bool {
	if name != "IsMax" {
		return false
	}
	return typeName(e) == "[date]"
}

func typeName(e *model.Element) string {
	if r := e.Relationship("Type"); len(r) == 1 {
		return r[0].Name()
	}
	return ""
}

// isReal is a float(1) to float(24), which the server makes a real.
func isReal(e *model.Element) bool {
	p := e.Property("Precision")
	if p == nil || typeName(e) != "[float]" {
		return false
	}
	n, err := strconv.Atoi(p.Value)
	return err == nil && 1 <= n && n <= 24
}

func (c *comparer) relationship(path, name string, a, b *model.Element) []PropertyChange {
	x, y := c.list(c.source, a, name), c.list(c.target, b, name)
	if name == "Grantor" && (len(x) == 0) != (len(y) == 0) {
		return nil // a project does not say who grants, and a database always does
	}
	change := func(from, to string) []PropertyChange {
		return []PropertyChange{{Path: path + name, Source: a, Target: b, SourceValue: from, TargetValue: to}}
	}
	if slices.Contains(sets, name) {
		same := func(f scriptForm) bool {
			c.scripts = f
			defer func() { c.scripts = asWritten }()
			return slices.Equal(c.sorted(c.source, x), c.sorted(c.target, y))
		}
		if same(asWritten) || same(asNormal) {
			return nil
		}
		out := change(strings.Join(c.sorted(c.source, x), ", "), strings.Join(c.sorted(c.target, y), ", "))
		if same(asKnown) {
			out[0].Uncertain = c.doubtIn(x, y)
		}
		return out
	}
	if name == "Columns" || name == "Parameters" {
		if all := slices.Concat(x, y); !slices.ContainsFunc(all, func(n model.Entry) bool { return n.Element == nil || n.Element.Name == "" }) {
			return c.named(path, name, a, b, x, y)
		}
	}
	if len(x) == len(y) && !slices.ContainsFunc(slices.Concat(x, y), func(n model.Entry) bool { return n.Element == nil }) {
		var out []PropertyChange
		for i := range x {
			at := path + name + "."
			if len(x) > 1 {
				at += strconv.Itoa(i+1) + "."
			}
			e, f := x[i].Element, y[i].Element
			if e.Type != f.Type {
				out = append(out, PropertyChange{Path: strings.TrimSuffix(at, "."), Source: e, Target: f, SourceValue: c.describe(c.source, e), TargetValue: c.describe(c.target, f)})
				continue
			}
			out = append(out, c.element(at, e, f)...)
		}
		return out
	}
	if from, to := c.join(c.source, x), c.join(c.target, y); from != to {
		return change(from, to)
	}
	return nil
}

// list is the entries of a relationship, with its default and without those that say no more
// than it.
func (c *comparer) list(s *side, e *model.Element, name string) []model.Entry {
	r := e.Relationship(name)
	switch name {
	case "Filegroup":
		if len(r) == 0 && e.Type != "SqlFullTextIndex" && len(e.Relationship("PartitionScheme")) == 0 {
			return []model.Entry{{Reference: &model.Reference{Name: s.defaultFilegroup()}}}
		}
	case "Type":
		if isReal(e) {
			return []model.Entry{{Reference: &model.Reference{Name: "[real]"}}}
		}
	case "User":
		if len(r) == 0 && e.Type == "SqlQueue" && e.Property("IsSelf") != nil { // who creates it, which Microsoft's takes for dbo
			return []model.Entry{{Reference: &model.Reference{Name: "[dbo]"}}}
		}
	case "DefaultFilegroup":
		if len(r) == 0 {
			return []model.Entry{{Reference: &model.Reference{Name: s.defaultFilegroup()}}}
		}
	case "DataCompressionOptions", "XmlCompressionOptions":
		level := "CompressionLevel"
		if name == "XmlCompressionOptions" {
			level = "IsCompressed"
		}
		return slices.DeleteFunc(slices.Clone(r), func(n model.Entry) bool {
			if n.Element == nil {
				return false
			}
			v, _ := c.value(s, n.Element, level)
			return v == "0" || v == "False"
		})
	}
	return r
}

func (s *side) defaultFilegroup() string {
	if n := s.option("DefaultFilegroup"); n != "" {
		return n
	}
	return "[PRIMARY]"
}

// named compares parts that have names: columns and parameters.
func (c *comparer) named(path, name string, a, b *model.Element, x, y []model.Entry) (out []PropertyChange) {
	there := map[string]*model.Element{}
	for _, n := range y {
		there[c.name(c.target, n.Element.Name)] = n.Element
	}
	var from, to []string // those that both have, in the order of each
	for _, n := range x {
		e := n.Element
		k, at := c.name(c.source, e.Name), path+name+"."+e.Name
		f := there[k]
		switch {
		case f == nil:
			out = append(out, PropertyChange{Path: at, Source: e})
			continue
		case e.Type != f.Type:
			out = append(out, PropertyChange{Path: at, Source: e, Target: f, SourceValue: c.describe(c.source, e), TargetValue: c.describe(c.target, f)})
		default:
			out = append(out, c.element(at+".", e, f)...)
		}
		from = append(from, k)
	}
	for _, n := range y {
		k := c.name(c.target, n.Element.Name)
		if slices.Contains(from, k) {
			to = append(to, k)
			continue
		}
		out = append(out, PropertyChange{Path: path + name + "." + n.Element.Name, Target: n.Element})
	}
	if !slices.Equal(from, to) && !(a.Type == "SqlTable" && c.IgnoreColumnOrder) {
		out = append(out, PropertyChange{Path: path + name, Source: a, Target: b, SourceValue: strings.Join(from, ", "), TargetValue: strings.Join(to, ", ")})
	}
	return out
}

// annotations compares the notes that are schema: that a constraint is not trusted, and those
// of a type not known here. The others say how a name came about, or the last value given.
func (c *comparer) annotations(path string, a, b *model.Element) (out []PropertyChange) {
	if x, y := a.IsNotTrusted(), b.IsNotTrusted(); x != y && !c.ignored(a.Type, notTrusted) {
		out = append(out, PropertyChange{Path: path + notTrusted, Source: a, Target: b, SourceValue: title(x), TargetValue: title(y)})
	}
	if x, y := unknownNotes(a), unknownNotes(b); x != y {
		out = append(out, PropertyChange{Path: path + "Annotations", Source: a, Target: b, SourceValue: x, TargetValue: y})
	}
	return out
}

func title(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

func unknownNotes(e *model.Element) string {
	var out []string
	for _, a := range e.Annotations {
		if !model.KnownAnnotation(a.Type) {
			s := a.Type + " " + a.Name
			for _, p := range a.Properties {
				s += " " + p.Name + "=" + p.Value
			}
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

// entries is a relationship as one text, in the form that is compared.
func (c *comparer) entries(s *side, e *model.Element, name string) string {
	return c.join(s, c.list(s, e, name))
}

func (c *comparer) join(s *side, ns []model.Entry) string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = c.entry(s, n)
	}
	return strings.Join(out, ", ")
}

func (c *comparer) sorted(s *side, ns []model.Entry) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = c.entry(s, n)
	}
	slices.Sort(out)
	return out
}

func (c *comparer) entry(s *side, n model.Entry) string {
	switch {
	case n.Element != nil:
		return c.describe(s, n.Element)
	case n.Reference != nil && n.Reference.Name == "":
		// By its number only: the database, or a constraint without a name.
		if e := s.index.ByID(n.Reference.ID); e != nil {
			return e.Type
		}
	}
	return c.name(s, n.Name())
}

// describe is all that counts of a part, in one text: equal parts have equal ones.
func (c *comparer) describe(s *side, e *model.Element) string {
	var out []string
	if !c.ignored(e.Type, "") {
		for _, p := range e.Properties {
			if c.ignored(e.Type, p.Name) {
				continue
			}
			v, known := c.value(s, e, p.Name)
			if def, ok := model.DefaultValue(e.Type, p.Name); !known || ok && v == def {
				continue
			}
			if p.Script {
				v = c.script(e, p.Name, v)
			}
			out = append(out, p.Name+"="+v)
		}
		for _, r := range e.Relationships {
			if c.ignored(e.Type, r.Name) {
				continue
			}
			if v := c.entries(s, e, r.Name); v != "" {
				out = append(out, r.Name+"="+v)
			}
		}
	}
	slices.Sort(out)
	name := e.Name
	if name != "" {
		name = " " + c.name(s, name)
	}
	return e.Type + name + "{" + strings.Join(out, "; ") + "}"
}
