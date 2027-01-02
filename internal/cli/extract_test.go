package cli

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/internal/output"
)

// What is wrong with the command line is said before a server is asked for anything: there is
// none of this name.
func TestExtractRefuses(t *testing.T) {
	dir := t.TempDir()
	there := filepath.Join(dir, "there.dacpac")
	if err := os.WriteFile(there, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	const db = "/ssn:no-such-host.invalid|/sdn:d|/su:u|"
	pkg := "../../dac/testdata/packages/17/empty.dacpac"
	for line, want := range map[string]struct {
		code    output.Code
		message string
	}{
		db + "/q":                          {output.CodeUsageError, "needs /TargetFile:"},
		"/tf:" + there:                     {output.CodeUsageError, "needs /SourceServerName:"},
		db + "/tf:x.bacpac":                {output.CodeUsageError, "extension .dacpac"},
		db + "/tf:no/x.dacpac":             {output.CodeUsageError, "/TargetFile: "},
		db + "/tf:" + there + "|/of:False": {output.CodeBlocked, "is there already"},
		db + "/tf:" + there + "|/p:DacMajorVersion=-1":                          {output.CodeUsageError, "/p:DacMajorVersion=-1"},
		db + "/tf:" + there + "|/p:ExtractAllTableData=True|/p:TableData=dbo.t": {output.CodeUsageError, "ExtractAllTableData"},
		db + "/tf:" + there + "|/p:TableData=t":                                 {output.CodeUsageError, "/p:TableData=t is not"},
		db + "/tf:" + there + "|/mp:0":                                          {output.CodeUsageError, "/MaxParallelism:0"},
		"/sf:x.bacpac|/tf:y":                                                    {output.CodeUsageError, "/SourceFile: "},
		"/sf:" + pkg + "|/tf:" + dir + "|/p:VerifyExtraction=True":              {output.CodeUsageError, "VerifyExtraction"},
	} {
		r, err := Read(append([]string{"/a:Extract"}, strings.Split(line, "|")...), Env{})
		if err != nil {
			t.Errorf("%s: %v", line, err)
			continue
		}
		_, err = Run(context.Background(), r)
		if e, ok := err.(*output.Error); !ok || e.Code != want.code || !strings.Contains(e.Message, want.message) {
			t.Errorf("%s: %v", line, err)
		}
	}
	if b, err := os.ReadFile(there); string(b) != "old" || err != nil {
		t.Errorf("the file has %q", b)
	}
}

func TestExtractOptions(t *testing.T) {
	options := func(args ...string) dac.ExtractOptions {
		t.Helper()
		r, err := Read(append([]string{"/a:Extract"}, args...), Env{})
		if err != nil {
			t.Fatal(err)
		}
		o, err := r.extractOptions()
		if err != nil {
			t.Fatal(err)
		}
		if o.Progress == nil || o.ProductName == "" {
			t.Errorf("%+v", o)
		}
		o.ProductName, o.ProductVersion, o.Progress = "", "", nil
		return o
	}
	if got, want := options(), (dac.ExtractOptions{Version: "1.0", CommandTimeout: 60e9, DataOptions: dac.DataOptions{MaxParallelism: 8}}); !reflect.DeepEqual(got, want) {
		t.Errorf("the defaults: %+v", got)
	}
	got := options("/p:DacApplicationName=n", "/p:DacApplicationDescription=d", "/p:DacMajorVersion=3", "/p:DacMinorVersion=07", "/p:IgnorePermissions=False",
		"/p:IgnoreExtendedProperties=True", "/p:IgnoreUserLoginMappings=True", "/p:ExtractReferencedServerScopedElements=False", "/p:VerifyExtraction=True",
		"/p:AllowUnsupportedObjects=True", "/p:CompressionOption=NotCompressed", "/p:CommandTimeout=0", "/p:LongRunningCommandTimeout=9", "/mp:3", "/p:TableData=dbo.t", "/p:TableData=[a.b].[c d]")
	if want := (dac.ExtractOptions{Name: "n", Description: "d", Version: "3.7", Permissions: true, IgnoreExtendedProperties: true, IgnoreLogins: true,
		IgnoreServerObjects: true, Verify: true, AllowUnsupportedObjects: true, Compression: dac.CompressionNone,
		DataOptions: dac.DataOptions{MaxParallelism: 3, LongCommandTimeout: 9e9, Tables: []dac.TableName{{Schema: "dbo", Table: "t"}, {Schema: "a.b", Table: "c d"}}}}); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestExtractUnpacks(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")
	file := strings.TrimSuffix(testPackage(t, `<Element Type="SqlAggregate" Name="[dbo].[Q]" />`, nil, 0), ".bacpac")
	if err := os.Rename(file+".bacpac", file+".dacpac"); err != nil {
		t.Fatal(err)
	}
	r, err := Read([]string{"/a:Extract", "/sf:" + file + ".dacpac", "/tf:" + dir}, Env{})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(res, "files"); !strings.HasSuffix(got, "|model.sql") || !strings.Contains(got, "model.xml|") {
		t.Errorf("files: %s", got)
	}
	if got := rowsOf(res, "unsupported"); !strings.Contains(got, "Aggregate [dbo].[Q]") || len(res.Warnings) != 1 {
		t.Errorf("unsupported: %s, %v", got, res.Warnings)
	}
	if _, err := Run(context.Background(), r); err == nil || err.(*output.Error).Code != output.CodeBlocked {
		t.Errorf("a second time: %v", err)
	}
}
