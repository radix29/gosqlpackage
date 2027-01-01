package dac

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// UnpackResult is what [Unpack] did.
type UnpackResult struct {
	Files   []string      // by their names in the folder, with slashes
	LeftOut []ddl.Refused // what model.sql does not have
}

const scriptName = "model.sql"

// Unpack writes the parts of a package into the folder dir, which it makes if need be, and the
// script model.sql, which creates the schema. What we have no T-SQL for is not in the script, which
// says so at its head; model.xml has it.
//
// It replaces no file: one that is there is an error, before anything is written.
func Unpack(ctx context.Context, p *dacpac.Package, dir string) (*UnpackResult, error) {
	res, err := unpack(ctx, p, dir)
	if err != nil {
		return nil, fmt.Errorf("dac: unpack: %w", err)
	}
	return res, nil
}

func unpack(ctx context.Context, p *dacpac.Package, dir string) (res *UnpackResult, err error) {
	if err := p.VerifyModel(); err != nil {
		return nil, err
	}
	m, err := readModel(ctx, p.Part(dacpac.KindModel))
	if err != nil {
		return nil, err
	}
	res = &UnpackResult{}
	script, err := createScript(m, res)
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(dir, 0o777); err != nil {
		return nil, err
	}
	// Of a package from anywhere: nothing of it gets out of the folder.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var parts []*dacpac.Part
	for _, part := range p.Parts {
		if part.Kind != dacpac.KindContentTypes { // Microsoft's leaves it out too
			parts = append(parts, part)
			res.Files = append(res.Files, part.Name)
		}
	}
	res.Files = append(res.Files, scriptName)
	for _, name := range res.Files {
		if _, err := root.Lstat(filepath.FromSlash(name)); err == nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(dir, filepath.FromSlash(name)), os.ErrExist)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}

	written := 0
	defer func() {
		if err != nil {
			for _, name := range res.Files[:written] {
				root.Remove(filepath.FromSlash(name))
			}
		}
	}()
	write := func(name string, from io.Reader) error {
		if folder := path.Dir(name); folder != "." {
			if err := root.MkdirAll(filepath.FromSlash(folder), 0o777); err != nil {
				return err
			}
		}
		f, err := root.OpenFile(filepath.FromSlash(name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
		if err != nil {
			return err
		}
		written++
		_, err = io.Copy(f, ctxReader{ctx, from})
		return errors.Join(err, f.Close())
	}
	for _, part := range parts {
		r, err := part.Open()
		if err != nil {
			return nil, err
		}
		err = write(part.Name, r)
		r.Close()
		if err != nil {
			return nil, err
		}
	}
	return res, write(scriptName, bytes.NewReader(script))
}

// createScript is the script that creates what is in m, in the order that it needs.
func createScript(m *model.Model, res *UnpackResult) ([]byte, error) {
	unknown, whole := unknownOf(m)
	target, _ := m.Platform() // whole has one that is not known
	g := ddl.New(m, target)
	if !slices.ContainsFunc(m.Elements, func(e *model.Element) bool { return e.Type == "SqlPermissionStatement" }) {
		g.KeepGrants() // Extract leaves them out by default
	}
	kept, refused := g.Supported(m.Elements, unknown)
	res.LeftOut = append(whole, refused...)
	all, err := g.CreateAll(kept)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	for _, r := range res.LeftOut {
		b.WriteString("-- Not in this script: " + strings.Join(strings.Fields(r.String()), " ") + "\n")
	}
	settings := defaultSettings
	onOff := map[bool]string{true: "ON", false: "OFF"}
	for _, s := range all {
		if s.Settings != settings {
			settings = s.Settings
			fmt.Fprintf(&b, "SET QUOTED_IDENTIFIER %s;\nSET ANSI_NULLS %s;\nGO\n", onOff[settings.QuotedIdentifiers], onOff[settings.AnsiNulls])
		}
		if s.Master {
			b.WriteString("-- In the database master:\n")
		}
		b.WriteString(strings.TrimRight(s.SQL, "\r\n") + "\nGO\n\n")
	}
	return b.Bytes(), nil
}
