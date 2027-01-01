package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/radix29/gosmo"
	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/internal/output"
	"github.com/radix29/gosqlpackage/internal/version"
)

// extract is /Action:Extract. The file is there only when it is whole.
func extract(ctx context.Context, r *Request) (*output.Result, error) {
	if r.Value(paramSourceFile) != "" && r.Value(paramTargetFile) != "" {
		return unpack(ctx, r)
	}
	o, err := r.extractOptions()
	if err != nil {
		return nil, err
	}
	var got *dac.ExtractResult
	res, err := r.writePackage(ctx, ".dacpac", func(db *gosmo.Database, to io.Writer) (err error) {
		got, err = dac.Extract(ctx, db, to, o)
		return err
	})
	if err != nil {
		return res, err
	}
	for _, f := range [][2]string{{"name", got.Metadata.Name}, {"version", got.Metadata.Version}, {"platform", platformName(got.Model)}, {"objects", strconv.Itoa(len(got.Model.Elements))}} {
		res.Fields = append(res.Fields, output.Field{Key: f[0], Value: f[1]})
	}
	res.Sets = append(res.Sets, objectsSet(got.Model))
	if o.AllTableData || len(o.Tables) > 0 {
		res.Sets = append(res.Sets, rowsSet(got.Tables))
	}
	addLeftOut(res, got.Notes, got.Lost, got.LeftOut)
	return res, nil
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
		AllTableData:             is("ExtractAllTableData"),
		Compression:              r.compression(),
		CommandTimeout:           r.timeouts.command,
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
	var err error
	if o.DataOptions, err = r.dataOptions(); err != nil {
		return o, err
	}
	if o.AllTableData && len(o.Tables) > 0 {
		return o, usage("Leave one of them out.", "/p:ExtractAllTableData=True is for all tables, and /p:TableData= for some")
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
	p, err := openPackage(paramSourceFile, file)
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
