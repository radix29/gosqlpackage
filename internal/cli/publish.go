package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/internal/output"
)

// publish is /Action:Publish: the plan of Script, run. When it fails after the first change, the database is left as it is, and the result
// shows what was done.
func publish(ctx context.Context, r *Request) (*output.Result, error) {
	registers := r.property("RegisterDataTierApplication") == "True"
	if !registers {
		r.withoutEffect("without /p:RegisterDataTierApplication=True", "BlockWhenDriftDetected")
	}
	files, err := r.planFiles()
	if err != nil {
		return nil, err
	}
	o := dac.RunOptions{Confirm: r.Value("ConfirmDatabase"), CommandTimeout: r.timeouts.command, LongCommandTimeout: r.timeouts.long}
	if o.Edition, o.ServiceObjective, o.MaxSizeGB, err = r.serviceTier(); err != nil {
		return nil, err
	}
	r.withoutEffect("here, as with Microsoft's", "ScriptFileSize")
	if o.MaxParallelism, err = r.parallelism(); err != nil {
		return nil, err
	}
	is := func(name string) bool { return r.property(name) == "True" }
	o.KeepIndexes, o.SerialIndexes = !is("DisableIndexesForDataPhase"), is("DisableParallelismForEnablingIndexes")
	o.OfflineIndexes, o.PreserveIdentityLastValues = is("RebuildIndexesOfflineForDataPhase"), is("PreserveIdentityLastValues")
	d, res, err := r.deployment(ctx)
	if err != nil {
		return res, err
	}
	defer d.close()
	if d.rows == nil {
		r.withoutEffect("without rows in the package", "PreserveIdentityLastValues", "DisableIndexesForDataPhase", "DisableParallelismForEnablingIndexes", "RebuildIndexesOfflineForDataPhase")
	}
	if !d.script.Create || !d.platform.Azure {
		r.withoutEffect("but for a new Azure SQL Database", "DatabaseEdition", "DatabaseServiceObjective", "DatabaseMaximumSize")
	}
	if registers {
		if err := d.beforeRegistering(ctx, r, res); err != nil {
			return res, err
		}
	}
	if err := d.write(files, res); err != nil { // first, as with Microsoft's: they are there also if it fails
		return res, err
	}
	o.ScriptOptions, o.Rows = d.script, d.rows
	messages := newSet("messages", textual("phase"), textual("message"))
	o.Progress = func(p dac.RunProgress) {
		switch {
		case p.Statement != nil: // never its SQL, which can have a password in it
			slog.Debug("statement", "action", p.Statement.Action.String(), "type", p.Statement.Element.Type, "name", objectName(label(p.Statement.Element)))
		case p.Loaded != nil:
			logImport(*p.Loaded)
		case p.Message == "":
			slog.Info("phase", "name", string(p.Phase))
			if p.Phase == dac.RunDatabase && d.script.Drop && d.exists && r.notice != nil {
				r.notice(fmt.Sprintf("The database %s is dropped now, with all that is in it, as /p:CreateNewDatabase=True asks.", d.script.Database))
			}
		case p.Phase == dac.RunPreDeploy || p.Phase == dac.RunPostDeploy: // of the package's scripts
			messages.add(string(p.Phase), p.Message)
		default:
			slog.Debug("message", "text", objectName(p.Message))
		}
	}
	got, err := d.plan.Run(ctx, d.server, o)
	d.ran(res, got, err)
	if len(messages.Rows) > 0 {
		res.Sets = append(res.Sets, messages.done())
	}
	if err == nil && registers {
		return res, d.register(ctx, r, res)
	}
	return res, publishError(err, got != nil)
}

// ran tells of what was done. got is nil if that is nothing, or no more than a backup.
func (d *deployment) ran(res *output.Result, got *dac.RunResult, err error) {
	statements := len(d.plan.Checks)
	for _, x := range d.plan.Statements {
		if !x.Guard {
			statements++
		}
	}
	started := got != nil
	if !started {
		got = &dac.RunResult{}
	}
	res.Fields = append(res.Fields,
		output.Field{Key: "backup", Value: got.Backup, Null: got.Backup == ""},
		output.Field{Key: "statements", Value: strconv.Itoa(statements)},
		output.Field{Key: "applied", Value: strconv.Itoa(len(got.Applied))},
		output.Field{Key: "complete", Value: strconv.FormatBool(err == nil)})
	if d.rows != nil {
		res.Fields = append(res.Fields, output.Field{Key: "rows", Value: strconv.FormatInt(got.Rows, 10)})
		res.Sets = append(res.Sets, rowsSet(got.Tables))
	}
	res.Warnings = append(res.Warnings, got.Notes...)
	if len(got.Failed) > 0 {
		failed := newSet("failed", textual("action"), textual("type"), textual("object"))
		for _, x := range got.Failed {
			failed.add(x.Action.String(), strings.TrimPrefix(x.Element.Type, "Sql"), label(x.Element))
		}
		res.Sets = append(res.Sets, failed.done())
	}
	if err == nil || !started {
		return
	}
	left := "is left as it is then"
	switch {
	case d.script.Create && !got.Created && got.Dropped:
		left = "was dropped, and the new one is not there"
	case d.script.Create && !got.Created:
		left = "was not created"
	}
	res.Warnings = append(res.Warnings, fmt.Sprintf("Publish ended in the phase %q, after %d of %d statements. The database %s %s.", got.Phase, len(got.Applied), statements, d.script.Database, left))
}

// publishError gives an error of [dac.Plan.Run] its code.
func publishError(err error, started bool) error {
	if err == nil {
		return nil
	}
	e := *failure(err)
	switch {
	case errors.Is(err, dac.ErrDataLoss):
		e.Code, e.Hint = output.CodeBlocked, "The set alerts says what can be lost. /p:BlockOnPossibleDataLoss=False does it all the same."
	case errors.Is(err, dac.ErrChanged):
		e.Code, e.Hint = output.CodeBlocked, "Somebody else is at work in it. Publish again, for a plan of how it is now."
	case errors.Is(err, dac.ErrConfirm):
		e.Code, e.Hint = output.CodeBlocked, "/ConfirmDatabase: has the name of another database than the target."
	case errors.Is(err, dac.ErrReferred):
		e.Code, e.Hint = output.CodeBlocked, "A package with the rows of those tables too, extracted with /p:ExtractAllTableData=True, replaces all of them. The rows are as they were."
	case errors.Is(err, dac.ErrOptions):
		e.Code, e.Hint = output.CodeUsageError, ""
	case errors.Is(err, ddl.ErrUnsupported):
		e.Code = output.CodeUnsupported
	}
	e.Message = strings.ReplaceAll(e.Message, "\n", "; ")
	if !started {
		e.Hint = strings.TrimSpace(e.Hint + " " + nothingChanged)
	}
	return &e
}
