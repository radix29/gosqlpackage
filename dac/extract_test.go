package dac

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosmo"
	"github.com/radix29/gosmo/gosmotest"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/model"
)

// The counts are those of Microsoft's packages.
func TestObjectCounts(t *testing.T) {
	files, err := filepath.Glob("testdata/packages/1*/*.dacpac")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, file := range files {
		p, m := openPackage(t, file)
		sorted := func(all []dacpac.ObjectCount) []dacpac.ObjectCount {
			return slices.SortedFunc(slices.Values(all), func(a, b dacpac.ObjectCount) int { return strings.Compare(a.Type, b.Type) })
		}
		if got, want := sorted(objectCounts(m)), sorted(p.Origin.ObjectCounts); !slices.Equal(got, want) {
			t.Errorf("%s:\n%v, want\n%v", file, got, want)
		}
	}
}

func TestUnresolved(t *testing.T) {
	gone := model.Entry{Unresolved: []*model.Annotation{{Name: "[msdb]|[dbo].[x]"}}}
	to := func(name string) model.Entry { return model.Entry{Reference: &model.Reference{Name: name}} }
	element := func(typ, name, relationship string, entries ...model.Entry) *model.Element {
		return &model.Element{Type: typ, Name: name, Relationships: []model.Relationship{{Name: relationship, Entries: entries}}}
	}
	m := &model.Model{Elements: []*model.Element{
		element("SqlSynonym", "[dbo].[far]", "ForObject", gone),
		element("SqlSynonym", "[dbo].[near]", "ForObject", to("[dbo].[v]")),
		element("SqlView", "[dbo].[v]", "QueryDependencies", to("[dbo].[near]")),
		element("SqlView", "[dbo].[bad]", "QueryDependencies", to("[dbo].[v]"), gone),
		element("SqlInlineTableValuedFunction", "[dbo].[f]", "BodyDependencies", to("[dbo].[far]")),
		element("SqlProcedure", "[dbo].[p]", "BodyDependencies", gone),
	}}
	var got []string
	for _, x := range unresolved(m) {
		got = append(got, x.Element.Name+" "+x.Text)
	}
	want := []string{"[dbo].[bad] it names [msdb].[dbo].[x], which is not in the database",
		"[dbo].[f] it names the synonym [dbo].[far] of [msdb].[dbo].[x], which is not in the database"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestVersionNumbers(t *testing.T) {
	for text, want := range map[string]string{"1.2.3": "1.2.3", "1.2.3.4": "1.2.3.4", "0.0.0-2027+dirty": "0.0.0", "1.2-rc1": "1.2", "(devel)": "", "1": "", "": "", "1.20270101021708": ""} {
		if got := versionNumbers.FindString(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	if s := newGUID(); !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(s) || s == newGUID() {
		t.Error(s)
	}
}

func TestExtractRefuses(t *testing.T) {
	for _, c := range []struct {
		info func(*gosmotest.Info)
		want error
	}{
		{func(i *gosmotest.Info) { i.ProductVersion = "12.0.5000.0" }, gosmo.ErrUnsupportedVersion},
		{func(i *gosmotest.Info) { i.EngineEdition = gosmo.EngineAzureSynapse }, gosmo.ErrUnsupported},
	} {
		f := gosmotest.New(t)
		c.info(&f.Info)
		var b bytes.Buffer
		if got, err := Extract(t.Context(), f.Server().DatabaseRef("d"), &b, ExtractOptions{}); got != nil || !errors.Is(err, c.want) || b.Len() > 0 {
			t.Errorf("%v, %v, %d bytes", got, err, b.Len())
		}
	}
}

// TestUnpack compares the files with the parts.
func TestUnpack(t *testing.T) {
	for _, file := range []string{"testdata/packages/projects/shop.dacpac", "testdata/packages/17/heads.dacpac", "testdata/packages/17/types.bacpac"} {
		p, _ := openPackage(t, file)
		dir := filepath.Join(t.TempDir(), "new", "folder")
		got, err := Unpack(t.Context(), p, dir)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		n := 0
		for _, part := range p.Parts {
			b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(part.Name)))
			if part.Kind == dacpac.KindContentTypes {
				if err == nil {
					t.Errorf("%s: %s is there", file, part.Name)
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			n++
			r, err := part.Open()
			if err != nil {
				t.Fatal(err)
			}
			want, err := io.ReadAll(r)
			r.Close()
			if err != nil || !bytes.Equal(b, want) {
				t.Errorf("%s: %s differs, %v", file, part.Name, err)
			}
		}
		if len(got.Files) != n+1 {
			t.Errorf("%s: %v", file, got.Files)
		}
	}
}

func TestUnpackScript(t *testing.T) {
	script := func(file string, change func(*model.Model)) string {
		_, m := openPackage(t, file)
		if change != nil {
			change(m)
		}
		b, err := createScript(m, &UnpackResult{})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	const schema = "testdata/packages/17/schema.dacpac"
	noPermissions := func(m *model.Model) {
		m.Elements = slices.DeleteFunc(m.Elements, func(e *model.Element) bool { return e.Type == "SqlPermissionStatement" })
	}
	// What the package does not say of permissions is not revoked.
	if s := script(schema, noPermissions); strings.Contains(s, "REVOKE") || !strings.Contains(s, "CREATE USER [app_user]") {
		t.Error("without permissions something is revoked")
	}
	if s := script(schema, nil); !strings.Contains(s, "GRANT ") || !strings.Contains(s, "\nGO\n") {
		t.Error("no grants")
	}
	if s := script("testdata/packages/17/fulltext.dacpac", nil); !strings.HasPrefix(s, "-- Not in this script: ") {
		t.Errorf("%.200s", s)
	}
}

func TestUnpackFails(t *testing.T) {
	const file = "testdata/packages/projects/shop.dacpac"
	files := func(dir string) (names []string) {
		filepath.WalkDir(dir, func(_ string, d os.DirEntry, _ error) error {
			if d != nil && !d.IsDir() {
				names = append(names, d.Name())
			}
			return nil
		})
		return names
	}
	p, _ := openPackage(t, file)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "model.sql"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Unpack(t.Context(), p, dir); !errors.Is(err, os.ErrExist) {
		t.Errorf("a file that is there: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "model.sql")); string(b) != "mine" || err != nil || len(files(dir)) != 1 {
		t.Errorf("it holds %q and %v", b, files(dir))
	}

	dir = t.TempDir()
	if _, err := Unpack(t.Context(), changedModel(t, file), dir); !errors.Is(err, dacpac.ErrChecksum) || len(files(dir)) > 0 {
		t.Errorf("a wrong checksum: %v, %v", err, files(dir))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Unpack(ctx, p, dir); !errors.Is(err, context.Canceled) || len(files(dir)) > 0 {
		t.Errorf("cancelled: %v, %v", err, files(dir))
	}
}
