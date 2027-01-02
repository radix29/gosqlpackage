package dac

import (
	"context"
	"fmt"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/internal/catalog"
	"github.com/radix29/gosqlpackage/dac/model"
)

// ReadOptions is how [ReadModel] works. The fields are as those of [ExtractOptions].
type ReadOptions struct {
	AllowUnsupportedObjects  bool
	Permissions              bool
	IgnoreExtendedProperties bool
	CommandTimeout           time.Duration
	// Routes has those of Service Broker in the model, which no package of Extract has: what is to be changed needs them.
	Routes bool
}

// ReadResult is what [ReadModel] read.
type ReadResult struct {
	Model *model.Model
	// LeftOut and Lost are as in [ExtractResult].
	LeftOut, Lost []ddl.Refused
}

// ReadModel reads the schema of db, as the package that [Extract] makes of it has it. What a package cannot
// have is refused with an [UnsupportedError].
func ReadModel(ctx context.Context, db *gosmo.Database, o ReadOptions) (*ReadResult, error) {
	err := checkServer(db.Server().Info())
	res := &ReadResult{}
	if err == nil {
		res.Model, res.LeftOut, res.Lost, err = readCatalog(ctx, db, catalog.Options{AllowUnsupportedObjects: o.AllowUnsupportedObjects,
			IgnorePermissions: !o.Permissions, IgnoreExtendedProperties: o.IgnoreExtendedProperties, Timeout: o.CommandTimeout, Routes: o.Routes})
	}
	if err != nil {
		return nil, fmt.Errorf("dac: read: %w", err)
	}
	return res, nil
}

// ReadTarget reads the schema of a database that is to be changed, for [NewPlan]: all of it, whatever the options of the plan
// leave alone, as some of that has to be put back. [Plan.Run] reads it again, to see whether it is still the same. 0 is no limit.
func ReadTarget(ctx context.Context, db *gosmo.Database, commandTimeout time.Duration) (*ReadResult, error) {
	return ReadModel(ctx, db, ReadOptions{AllowUnsupportedObjects: true, Permissions: true, Routes: true, CommandTimeout: commandTimeout})
}

// ReadPackageModel reads the schema in p, after its checksum.
func ReadPackageModel(ctx context.Context, p *dacpac.Package) (*model.Model, error) {
	err := p.VerifyModel()
	var m *model.Model
	if err == nil {
		m, err = readModel(ctx, p.Part(dacpac.KindModel))
	}
	if err != nil {
		return nil, fmt.Errorf("dac: read: %w", err)
	}
	return m, nil
}
