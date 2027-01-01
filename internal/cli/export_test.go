package cli

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/dac/model"
	"github.com/radix29/gosqlpackage/internal/output"
)

// What is wrong with the command line is said before a server is asked for anything.
func TestExportRefuses(t *testing.T) {
	const db = "/ssn:no-such-host.invalid|/sdn:d|/su:u|"
	for line, want := range map[string]string{
		db + "/q":                              "the Export action needs /TargetFile:",
		db + "/tf:x.dacpac":                    "extension .bacpac",
		"/tf:x.bacpac":                         "needs /SourceServerName:",
		db + "/tf:x.bacpac|/p:TableData=a.b.c": "/p:TableData=a.b.c is not",
		db + "/tf:x.bacpac|/p:TableData=":      "TableData needs a name and a value",
		db + "/tf:x.bacpac|/mp:0":              "/MaxParallelism:0",
	} {
		r, err := Read(append([]string{"/a:Export"}, strings.Split(line, "|")...), Env{})
		if err == nil {
			_, err = Run(context.Background(), r)
		}
		if e, ok := err.(*output.Error); !ok || e.Code != output.CodeUsageError || !strings.Contains(e.Message, want) {
			t.Errorf("%s: %v", line, err)
		}
	}
}

func TestExportOptions(t *testing.T) {
	options := func(args ...string) dac.ExportOptions {
		t.Helper()
		r, err := Read(append([]string{"/a:Export"}, args...), Env{})
		if err != nil {
			t.Fatal(err)
		}
		o, err := r.exportOptions()
		if err != nil {
			t.Fatal(err)
		}
		o.ProductName, o.ProductVersion, o.Progress = "", "", nil
		return o
	}
	if got, want := options(), (dac.ExportOptions{CommandTimeout: 60e9, DataOptions: dac.DataOptions{MaxParallelism: 8}}); !reflect.DeepEqual(got, want) {
		t.Errorf("the defaults: %+v", got)
	}
	got := options("/p:AllowUnsupportedObjects=True", "/p:VerifyExtraction=False", "/p:SnapshotIsolation=True", "/p:CompressionOption=Fast", "/p:CommandTimeout=5",
		"/p:LongRunningCommandTimeout=7", "/mp:2", "/p:TableData=dbo.t")
	if want := (dac.ExportOptions{AllowUnsupportedObjects: true, SkipVerify: true, SnapshotIsolation: true, Compression: dac.CompressionFast, CommandTimeout: 5e9,
		DataOptions: dac.DataOptions{Tables: []dac.TableName{{Schema: "dbo", Table: "t"}}, MaxParallelism: 2, LongCommandTimeout: 7e9}}); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestRefusal(t *testing.T) {
	problems := []model.Problem{{Element: &model.Element{Type: "SqlUser", Name: "[w]"}, Text: "it is a user of a Windows account"}}
	res, err := refusal(&dac.NotExportableError{Problems: problems}, "")
	if err.(*output.Error).Code != output.CodeBlocked || rowsOf(res, "notExportable") == "" {
		t.Errorf("%v, %+v", err, res)
	}
	if _, err := refusal(dac.ErrNoSnapshot, ""); err.(*output.Error).Code != output.CodeBlocked {
		t.Error(err)
	}
}
