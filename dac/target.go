package dac

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/radix29/gosmo"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// PlatformOf is the platform of a server, as a model has it.
func PlatformOf(info *gosmo.ServerInfo) model.Platform {
	switch {
	case info.IsDatabaseScoped():
		return model.Platform{Azure: true}
	case !info.IsAzure():
		return model.Platform{Major: info.VersionMajor}
	}
	return model.Platform{} // a Managed Instance is as the newest version, whatever it says
}

// DefaultPaths is the folders where the server puts new files of data and of logs; empty in Azure SQL Database.
func DefaultPaths(ctx context.Context, s *gosmo.Server) (data, log string, err error) {
	var d, l sql.NullString
	if err := s.DB().QueryRowContext(ctx, "SELECT CONVERT(nvarchar(4000), SERVERPROPERTY('InstanceDefaultDataPath')), CONVERT(nvarchar(4000), SERVERPROPERTY('InstanceDefaultLogPath'))").Scan(&d, &l); err != nil {
		return "", "", fmt.Errorf("dac: read the default folders: %w", err)
	}
	return d.String, l.String, nil
}

// DeployedRefactorings is the keys of the operations of rename logs that db has had: see [PublishOptions].
func DeployedRefactorings(ctx context.Context, db *gosmo.Database) (out []string, err error) {
	err = db.InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
		var is bool
		if err := conn.QueryRowContext(ctx, "SELECT CONVERT(bit, CASE WHEN COL_LENGTH(N'dbo.__RefactorLog', N'OperationKey') IS NULL THEN 0 ELSE 1 END)").Scan(&is); err != nil || !is {
			return err
		}
		rows, err := conn.QueryContext(ctx, "SELECT CONVERT(nvarchar(100), OperationKey) FROM dbo.__RefactorLog")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key string
			if err := rows.Scan(&key); err != nil {
				return err
			}
			out = append(out, strings.ToLower(key))
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("dac: read dbo.__RefactorLog: %w", err)
	}
	return out, nil
}

// Supported is source without what cannot be created on a platform in full, and what needs that, and what this is.
func Supported(source *model.Model, platform model.Platform) (*model.Model, []ddl.Refused, error) {
	unknown, whole := unknownOf(source)
	if len(whole) > 0 {
		return nil, nil, &UnsupportedError{Refused: whole}
	}
	kept, refused := ddl.New(source, platform).Supported(source.Elements, unknown)
	if len(refused) == 0 {
		return source, nil, nil
	}
	out := *source
	out.Elements = kept
	return &out, refused, nil
}

// IsObjectType reports whether name is one that DoNotDropObjectTypes and ExcludeObjectTypes take, in any case.
func IsObjectType(name string) bool {
	_, ok := objectTypes[strings.ToLower(name)]
	return ok
}
