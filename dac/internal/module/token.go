package module

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/radix29/gosmo/tsql"
)

type tokenKind uint8

const (
	tokenEnd     tokenKind = iota // after the last one
	tokenWord                     // a keyword, a name without quotes, @x
	tokenQuoted                   // [x] or "x"
	tokenLiteral                  // 'x' or N'x'
	tokenNumber                   // 1.5, 0x1F, without a sign
	tokenSymbol                   // one character, a currency sign among them
)

// token is a piece of the text between white space and comments.
type token struct {
	kind       tokenKind
	start, end int
	text       string // as written, a quoted name without its quotes
}

// is tells whether t is the keyword or the symbol s. A name in quotes is neither.
func (t token) is(s string) bool {
	return (t.kind == tokenWord || t.kind == tokenSymbol) && strings.EqualFold(t.text, s)
}

func (t token) isAny(words ...string) bool {
	for _, s := range words {
		if t.is(s) {
			return true
		}
	}
	return false
}

// tokens cuts text up. It is false when a comment or something in quotes has no end.
func tokens(text string) ([]token, bool) {
	var out []token
	for sp := range tsql.Spans(text) {
		switch {
		case !sp.Closed:
			return nil, false
		case sp.IsComment():
		case sp.IsLiteral():
			out = append(out, token{tokenLiteral, sp.Start, sp.End, text[sp.Start:sp.End]})
		case sp.IsQuoted():
			out = append(out, token{tokenQuoted, sp.Start, sp.End, sp.Unescape(text)})
		default:
			for i := sp.Start; i < sp.End; {
				r, size := utf8.DecodeRuneInString(text[i:sp.End])
				kind, end := tokenSymbol, i+size
				switch {
				case isSpace(r):
					i = end
					continue
				case r != '$' && isWord(r) && !isDigit(text[i]):
					kind = tokenWord
					for end < sp.End {
						r, size := utf8.DecodeRuneInString(text[end:sp.End])
						if !isWord(r) {
							break
						}
						end += size
					}
				case isDigit(text[i]), r == '.' && end < sp.End && isDigit(text[end]):
					kind, end = tokenNumber, i+numberLen(text[i:sp.End])
				}
				out = append(out, token{kind, i, end, text[i:end]})
				i = end
			}
		}
	}
	return out, true
}

// isSpace tells what SQL Server takes as white space, tried with every character:
// more than unicode.IsSpace.
func isSpace(r rune) bool {
	return 0 < r && r <= ' ' || r == '\u200b' || unicode.IsSpace(r)
}

// isWord tells whether r can be in a name without quotes. SQL Server knows only the
// letters of an old Unicode; which they are matters to no text that it took.
func isWord(r rune) bool {
	if r < utf8.RuneSelf {
		return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || strings.ContainsRune("_@#$", r)
	}
	return !isSpace(r) && !unicode.Is(unicode.Sc, r)
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// numberLen is the length of the number at the start of s. As for the server, 1as is
// a number and a word, and 1e and 0x are numbers.
func numberLen(s string) int {
	if len(s) > 1 && s[0] == '0' && s[1]|0x20 == 'x' {
		i := 2
		for i < len(s) && (isDigit(s[i]) || 'a' <= s[i]|0x20 && s[i]|0x20 <= 'f') {
			i++
		}
		return i
	}
	i := 0
	digits := func() {
		for i < len(s) && isDigit(s[i]) {
			i++
		}
	}
	digits()
	if i < len(s) && s[i] == '.' {
		i++
		digits()
	}
	if i < len(s) && s[i]|0x20 == 'e' {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		digits()
	}
	return i
}
