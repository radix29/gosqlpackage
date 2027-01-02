package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/internal/output"
)

// with is a and more, in a slice of its own.
func with(a []string, more ...string) []string { return slices.Concat(a, more) }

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
		{"/sf:" + rows, 3, "127.0.0.1"},
		{"/sf:" + rows + " /mp:0", 2, "/MaxParallelism:0"},
		{"/sf:" + asDacpac(t, testPackage(t, "", nil, 0)) + " /p:DisableIndexesForDataPhase=False", 3, "127.0.0.1"},
		{"/sf:" + shopFile, 2, "have no value: Region"},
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

// The properties on the verification of a plan give a warning if they are not at their defaults, and
// UnmodifiableObjectWarnings, which only silences messages, gives none.
func TestVerificationProperties(t *testing.T) {
	for _, action := range []string{"Publish", "Script", "DeployReport"} {
		for property, warns := range map[string]bool{
			"VerifyDeployment=False": true, "VerifyDeployment=True": false,
			"TreatVerificationErrorsAsWarnings=True": true, "TreatVerificationErrorsAsWarnings=False": false,
			"UnmodifiableObjectWarnings=False": false,
		} {
			r, err := Read([]string{"/a:" + action, "/sf:" + emptyFile, "/tsn:127.0.0.1,9", "/tdn:shop", "/tu:u", "/tp:x", "/p:" + property}, Env{})
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = r.deployment(t.Context())
			name, _, _ := strings.Cut(property, "=")
			got := slices.ContainsFunc(r.Warnings, func(w string) bool { return strings.HasPrefix(w, "/p:"+name+"= has no effect here: ") })
			if e, ok := errors.AsType[*output.Error](err); !ok || e.Code != output.CodeConnectionFailed || got != warns {
				t.Errorf("%s %s: %v, warnings %q", action, property, err, r.Warnings)
			}
		}
	}
}

func TestRegistrationError(t *testing.T) {
	for err, want := range map[error]output.Code{dac.ErrNotRegistered: output.CodeNotFound, dac.ErrRegistrar: output.CodePermissionDenied, errors.New("other"): output.CodeGeneralError} {
		e, ok := errors.AsType[*output.Error](registrationError(fmt.Errorf("x: %w", err), nothingChanged))
		if !ok || e.Code != want || !strings.HasSuffix(e.Hint, nothingChanged) {
			t.Errorf("%v: %+v", err, e)
		}
	}
}

// What DriftReport refuses without asking a server, and its limits, as it takes no property.
func TestDriftReportRefuses(t *testing.T) {
	to := []string{"/a:DriftReport", "/tsn:127.0.0.1,9", "/tdn:shop", "/tu:u", "/tp:x"}
	for _, c := range []struct {
		arg  string
		exit int
		want string
	}{{"/q", 2, "needs /OutputPath"}, {"/op:" + t.TempDir(), 2, "is a folder"}, {"/op:" + t.TempDir() + "/x.xml", 3, "127.0.0.1"}} {
		if exit, stdout, stderr := runMain(with(to, c.arg)...); exit != c.exit || !strings.Contains(stdout+stderr, c.want) {
			t.Errorf("%s: exit %d: %s", c.arg, exit, stderr)
		}
	}
	r, err := Read(to, Env{})
	if err != nil || r.timeouts.lock != 60000 || r.timeouts.command != time.Minute || r.timeouts.long != 0 {
		t.Errorf("%+v, %v", r.timeouts, err)
	}
}

func TestPublishError(t *testing.T) {
	for err, want := range map[error]output.Code{
		dac.ErrDataLoss: output.CodeBlocked, dac.ErrChanged: output.CodeBlocked, dac.ErrConfirm: output.CodeBlocked, dac.ErrReferred: output.CodeBlocked, dac.ErrOptions: output.CodeUsageError,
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
