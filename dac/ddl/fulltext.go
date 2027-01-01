package ddl

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/internal/module"
	"github.com/radix29/gosqlpackage/dac/model"
)

// Nothing here can run in a transaction.

func (b *builder) authorization(r *model.Reference) string {
	if r == nil {
		return ""
	}
	return " AUTHORIZATION " + b.name(r.Name, 1)
}

func (b *builder) fullTextCatalog(c model.FullTextCatalog) {
	sql := "CREATE FULLTEXT CATALOG " + b.name(c.Name, 1) + " WITH ACCENT_SENSITIVITY = " + onOff(c.IsAccentSensitive)
	if c.IsDefault {
		sql += " AS DEFAULT"
	}
	b.add(sql + b.authorization(c.Authorizer) + ";")
}

// fullTextStopList makes an empty one: no package has the words.
func (b *builder) fullTextStopList(l model.FullTextStopList) {
	b.add("CREATE FULLTEXT STOPLIST " + b.name(l.Name, 1) + b.authorization(l.Authorizer) + ";")
}

func (b *builder) searchPropertyList(l model.SearchPropertyList) {
	b.refuse(b.target.Azure, "a search property list in Azure SQL Database")
	b.add("CREATE SEARCH PROPERTY LIST " + b.name(l.Name, 1) + b.authorization(l.Authorizer) + ";")
}

func (b *builder) searchProperty(p model.SearchProperty) {
	b.refuse(b.target.Azure, "a search property list in Azure SQL Database")
	b.name(p.Name, 2)
	sql := fmt.Sprintf("ALTER SEARCH PROPERTY LIST %s ADD %s WITH (PROPERTY_SET_GUID = %s, PROPERTY_INT_ID = %d", b.name(p.SearchPropertyList.Name, 1),
		tsql.QuoteLiteral(b.lastName(p.Name)), tsql.QuoteLiteral(p.PropertySetGuid), p.Identifier)
	if p.Description != "" {
		sql += ", PROPERTY_DESCRIPTION = " + tsql.QuoteLiteral(p.Description)
	}
	b.add(sql + ");")
}

// fullTextIndex is for when the rows are there: its key cannot be disabled while they are
// loaded, and it would be filled as they come.
func (b *builder) fullTextIndex(x model.FullTextIndex) {
	b.afterRows = true
	table, ok := b.owner(x.IndexedObject)
	if !ok {
		b.unsupported("a full-text index on %s", x.IndexedObject)
		return
	}
	if b.find(x.KeyName, fullTextKeys...) == nil {
		b.invalid("its key %s is not there", x.KeyName)
	}
	var columns []string
	for _, c := range x.Columns {
		sql := b.quotedLast(c.Column.Name)
		if c.TypeColumn != nil {
			sql += " TYPE COLUMN " + b.quotedLast(c.TypeColumn.Name)
		}
		if c.LanguageId != nil {
			sql += fmt.Sprintf(" LANGUAGE %d", *c.LanguageId)
		}
		if c.IsPartOfStatisticalSemanticAnalysis {
			b.refuse(b.target.Azure, "STATISTICAL_SEMANTICS in Azure SQL Database")
			sql += " STATISTICAL_SEMANTICS"
		}
		columns = append(columns, sql)
	}
	sql := "CREATE FULLTEXT INDEX ON " + table + " (" + strings.Join(columns, ", ") + ") KEY INDEX " + b.quotedLast(x.KeyName.Name)

	var on []string
	if x.Catalog != nil {
		on = append(on, b.name(x.Catalog.Name, 1))
	}
	if f := cmp.Or(x.Filegroup, b.unsaidFilegroup); f != nil {
		b.checkFilegroup(f.Name)
		on = append(on, "FILEGROUP "+b.name(f.Name, 1))
	}
	if len(on) > 0 {
		sql += " ON (" + strings.Join(on, ", ") + ")"
	}

	var options []string
	tracking := keyword(b, "change tracking", x.ChangeTrackingOption, map[model.FullTextTracking]string{
		model.TrackAuto: "AUTO", model.TrackManual: "MANUAL", model.TrackOff: "OFF", model.TrackOffNoPopulation: "OFF, NO POPULATION"})
	if x.ChangeTrackingOption != model.TrackAuto {
		options = append(options, "CHANGE_TRACKING = "+tracking)
	}
	switch {
	case x.IsStopListOff && (x.StopList != nil || x.DoUseSystemStopList), x.DoUseSystemStopList && x.StopList != nil:
		b.invalid("more than one stoplist")
	case x.IsStopListOff:
		options = append(options, "STOPLIST = OFF")
	case x.StopList != nil:
		options = append(options, "STOPLIST = "+b.name(x.StopList.Name, 1))
	case !x.DoUseSystemStopList:
		b.invalid("no stoplist, and it is not off")
	}
	if x.SearchPropertyList != nil {
		b.refuse(b.target.Azure, "a search property list in Azure SQL Database")
		options = append(options, "SEARCH PROPERTY LIST = "+b.name(x.SearchPropertyList.Name, 1))
	}
	b.add(sql + with(options) + ";")
	if x.IsDisabled {
		b.add("ALTER FULLTEXT INDEX ON " + table + " DISABLE;")
	}
}

var fullTextKeys = []string{"SqlPrimaryKeyConstraint", "SqlUniqueConstraint", "SqlIndex"}

// unsaidFilegroup is where the full-text indexes are that do not say. Extract leaves the default filegroup out, also
// when the table is in another, which the server would take then. It is nil when there is no other, and for a
// project, which leaves out what its author did.
func unsaidFilegroup(m *model.Model) *model.Reference {
	var is *model.Reference
	several := false
	for _, e := range m.Elements {
		switch e.Type {
		case "SqlFilegroup":
			several = true
		case "SqlDatabaseOptions":
			if n := e.Relationship("DefaultFilegroup"); len(n) == 1 {
				is = n[0].Reference
			}
		}
	}
	if !several || len(m.CustomData) > 0 {
		return nil
	}
	return is
}

// fullTextIndexes is the full-text index of each table and view that has one.
func fullTextIndexes(m *model.Model, index *model.Index) map[*model.Element]*model.Element {
	out := map[*model.Element]*model.Element{}
	for _, e := range m.Elements {
		if e.Type != "SqlFullTextIndex" {
			continue
		}
		if n := e.Relationship("IndexedObject"); len(n) == 1 && n[0].Reference != nil {
			if on := findIn(index, *n[0].Reference, "SqlTable", "SqlView"); on != nil {
				out[on] = e
			}
		}
	}
	return out
}

// searched is the full-text indexes that the module e cannot be created without. The
// package does not tell that it needs them.
func (g *Generator) searched(e *model.Element) []*model.Element {
	if len(g.fullText) == 0 {
		return nil
	}
	if text, ok := e.ModuleText(); !ok || !module.SearchesFullText(text) {
		return nil
	}
	var out []*model.Element
	for _, x := range g.reads(e) {
		if i := g.fullText[x]; i != nil {
			out = append(out, i)
		}
	}
	return out
}
