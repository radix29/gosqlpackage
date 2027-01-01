package module

import "testing"

func TestSame(t *testing.T) {
	all := TextOptions{Space: true, Comments: true, KeywordCase: true, Semicolons: true, FoldNames: true}
	for _, c := range []struct {
		a, b string
		o    TextOptions
		same bool
	}{
		{"SELECT a", "SELECT a", TextOptions{}, true},
		{"SELECT a", "SELECT  a", TextOptions{FoldNames: true}, false},
		{"SELECT a;\r\n-- x\r\nRETURN", "select [A] RETURN", all, true},
		{"SELECT a /* x */ b", "SELECT a  b", TextOptions{Comments: true}, true},
		{"SELECT a /* x */ b", "SELECT a b", TextOptions{Comments: true}, false},
		{"SELECT a; RETURN", "SELECT a RETURN", TextOptions{Semicolons: true}, true},
		{"SELECT a ; RETURN", "SELECT a  RETURN", TextOptions{Semicolons: true}, true},
		{"SELECT a", "SELECT A", TextOptions{Space: true}, false},
		{"SELECT USER", "SELECT [USER]", all, false},
		{"SELECT 1e5", "SELECT 1E5", all, true},
		{"SELECT 'a'", "SELECT 'A'", all, false},
		{"SELECT 'a b'", "SELECT 'a  b'", all, false},
		{"SELECT 'a--b'", "SELECT 'a'", all, false},
		{"SELECT \"a\"", "SELECT 'a'", all, false},
		{"SELECT 1 a", "SELECT 1 b", all, false},
		{"SELECT 'a", "SELECT  'a", all, false}, // no end: only the same as itself
		{"SELECT [a]]b]", "SELECT [a]", all, false},
	} {
		if got := Same(c.a, c.b, c.o); got != c.same {
			t.Errorf("%q and %q, %+v: %v", c.a, c.b, c.o, got)
		}
		if got := Same(c.b, c.a, c.o); got != c.same {
			t.Errorf("%q and %q, %+v: %v", c.b, c.a, c.o, got)
		}
	}
}

func TestCanonical(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"((0))", "0"},
		{"([a]>(0))", "[a] > 0"},
		{"a > 0", "[a] > 0"},
		{"(a>0) and (b>0)", "( [a] > 0 ) AND ( [b] > 0 )"}, // not one pair around it all
		{"a in ('x')", "[a] IN ( 'x' )"},                   // the list, not a constant
		{"f(1)", "[f] ( 1 )"},
		{"[dbo].[F]((1))", "[dbo] . [f] ( 1 )"},
		{"-(1)", "- 1"},
		{"()", "( )"},
		{"", ""},
		{"'a", "'a"},
	} {
		if got := Canonical(c.in, true); got != c.want {
			t.Errorf("%q: got %q, want %q", c.in, got, c.want)
		}
	}
}
