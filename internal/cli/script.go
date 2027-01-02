package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/gokit/textenc"
	"github.com/radix29/gosmo"
	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
	"github.com/radix29/gosqlpackage/internal/output"
)

// script is /Action:Script, and /Action:DeployReport: the plan of Publish, written to files. Nothing is changed.
func script(ctx context.Context, r *Request) (*output.Result, error) {
	files, err := r.planFiles()
	if err != nil {
		return nil, err
	}
	d, res, err := r.deployment(ctx)
	if err != nil {
		return res, err
	}
	return res, d.write(files, res)
}

// write writes the files, and says in res where.
func (d *deployment) write(files []planFile, res *output.Result) error {
	// Both are written before one is put in its place.
	var done []*fileutil.Stream
	for _, f := range files {
		to, err := fileutil.CreateStream(f.path, 0o666)
		if err != nil {
			return usage("", "/%s: %v", f.param, err)
		}
		defer to.Abort()
		write := d.plan.Report
		if f.isScript {
			write = func(w io.Writer) error { return d.plan.Script(w, d.script) }
		}
		if err := write(to); err != nil {
			return planError(err, nothingWritten)
		}
		done = append(done, to)
	}
	for i, to := range done {
		if err := to.Commit(); err != nil {
			return fmt.Errorf("write /%s: %w", files[i].param, err)
		}
	}
	for _, key := range []bool{true, false} {
		f := output.Field{Key: map[bool]string{true: "script", false: "report"}[key], Null: true}
		for _, x := range files {
			if x.isScript == key {
				f.Value, f.Null = x.path, false
			}
		}
		res.Fields = append(res.Fields, f)
	}
	return nil
}

type planFile struct {
	param, path string
	isScript    bool
}

// planFiles is the files to write, looked at before a server is asked for anything.
func (r *Request) planFiles() ([]planFile, error) {
	out, script, report := r.Value("OutputPath"), r.Value("DeployScriptPath"), r.Value("DeployReportPath")
	var files []planFile
	switch {
	case out != "" && (script != "" || report != ""):
		return nil, usage("Leave out one of them.", "/OutputPath is given, and so is /DeployScriptPath or /DeployReportPath")
	case out != "":
		files = append(files, planFile{"OutputPath", out, r.Action == Script})
	case r.Action == DeployReport, r.Action == DriftReport:
		return nil, usage(helpHint, "the %s action needs /OutputPath:", r.Action)
	case script == "" && report == "" && r.Action == Script:
		return nil, usage(helpHint, "the Script action needs /OutputPath:, /DeployScriptPath: or /DeployReportPath:")
	}
	if script != "" {
		files = append(files, planFile{"DeployScriptPath", script, true})
	}
	if report != "" {
		files = append(files, planFile{"DeployReportPath", report, false})
	}
	if len(files) == 2 && sameFile(script, report) {
		return nil, usage("", "/DeployScriptPath and /DeployReportPath are the same file")
	}
	for _, f := range files {
		if _, err := os.Stat(filepath.Dir(f.path)); err != nil {
			return nil, usage("The folder has to be there.", "/%s: %v", f.param, err)
		}
		info, err := os.Stat(f.path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return nil, usage("", "/%s: %v", f.param, err)
		case info.IsDir():
			return nil, usage("", "/%s: %s is a folder", f.param, f.path)
		case r.Value("OverwriteFiles") == "False":
			return nil, output.NewError(output.CodeBlocked, fmt.Sprintf("/%s: %s is there already", f.param, f.path), "/OverwriteFiles:True, the default, replaces it.")
		}
	}
	return files, nil
}

// sameFile reports whether two paths are of one file, which need not be there yet.
func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	y, err2 := os.Stat(b)
	if err == nil && err2 == nil {
		return os.SameFile(x, y)
	}
	if err == nil || err2 == nil { // one is there and the other is not
		return false
	}
	x, err = os.Stat(filepath.Dir(a))
	y, err2 = os.Stat(filepath.Dir(b))
	if err != nil || err2 != nil || !os.SameFile(x, y) {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	a, b = filepath.Base(a), filepath.Base(b)
	// The file systems of Windows and macOS do not tell A.sql from a.sql: the report would take the place of the script.
	return a == b || (runtime.GOOS == "windows" || runtime.GOOS == "darwin") && strings.EqualFold(a, b)
}

// deployment is a plan with what a script or a run of it needs.
type deployment struct {
	plan     *dac.Plan
	script   dac.ScriptOptions
	platform model.Platform
	server   *gosmo.Server // of the target, for Publish, which closes it; nil otherwise
	exists   bool          // the database, when it was planned
	target   dac.ReadResult
	metadata dacpac.Metadata  // of the source
	rows     *dac.PackageRows // for Publish; nil if there are none
	file     *dacpac.Package  // that has them, which Publish closes too
}

// close is for who has a deployment for Publish.
func (d *deployment) close() {
	d.server.Close()
	if d.file != nil {
		d.file.Close()
	}
}

// What an error says that comes before all else.
const (
	nothingWritten = "Nothing was written."
	nothingChanged = "Nothing was changed."
)

// deployment plans what Publish does. The result explains an error, or tells of the plan.
func (r *Request) deployment(ctx context.Context) (*deployment, *output.Result, error) {
	o, err := r.publishOptions()
	if err != nil {
		return nil, nil, err
	}
	// Microsoft's goes on with the first past something that only the target has and that is in the way, and takes its SCHEMABINDING or drops it.
	// We put that back, or refuse. UnmodifiableObjectWarnings=False needs no word: it silences messages on files, which are not supported here.
	r.withoutEffect("here: what cannot be done is always refused before the first change", "VerifyDeployment", "TreatVerificationErrorsAsWarnings")
	d := &deployment{script: r.scriptOptions()}
	defer func() {
		if d.server == nil && d.file != nil {
			d.file.Close()
		}
	}()
	publishes, nothing := r.Action == Publish, nothingWritten
	if publishes {
		nothing = nothingChanged
	} else {
		r.withoutEffect("in a script, as with Microsoft's", "RegisterDataTierApplication", "BlockWhenDriftDetected", "PreserveIdentityLastValues", "ScriptFileSize", "DatabaseEdition", "DatabaseServiceObjective", "DatabaseMaximumSize")
	}
	source := &schemaSide{name: "Source"}
	target := &schemaSide{name: "Target"}
	isNew := r.property("CreateNewDatabase") == "True"
	if r.Value(paramSourceFile) == "" {
		if source.conn, err = r.database("Source"); err != nil {
			return nil, nil, err
		}
	} else if err := isDacpac(paramSourceFile, r.Value(paramSourceFile)); err != nil {
		return nil, nil, err
	}
	if file := r.Value(paramTargetFile); file != "" {
		if d.script.Database = r.Value("TargetDatabaseName"); d.script.Database == "" {
			d.script.Database = r.profileDatabase
		}
		if d.script.Database == "" {
			return nil, nil, usage("The script is for a database of that name.", "the %s action needs /TargetDatabaseName:", r.Action)
		}
		if err := isDacpac(paramTargetFile, file); err != nil {
			return nil, nil, err
		}
	} else {
		if target.conn, err = r.database("Target"); err != nil {
			return nil, nil, err
		}
		d.script.Database = target.conn.options.Database
	}
	// Without its value an object that has it would differ from what was made of it, each time.
	setDefault(o.Variables, "DatabaseName", d.script.Database)
	setDefault(o.Variables, "DefaultFilePrefix", d.script.Database)

	res := &output.Result{}
	if got, err := r.readSource(ctx, source, d, &o); err != nil {
		return nil, got, err
	}
	if source.s != nil {
		defer source.s.Close()
	}
	if unset := dac.Unset(source.Model, o.Variables); len(unset) > 0 {
		if publishes || r.property("DoNotEvaluateSqlCmdVariables") == "False" {
			return nil, nil, usage("Give them as /v:Name=Value.", "SQLCMD variables of the package have no value: %s", strings.Join(unset, ", "))
		}
		res.Warnings = append(res.Warnings, "These SQLCMD variables have no value, and the script sets them to an empty text: "+strings.Join(unset, ", ")+
			". What uses them counts as a difference. Give them as /v:Name=Value.")
	}
	server := &limitedServer{limit: r.timeouts.command}
	defer server.release()
	if target.conn == nil {
		if got, err := target.read(ctx, r, o.Compare); err != nil {
			return nil, got, err
		}
		if d.platform, err = target.Model.Platform(); err != nil {
			return nil, nil, target.fail(err)
		}
	} else {
		there, err := r.openTarget(ctx, target, isNew)
		if target.s != nil {
			defer func() {
				if d.server == nil {
					target.s.Close()
				}
			}()
		}
		if err != nil {
			return nil, nil, target.fail(err)
		}
		d.exists = there
		d.platform = dac.PlatformOf(target.s.Info())
		if !isNew && there {
			limited, cancel := withLimit(ctx, r.timeouts.command)
			defer cancel()
			db := target.s.DatabaseRef(d.script.Database)
			if o.Deployed, err = dac.DeployedRefactorings(limited, db); err != nil {
				return nil, nil, target.fail(err)
			}
			got, err := dac.ReadTarget(ctx, db, r.timeouts.command)
			if err != nil {
				return nil, nil, target.fail(err)
			}
			target.ReadResult = *got
			server.db = target.s.DB()
			o.Compare.Normalize = server
		} else if !isNew {
			res.Warnings = append(res.Warnings, fmt.Sprintf(map[bool]string{false: "The database %s is not there: the script creates it.", true: "The database %s was not there."}[publishes], d.script.Database))
		}
		d.script.Create, d.script.Drop = isNew || !there, isNew
		if d.script.DataPath, d.script.LogPath, err = dac.DefaultPaths(ctx, target.s); err != nil {
			return nil, nil, target.fail(err)
		}
		setDefault(o.Variables, "DefaultDataPath", d.script.DataPath)
		setDefault(o.Variables, "DefaultLogPath", d.script.LogPath)
	}
	if isNew {
		d.script.Create, d.script.Drop = true, true
		if !publishes { // which says it when it is about to
			res.Warnings = append(res.Warnings, fmt.Sprintf("The script drops the database %s if it is there, with all that is in it, as CreateNewDatabase=True asks.", d.script.Database))
		}
	}
	if d.script.Create {
		target.ReadResult = dac.ReadResult{Model: dac.NewDatabase(source.Model, d.platform)}
	}
	o.LeftOut = target.LeftOut

	supported, refused, err := dac.Supported(source.Model, d.platform)
	if err != nil {
		return nil, nil, source.fail(err)
	}
	refused = append(refused, source.LeftOut...)
	if len(refused) > 0 {
		res.Sets = append(res.Sets, refusedSet(refused))
		if r.property("AllowUnsupportedObjects") != "True" {
			return nil, res, output.NewError(output.CodeUnsupported, fmt.Sprintf("%d objects or attributes of the source are not supported", len(refused)),
				"The set unsupported lists all of them. /p:AllowUnsupportedObjects=True leaves them out. "+nothing)
		}
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d objects or attributes of the source are not supported and were left out: see unsupported.", len(refused)))
	}
	start := time.Now()
	if d.plan, err = dac.NewPlan(ctx, supported, target.Model, o); err != nil {
		return nil, res, planError(err, nothing)
	}
	slog.Info("planned", "statements", len(d.plan.Statements), "elapsed", time.Since(start))
	r.planned(res, d, target)
	if publishes {
		d.server, d.target = target.s, target.ReadResult
	}
	return d, res, nil
}

// setDefault gives a variable that every script has its value, unless it has one or there is none.
func setDefault(variables map[string]string, name, value string) {
	for k := range variables {
		if strings.EqualFold(k, name) {
			return
		}
	}
	if value != "" {
		variables[name] = value
	}
}

// withoutEffect warns of properties that are not at their defaults.
func (r *Request) withoutEffect(where string, names ...string) {
	for _, name := range names {
		if p := findProperty(r.Action, name); r.property(name) != p.def {
			r.Warnings = append(r.Warnings, fmt.Sprintf("/p:%s= has no effect %s.", name, where))
		}
	}
}

func isDacpac(param, file string) error {
	if !strings.EqualFold(filepath.Ext(file), ".dacpac") {
		return usage("", "/%s: a file with the extension .dacpac is needed", param)
	}
	return nil
}

// readSource reads the schema of the source, and what else a package has for a script.
func (r *Request) readSource(ctx context.Context, source *schemaSide, d *deployment, o *dac.PublishOptions) (*output.Result, error) {
	if source.conn != nil {
		if r.Value("ModelFilePath") != "" {
			return nil, usage("", "/ModelFilePath is only for /SourceFile")
		}
		d.metadata = dacpac.Metadata{Name: source.conn.options.Database}
		return source.read(ctx, r, o.Compare)
	}
	p, err := openPackage(paramSourceFile, r.Value(paramSourceFile))
	if err != nil {
		return nil, err
	}
	defer func() {
		if d.file == nil {
			p.Close()
		}
	}()
	d.metadata = p.Metadata
	if name := r.Value("ModelFilePath"); name != "" {
		source.Model, err = readModelFile(name)
	} else if source.Model, err = dac.ReadPackageModel(ctx, p); err != nil {
		err = source.fail(err)
	}
	if err != nil {
		return nil, err
	}
	if o.Refactorings, err = dac.RefactorLog(p); err != nil {
		return nil, source.fail(err)
	}
	for _, x := range []struct {
		kind   dacpac.Kind
		ignore string
		to     *string
	}{{dacpac.KindPreDeploy, "IgnorePreDeployScript", &d.script.PreDeploy}, {dacpac.KindPostDeploy, "IgnorePostDeployScript", &d.script.PostDeploy}} {
		if r.property(x.ignore) == "True" {
			continue
		}
		b, err := p.Read(x.kind)
		if err != nil {
			return nil, source.fail(err)
		}
		text, _, lossy := textenc.Decode(b)
		if lossy {
			return nil, output.NewError(output.CodeGeneralError, "the source: a deployment script of the package is in an encoding that is not known", "")
		}
		*x.to = text
	}
	if r.Action == Publish {
		if d.rows, err = dac.RowsOfPackage(p, source.Model); err != nil {
			return nil, source.fail(err)
		}
		if d.rows != nil {
			d.file = p
		}
	} else if p.DataSize() > 0 {
		r.Warnings = append(r.Warnings, "The package has rows of tables, which are not in the script.")
	}
	return nil, nil
}

// openTarget connects to the database, or to master if that is not there or not asked for. It reports whether it is.
func (r *Request) openTarget(ctx context.Context, target *schemaSide, isNew bool) (there bool, err error) {
	if !isNew {
		if target.s, err = target.conn.open(ctx); err == nil {
			return true, nil
		}
		if e, ok := errors.AsType[*output.Error](err); !ok || e.Code != output.CodeNotFound {
			return false, err
		}
	}
	master := *target.conn
	master.options.Database = "master"
	s, err2 := master.open(ctx)
	if err2 != nil {
		if err != nil {
			return false, err
		}
		return false, err2
	}
	target.s = s
	limited, cancel := withLimit(ctx, r.timeouts.command)
	defer cancel()
	switch _, err2 = s.DatabaseByName(limited, target.conn.options.Database); {
	case errors.Is(err2, gosmo.ErrNotFound):
		return false, nil
	case err2 != nil:
		return false, err2
	case err != nil: // it is there, and the login cannot open it
		return false, err
	}
	return true, nil
}

func (r *Request) publishOptions() (dac.PublishOptions, error) {
	o := dac.DefaultPublishOptions()
	for f, v := range reflect.ValueOf(&o).Elem().Fields() {
		if f.Type.Kind() == reflect.Bool && f.Name != "DeferConstraintChecks" { // TestPublishOptions: each is a property
			v.SetBool(r.property(f.Name) == "True")
		}
	}
	o.Compare = r.compareOptions()
	o.DeferConstraintChecks = true
	types := func(option string) (out []string) {
		for _, s := range r.Properties {
			if s.Name != option && s.Name != option+"s" {
				continue
			}
			for _, t := range strings.Split(s.Value, ";") {
				if t = strings.TrimSpace(t); t != "" {
					out = append(out, t)
				}
			}
		}
		return out
	}
	o.DoNotDropObjectTypes, o.ExcludeObjectTypes = types("DoNotDropObjectType"), types("ExcludeObjectType")
	o.Variables = map[string]string{}
	for _, v := range r.Variables {
		if strings.EqualFold(v.Name, "DatabaseName") {
			r.Warnings = append(r.Warnings, "The variable DatabaseName has the name of the target, whatever /v: says.")
			continue
		}
		o.Variables[v.Name] = v.Value
	}
	return o, nil
}

func (r *Request) scriptOptions() dac.ScriptOptions {
	is := func(name string) bool { return r.property(name) == "True" }
	return dac.ScriptOptions{Backup: is("BackupDatabaseBeforeChanges"), SingleUser: is("DeployDatabaseInSingleUserMode"), StateChecks: is("ScriptDeployStateChecks"),
		CommentVariables: is("CommentOutSetVarDeclarations"), Transaction: is("IncludeTransactionalScripts"), SwitchOffTriggers: is("DisableAndReenableDdlTriggers")}
}

// planError gives the error of a plan its code.
func planError(err error, nothing string) error {
	fail := func(code output.Code, hint string) error {
		return output.NewError(code, strings.ReplaceAll(err.Error(), "\n", "; "), strings.TrimSpace(hint+" "+nothing))
	}
	switch {
	case errors.Is(err, dac.ErrOptions):
		return usage("", "%s", strings.ReplaceAll(err.Error(), "\n", "; "))
	case errors.Is(err, dac.ErrPlatform):
		return fail(output.CodeBlocked, "/p:AllowIncompatiblePlatform=True tries it all the same.")
	case errors.Is(err, dac.ErrCollation):
		return fail(output.CodeBlocked, "/p:VerifyCollationCompatibility=False tries it all the same.")
	case errors.Is(err, dac.ErrRebuild), errors.Is(err, ddl.ErrInTheWay):
		return fail(output.CodeBlocked, "")
	case errors.Is(err, ddl.ErrUnsupported):
		return fail(output.CodeUnsupported, "")
	}
	return err
}

// planned tells of a plan.
func (r *Request) planned(res *output.Result, d *deployment, target *schemaSide) {
	p := d.plan
	add := func(key, value string) { res.Fields = append(res.Fields, output.Field{Key: key, Value: value}) }
	kinds := map[compare.ChangeKind]int{}
	changes := newSet("changes", textual("change"), textual("type"), textual("object"))
	for _, x := range p.Renames {
		changes.add("Rename", strings.TrimPrefix(x.Type, "Sql"), x.From+" to "+x.To)
	}
	for _, c := range p.Changes {
		kinds[c.Kind]++
		e := c.Source
		if e == nil {
			e = c.Target
		}
		changes.add(c.Kind.String(), strings.TrimPrefix(e.Type, "Sql"), label(e))
	}
	add("database", d.script.Database)
	add("createsDatabase", strconv.FormatBool(d.script.Create))
	for _, k := range []compare.ChangeKind{compare.Create, compare.Alter, compare.Drop} {
		add(strings.ToLower(k.String())+"s", strconv.Itoa(kinds[k]))
	}
	add("renames", strconv.Itoa(len(p.Renames)))
	add("rebuilds", strconv.Itoa(len(p.Rebuilt)))
	res.Sets = append(res.Sets, changes.done())
	if len(p.Alerts) > 0 {
		alerts := newSet("alerts", textual("kind"), textual("stops"), textual("alert"))
		blocks := r.property("BlockOnPossibleDataLoss") == "True"
		for _, a := range p.Alerts {
			alerts.add(string(a.Kind), map[bool]string{true: "if there are rows", false: ""}[a.Blocks && blocks], a.Message)
		}
		res.Sets = append(res.Sets, alerts.done())
		res.Warnings = append(res.Warnings, fmt.Sprintf(map[bool]string{false: "%d things to know before it runs: see alerts.", true: "%d things to know of what it does: see alerts."}[r.Action == Publish], len(p.Alerts)))
	}
	if len(p.Kept) > 0 {
		kept := newSet("kept", textual("type"), textual("object"), textual("reason"))
		for _, k := range p.Kept {
			kept.add(strings.TrimPrefix(k.Element.Type, "Sql"), label(k.Element), strings.ReplaceAll(k.Err.Error(), "\n", "; "))
		}
		res.Sets = append(res.Sets, kept.done())
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d objects stay as they are, although they differ: see kept.", len(p.Kept)))
	}
	for _, x := range p.Skipped {
		res.Warnings = append(res.Warnings, fmt.Sprintf("Of the rename log, %s is not done: %s.", x.Refactoring, x.Why))
	}
	left := map[string]bool{}
	for _, x := range target.LeftOut {
		if x.Element != nil {
			left[strings.TrimPrefix(x.Element.Type, "Sql")+" "+x.Element.Name] = true
		}
	}
	if len(left) > 0 {
		names := slices.Sorted(maps.Keys(left))
		more := ""
		if len(names) > 10 {
			names, more = names[:10], fmt.Sprintf(" and %d more", len(left)-10)
		}
		res.Warnings = append(res.Warnings, "The target has objects or attributes that are not supported, and stay as they are: "+strings.Join(names, ", ")+more+".")
	}
}
