package dac

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestBatchesOf(t *testing.T) {
	for _, c := range []struct {
		script string
		want   []string // the line, how often, and the text
	}{
		{"\ufeffa\r\nGO\r\n\r\ngo 3 -- c\n b\n  Go--x\nc", []string{"1 1 a\r\n", "5 1  b\n", "7 1 c"}},
		{"a\nGO 2\nb\nGO 0", []string{"1 2 a\n", "3 0 b\n"}},
		{"GO;\nGO x\nGOTO y\nGO 1 2", []string{"1 1 GO;\nGO x\nGOTO y\nGO 1 2"}},
		{"'x''\nGO\n' + [a]]'\nGO\n] + \"\nGO\n\"/* /* */\nGO\n'*/\nGO\nz", []string{"1 1 'x''\nGO\n' + [a]]'\nGO\n] + \"\nGO\n\"/* /* */\nGO\n'*/\n", "11 1 z"}},
		{"[a]]']\nGO\nb", []string{"1 1 [a]]']\n", "3 1 b"}},
		{"-- it's\nGO\n1--5'\nGO\nz", []string{"1 1 -- it's\n", "3 1 1--5'\n", "5 1 z"}},
		{"'$(region) $(Region)' [$(Region)] -- $(nope)\n/* $(nope) */ $(Region) $( x $()", []string{"1 1 'north north' [north] -- $(nope)\n/* $(nope) */ north $( x $()"}},
		{"$(Region)\n:setvar Region \"a \"\"b\"\"\"\n$(Region)\n :SetVar x y\n$(x)", []string{"1 1 north\n\na \"b\"\n\ny"}},
		{":on error exit\n::fn_x()\n':r x\n:r x'", []string{"1 1 \n::fn_x()\n':r x\n:r x'"}},
		{" \n\t\nGO\n", nil},
	} {
		got, err := batchesOf(c.script, map[string]string{"region": "north"})
		if err != nil {
			t.Errorf("%q: %v", c.script, err)
			continue
		}
		var is []string
		for _, b := range got {
			is = append(is, fmt.Sprintf("%d %d %s", b.line, b.count, b.text))
		}
		if !slices.Equal(is, c.want) {
			t.Errorf("%q:\n got %q\nwant %q", c.script, is, c.want)
		}
	}
	for script, says := range map[string]string{
		"a\n:r other.sql":             "line 2: the command :r of sqlcmd",
		":connect x":                  ":connect",
		":on error maybe":             ":on",
		":setvar":                     ":setvar",
		":setvar a b c":               ":setvar a b c",
		"$(nope) $(Nope2) $(nope)":    "no value: nope, Nope2",
		":setvar Region\n'$(Region)'": "no value: Region",
		"a\nGO 99999999999999999999999999999999\n": "line 2: GO 9",
	} {
		if _, err := batchesOf(script, map[string]string{"region": "north"}); !errors.Is(err, ErrOptions) || !strings.Contains(err.Error(), says) {
			t.Errorf("%q: %v", script, err)
		}
	}
}
