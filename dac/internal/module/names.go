package module

import "strings"

// NameUse is a name in a text: of an object, a column, a variable, or a keyword, which it does not
// tell apart.
type NameUse struct {
	Parts []string // without quotes; one left out, as in db..t, is empty
	// Before is the keyword or symbol that stands before the name, in upper case: EXEC
	// also for EXEC @i = p, and NEXT VALUE FOR in full. It is empty behind anything else.
	Before string
	Call   bool   // an opening parenthesis follows
	Alias  string // the word that follows, with AS or without, and all in the parentheses
}

// Names lists the names in a text, such as the body of a module. With QUOTED_IDENTIFIER
// off, what is in double quotes is a string. It is nil for a text that Parse refuses for
// its quotes and comments.
func Names(text string, quotedIdentifiers bool) []NameUse {
	all, ok := tokens(text)
	if !ok {
		return nil
	}
	if !quotedIdentifiers {
		for i := range all {
			if all[i].kind == tokenQuoted && text[all[i].start] == '"' {
				all[i].kind = tokenLiteral
			}
		}
	}
	closing := make([]int, len(all)) // by the index of the opening parenthesis
	var open []int
	for i, t := range all {
		switch n := len(open); {
		case t.is("("):
			open = append(open, i)
		case t.is(")") && n > 0:
			closing[open[n-1]] = i
			open = open[:n-1]
		}
	}
	at := func(i int) token {
		if 0 <= i && i < len(all) {
			return all[i]
		}
		return token{}
	}
	isName := func(i int) bool { k := at(i).kind; return k == tokenWord || k == tokenQuoted }

	var out []NameUse
	for i := 0; i < len(all); i++ {
		if !isName(i) || all[i].is("AS") { // reserved, but the word most often before a name
			continue
		}
		n := NameUse{Parts: []string{all[i].text}, Before: before(at, i)}
		for at(i + 1).is(".") {
			switch {
			case isName(i + 2):
				i += 2
				n.Parts = append(n.Parts, all[i].text)
				continue
			case at(i+2).is(".") && isName(i+3):
				i += 3
				n.Parts = append(n.Parts, "", all[i].text)
				continue
			}
			break
		}
		next := i + 1
		if n.Call = at(next).is("("); n.Call && closing[next] > 0 {
			next = closing[next] + 1
		}
		if at(next).is("AS") {
			next++
		}
		if isName(next) && !at(next+1).isAny(".", "(") {
			n.Alias = all[next].text
		}
		out = append(out, n)
	}
	return out
}

// before is what [NameUse.Before] has for the token i.
func before(at func(int) token, i int) string {
	t := at(i - 1)
	switch {
	case t.is("=") && strings.HasPrefix(at(i-2).text, "@") && at(i-3).isAny("EXEC", "EXECUTE"), t.is("EXECUTE"):
		return "EXEC"
	case t.is("FOR") && at(i-2).is("VALUE") && at(i-3).is("NEXT"):
		return "NEXT VALUE FOR"
	case t.kind == tokenWord, t.kind == tokenSymbol:
		return strings.ToUpper(t.text)
	}
	return ""
}

// SearchesFullText tells whether a text has a predicate or a function of full-text search. The server
// creates a module with one only when the full-text index is there, a procedure too.
func SearchesFullText(text string) bool {
	all, _ := tokens(text)
	for i, t := range all {
		if t.isAny("CONTAINS", "FREETEXT", "CONTAINSTABLE", "FREETEXTTABLE", "SEMANTICKEYPHRASETABLE", "SEMANTICSIMILARITYTABLE", "SEMANTICSIMILARITYDETAILSTABLE") &&
			i+1 < len(all) && all[i+1].is("(") && (i == 0 || !all[i-1].is(".")) {
			return true
		}
	}
	return false
}
