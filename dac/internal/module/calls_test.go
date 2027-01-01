package module

import (
	"fmt"
	"strings"
	"testing"
)

func TestCalls(t *testing.T) {
	isFunction := func(parts []string) bool {
		return len(parts) == 2 && parts[0] == "dbo" && strings.EqualFold(parts[1], "f")
	}
	for _, c := range []struct{ in, want string }{
		{"a > 1", "[] [a]"},
		{"dbo.f(a, (b + 1), ',') + c", `["dbo.f(a, (b + 1), ',')": "a" " (b + 1)" " ','"] [c]`},
		{"[dbo] . [F] ( /* ) */ )", `["[dbo] . [F] ( /* ) */ )":] []`},
		{"dbo.f(dbo.f(a, 1), 2)", `["dbo.f(dbo.f(a, 1), 2)": "dbo.f(a, 1)" " 2"] []`},
		{"dbo.g(a)", "[] [dbo g a]"},
		{"x.dbo.f(a)", "[] [x dbo f a]"}, // of another database
		{"geo.STArea() > 1", "[] [geo STArea]"},
		{"'A' + str(next value for dbo.[s q])", `["next value for dbo.[s q]":] [str]`},
		{"next + value", "[] [next value]"},
		{"[next] value for x", "[] [next value for x]"},
		{"a) ; drop table x; select (1", "refused"},
		{"(a", "refused"},
		{"a'", "refused"},
		{"a /* ", "refused"},
		{"')' + [(] -- )", "[] [(]"},
	} {
		calls, names, ok := Calls(c.in, isFunction)
		var out []string
		for _, x := range calls {
			s := fmt.Sprintf("%q:", c.in[x.Start:x.End])
			for _, a := range x.Args {
				s += fmt.Sprintf(" %q", a)
			}
			out = append(out, s)
		}
		got := fmt.Sprint(out, names)
		if !ok {
			got = "refused"
		}
		if got = strings.ReplaceAll(got, `\"`, `"`); got != c.want {
			t.Errorf("%q: got %s, want %s", c.in, got, c.want)
		}
	}
}
