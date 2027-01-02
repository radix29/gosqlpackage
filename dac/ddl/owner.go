package ddl

import (
	"cmp"
	"slices"

	"github.com/radix29/gosmo/deporder"
	"github.com/radix29/gosqlpackage/dac/model"
)

// owned are the words for what can be given another owner.
var owned = map[string]string{"SqlSchema": "SCHEMA", "SqlRole": "ROLE", "SqlFullTextCatalog": "FULLTEXT CATALOG", "SqlFullTextStopList": "FULLTEXT STOPLIST", "SqlSearchPropertyList": "SEARCH PROPERTY LIST",
	"SqlMessageType": "MESSAGE TYPE", "SqlContract": "CONTRACT", "SqlService": "SERVICE", "SqlRemoteServiceBinding": "REMOTE SERVICE BINDING"}

func ownerOf(e *model.Element) string { return cmp.Or(nameIn(e, "Authorizer"), "[dbo]") }

// changesOwner reports whether c gives something another owner. The server then takes away all permissions on
// it, and on what is in a schema, without a word (docs/format.md § What ALTER takes).
func (g *Generator) changesOwner(c Change) bool {
	return c.Source != nil && c.Target != nil && !c.Replace && !c.Refresh && owned[c.Source.Type] != "" && slices.Contains(c.Differs, "Authorizer") &&
		g.lexicon.key(ownerOf(c.Source)) != g.lexicon.key(ownerOf(c.Target))
}

func (b *builder) authorize(target *Generator, c Change) {
	if target.changesOwner(c) {
		b.add("ALTER AUTHORIZATION ON " + owned[c.Source.Type] + "::" + b.name(c.Source.Name, 1) + " TO " + b.name(ownerOf(c.Source), 1) + ";")
	}
}

// permissionsOn is the permissions on e, and on what is in it if that is a schema.
func (g *Generator) permissionsOn(e *model.Element) (out []*model.Element) {
	for _, p := range g.elements {
		if p.Type != "SqlPermissionStatement" {
			continue
		}
		if slices.ContainsFunc(g.On(p), func(x *model.Element) bool {
			return x == e || e.Type == "SqlSchema" && slices.Contains(g.related(x, "Schema"), e)
		}) {
			out = append(out, p)
		}
	}
	return out
}

// grantedBy is the permissions that rest on p, one WITH GRANT OPTION.
func (g *Generator) grantedBy(p *model.Element) []*model.Element {
	_, resting := g.relations()
	return resting[p]
}

// ownerNeeds has the permissions that go revoked before another owner takes them away: later
// the one who granted them has no right to do that any more.
func (g *Generator) ownerNeeds(changes []Change) (edges []deporder.Edge[int]) {
	var at map[*model.Element]int
	for i, c := range changes {
		if !g.changesOwner(c) {
			continue
		}
		if at == nil {
			at = g.byTarget(changes)
		}
		for _, p := range g.permissionsOn(c.Target) {
			if j, ok := at[p]; ok && changes[j].action() == Drop && changes[j].Target == p { // and not with its user
				edges = append(edges, deporder.Edge[int]{From: i, To: j, Bound: true})
			}
		}
	}
	return edges
}

// ownerPermissions gives once more the permissions that stay and that another owner takes away.
func (g *Generator) ownerPermissions(changes []Change) (out []Statement, given map[*model.Element]bool, err error) {
	given = map[*model.Element]bool{}
	var at map[*model.Element]int
	for _, c := range changes {
		if !g.changesOwner(c) {
			continue
		}
		if at == nil {
			at = g.byTarget(changes)
		}
		for _, p := range g.permissionsOn(c.Target) {
			if j, ok := at[p]; given[p] || ok && changes[j].action() != Alter {
				continue
			}
			given[p] = true
			b := &builder{Generator: g, element: p, formerOwner: ownerOf(c.Target)}
			b.create()
			all, err := b.result("create")
			if err != nil {
				return nil, nil, err
			}
			out = append(out, all...)
		}
	}
	return out, given, nil
}
