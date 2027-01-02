//go:build livedb

package catalog

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	viewUsed = regexp.MustCompile(`\bsys\.(\w+)(?:\s+(\w+))?`)
	word     = regexp.MustCompile(`(?:(\w+)\.)?(\w+)`)
	texts    = regexp.MustCompile(`'(?:[^']|'')*'`)
	keywords = []string{"WHERE", "ORDER", "GROUP", "ON", "JOIN", "LEFT", "CROSS", "UNION"}
)

// usedIn adds the columns that a query uses, as view.column, to used, and each view.
func usedIn(t *testing.T, query string, used map[string]bool) {
	query = texts.ReplaceAllString(query, "''")
	of := map[string]string{} // aliases
	for _, x := range viewUsed.FindAllStringSubmatch(query, -1) {
		view, alias := x[1], x[2]
		used[view] = true
		if slices.Contains(keywords, strings.ToUpper(alias)) {
			alias = ""
		}
		if other := of[alias]; alias != "" && other != "" && other != view {
			t.Errorf("%s is both %s and %s, so that this test cannot tell their columns apart, in\n%s", alias, other, view, query)
		}
		if alias != "" {
			of[alias] = view
			continue
		}
		for _, w := range word.FindAllStringSubmatch(query, -1) {
			if w[1] == "" {
				used[view+"."+w[2]] = true
			}
		}
	}
	for _, w := range word.FindAllStringSubmatch(query, -1) {
		if view := of[w[1]]; view != "" {
			used[view+"."+w[2]] = true
		}
	}
}

// Each view of the catalog and each column of a view that Read uses is used, or is in
// testdata/passed_over.txt with the reason why it is not. A new version of SQL Server adds some:
// what they tell belongs into searches, or into a query of Read, or into that file.
func TestLiveColumns(t *testing.T) {
	live := connect(t)
	f := catalog(t, nil)
	f.Info.ProductVersion = live.smo.Info().ProductVersion
	if _, _, err := Read(t.Context(), f.Server().DatabaseRef("d"), Options{Routes: true}); err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, q := range f.Queries() {
		if !strings.Contains(q.Text, inventoryQuery) && !strings.Contains(q.Text, "sys.all_objects") {
			usedIn(t, q.Text, used)
		}
	}
	for _, s := range searches {
		usedIn(t, s.query, used)
	}

	b, err := os.ReadFile("testdata/passed_over.txt")
	if err != nil {
		t.Fatal(err)
	}
	passed := map[string]bool{} // whether it was there
	repeats := map[string][]string{}
	for line := range strings.Lines(string(b)) {
		names, reason, _ := strings.Cut(strings.TrimSpace(line), ": ")
		if strings.HasPrefix(line, "#") || names == "" {
			continue
		}
		if reason == "" {
			t.Errorf("no reason: %s", names)
		}
		for name := range strings.FieldsSeq(names) {
			if view, other, ok := strings.Cut(name, "="); ok {
				repeats[view] = append(repeats[view], other)
				continue
			}
			passed[name] = false
		}
	}

	rows, err := live.db.QueryContext(t.Context(), `SELECT v.name, c.name FROM sys.all_objects v JOIN sys.all_columns c ON c.object_id = v.object_id
WHERE v.schema_id = 4 AND v.type = 'V' AND v.name NOT LIKE 'dm[_]%' AND v.name NOT LIKE 'sys%' ORDER BY v.name, c.column_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	there := map[string]bool{}
	var all [][2]string
	for rows.Next() {
		var c [2]string
		if err := rows.Scan(&c[0], &c[1]); err != nil {
			t.Fatal(err)
		}
		all = append(all, c)
		there[c[0]], there[c[0]+"."+c[1]] = true, true
	}
	if err := rows.Err(); err != nil || len(all) < 2000 {
		t.Fatalf("%d columns, %v", len(all), err)
	}
	seen := map[string]bool{}
	for _, c := range all {
		view, column := c[0], c[0]+"."+c[1]
		if _, ok := passed[view]; ok {
			passed[view] = true
			if used[view] {
				t.Errorf("%s is used and passed over", view)
			}
			continue
		}
		if !used[view] {
			if !seen[view] {
				t.Errorf("the view %s is not used, nor passed over", view)
			}
			seen[view] = true
			continue
		}
		if used[column] {
			if _, ok := passed[column]; ok {
				t.Errorf("%s is used and passed over", column)
			}
			continue
		}
		if base, ok := strings.CutSuffix(column, "_desc"); ok && there[base] || used[column+"_desc"] {
			continue // the number in words
		}
		if slices.ContainsFunc(repeats[view], func(other string) bool { return there[other+"."+c[1]] }) {
			continue
		}
		found := false
		for _, name := range []string{column, view + ".*", "*." + c[1]} {
			if _, ok := passed[name]; ok {
				passed[name], found = true, true
				break
			}
		}
		if !found {
			t.Errorf("the column %s is not used, nor passed over", column)
		}
	}
	const newest = 17
	for name, found := range passed {
		if !found && live.major == newest {
			t.Errorf("%s is passed over, and not there", name)
		}
	}
	for _, s := range searches {
		if live.major == newest && s.needs != "" && !there[s.needs] && s.needs != "database_event_sessions" { // of Azure
			t.Errorf("%s, which a search needs, is not there", s.needs)
		}
	}
}
