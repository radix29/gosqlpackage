package module

// Call is where an expression calls a function of a user, or asks a sequence for a value.
type Call struct {
	Parts      []string // of the name, without quotes
	Sequence   bool     // NEXT VALUE FOR
	Start, End int      // in the text, from the name or NEXT to the closing parenthesis
	Args       []string // as written
}

// Calls finds the outermost calls in an expression of the functions that isFunction knows, and the
// names outside them, keywords among those. It is false for a text that is no expression
// by itself: one that has quotes or a comment without an end, or closes a parenthesis
// that it did not open. Any other stays within the parentheses that are put around it.
func Calls(expression string, isFunction func(parts []string) bool) (calls []Call, names []string, ok bool) {
	all, ok := tokens(expression)
	if !ok {
		return nil, nil, false
	}
	closing := map[int]int{}
	var open []int
	for i, t := range all {
		switch n := len(open); {
		case t.is("("):
			open = append(open, i)
		case t.is(")"):
			if n == 0 {
				return nil, nil, false
			}
			closing[open[n-1]] = i
			open = open[:n-1]
		}
	}
	if len(open) > 0 {
		return nil, nil, false
	}
	isName := func(i int) bool { return i < len(all) && (all[i].kind == tokenWord || all[i].kind == tokenQuoted) }
	symbol := func(i int, s string) bool { return i < len(all) && all[i].is(s) }
	// name is the parts of the name at i, and what comes behind it.
	name := func(i int) (parts []string, next int) {
		for parts = append(parts, all[i].text); symbol(i+1, ".") && isName(i+2); i += 2 {
			parts = append(parts, all[i+2].text)
		}
		return parts, i + 1
	}
	for i := 0; i < len(all); {
		if !isName(i) {
			i++
			continue
		}
		if all[i].is("NEXT") && symbol(i+1, "VALUE") && symbol(i+2, "FOR") && isName(i+3) {
			parts, next := name(i + 3)
			calls = append(calls, Call{Parts: parts, Sequence: true, Start: all[i].start, End: all[next-1].end})
			i = next
			continue
		}
		parts, next := name(i)
		if !symbol(next, "(") || !isFunction(parts) {
			names = append(names, parts...)
			i = next
			continue
		}
		last := closing[next]
		c := Call{Parts: parts, Start: all[i].start, End: all[last].end}
		from := all[next].end
		for j := next + 1; j < last; j++ {
			if k, ok := closing[j]; ok {
				j = k
			} else if all[j].is(",") {
				c.Args = append(c.Args, expression[from:all[j].start])
				from = all[j].end
			}
		}
		if last > next+1 {
			c.Args = append(c.Args, expression[from:all[last].start])
		}
		calls = append(calls, c)
		i = last + 1
	}
	return calls, names, true
}
