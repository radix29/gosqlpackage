package module

import (
	"slices"
	"strings"

	"github.com/radix29/gosmo/tsql"
)

// TextOptions are the differences between two texts that do not count.
type TextOptions struct {
	Space       bool // white space between the tokens
	Comments    bool // but not the white space around them
	KeywordCase bool // of the reserved words
	Semicolons  bool
	// FoldNames takes names that differ in their case only for the same one.
	FoldNames bool
}

func (o TextOptions) exact() bool { return !o.Space && !o.Comments && !o.KeywordCase && !o.Semicolons }

// Same compares two texts of T-SQL. With an option but FoldNames on it compares tokens, and
// then a name is the same with brackets and without, and a line end is one however it is written.
// What is in quotes counts to the character. A text that cannot be cut up is the same only as itself.
func Same(a, b string, o TextOptions) bool {
	if a == b {
		return true
	}
	if o.exact() {
		return false
	}
	x, ok := pieces(a, o)
	y, ok2 := pieces(b, o)
	return ok && ok2 && slices.Equal(x, y)
}

// Canonical is an expression in a form that is the same for two that differ only in what the
// options of Same are for, or in parentheses around the whole or around a constant, which
// the server adds. What cannot be cut up stays as it is.
func Canonical(expression string, foldNames bool) string {
	ps, ok := pieces(expression, TextOptions{Space: true, Comments: true, KeywordCase: true, Semicolons: true, FoldNames: foldNames})
	if !ok {
		return expression
	}
	out := make([]string, 0, len(ps))
	for _, p := range bare(ps) {
		if p.kind == tokenQuoted && !strings.HasPrefix(p.text, `"`) {
			p.text = tsql.QuoteName(p.text)
		}
		out = append(out, p.text)
	}
	return strings.Join(out, " ")
}

// piece is a token, or what is between two of them, in the form that is compared.
type piece struct {
	kind tokenKind // tokenEnd for white space and comments
	text string
}

func pieces(text string, o TextOptions) ([]piece, bool) {
	all, ok := tokens(text)
	if !ok {
		return nil, false
	}
	var out []piece
	gap := func(from, to int) {
		if s := between(text[from:to], o); s != "" {
			if n := len(out); n > 0 && out[n-1].kind == tokenEnd { // a semicolon was between them
				out[n-1].text += s
			} else {
				out = append(out, piece{text: s})
			}
		}
	}
	end := 0
	for i, t := range all {
		gap(end, t.start)
		end = t.end
		p := piece{t.kind, t.text}
		switch {
		case t.is(";") && o.Semicolons:
			continue
		case t.kind == tokenQuoted && text[t.start] == '"':
			p.text = text[t.start:t.end] // a string, with QUOTED_IDENTIFIER off
		case t.kind == tokenQuoted:
			p.text = foldName(t.text, o)
		case t.kind == tokenWord && tsql.IsReservedKeyword(t.text) && (i == 0 || !all[i-1].is(".")):
			p.kind = tokenSymbol // so that it is not the name in brackets
			if o.KeywordCase {
				p.text = strings.ToUpper(t.text)
			}
		case t.kind == tokenWord:
			p.kind, p.text = tokenQuoted, foldName(t.text, o)
		case t.kind == tokenNumber:
			p.text = strings.ToLower(t.text)
		}
		out = append(out, p)
	}
	gap(end, len(text))
	return out, true
}

func foldName(s string, o TextOptions) string {
	if o.FoldNames {
		return strings.ToLower(s)
	}
	return s
}

// between is what counts of the white space and the comments in s.
func between(s string, o TextOptions) string {
	var b strings.Builder
	for sp := range tsql.Spans(s) {
		if sp.IsComment() && !o.Comments || !sp.IsComment() && !o.Space {
			b.WriteString(s[sp.Start:sp.End])
		}
	}
	return strings.ReplaceAll(b.String(), "\r\n", "\n")
}

// bare takes the parentheses off that are around all of ps, and off each constant that is
// not the list of IN or the arguments of a function.
func bare(ps []piece) []piece {
	open, closed := piece{tokenSymbol, "("}, piece{tokenSymbol, ")"}
	var out []piece
	for _, p := range ps {
		out = append(out, p)
		for n := len(out); n >= 3 && out[n-1] == closed && out[n-3] == open && (out[n-2].kind == tokenNumber || out[n-2].kind == tokenLiteral); n = len(out) {
			if n > 3 && (out[n-4].kind != tokenSymbol || len(out[n-4].text) > 1 || out[n-4] == closed) {
				break
			}
			out = append(out[:n-3], out[n-2])
		}
	}
	for len(out) > 2 && out[0] == open && out[len(out)-1] == closed {
		depth, whole := 0, true
		for i, p := range out {
			switch p {
			case open:
				depth++
			case closed:
				depth--
			}
			if depth == 0 && i < len(out)-1 {
				whole = false
				break
			}
		}
		if !whole {
			break
		}
		out = out[1 : len(out)-1]
	}
	return out
}
