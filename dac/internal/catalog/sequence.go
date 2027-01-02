package catalog

import (
	"database/sql"
	"math/big"
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

func (r *reader) sequences() error {
	return r.query("sequences", `
SELECT schema_id, name, user_type_id, system_type_id, precision, scale, CONVERT(varchar(50), start_value), CONVERT(varchar(50), increment), CONVERT(varchar(50), minimum_value),
	CONVERT(varchar(50), maximum_value), is_cycling, is_cached, ISNULL(cache_size, 0), CONVERT(varchar(50), current_value), `+r.since(14, "CONVERT(varchar(50), last_used_value)", "NULL")+`
FROM sys.sequences WHERE is_ms_shipped = 0 ORDER BY object_id`, func(scan func(...any) error) error {
		var schema, system, cache int
		var name, start, increment, lowest, highest, current string
		var last sql.NullString
		var typ typeUse
		var cycling, cached bool
		if err := scan(&schema, &name, &typ.id, &system, &typ.precision, &typ.scale, &start, &increment, &lowest, &highest, &cycling, &cached, &cache, &current, &last); err != nil {
			return err
		}
		e := r.add("SqlSequence", model.JoinName(r.schemaNames[schema], name))
		setBool(e, "IsCycling", cycling, false)
		setBool(e, "IsCached", cached, true)
		setInt(e, "CacheSize", cache, 0)
		least, most := limits(r.typeNames[system].base, typ.precision)
		setBool(e, "HasNoMaxValue", highest == most, true)
		setBool(e, "HasNoMinValue", lowest == least, true)
		if lowest != least {
			set(e, "MinValue", lowest)
		}
		if highest != most {
			set(e, "MaxValue", highest)
		}
		set(e, "Increment", increment)
		first := lowest
		if strings.HasPrefix(increment, "-") {
			first = highest
		}
		if start != first {
			set(e, "StartValue", start)
		}
		relate(e, "Schema", r.schema(schema))
		specifier, err := r.typeSpecifier(typ)
		if err != nil {
			return err
		}
		relateParts(e, "TypeSpecifier", []*model.Element{specifier})
		note := func(name, value string) {
			if fitsDotNet(value) {
				e.Annotations = append(e.Annotations, &model.Annotation{Type: annOnline, Name: name, Properties: []model.Property{{Name: "Value", Value: value}}})
			}
		}
		note("[CurrentValue]", current)
		if last.Valid {
			note("[LastUsedValue]", last.String)
		}
		return nil
	})
}

// limits are the lowest and the highest value of a type that a sequence can have.
func limits(base string, precision int) (string, string) {
	switch base {
	case "tinyint":
		return "0", "255"
	case "smallint":
		return "-32768", "32767"
	case "int":
		return "-2147483648", "2147483647"
	case "bigint":
		return "-9223372036854775808", "9223372036854775807"
	}
	nines := strings.Repeat("9", precision)
	return "-" + nines, nines
}

// fitsDotNet tells whether .NET's decimal has the number. Extract leaves out the current value
// of a sequence that it does not have.
func fitsDotNet(value string) bool {
	n, ok := new(big.Int).SetString(value, 10)
	return ok && n.CmpAbs(maxDecimal) <= 0
}

var maxDecimal, _ = new(big.Int).SetString("79228162514264337593543950335", 10)

// synonyms reads them and finds the objects behind them, as a text can name the columns of
// those. Extract does not find a queue behind one.
func (r *reader) synonyms() error {
	r.synonymOf = map[int]int{}
	return r.query("synonyms", `
SELECT s.object_id, s.schema_id, s.name, s.base_object_name, ISNULL(n.srv, N''), ISNULL(n.db, N''), ISNULL(n.sch, N''), n.obj, n.own,
	ISNULL(o.object_id, 0), ISNULL(COALESCE(o.schema_id, t.schema_id), 0), ISNULL(COALESCE(o.name, t.name), N'')
FROM sys.synonyms s
CROSS APPLY (SELECT PARSENAME(s.base_object_name, 4) AS srv, PARSENAME(s.base_object_name, 3) AS db, PARSENAME(s.base_object_name, 2) AS sch, PARSENAME(s.base_object_name, 1) AS obj,
	CONVERT(bit, IIF(PARSENAME(s.base_object_name, 4) IS NULL AND DB_ID(PARSENAME(s.base_object_name, 3)) = DB_ID(), 1, 0)) AS own) n
CROSS APPLY (SELECT QUOTENAME(COALESCE(n.sch, IIF(n.own = 1, N'dbo', SCHEMA_NAME(s.schema_id)))) + N'.' + QUOTENAME(n.obj) AS here, QUOTENAME(ISNULL(n.sch, N'dbo')) + N'.' + QUOTENAME(n.obj) AS dbo) q
LEFT JOIN sys.objects o ON n.srv IS NULL AND (n.db IS NULL OR n.own = 1) AND o.object_id = COALESCE(OBJECT_ID(q.here), OBJECT_ID(q.dbo)) AND o.type <> 'SQ'
LEFT JOIN sys.types t ON n.srv IS NULL AND (n.db IS NULL OR n.own = 1) AND o.object_id IS NULL AND t.is_user_defined = 1 AND t.user_type_id = COALESCE(TYPE_ID(q.here), TYPE_ID(q.dbo))
ORDER BY s.object_id`, func(scan func(...any) error) error {
		var id, schema, base, baseSchema int
		var name, text, server, database, in, object, baseName string
		var own bool
		if err := scan(&id, &schema, &name, &text, &server, &database, &in, &object, &own, &base, &baseSchema, &baseName); err != nil {
			return err
		}
		if base != 0 {
			r.synonymOf[id] = base
		}
		from := r.schemaNames[schema]
		if own { // Extract drops the name of this database, but not the dot behind an empty schema
			text = "." + model.JoinName(object)
			if in != "" {
				text = model.JoinName(in, object)
			}
			database, from = "", "dbo"
		}
		e := r.add("SqlSynonym", model.JoinName(r.schemaNames[schema], name))
		setScript(e, "ForObjectScript", text)
		if baseName != "" {
			relate(e, "ForObject", refer(model.JoinName(r.schemaNames[baseSchema], baseName)))
		} else {
			relate(e, "ForObject", noTarget(server, database, in, object, from))
		}
		relate(e, "Schema", r.schema(schema))
		return nil
	})
}

// noTarget is the entry for what a synonym stands for, if that is not there; own is the schema in
// which the server looks first for a name without one. The
// numbers of the affinities are those of Extract; what they mean is not known.
func noTarget(server, database, schema, object, own string) model.Entry {
	prefix := ""
	switch {
	case server != "":
		prefix = model.JoinName(server, database) + "|"
	case database != "":
		prefix = model.JoinName(database) + "|"
	}
	var n model.Entry
	add := func(schema, kind, affinity string) {
		a := unresolvedName(prefix+model.JoinName(schema, object), kind)
		if affinity != "" {
			a.Properties = slices.Insert(a.Properties, 0, model.Property{Name: "Affinity", Value: affinity})
		}
		n.Unresolved = append(n.Unresolved, a)
	}
	first := schema
	if first == "" {
		first = "dbo"
	}
	add(first, "SqlTable", "1")
	add(first, "ISqlSynonymTarget", "")
	if schema == "" && prefix == "" && own != "dbo" {
		add(own, "ISqlSynonymTarget", "2")
		add(own, "SqlTable", "3")
	}
	return n
}
