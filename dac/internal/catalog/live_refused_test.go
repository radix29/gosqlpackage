//go:build livedb

package catalog

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

// What testdata/refused.sql has is refused, each with its reason, and Microsoft's Publish makes
// a database of the rest.
func TestLiveRefused(t *testing.T) {
	live := connect(t)
	const name = "gosmo_catalog_refused"
	live.create(t, name, "testdata/refused.sql")
	db := live.smo.DatabaseRef(name)
	m, _, err := Read(t.Context(), db, Options{})
	refusal, ok := errors.AsType[*RefusedError](err)
	if !ok || m != nil {
		t.Fatalf("%v, %v", m, err)
	}
	m, refused, err := Read(t.Context(), db, Options{AllowUnsupportedObjects: true})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	stops := map[string]bool{}
	for _, r := range refusal.Refused {
		stops[r.String()] = true
	}
	for _, r := range refused {
		s := r.String()
		if stops[s] == r.Lost {
			t.Errorf("%s: lost %v, refused without the option %v", s, r.Lost, stops[s])
		}
		if r.Lost {
			s = "lost " + s
		}
		got = append(got, s)
	}
	b, err := os.ReadFile("testdata/refused.txt")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for line := range strings.Lines(string(b)) { // each begins with the first version that has it; lost is a warning
		since, text, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		if n, err := strconv.Atoi(since); err != nil {
			t.Fatal(err)
		} else if live.major >= n {
			want = append(want, text)
		}
	}
	for _, s := range got {
		if !slices.Contains(want, s) {
			t.Errorf("listed: %s", s)
		}
	}
	for _, s := range want {
		if !slices.Contains(got, s) {
			t.Errorf("not listed: %s", s)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d are listed, want %d", len(got), len(want))
	}

	x := m.Index()
	for _, top := range m.Elements {
		walk(top, func(e *model.Element) {
			for _, r := range e.Relationships {
				for _, n := range r.Entries {
					if n.Reference != nil && n.Reference.External == "" && len(x.Find(*n.Reference)) == 0 {
						t.Errorf("%s %s: its %s %s is not there", top.Type, top.Name, r.Name, n.Name())
					}
				}
			}
		})
	}
	ours := filepath.Join(t.TempDir(), "ours.dacpac")
	var text bytes.Buffer
	if err := m.Write(&text); err != nil {
		t.Fatal(err)
	}
	if err := oracle.WriteWithModel(filepath.Join("../../testdata/packages", strconv.Itoa(live.major), "empty.dacpac"), ours, text.Bytes()); err != nil {
		t.Fatal(err)
	}
	live.create(t, name+"_2", "")
	if err := live.tool.Publish(t.Context(), live.server, ours, name+"_2"); err != nil {
		t.Error(err)
	}
}
