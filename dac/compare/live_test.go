//go:build livedb

// What sqlpackage ignores under which option. It needs the tool and no server:
//
//	go test -tags livedb ./dac/compare -run 'TestLive(Options|Cases)' -timeout 60m
//
// -update-options writes testdata anew, which takes three times as long; with -run for some
// of the cases, their lines only.
package compare

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/radix29/gosqlpackage/dac/internal/oracle"
	"github.com/radix29/gosqlpackage/dac/model"
)

var updateOptions = flag.Bool("update-options", false, "write testdata/options.txt and testdata/cases.txt from what sqlpackage ignores")

// probe asks which options each hide alone what differs between two packages. The answer is as in
// testdata/cases.txt. One that was recorded is only confirmed, if it can be.
func probe(t *testing.T, tool *oracle.Tool, src, dst, recorded string) (string, error) {
	same := func(names ...string) (bool, error) {
		var p []string
		for _, n := range names {
			p = append(p, n+"=True")
		}
		d, err := tool.PackageDiff(t.Context(), src, dst, p...)
		return len(d) == 0, err
	}
	confirmed := func() bool {
		hidden := strings.Fields(recorded)
		if recorded == "equal" || recorded == "refused" {
			return false // one run tells
		}
		others := slices.DeleteFunc(slices.Clone(optionNames), func(n string) bool { return slices.Contains(hidden, n) })
		if ok, err := same(others...); err != nil || ok {
			return false
		}
		for _, n := range hidden {
			if ok, err := same(n); err != nil || !ok {
				return false
			}
		}
		return true
	}
	if !*updateOptions && confirmed() {
		return recorded, nil
	}
	if ok, err := same(); err != nil || ok {
		return "equal", err
	}
	var hidden []string
	var search func(names []string) error
	search = func(names []string) error {
		if ok, err := same(names...); err != nil || !ok {
			return err
		}
		if len(names) == 1 {
			hidden = append(hidden, names[0])
			return nil
		}
		if err := search(names[:len(names)/2]); err != nil {
			return err
		}
		return search(names[len(names)/2:])
	}
	err := search(optionNames)
	return strings.Join(hidden, " "), err
}

// TestLiveOptions takes each property and element out of a package, as
// TestLiveStrictOracleMutations of package oracle does.
func TestLiveOptions(t *testing.T) {
	if testing.Short() {
		t.Skip("slow (several minutes), skipped under -short")
	}
	tool, err := oracle.FindTool()
	if err != nil {
		t.Skip(err)
	}
	type job struct {
		oracle.Mutation
		file string
		i    int
	}
	var all []string
	jobs, models := map[string][]job{}, map[string][]byte{}
	for _, file := range append(packages(t, "17/*.dacpac"), packages(t, "projects/principals.dacpac")...) {
		if models[file], err = oracle.ReadPart(file, "model.xml"); err != nil {
			t.Fatal(err)
		}
		groups, err := oracle.Mutations(models[file])
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range groups {
			k := g[0].String()
			if strings.HasPrefix(k, "SqlTypeSpecifier") && strings.HasSuffix(file, "broker.dacpac") {
				continue // of the columns of a queue, which are the same in each and not compared
			}
			if jobs[k] == nil {
				all = append(all, k)
			}
			for i, m := range g[:min(3, len(g))] {
				jobs[k] = append(jobs[k], job{m, file, i})
			}
		}
	}
	recorded := map[string]string{}
	b, err := os.ReadFile(optionsFile)
	if err != nil && !*updateOptions {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		recorded[strings.Fields(line)[0]] = strings.TrimSpace(line)
	}
	var (
		mu   sync.Mutex
		out  []string
		next = make(chan string)
		wg   sync.WaitGroup
		dir  = t.TempDir()
	)
	// ask tries the elements until sqlpackage sees one.
	ask := func(k string) string {
		line := k + " unnoticed"
		for _, j := range jobs[k] {
			where := fmt.Sprintf("%s %s %d", k, strings.TrimSuffix(strings.TrimPrefix(j.file, "../testdata/packages/"), ".dacpac"), j.i)
			was, same := strings.CutPrefix(recorded[k], where+" noticed")
			if !*updateOptions && !same && strings.Contains(recorded[k], " noticed") {
				continue // another one is on record
			}
			f := filepath.Join(dir, k+".dacpac")
			if err := oracle.WriteWithModel(j.file, f, j.Apply(models[j.file])); err != nil {
				t.Error(err)
				continue
			}
			if !same {
				was = "equal"
			}
			switch got, err := probe(t, tool, f, j.file, strings.TrimSpace(was)); {
			case err != nil && line == k+" unnoticed":
				line = where + " refused"
			case err == nil && got != "equal":
				return strings.TrimSpace(where + " noticed " + got)
			}
		}
		return line
	}
	for range max(1, runtime.NumCPU()-1) {
		wg.Go(func() {
			for k := range next {
				line := ask(k)
				mu.Lock()
				out = append(out, line)
				mu.Unlock()
			}
		})
	}
	for _, k := range all {
		next <- k
	}
	close(next)
	wg.Wait()
	slices.Sort(out)
	if *updateOptions {
		if err := os.WriteFile(optionsFile, []byte(strings.Join(out, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, line := range out {
		if k, _, _ := strings.Cut(line, " "); recorded[k] != line {
			t.Errorf("got %q, want %q", line, recorded[k])
		}
	}
}

func TestLiveCases(t *testing.T) {
	tool, err := oracle.FindTool()
	if err != nil {
		t.Skip(err)
	}
	recorded := recordedCases(t)
	out := make([]string, len(cases))
	t.Run("all", func(t *testing.T) {
		for i, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				files := [2]string{filepath.Join(dir, "a.dacpac"), filepath.Join(dir, "b.dacpac")}
				src, dst := c.models(t)
				for i, m := range []*model.Model{src, dst} {
					var b bytes.Buffer
					if err := m.Write(&b); err != nil {
						t.Fatal(err)
					}
					if err := oracle.WriteWithModel(emptyPackage, files[i], b.Bytes()); err != nil {
						t.Fatal(err)
					}
				}
				got, err := probe(t, tool, files[0], files[1], recorded[c.name])
				if err != nil {
					got = "refused"
				}
				if out[i] = strings.TrimSpace(c.name + ": " + got); !*updateOptions && got != recorded[c.name] {
					t.Errorf("got %q, want %q (%v)", got, recorded[c.name], err)
				}
			})
		}
	})
	if !*updateOptions {
		return
	}
	// Cases that did not run keep their lines.
	for i, c := range cases {
		if was, ok := recorded[c.name]; ok && out[i] == "" {
			out[i] = strings.TrimSpace(c.name + ": " + was)
		}
	}
	if err := os.WriteFile("testdata/cases.txt", []byte(strings.Join(out, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
