package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/gosmo"
	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/internal/output"
	"github.com/radix29/gosqlpackage/internal/version"
)

// export is /Action:Export. The file is there only when it is whole.
func export(ctx context.Context, r *Request) (*output.Result, error) {
	o, err := r.exportOptions()
	if err != nil {
		return nil, err
	}
	var got *dac.ExportResult
	res, err := r.writePackage(ctx, ".bacpac", func(db *gosmo.Database, to io.Writer) (err error) {
		got, err = dac.Export(ctx, db, to, o)
		return err
	})
	if err != nil {
		return res, err
	}
	add := func(key, value string) { res.Fields = append(res.Fields, output.Field{Key: key, Value: value}) }
	add("platform", platformName(got.Model))
	add("objects", strconv.Itoa(len(got.Model.Elements)))
	consistency := "none" // each row as it was when it was read
	if o.SnapshotIsolation {
		consistency = "table"
	}
	rows := rowsSet(got.Tables)
	add("tables", strconv.Itoa(len(rows.Rows)))
	add("rows", strconv.FormatInt(got.Rows, 10))
	add("consistency", consistency)
	res.Sets = append(res.Sets, objectsSet(got.Model), rows)
	if r.property("TargetEngineVersion") == "V11" {
		res.Warnings = append(res.Warnings, "/p:TargetEngineVersion=V11 has no effect: the package is for the version 12 of Azure SQL Database and later.")
	}
	addLeftOut(res, got.Notes, got.Lost, got.LeftOut)
	return res, nil
}

// writePackage opens the source and has write fill /TargetFile:, which is there only when that goes well. The result
// has the fields of both, or with an error the set that explains it.
func (r *Request) writePackage(ctx context.Context, extension string, write func(*gosmo.Database, io.Writer) error) (*output.Result, error) {
	file := r.Value(paramTargetFile)
	if file == "" {
		return nil, usage(helpHint, "the %s action needs /TargetFile:", r.Action)
	}
	source, err := r.database("Source")
	if err != nil {
		return nil, err
	}
	if err := r.checkTargetFile(file, extension); err != nil {
		return nil, err
	}
	s, err := source.open(ctx)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	to, err := fileutil.CreateStream(file, 0o666)
	if err != nil {
		return nil, usage("", "/TargetFile: %v", err)
	}
	defer to.Abort()
	start := time.Now()
	if err := write(s.DatabaseRef(source.options.Database), to); err != nil {
		return refusal(err, "No file was written.")
	}
	if err := to.Commit(); err != nil {
		return nil, fmt.Errorf("write /TargetFile: %w", err)
	}
	slog.Info("package written", "elapsed", time.Since(start))
	return &output.Result{Fields: []output.Field{{Key: "file", Value: file}, {Key: "database", Value: source.options.Database}}}, nil
}

// refusal gives the error of reading a database its code and its set; undone is what did not happen.
func refusal(err error, undone string) (*output.Result, error) {
	if e, ok := errors.AsType[*dac.UnsupportedError](err); ok {
		return &output.Result{Sets: []output.Set{refusedSet(e.Refused)}}, output.NewError(output.CodeUnsupported, err.Error(),
			"The set unsupported lists all of them. /p:AllowUnsupportedObjects=True leaves them out. "+undone)
	}
	if e, ok := errors.AsType[*dac.UnresolvedError](err); ok {
		return &output.Result{Sets: []output.Set{problemsSet("unresolved", e.Problems)}}, output.NewError(output.CodeBlocked, err.Error(),
			"The set unresolved lists all of them. /p:VerifyExtraction=False takes the database as it is. "+undone)
	}
	if e, ok := errors.AsType[*dac.NotExportableError](err); ok {
		return &output.Result{Sets: []output.Set{problemsSet("notExportable", e.Problems)}}, output.NewError(output.CodeBlocked, err.Error(),
			"The set notExportable lists all of them; docs/cli.md says which property takes or leaves out what. "+undone)
	}
	if errors.Is(err, dac.ErrNoSnapshot) {
		return nil, output.NewError(output.CodeBlocked, err.Error(),
			"ALTER DATABASE … SET ALLOW_SNAPSHOT_ISOLATION ON allows it. Without /p:SnapshotIsolation=True it is not needed.")
	}
	return nil, err
}

// addLeftOut adds what the package does not have as it is in the database.
func addLeftOut(res *output.Result, notes []string, lost, leftOut []ddl.Refused) {
	res.Warnings = append(res.Warnings, notes...)
	for _, x := range lost {
		res.Warnings = append(res.Warnings, "Not in the package, as it would not be in one of Microsoft's: "+lostText(x))
	}
	if len(leftOut) > 0 {
		res.Sets = append(res.Sets, refusedSet(leftOut))
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d objects or attributes are not supported and were left out: see unsupported.", len(leftOut)))
	}
}

// rowsSet is the tables that have rows.
func rowsSet(tables []dac.TableRows) output.Set {
	set := newSet("tables", textual("schema"), textual("table"), number("rows"))
	for _, t := range tables {
		if t.Rows > 0 {
			set.add(t.Schema, t.Table, strconv.FormatInt(t.Rows, 10))
		}
	}
	return set.done()
}

func (r *Request) exportOptions() (dac.ExportOptions, error) {
	is := func(name string) bool { return r.property(name) == "True" }
	o := dac.ExportOptions{
		ProductName:             "gosqlpackage",
		ProductVersion:          version.Version,
		AllowUnsupportedObjects: is("AllowUnsupportedObjects"),
		SkipVerify:              !is("VerifyExtraction"),
		SnapshotIsolation:       is("SnapshotIsolation"),
		Compression:             r.compression(),
		CommandTimeout:          r.timeouts.command,
	}
	var err error
	o.DataOptions, err = r.dataOptions()
	return o, err
}

func (r *Request) compression() dac.Compression {
	return map[string]dac.Compression{"Maximum": dac.CompressionMaximum, "Fast": dac.CompressionFast,
		"SuperFast": dac.CompressionSuperFast, "NotCompressed": dac.CompressionNone}[r.property("CompressionOption")]
}

// dataOptions is how Extract and Export read rows.
func (r *Request) dataOptions() (dac.DataOptions, error) {
	o := dac.DataOptions{LongCommandTimeout: r.timeouts.long, Progress: logTable}
	var err error
	if o.MaxParallelism, err = r.parallelism(); err != nil {
		return o, err
	}
	for _, p := range r.Properties {
		if p.Name != "TableData" {
			continue
		}
		name, err := dac.ParseTableName(p.Value)
		if err != nil {
			return o, usage("It is one table, with its schema: dbo.t or [dbo].[my table]. Give the property again for another.",
				"/p:TableData=%s is not a valid value", p.Value)
		}
		o.Tables = append(o.Tables, name)
	}
	return o, nil
}

// parallelism is /MaxParallelism:, whose number check has read.
func (r *Request) parallelism() (int, error) {
	n, _ := strconv.Atoi(cmp.Or(r.Value("MaxParallelism"), "8"))
	if n < 1 {
		return 0, usage("It is 1 or more.", "/MaxParallelism:%d is not a valid value", n)
	}
	return n, nil
}

// logTable puts the progress in the diagnostic log.
func logTable(t dac.TableRows) {
	slog.Debug("read a table", "schema", objectName(t.Schema), "table", objectName(t.Table), "rows", t.Rows)
}

func lostText(x ddl.Refused) string {
	typ := strings.TrimPrefix(x.Element.Type, "Sql")
	if x.Element.Name != "" {
		typ += " " + x.Element.Name
	}
	return typ + ": " + strings.TrimPrefix(x.Err.Error(), "not supported: ")
}
