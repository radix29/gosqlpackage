package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/internal/output"
	"github.com/radix29/gosqlpackage/internal/version"
)

// extract is /Action:Extract. The file is there only when it is whole.
func extract(ctx context.Context, r *Request) (*output.Result, error) {
	file := r.Value(paramTargetFile)
	if file == "" {
		return nil, usage(helpHint, "the Extract action needs /TargetFile:")
	}
	if r.Value(paramSourceFile) != "" {
		return unpack(ctx, r)
	}
	o, err := r.extractOptions()
	if err != nil {
		return nil, err
	}
	source, err := r.database("Source")
	if err != nil {
		return nil, err
	}
	if err := r.checkTargetFile(file, ".dacpac"); err != nil {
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
	got, err := dac.Extract(ctx, s.DatabaseRef(source.options.Database), to, o)
	if e, ok := errors.AsType[*dac.UnsupportedError](err); ok {
		return &output.Result{Sets: []output.Set{refusedSet(e.Refused)}}, output.NewError(output.CodeUnsupported, err.Error(),
			"The set unsupported lists all of them. /p:AllowUnsupportedObjects=True leaves them out. No file was written.")
	}
	if e, ok := errors.AsType[*dac.UnresolvedError](err); ok {
		return &output.Result{Sets: []output.Set{problemsSet("unresolved", e.Problems)}}, output.NewError(output.CodeBlocked, err.Error(),
			"The set unresolved lists all of them. /p:VerifyExtraction=False takes the database as it is. No file was written.")
	}
	if err != nil {
		return nil, err
	}
	if err := to.Commit(); err != nil {
		return nil, fmt.Errorf("write /TargetFile: %w", err)
	}
	slog.Info("extracted", "elements", len(got.Model.Elements), "elapsed", time.Since(start))

	res := &output.Result{Sets: []output.Set{objectsSet(got.Model)}}
	for _, f := range [][2]string{{"file", file}, {"database", source.options.Database}, {"name", got.Metadata.Name}, {"version", got.Metadata.Version},
		{"platform", platformName(got.Model)}, {"objects", strconv.Itoa(len(got.Model.Elements))}} {
		res.Fields = append(res.Fields, output.Field{Key: f[0], Value: f[1]})
	}
	for _, x := range got.Lost {
		res.Warnings = append(res.Warnings, "Not in the package, as it would not be in one of Microsoft's: "+lostText(x))
	}
	if len(got.LeftOut) > 0 {
		res.Sets = append(res.Sets, refusedSet(got.LeftOut))
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d objects or attributes are not supported and were left out: see unsupported.", len(got.LeftOut)))
	}
	return res, nil
}

func lostText(x ddl.Refused) string {
	typ := strings.TrimPrefix(x.Element.Type, "Sql")
	if x.Element.Name != "" {
		typ += " " + x.Element.Name
	}
	return typ + ": " + strings.TrimPrefix(x.Err.Error(), "not supported: ")
}

// checkTargetFile looks at the file to write, before a server is asked for anything.
func (r *Request) checkTargetFile(file, extension string) error {
	if !strings.EqualFold(filepath.Ext(file), extension) {
		return usage("", "/TargetFile: the %s action needs a file with the extension %s", r.Action, extension)
	}
	if _, err := os.Stat(filepath.Dir(file)); err != nil {
		return usage("The folder has to be there.", "/TargetFile: %v", err)
	}
	info, err := os.Stat(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return usage("", "/TargetFile: %v", err)
	case info.IsDir():
		return usage("", "/TargetFile: %s is a folder", file)
	case r.Value("OverwriteFiles") == "False":
		return output.NewError(output.CodeBlocked, fmt.Sprintf("/TargetFile: %s is there already", file), "/OverwriteFiles:True, the default, replaces it.")
	}
	return nil
}

func (r *Request) extractOptions() (dac.ExtractOptions, error) {
	is := func(name string) bool { return r.property(name) == "True" }
	o := dac.ExtractOptions{
		Name:                     r.property("DacApplicationName"),
		Description:              r.property("DacApplicationDescription"),
		ProductName:              "gosqlpackage",
		ProductVersion:           version.Version,
		AllowUnsupportedObjects:  is("AllowUnsupportedObjects"),
		Permissions:              !is("IgnorePermissions"),
		IgnoreExtendedProperties: is("IgnoreExtendedProperties"),
		IgnoreLogins:             is("IgnoreUserLoginMappings"),
		IgnoreServerObjects:      !is("ExtractReferencedServerScopedElements"),
		Verify:                   is("VerifyExtraction"),
		Compression: map[string]dac.Compression{"Maximum": dac.CompressionMaximum, "Fast": dac.CompressionFast,
			"SuperFast": dac.CompressionSuperFast, "NotCompressed": dac.CompressionNone}[r.property("CompressionOption")],
		CommandTimeout: r.timeouts.command,
	}
	var numbers []string
	for _, name := range []string{"DacMajorVersion", "DacMinorVersion"} {
		n, _ := strconv.Atoi(r.property(name)) // checkProperties has read it
		if n < 0 {
			return o, usage("It is 0 or more.", "/p:%s=%d is not a valid value", name, n)
		}
		numbers = append(numbers, strconv.Itoa(n))
	}
	o.Version = strings.Join(numbers, ".")
	if is("ExtractAllTableData") || r.property("TableData") != "" {
		return o, usage("Leave it out: the DACPAC has the schema then.", "table data in a DACPAC is not supported yet")
	}
	return o, nil
}

// unpack is Extract with a package for its source: the parts go into a folder, with a script
// of the schema.
func unpack(ctx context.Context, r *Request) (*output.Result, error) {
	file, dir := r.Value(paramSourceFile), r.Value(paramTargetFile)
	if !strings.EqualFold(filepath.Ext(file), ".dacpac") {
		return nil, usage("", "/SourceFile: the Extract action needs a file with the extension .dacpac")
	}
	if len(r.Properties) > 0 {
		return nil, usage("Leave them out.", "properties of Extract are not for a DACPAC as its source: /p:%s", r.Properties[0].Name)
	}
	p, err := openPackage(file)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	got, err := dac.Unpack(ctx, p, dir)
	if errors.Is(err, fs.ErrExist) {
		return nil, output.NewError(output.CodeBlocked, err.Error(), "A DACPAC is unpacked into a new folder, or one without files of these names. /OverwriteFiles: does not change that.")
	}
	if err != nil {
		return nil, err
	}
	res := &output.Result{Fields: []output.Field{{Key: "file", Value: file}, {Key: "folder", Value: dir}}}
	set := newSet("files", textual("name"))
	for _, name := range got.Files {
		set.add(name)
	}
	res.Sets = append(res.Sets, set.done())
	if len(got.LeftOut) > 0 {
		res.Sets = append(res.Sets, refusedSet(got.LeftOut))
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d objects are not in the script model.sql: see unsupported. They are in model.xml.", len(got.LeftOut)))
	}
	return res, nil
}
