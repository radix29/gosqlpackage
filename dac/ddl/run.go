package ddl

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/radix29/gosqlpackage/dac/model"
)

// serverError is that of go-mssqldb. The class is the severity.
type serverError interface {
	error
	SQLErrorClass() uint8
}

// Run gives exec the statements of [Generator.CreateAll] or [Migrate], or those of them from before or
// from after the rows, one after another. exec has to set the Settings.
//
// What the server refuses is tried again once something else has been created, since the
// package may not tell all that an object needs. The error has the last answer for each
// element that could not be created or dropped; nothing that comes after them all was run then. Any
// other error of exec, and one of the server of a severity over 16, ends Run at once.
func Run(ctx context.Context, statements []Statement, exec func(context.Context, Statement) error) error {
	for len(statements) > 0 {
		n := slices.IndexFunc(statements, func(s Statement) bool { return s.stage != statements[0].stage })
		if n < 0 {
			n = len(statements)
		}
		if err := runStage(ctx, statements[:n], exec); err != nil {
			return err
		}
		statements = statements[n:]
	}
	return nil
}

func runStage(ctx context.Context, statements []Statement, exec func(context.Context, Statement) error) error {
	again := false
	switch statements[0].stage {
	case stageNone, stageObjects, stageModules, stageTriggers:
		// In the others all that is needed is there, and to go on would give a wrong
		// result without an error: a table in another filegroup, a permission lost.
		again = true
	}
	for {
		var left []Statement
		var failed []error
		waiting := map[*model.Element]bool{} // a statement of it failed
		for _, s := range statements {
			if waiting[s.Element] {
				left = append(left, s)
				continue
			}
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("ddl: %s %s: %w", s.Action, label(s.Element), err)
			}
			err := exec(ctx, s)
			if err == nil {
				continue
			}
			err = fmt.Errorf("ddl: %s %s: %w", s.Action, label(s.Element), err)
			if e, ok := errors.AsType[serverError](err); !again || s.Guard || !ok || e.SQLErrorClass() > 16 || ctx.Err() != nil {
				return err
			}
			waiting[s.Element] = true
			left, failed = append(left, s), append(failed, err)
		}
		switch len(left) {
		case 0:
			return nil
		case len(statements):
			return errors.Join(failed...)
		}
		statements = left
	}
}
