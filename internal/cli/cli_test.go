package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/internal/output"
	"github.com/radix29/gosqlpackage/internal/version"
)

func runMain(argv ...string) (exit int, stdout, stderr string) {
	var out, errs strings.Builder
	exit = Main(context.Background(), argv, Env{}, &out, &errs)
	return exit, out.String(), errs.String()
}

func TestMainHelpVersion(t *testing.T) {
	exit, general, _ := runMain("/?")
	if exit != 0 || !strings.HasPrefix(general, "Usage: gosqlpackage /Action:") {
		t.Fatalf("/?: exit %d\n%s", exit, general)
	}
	for _, argv := range [][]string{{}, {"--help"}} {
		if exit, out, _ := runMain(argv...); exit != 0 || out != general {
			t.Errorf("%v differs from /?:\n%s", argv, out)
		}
	}
	if _, out, _ := runMain("/version"); out != version.Version+"\n" {
		t.Errorf("/version: %q", out)
	}
	for _, example := range Examples {
		if _, err := Read(strings.Fields(example)[1:], Env{Getenv: func(string) string { return "x" }}); err != nil {
			t.Errorf("%s: %v", example, err)
		}
	}
}

// An error comes in the format asked for, wherever that stands.
func TestMainErrors(t *testing.T) {
	exit, out, _ := runMain("/a:Inspect", "/nope:1", "/OutputFormat:json")
	var env struct {
		Status output.Status
		Errors []struct{ Code output.Code }
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if exit != 2 || env.Status != output.StatusError || len(env.Errors) != 1 || env.Errors[0].Code != output.CodeUsageError {
		t.Errorf("exit %d\n%s", exit, out)
	}
	exit, out, errs := runMain("/a:Inspect", "/sf:/no/such.dacpac")
	if exit != 2 || !strings.Contains(out, "COMMAND: Inspect") || !strings.Contains(errs, "such.dacpac") {
		t.Errorf("no file: exit %d, %s%s", exit, out, errs)
	}
}

// A password on the command line is accepted, warned about on stderr, and shown
// nowhere.
func TestMainPasswordWarning(t *testing.T) {
	_, out, errs := runMain("/a:Export", "/sp:hunter2", "/tf:x")
	if !strings.HasPrefix(errs, "gosqlpackage: warning: /SourcePassword ") || !strings.Contains(errs, "/SourcePasswordEnv:") {
		t.Errorf("stderr: %s", errs)
	}
	if strings.Contains(out+errs, "hunter2") {
		t.Errorf("the password is shown:\n%s%s", out, errs)
	}
}
