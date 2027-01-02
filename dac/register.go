package dac

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/radix29/gosmo"

	"github.com/radix29/gosqlpackage/dac/dacpac"
	"github.com/radix29/gosqlpackage/dac/internal/catalog"
	"github.com/radix29/gosqlpackage/dac/model"
)

// ErrNotRegistered is that a database is no registered data-tier application, and ErrRegistrar that the login may not register it, or
// not see what is registered.
var (
	ErrNotRegistered = errors.New("the database is not registered as a data-tier application")
	ErrRegistrar     = errors.New("the login has no right to the registration of the database")
)

// Registration is what the server keeps of a registered data-tier application: the schema that its database had then.
type Registration struct {
	Metadata dacpac.Metadata
	Model    *model.Model
}

// registry is the database that has the registrations.
func registry(s *gosmo.Server) *gosmo.Database {
	if s.Info().IsDatabaseScoped() {
		return s.DatabaseRef("master") // of Azure SQL Database, which has no msdb
	}
	return s.DatabaseRef("msdb")
}

// ReadRegistration reads what is registered of a database, by any tool: [ErrNotRegistered] if that is nothing. 0 is no limit.
func ReadRegistration(ctx context.Context, s *gosmo.Server, database string, commandTimeout time.Duration) (*Registration, error) {
	var stream []byte
	limited, cancel := within(ctx, commandTimeout)
	defer cancel()
	err := registry(s).InSession(limited, func(ctx context.Context, conn *sql.Conn) error {
		return conn.QueryRowContext(ctx, "SELECT type_stream FROM dbo.sysdac_instances WHERE instance_name = @p1", database).Scan(&stream)
	})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		err = ErrNotRegistered
	case err == nil && stream == nil: // as the view has it for who may not see it
		err = fmt.Errorf("%w: only a sysadmin and the owner of the database read it", ErrRegistrar)
	}
	if err != nil {
		return nil, fmt.Errorf("dac: registration: %w", err)
	}
	p, err := dacpac.NewReader(bytes.NewReader(stream), int64(len(stream)), dacpac.Limits{})
	if err != nil {
		return nil, fmt.Errorf("dac: registration: %w", err)
	}
	defer p.Close()
	m, err := ReadPackageModel(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("dac: registration: %w", err)
	}
	return &Registration{Metadata: p.Metadata, Model: m}, nil
}

// MayRegister is an [ErrRegistrar] if [Register] would be refused, for a database that is there, or, with create, one that is to be made.
func MayRegister(ctx context.Context, s *gosmo.Server, database string, create bool, commandTimeout time.Duration) error {
	limited, cancel := within(ctx, commandTimeout)
	defer cancel()
	err := registry(s).InSession(limited, func(ctx context.Context, conn *sql.Conn) error {
		id, is, err := registrationID(ctx, conn, database)
		if err != nil || is && id != "" {
			return err
		}
		if is && !create {
			return fmt.Errorf("%w: only a sysadmin and the owner of the database change it", ErrRegistrar)
		}
		var creator bool
		if err := conn.QueryRowContext(ctx, "SELECT CONVERT(bit, dbo.fn_sysdac_is_dac_creator())").Scan(&creator); err != nil {
			return err
		}
		if !creator {
			return fmt.Errorf("%w: a new one needs the server role dbcreator", ErrRegistrar)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("dac: register: %w", err)
	}
	return nil
}

// registrationID is that of a database that is registered. It is empty if the login may not see it.
func registrationID(ctx context.Context, conn *sql.Conn, database string) (id string, is bool, err error) {
	var x sql.NullString
	err = conn.QueryRowContext(ctx, "SELECT CONVERT(nvarchar(36), instance_id) FROM dbo.sysdac_instances WHERE instance_name = @p1", database).Scan(&x)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return x.String, err == nil, err
}

// RegisterOptions is how [Register] works.
type RegisterOptions struct {
	// Metadata is of the application: of the package that was published. Without them they are as those of [ExtractOptions].
	Metadata dacpac.Metadata
	// ProductName and ProductVersion are as in [ExtractOptions].
	ProductName, ProductVersion string
	CommandTimeout              time.Duration // of a query; 0 is no limit
}

// Register registers a database as a data-tier application with the schema that it has now, in the place of an older registration. The notes say what
// that does not have.
func Register(ctx context.Context, s *gosmo.Server, database string, o RegisterOptions) (notes []string, err error) {
	fail := func(err error) ([]string, error) { return nil, fmt.Errorf("dac: register: %w", err) }
	if err := checkServer(s.Info()); err != nil {
		return fail(err)
	}
	limited, cancel := within(ctx, o.CommandTimeout)
	defer cancel()
	db, err := s.DatabaseByName(limited, database)
	if err != nil {
		return fail(err)
	}
	started := time.Now()
	m, leftOut, _, err := readCatalog(ctx, db, catalog.Options{AllowUnsupportedObjects: true, Timeout: o.CommandTimeout})
	if err != nil {
		return fail(err)
	}
	metadata := dacpac.Metadata{Name: cmp.Or(o.Metadata.Name, db.Name), Version: cmp.Or(o.Metadata.Version, "1.0"), Description: o.Metadata.Description}
	c := contents{model: asRegistered(m), metadata: metadata, started: started, productName: o.ProductName, productVersion: o.ProductVersion,
		level: CompressionNormal.level(), limit: o.CommandTimeout}
	var b bytes.Buffer
	if _, _, err := c.write(ctx, db, &b); err != nil {
		return fail(err)
	}
	limited, cancel2 := within(ctx, o.CommandTimeout)
	defer cancel2()
	err = registry(s).InSession(limited, func(ctx context.Context, conn *sql.Conn) error {
		id, is, err := registrationID(ctx, conn, db.Name)
		switch {
		case err != nil:
			return err
		case is && id == "":
			return fmt.Errorf("%w: only a sysadmin and the owner of the database change it", ErrRegistrar)
		}
		procedure := "sp_sysdac_update_instance"
		if !is {
			procedure, id = "sp_sysdac_add_instance", newGUID()
		}
		_, err = conn.ExecContext(ctx, "EXEC dbo."+procedure+" @type_name = @p1, @instance_id = @p2, @instance_name = @p3, @type_version = @p4, @description = @p5, @type_stream = @p6",
			metadata.Name, id, db.Name, metadata.Version, metadata.Description, b.Bytes())
		return err
	})
	if err != nil {
		return fail(err)
	}
	if len(leftOut) > 0 {
		notes = append(notes, "The registration does not have what is not supported, so that no drift of it will be seen: "+leftOutNames(leftOut)+".")
	}
	return notes, nil
}
