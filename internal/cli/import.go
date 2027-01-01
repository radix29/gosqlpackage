package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
	"github.com/radix29/gosqlpackage/internal/output"
)

// importPackage is /Action:Import. The database is left as it is when it fails, and the
// result shows what is in it.
func importPackage(ctx context.Context, r *Request) (*output.Result, error) {
	file := r.Value(paramSourceFile)
	if !strings.EqualFold(filepath.Ext(file), ".bacpac") {
		return nil, usage("Publish takes a DACPAC.", "/SourceFile: the Import action needs a file with the extension .bacpac")
	}
	o, err := r.importOptions()
	if err != nil {
		return nil, err
	}
	target, err := r.database("Target")
	if err != nil {
		return nil, err
	}
	p, err := openPackage(file)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	if name := r.Value("ModelFilePath"); name != "" {
		if o.Model, err = readModelFile(name); err != nil {
			return nil, err
		}
	}

	database := target.options.Database
	master := *target
	master.options.Database = "master" // the new one is not there yet
	s, err := master.open(ctx)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	got, err := dac.Import(ctx, s, p, database, o)

	res := &output.Result{}
	refused := []ddl.Refused(nil)
	if e, ok := errors.AsType[*dac.UnsupportedError](err); ok {
		refused = e.Refused
		err = output.NewError(output.CodeUnsupported, err.Error(),
			"The set unsupported lists all of them. /p:AllowUnsupportedObjects=True leaves them out. Nothing was changed.")
	} else if errors.Is(err, dac.ErrNotEmpty) {
		err = output.NewError(output.CodeBlocked, err.Error(), "Import takes a new database, or one without objects. Nothing was changed.")
	}
	if got != nil {
		refused = got.LeftOut
		add := func(key, value string) { res.Fields = append(res.Fields, output.Field{Key: key, Value: value}) }
		add("file", file)
		add("database", database)
		add("created", strconv.FormatBool(got.Created))
		add("tables", strconv.Itoa(len(got.Tables)))
		add("rows", strconv.FormatInt(got.Rows, 10))
		add("complete", strconv.FormatBool(err == nil))
		set := newSet("tables", textual("schema"), textual("table"), number("rows"))
		for _, t := range got.Tables {
			set.add(t.Schema, t.Table, strconv.FormatInt(t.Rows, 10))
		}
		res.Sets = append(res.Sets, set.done())
		res.Warnings = append(res.Warnings, got.Notes...)
		if len(refused) > 0 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%d objects are not supported and were left out: see unsupported.", len(refused)))
		}
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"The database %s is not complete. It is left as it is: drop it before the next Import.", database))
		}
	}
	if len(refused) > 0 {
		res.Sets = append(res.Sets, refusedSet(refused))
	}
	return res, err
}

func (r *Request) importOptions() (dac.ImportOptions, error) {
	is := func(name string) bool { return r.property(name) == "True" }
	o := dac.ImportOptions{
		AllowUnsupportedObjects:    is("AllowUnsupportedObjects"),
		KeepIndexes:                !is("DisableIndexesForDataPhase"),
		SerialIndexes:              is("DisableParallelismForEnablingIndexes"),
		PreserveIdentityLastValues: is("PreserveIdentityLastValues"),
		ServiceObjective:           r.property("DatabaseServiceObjective"),
		CommandTimeout:             r.timeouts.command,
		LongCommandTimeout:         r.timeouts.long,
		Progress:                   logImport,
	}
	if e := r.property("DatabaseEdition"); e != "Default" {
		o.Edition = e
	}
	// check has read both numbers.
	if o.MaxSizeGB, _ = strconv.Atoi(r.property("DatabaseMaximumSize")); o.MaxSizeGB < 0 {
		return o, usage("It is in GB; 0 is the default of the edition.", "/p:DatabaseMaximumSize=%d is not a valid value", o.MaxSizeGB)
	}
	o.MaxParallelism, _ = strconv.Atoi(cmp.Or(r.Value("MaxParallelism"), "8"))
	if o.MaxParallelism < 1 {
		return o, usage("It is 1 or more.", "/MaxParallelism:%d is not a valid value", o.MaxParallelism)
	}
	return o, nil
}

// logImport puts the progress in the diagnostic log.
func logImport(p dac.ImportProgress) {
	if p.Table == "" {
		slog.Info("phase", "name", string(p.Phase))
		return
	}
	slog.Debug("loaded a file of rows", "schema", objectName(p.Schema), "table", objectName(p.Table),
		"rows", p.Rows, "bytes", p.Bytes, "totalBytes", p.TotalBytes)
}

// openPackage opens /SourceFile.
func openPackage(file string) (*dacpac.Package, error) {
	p, err := dacpac.Open(file, dacpac.Limits{})
	if errors.Is(err, dacpac.ErrFormat) || errors.Is(err, dacpac.ErrTooLarge) {
		return nil, output.NewError(output.CodeGeneralError, err.Error(), "")
	}
	if err != nil {
		return nil, usage("", "/SourceFile: %v", err)
	}
	return p, nil
}

// readModelFile reads /ModelFilePath.
func readModelFile(name string) (*model.Model, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, usage("", "/ModelFilePath: %v", err)
	}
	defer f.Close()
	m, err := model.Read(f)
	if err != nil {
		return nil, output.NewError(output.CodeGeneralError, fmt.Sprintf("/ModelFilePath: %s: %v", name, err), "")
	}
	return m, nil
}

func refusedSet(refused []ddl.Refused) output.Set {
	return problemsSet("unsupported", slicex.Map(refused, func(r ddl.Refused) model.Problem {
		return model.Problem{Element: r.Element, Text: strings.ReplaceAll(r.Err.Error(), "\n", "; ")}
	}))
}
