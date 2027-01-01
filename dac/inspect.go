package dac

import (
	"context"
	"fmt"
	"io"

	"github.com/radix29/gosqlpackage/dac/bcp"
	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/model"
)

// Inspection is what [Inspect] found in a package.
type Inspection struct {
	// Model is the schema; nil when model.xml cannot be read. It is there also
	// when the checksum is wrong.
	Model *model.Model
	// Tables is the tables that have rows, in the order of the model. One whose
	// rows are damaged is there with the rows before the damage.
	Tables []TableRows
	Rows   int64 // of all Tables

	// Damage is everything that is wrong with the package; empty for a sound one.
	// The wrong checksum of a model is a [dacpac.ErrChecksum].
	Damage []error
	// Problems is what is in the model and not known here ([model.Model.Check]).
	// The package can still be sound.
	Problems []model.Problem
}

// TableRows is the rows of one table.
type TableRows struct {
	Schema, Table string
	Rows          int64
	Data          *dacpac.TableData
}

// Inspect reads the whole of a package and checks it: the checksum of the model,
// every row against the columns of its table, and every other part to its end. It
// goes on after damage, to find all of it. The error is that of ctx only.
//
// The count of rows in Origin.xml is not compared: a DACPAC without data has one
// too, so it is the source's own idea of its size.
func Inspect(ctx context.Context, p *dacpac.Package) (*Inspection, error) {
	in := &Inspection{}
	read := map[*dacpac.Part]bool{}
	damage := func(err error) {
		if ctx.Err() == nil { // else it is only the interruption
			in.Damage = append(in.Damage, err)
		}
	}

	if err := p.VerifyModel(); err != nil {
		damage(err)
	}
	part := p.Part(dacpac.KindModel)
	read[part] = true
	if m, err := readModel(ctx, part); err != nil {
		damage(err)
	} else {
		in.Model = m
		in.Problems = m.Check()
		in.tables(ctx, p, read, damage)
	}

	for _, part := range p.Parts {
		if ctx.Err() != nil {
			break
		}
		if read[part] {
			continue
		}
		r, err := part.Open()
		if err == nil {
			_, err = io.Copy(io.Discard, ctxReader{ctx, r})
			r.Close()
		}
		if err != nil {
			damage(err)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("dac: inspect: %w", err)
	}
	return in, nil
}

func readModel(ctx context.Context, part *dacpac.Part) (*model.Model, error) {
	r, err := part.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return model.Read(ctxReader{ctx, r})
}

// tables counts the rows of every table of the model, and marks the parts it has
// read.
func (in *Inspection) tables(ctx context.Context, p *dacpac.Package, read map[*dacpac.Part]bool, damage func(error)) {
	x := in.Model.Index()
	files, problems := filesOfTables(p, in.Model)
	for _, err := range problems {
		damage(fmt.Errorf("dac: %w", err))
	}
	for _, f := range files {
		if ctx.Err() != nil {
			return
		}
		t := TableRows{Schema: f.schema, Table: f.table, Data: f.data}
		if layout, err := layoutOf(x, f.element); err != nil {
			damage(fmt.Errorf("dac: the rows of %s: %w", f.element.Name, err))
		} else {
			whole := true
			for _, part := range f.data.Rows {
				n, err := countRows(ctx, part, f.data, layout, read)
				t.Rows += n
				if err != nil {
					whole = false
					damage(fmt.Errorf("dac: %s: %w", part.Name, err))
				}
			}
			for _, part := range f.data.Blobs {
				if whole && !read[part] { // damaged rows may have had the reference
					damage(fmt.Errorf("dac: %w: no row refers to %s", dacpac.ErrFormat, part.Name))
				}
			}
		}
		in.Tables = append(in.Tables, t)
		in.Rows += t.Rows
	}
}

// tableFiles is a table with its files of rows.
type tableFiles struct {
	element       *model.Element
	schema, table string
	data          *dacpac.TableData
}

// filesOfTables is the tables of m that have rows in p, in the order of m, and what is
// wrong with that.
func filesOfTables(p *dacpac.Package, m *model.Model) (files []*tableFiles, damage []error) {
	owner := map[*dacpac.TableData]string{}
	for _, e := range m.Elements {
		if e.Type != "SqlTable" {
			continue
		}
		name, err := model.SplitName(e.Name)
		if err == nil && len(name) != 2 {
			err = fmt.Errorf("%w: table name %q", model.ErrFormat, e.Name)
		}
		if err != nil {
			damage = append(damage, err)
			continue
		}
		data := p.TableData(name[0], name[1])
		if data == nil {
			continue
		}
		if other, ok := owner[data]; ok {
			damage = append(damage, fmt.Errorf("%w: the rows in folder %s can be of %s or %s", dacpac.ErrFormat, data.Folder, other, e.Name))
			continue
		}
		owner[data] = e.Name
		files = append(files, &tableFiles{e, name[0], name[1], data})
	}
	for _, data := range p.Tables {
		if _, ok := owner[data]; !ok {
			damage = append(damage, fmt.Errorf("%w: the model has no table for the rows in folder %s", dacpac.ErrFormat, data.Folder))
		}
	}
	return files, damage
}

func layoutOf(x *model.Index, table *model.Element) (*bcp.Layout, error) {
	columns, err := dataColumns(x, table)
	if err != nil {
		return nil, err
	}
	return bcp.NewLayout(columns)
}

func dataColumns(x *model.Index, table *model.Element) ([]bcp.Column, error) {
	columns, err := x.DataColumns(table)
	if err != nil {
		return nil, err
	}
	cols := make([]bcp.Column, len(columns))
	for i, c := range columns {
		cols[i] = bcp.Column(c)
	}
	return cols, nil
}

func countRows(ctx context.Context, part *dacpac.Part, data *dacpac.TableData, layout *bcp.Layout, read map[*dacpac.Part]bool) (int64, error) {
	r, f, err := openRows(ctx, part, data, layout, func(blob *dacpac.Part) { read[blob] = true })
	if err != nil {
		return 0, err
	}
	defer f.Close()
	for n := int64(0); ; n++ {
		_, err := r.Read()
		if err == io.EOF {
			read[part] = true
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}

// openRows reads part, one of the files of rows of data, until ctx ends. opened is
// told of each file of a large value, unless it is nil.
func openRows(ctx context.Context, part *dacpac.Part, data *dacpac.TableData, layout *bcp.Layout, opened func(blob *dacpac.Part)) (*bcp.Reader, io.Closer, error) {
	f, err := part.Open()
	if err != nil {
		return nil, nil, err
	}
	r := bcp.NewReader(ctxReader{ctx, f}, layout)
	r.OpenFile = func(id string) (io.ReadCloser, error) {
		blob := data.Blob(id)
		if blob == nil {
			return nil, nil
		}
		b, err := blob.Open()
		if err != nil {
			return nil, err
		}
		if opened != nil {
			opened(blob)
		}
		return struct {
			io.Reader
			io.Closer
		}{ctxReader{ctx, b}, b}, nil
	}
	return r, f, nil
}

// ctxReader ends a read when ctx does.
type ctxReader struct {
	ctx context.Context
	io.Reader
}

func (r ctxReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}
