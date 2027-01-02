package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/internal/output"
)

// asDacpac gives a package of testPackage the other extension.
func asDacpac(t *testing.T, file string) string {
	t.Helper()
	to := strings.TrimSuffix(file, ".bacpac") + ".dacpac"
	if err := os.Rename(file, to); err != nil {
		t.Fatal(err)
	}
	return to
}

// What Publish refuses without asking a server: nobody answers at that address.
func TestPublishRefuses(t *testing.T) {
	rows := asDacpac(t, testPackage(t, "", ints(1, 2, 3), 3))
	for _, c := range []struct {
		args string
		exit int
		want string
	}{
		{"/sf:" + rows, 11, "has rows of tables"},
		{"/sf:" + rows + " /p:AllowUnsupportedObjects=True", 3, "127.0.0.1"},
		{"/sf:" + shopFile, 2, "have no value: Region"},
		{"/sf:" + emptyFile + " /p:RegisterDataTierApplication=True", 2, "not supported yet"},
		{"/sf:" + emptyFile + " /p:DatabaseMaximumSize=-1", 2, "DatabaseMaximumSize"},
		{"/sf:x.bacpac", 2, ".dacpac"},
		{"/sf:" + emptyFile + " /dsp:" + t.TempDir(), 2, "is a folder"},
		{"", 2, "needs /SourceServerName"},
	} {
		exit, stdout, stderr := runMain(append([]string{"/a:Publish", "/tsn:127.0.0.1,9", "/tdn:shop", "/tu:u", "/tp:x"}, strings.Fields(c.args)...)...)
		if exit != c.exit || !strings.Contains(stdout+stderr, c.want) {
			t.Errorf("%s: exit %d: %s", c.args, exit, stderr)
		}
	}
}

func TestPublishError(t *testing.T) {
	for err, want := range map[error]output.Code{
		dac.ErrDataLoss: output.CodeBlocked, dac.ErrChanged: output.CodeBlocked, dac.ErrConfirm: output.CodeBlocked, dac.ErrOptions: output.CodeUsageError,
		errors.New("other"): output.CodeGeneralError,
	} {
		for _, started := range []bool{false, true} {
			e, ok := errors.AsType[*output.Error](publishError(fmt.Errorf("x: %w", err), started))
			if !ok || e.Code != want || strings.Contains(e.Hint, nothingChanged) == started {
				t.Errorf("%v, %v: %+v", err, started, e)
			}
		}
	}
	if publishError(nil, true) != nil {
		t.Error("an error of none")
	}
}
