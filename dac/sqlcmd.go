package dac

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// sqlBatch is a batch of a script of a package, as it goes to the server.
type sqlBatch struct {
	text  string
	count int // of GO 5
	line  int // of the script, from 1, that it begins on
}

var (
	goLine = regexp.MustCompile(`(?i)^\s*GO(?:\s+([0-9]+))?\s*(?:--.*)?$`)
	// Not the :: of a function of the server.
	commandLine = regexp.MustCompile(`^\s*:\s*([A-Za-z]+)(?:\s+(.*?))?\s*$`)
	setting     = regexp.MustCompile(`^([^()\s"]+)(?:\s+(?:"((?:[^"]|"")*)"|(\S+)))?$`)
)

// batchesOf does what sqlcmd does with a script before the server gets it: GO lines, :setvar, and the values of variables, whose names are
// in lower case in values. A :setvar counts from its line on, and stays in values. Neither a GO nor a command in a literal, in a name or in a
// block comment is one, and no variable in a comment. What sqlpackage does not do either, such as :r, is an error.
func batchesOf(script string, values map[string]string) ([]sqlBatch, error) {
	var out []sqlBatch
	var problems []error
	var missing []string
	var text strings.Builder
	var x lexer
	start, n := 1, 0
	end := func(count int) {
		if strings.TrimSpace(text.String()) != "" {
			out = append(out, sqlBatch{text: text.String(), count: count, line: start})
		}
		text.Reset()
		start = n + 1
	}
	for line := range strings.Lines(strings.TrimPrefix(script, "\ufeff")) {
		n++
		if x == (lexer{}) {
			if m := goLine.FindStringSubmatch(strings.TrimRight(line, "\r\n")); m != nil {
				count := 1
				if m[1] != "" {
					var err error
					if count, err = strconv.Atoi(m[1]); err != nil {
						problems = append(problems, fmt.Errorf("line %d: GO %s", n, m[1]))
					}
				}
				end(count)
				continue
			}
			if m := commandLine.FindStringSubmatch(line); m != nil {
				if err := command(strings.ToLower(m[1]), m[2], values); err != nil {
					problems = append(problems, fmt.Errorf("line %d: %w", n, err))
				}
				text.WriteString("\n") // the server counts the lines
				continue
			}
		}
		for len(line) > 0 {
			i, isComment := x.next(line)
			part := line[:i]
			if !isComment {
				part = anyVariable.ReplaceAllStringFunc(part, func(v string) string {
					name := v[2 : len(v)-1]
					value, ok := values[strings.ToLower(name)]
					if !ok && !slices.Contains(missing, name) {
						missing = append(missing, name)
					}
					return value
				})
			}
			text.WriteString(part)
			line = line[i:]
		}
	}
	end(1)
	if len(missing) > 0 {
		problems = append(problems, fmt.Errorf("SQLCMD variables have no value: %s", strings.Join(missing, ", ")))
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("%w: %w", ErrOptions, errors.Join(problems...))
	}
	return out, nil
}

// command does a command of sqlcmd.
func command(name, rest string, values map[string]string) error {
	switch name {
	case "setvar":
		m := setting.FindStringSubmatch(rest)
		if m == nil {
			return fmt.Errorf(":setvar %s is not valid", rest)
		}
		key := strings.ToLower(m[1])
		if value := strings.TrimSpace(strings.TrimPrefix(rest, m[1])); value == "" {
			delete(values, key)
		} else {
			values[key] = strings.ReplaceAll(m[2], `""`, `"`) + m[3]
		}
		return nil
	case "on":
		// An error ends sqlpackage with a failure also after :on error ignore, and here at once.
		if f := strings.Fields(strings.ToLower(rest)); len(f) == 2 && f[0] == "error" && (f[1] == "exit" || f[1] == "ignore") {
			return nil
		}
	}
	return fmt.Errorf("the command :%s of sqlcmd is not supported here", name)
}

// lexer is where a line of T-SQL begins: in nothing, if it is zero.
type lexer struct {
	closer byte // of a literal or a name
	depth  int  // of block comments
}

// next is the length of the part that line begins with, which is either a comment or has none.
func (x *lexer) next(line string) (n int, isComment bool) {
	if x.depth > 0 {
		for i := 0; i < len(line); i++ {
			switch {
			case strings.HasPrefix(line[i:], "/*"):
				x.depth++
				i++
			case strings.HasPrefix(line[i:], "*/"):
				x.depth--
				i++
				if x.depth == 0 {
					return i + 1, true
				}
			}
		}
		return len(line), true
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case x.closer != 0:
			if c != x.closer {
				continue
			}
			if i+1 < len(line) && line[i+1] == c { // a doubled one is a character
				i++
			} else {
				x.closer = 0
			}
		case c == '\'' || c == '"':
			x.closer = c
		case c == '[':
			x.closer = ']'
		case strings.HasPrefix(line[i:], "--"):
			if i > 0 {
				return i, false
			}
			return len(line), true
		case strings.HasPrefix(line[i:], "/*"):
			if i > 0 {
				return i, false
			}
			x.depth = 1
			n, _ := x.next(line[2:])
			return n + 2, true
		}
	}
	return len(line), false
}
