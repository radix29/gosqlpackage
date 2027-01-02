package model

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

var variable = regexp.MustCompile(`\$\(([^()\s]+)\)`)

// Variables is the SQLCMD variables that the project of the package declares, in its order.
func (m *Model) Variables() []string {
	var out []string
	for _, c := range m.CustomData {
		if c.Category != "SqlCmdVariables" {
			continue
		}
		for _, x := range c.Metadata {
			out = append(out, x.Name)
		}
	}
	return out
}

// Substitute is a copy of m with the values of SQLCMD variables in the place of $(Name), in texts and in names. The
// value of a name that is not one of values, in any case, is not known, and it stays. written is each string that has changed, by
// element of the copy: what it is now and what it was.
func (m *Model) Substitute(values map[string]string) (out *Model, written map[*Element][][2]string) {
	known := map[string]string{}
	for name, v := range values {
		known[strings.ToLower(name)] = v
	}
	out, written = m.Clone(), map[*Element][][2]string{}
	var top *Element
	set := func(s *string, inName bool) {
		if !strings.Contains(*s, "$(") {
			return
		}
		was := *s
		*s = variable.ReplaceAllStringFunc(was, func(v string) string {
			value, ok := known[strings.ToLower(v[2:len(v)-1])]
			if !ok {
				return v
			}
			if inName {
				value = strings.ReplaceAll(value, "]", "]]")
			}
			return value
		})
		if *s == was {
			return
		}
		pairs := [][2]string{{*s, was}}
		if inName {
			pairs = nil
			now, err := SplitName(*s)
			before, err2 := SplitName(was)
			for i := 0; err == nil && err2 == nil && len(now) == len(before) && i < len(now); i++ {
				if now[i] != before[i] {
					pairs = append(pairs, [2]string{JoinName(now[i]), JoinName(before[i])})
				}
			}
		}
		for _, p := range pairs {
			if !slices.Contains(written[top], p) {
				written[top] = append(written[top], p)
			}
		}
	}
	annotations := func(as []*Annotation) {
		for _, a := range as {
			set(&a.Name, true)
			for i := range a.Properties {
				set(&a.Properties[i].Value, false)
			}
		}
	}
	var walk func(e *Element)
	walk = func(e *Element) {
		whole := false
		if e.Annotation(annModuleText) != nil {
			_, whole = e.ModuleText()
		}
		set(&e.Name, true)
		for i := range e.Properties {
			set(&e.Properties[i].Value, false)
		}
		annotations(e.Annotations)
		for _, r := range e.Relationships {
			for _, n := range r.Entries {
				if n.Element != nil {
					walk(n.Element)
				}
				if n.Reference != nil {
					set(&n.Reference.Name, true)
				}
				annotations(n.Unresolved)
			}
		}
		if whole {
			e.measure()
		}
	}
	for _, e := range out.Elements {
		top = e
		walk(e)
	}
	return out, written
}

// measure sets the length that the file gives for the text of a module to what it is.
func (e *Element) measure() {
	text, ok := e.ModuleText()
	if ok {
		return
	}
	n := 0
	for _, r := range text {
		n += utf16.RuneLen(r)
	}
	e.Annotation(annModuleText).Property("Length").Value = strconv.Itoa(n)
}
