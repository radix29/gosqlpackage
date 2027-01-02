package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"time"

	"github.com/radix29/gosqlpackage/internal/output"
	"github.com/radix29/gosqlpackage/internal/version"
)

// Main runs one command line, the words after the program's name, and gives the
// process exit code.
func Main(ctx context.Context, argv []string, env Env, stdout, stderr io.Writer) int {
	req, err := Read(argv, env)
	o := output.Options{Format: req.Format(), Quiet: req.Quiet()}
	for _, name := range req.Secrets {
		hint := ""
		if name == "SourcePassword" || name == "TargetPassword" {
			hint = fmt.Sprintf(" Use /%sEnv: or /%sStdin.", name, name)
		}
		fmt.Fprintf(stderr, "gosqlpackage: warning: /%s is a secret written in clear: process lists and shell history show it.%s\n", name, hint)
	}

	res := &output.Result{}
	start := time.Now()
	switch {
	case err != nil:
	case req.Version, req.Help:
		text := Help(req.Action)
		if req.Version {
			text = version.Version + "\n"
		}
		if _, err := io.WriteString(stdout, text); err != nil {
			fmt.Fprintf(stderr, "gosqlpackage: %s: writing output: %v\n", output.CodeGeneralError, err)
			return 1
		}
		return 0
	default:
		// Ctrl+C cancels the context; the first one only, so a second still
		// kills an action that ignores it.
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		context.AfterFunc(ctx, stop)
		var d *diagnostics
		if d, err = req.startLog(stderr); err != nil {
			break
		}
		defer d.close()
		req.notice = func(text string) { fmt.Fprintf(stderr, "gosqlpackage: warning: %s\n", text) }
		var got *output.Result
		if got, err = call(ctx, req, d.w, Run); got != nil {
			res = got
		}
		if err != nil {
			if ctx.Err() != nil { // whatever the driver made of it
				err = ctx.Err()
			}
			e := failure(err)
			d.failed(e)
			err = e
		}
		slog.Info("finished", "elapsed", time.Since(start))
	}
	res.Command = req.Action.String()
	res.Duration = time.Since(start)
	if err != nil {
		res.Errors = append(res.Errors, failure(err))
	}
	return render(res, o, stdout, stderr)
}

// call is run with a panic turned into an error, its stack in the diagnostic log; w is
// nil when there is none.
func call(ctx context.Context, r *Request, w io.Writer, run handler) (res *output.Result, err error) {
	defer func() {
		if p := recover(); p != nil {
			hint := "Re-run with /Diagnostics:True for the stack trace."
			if w != nil {
				fmt.Fprintf(w, "panic: %v\n%s", p, debug.Stack())
				hint = ""
			}
			res, err = nil, output.NewError(output.CodeGeneralError, fmt.Sprintf("internal error: %v", p), hint)
		}
	}()
	return run(ctx, r)
}

// render sets res's status from its errors, writes it, and gives the exit code.
func render(res *output.Result, o output.Options, stdout, stderr io.Writer) int {
	exit := 0
	res.Status = output.StatusOK
	if len(res.Errors) > 0 {
		e := res.Errors[0]
		exit = e.Exit()
		res.Status = output.StatusError
		switch e.Code {
		case output.CodeCancelled:
			res.Status = output.StatusCancelled
		case output.CodeBlocked:
			res.Status = output.StatusBlocked
		}
	}
	if err := output.Render(stdout, res, o); err != nil {
		fmt.Fprintf(stderr, "gosqlpackage: %s: writing output: %v\n", output.CodeGeneralError, err)
		return max(exit, 1)
	}
	if len(res.Errors) > 0 {
		fmt.Fprintf(stderr, "gosqlpackage: %s: %s\n", res.Errors[0].Code, res.Errors[0].Message)
	}
	return exit
}
