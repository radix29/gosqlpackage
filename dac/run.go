package dac

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/radix29/gosmo"
	"github.com/radix29/gosmo/tsql"

	"github.com/radix29/gosqlpackage/dac/compare"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// RunOptions is how [Plan.Run] works. Of the ScriptOptions, StateChecks and CommentVariables have no effect, and the two paths are read from
// the server if they are empty.
type RunOptions struct {
	ScriptOptions
	// Confirm is the name of the database, or empty. Another one is refused.
	Confirm string

	// The service tier of a new Azure SQL Database (gosmo.CreateDatabaseRequest).
	Edition, ServiceObjective string
	MaxSizeGB                 int

	// Rows is what the tables get in the place of their rows, after the changes and the script after them: see [RowsOfPackage]. A table that the
	// package has no rows for keeps its own. nil leaves all rows alone.
	Rows *PackageRows
	// As those of [ImportOptions]. OfflineIndexes has others wait for a table while its indexes are rebuilt, which is faster.
	MaxParallelism                                                         int
	KeepIndexes, SerialIndexes, OfflineIndexes, PreserveIdentityLastValues bool

	// CommandTimeout is the longest that a query of the catalog or a guard may take, and LongCommandTimeout that for a statement that
	// changes something, or a batch of a script of the package: any of them can go through rows. 0 is no limit.
	CommandTimeout, LongCommandTimeout time.Duration

	// Progress, unless nil, is told when a phase begins, when a statement of the plan does, and what the server says; one call at a time.
	Progress func(RunProgress)
}

// RunPhase is a part of the work of [Plan.Run].
type RunPhase string

// The phases, in their order. One that has nothing to do is left out.
const (
	RunCheck       RunPhase = "look at the target"
	RunBackup      RunPhase = "back up the database"
	RunDatabase    RunPhase = "create the database"
	RunPrepare     RunPhase = "prepare the database"
	RunPreDeploy   RunPhase = "run the pre-deployment script"
	RunChanges     RunPhase = "change the schema"
	RunPostDeploy  RunPhase = "run the post-deployment script"
	RunRows        RunPhase = "load the rows"
	RunConstraints RunPhase = "check the rows against the new constraints"
	RunFinish      RunPhase = "give the database back"
	RunDone        RunPhase = "done"
)

// RunProgress is something that [Plan.Run] does: one of Statement, Loaded and Message is set, or neither when a phase begins.
type RunProgress struct {
	Phase     RunPhase
	Statement *ddl.Statement  // that begins; not to be shown if it is Secret
	Loaded    *ImportProgress // a file of rows is, whose Phase is that of Import
	Message   string          // of the server, such as of a PRINT in a script of the package
}

// RunResult is what [Plan.Run] did.
type RunResult struct {
	Phase   RunPhase // the last that began; RunDone when all went well
	Backup  string   // the file on the server
	Dropped bool     // the database that was there
	Created bool
	// Applied is the statements of the plan that are done, and not rolled back. Those of its Checks are among them.
	Applied []ddl.Statement
	// Failed is those that the server refused, whose reasons are in the error. Do not show one that is Secret.
	Failed []ddl.Statement
	Tables []TableRows // the rows that are loaded, for each table that has some
	Rows   int64       // of all Tables
	Notes  []string    // what the caller may not expect
}

// ErrChanged is that the target is not as it was when the plan was made, ErrDataLoss that a table has rows that can lose something, and
// ErrConfirm that the database is not the one of RunOptions.Confirm.
var (
	ErrChanged  = errors.New("the target has changed since the plan was made")
	ErrDataLoss = errors.New("data loss might occur")
	ErrConfirm  = errors.New("the database is not the one to confirm")
)

// Run makes the changes on s, in the database that the plan was made from, or, with Create, in a new one.
//
// First it looks whether the database is still as it was ([ErrChanged]), and asks the guards of the plan ([ErrDataLoss]). If there is a script
// for before, which may see to the rows, these are only a note, and ask again after it. There is no result with an error of before the
// first change, and after a backup that failed. So are rows that could not be replaced ([ErrReferred]).
//
// After one, Run ends at the first statement that fails, or when ctx is cancelled. It leaves the database as it is then, and the result says what was done;
// but it is open to all again, and its triggers are on. With Transaction there is no more than what was committed: everything but
// what the server does not take in a transaction, and the scripts.
func (p *Plan) Run(ctx context.Context, s *gosmo.Server, o RunOptions) (*RunResult, error) {
	d := &deployer{p: p, s: s, o: o, res: &RunResult{}, settings: defaultSettings}
	err := d.check(ctx)
	if err == nil && o.Backup && d.there != nil {
		err = d.backup(ctx)
	}
	if err != nil {
		return nil, fmt.Errorf("dac: publish: %s: %w", d.res.Phase, err)
	}
	if o.Create {
		err = d.create(ctx)
	}
	if err == nil {
		err = d.session(ctx)
	}
	if err != nil {
		return d.res, fmt.Errorf("dac: publish: %s: %w", d.res.Phase, err)
	}
	d.begin(RunDone)
	return d.res, nil
}

type deployer struct {
	p   *Plan
	s   *gosmo.Server
	o   RunOptions
	res *RunResult

	there     *gosmo.Database // the one that was there, or nil
	collation string
	own       map[string]string // values of the variables that every script has, by their names in lower case
	pre, post []sqlBatch
	toLoad    *rowsPhase // or nil

	conn     *sql.Conn
	settings model.ScriptSettings // of conn
	isSingle bool
	isOff    bool            // the triggers of the database
	isOpen   bool            // a transaction
	pending  []ddl.Statement // in it
}

func (d *deployer) begin(phase RunPhase) {
	d.res.Phase = phase
	d.tell(RunProgress{})
}

func (d *deployer) tell(p RunProgress) {
	if d.o.Progress != nil {
		p.Phase = d.res.Phase
		d.o.Progress(p)
	}
}

func (d *deployer) note(format string, args ...any) {
	d.res.Notes = append(d.res.Notes, fmt.Sprintf(format, args...))
}

// check is all that comes before the first change.
func (d *deployer) check(ctx context.Context) error {
	d.begin(RunCheck)
	info := d.s.Info()
	if err := checkServer(info); err != nil {
		return err
	}
	if d.o.Create && PlatformOf(info) != d.p.platform {
		return fmt.Errorf("%w: it was for another version of the server", ErrChanged)
	}
	if unset := Unset(d.p.source, d.p.variables); len(unset) > 0 {
		return fmt.Errorf("%w: SQLCMD variables have no value: %s", ErrOptions, strings.Join(unset, ", "))
	}
	if d.o.Create {
		var err error
		if d.collation, err = databaseCollation(d.p.source); err != nil {
			return err
		}
	}
	limited, cancel := within(ctx, d.o.CommandTimeout)
	defer cancel()
	db, err := d.s.DatabaseByName(limited, d.o.Database)
	switch {
	case err == nil:
		d.there = db
	case !errors.Is(err, gosmo.ErrNotFound) || !d.o.Create:
		return err
	}
	if c := d.o.Confirm; c != "" && c != d.o.Database && (db == nil || c != db.Name) {
		return fmt.Errorf("%w: it is %s, not %s", ErrConfirm, d.o.Database, c)
	}
	if err := d.scripts(limited); err != nil {
		return err
	}
	d.toLoad = d.rowsPhase()
	switch {
	case d.there == nil:
		return nil
	case d.o.Create && !d.o.Drop:
		return fmt.Errorf("%w: there is a database %s now", ErrChanged, db.Name)
	case db.IsSnapshot():
		return fmt.Errorf("%w: %s is a snapshot", gosmo.ErrUnsupported, db.Name)
	case d.o.Create:
		if db.IsSystem() {
			return fmt.Errorf("%w: %s belongs to the server", gosmo.ErrUnsupported, db.Name)
		}
		return nil
	case db.IsReadOnly:
		return fmt.Errorf("%w: %s is read-only", gosmo.ErrUnsupported, db.Name)
	}
	if err := d.p.unchanged(ctx, db, d.o.CommandTimeout); err != nil {
		return err
	}
	if err := d.guards(ctx); err != nil || d.toLoad == nil {
		return err
	}
	return d.toLoad.before(ctx, d)
}

// scripts reads the scripts of the package, so that what is wrong with one is known before anything runs.
func (d *deployer) scripts(ctx context.Context) error {
	o := d.o.ScriptOptions
	if o.DataPath == "" && o.LogPath == "" {
		var err error
		if o.DataPath, o.LogPath, err = DefaultPaths(ctx, d.s); err != nil {
			return err
		}
	}
	values := map[string]string{strings.ToLower(varMode): "True"}
	for _, v := range d.p.scriptVariables(o) {
		values[strings.ToLower(v.name)] = v.value
	}
	d.own = map[string]string{}
	for _, name := range ownVariables {
		d.own[strings.ToLower(name)] = values[strings.ToLower(name)]
	}
	var problems []error
	for _, x := range []struct {
		what, script string
		to           *[]sqlBatch
	}{{"pre", o.PreDeploy, &d.pre}, {"post", o.PostDeploy, &d.post}} {
		var err error
		if *x.to, err = batchesOf(x.script, values); err != nil {
			problems = append(problems, fmt.Errorf("the %s-deployment script: %w", x.what, err))
		}
	}
	return errors.Join(problems...)
}

// unchanged is an [ErrChanged] unless db is as the target that p was made from.
func (p *Plan) unchanged(ctx context.Context, db *gosmo.Database, limit time.Duration) error {
	now, err := ReadTarget(ctx, db, limit)
	if err != nil {
		return err
	}
	diff, err := compare.Compare(ctx, p.target, now.Model, compare.Options{})
	if err != nil {
		return err
	}
	var what []string
	for _, c := range diff.Changes {
		e := cmpElement(c)
		what = append(what, strings.TrimSpace(kindName(e.Type)+" "+e.Name))
	}
	list := func(all []ddl.Refused) (out []string) {
		for _, r := range all {
			out = append(out, r.String())
		}
		return out
	}
	what = append(what, notInBoth(list(p.leftOut), list(now.LeftOut))...)
	limited, cancel := within(ctx, limit)
	defer cancel()
	done, err := DeployedRefactorings(limited, db)
	if err != nil {
		return err
	}
	if len(notInBoth(p.deployed, done)) > 0 {
		what = append(what, "the rename log in dbo.__RefactorLog")
	}
	if len(what) == 0 {
		return nil
	}
	const most = 5
	more := ""
	if n := len(what) - most; n > 0 {
		what, more = what[:most], fmt.Sprintf(", and %d more", n)
	}
	return fmt.Errorf("%w: %s%s", ErrChanged, strings.Join(what, ", "), more)
}

func cmpElement(c compare.Change) *model.Element {
	if c.Target != nil {
		return c.Target
	}
	return c.Source
}

// notInBoth is what one of two lists has more often than the other, in any case of the letters.
func notInBoth(a, b []string) (out []string) {
	n := map[string]int{}
	for _, x := range a {
		n[strings.ToLower(x)]++
	}
	for _, x := range b {
		n[strings.ToLower(x)]--
	}
	for _, x := range slices.Concat(a, b) {
		if k := strings.ToLower(x); n[k] != 0 {
			out, n[k] = append(out, x), 0
		}
	}
	return out
}

// guards asks the guards of the plan before anything is changed.
func (d *deployer) guards(ctx context.Context) error {
	guards := slices.DeleteFunc(slices.Clone(d.p.Statements), func(x ddl.Statement) bool { return !x.Guard })
	if len(guards) == 0 {
		return nil
	}
	var problems []error
	if err := d.there.InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
		for _, g := range guards {
			limited, cancel := within(ctx, d.o.CommandTimeout)
			_, err := gosmo.ExecMessages(limited, conn, g.SQL)
			cancel()
			if err = guardError(err); err != nil && !errors.Is(err, ErrDataLoss) {
				return err
			}
			if err != nil {
				problems = append(problems, err)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if len(d.pre) > 0 {
		for _, err := range problems {
			d.note("Before the pre-deployment script: %v", err)
		}
		return nil
	}
	return errors.Join(problems...)
}

// guardError makes the error of a guard an [ErrDataLoss], if it is the one that the guard raises.
func guardError(err error) error {
	if e, ok := gosmo.AsSQLError(err); ok && e.Number == 50000 {
		return fmt.Errorf("%w: %w", ErrDataLoss, err)
	}
	return err
}

// backup puts a backup into the default folder of the server, under a name with the time, as with Microsoft's.
func (d *deployer) backup(ctx context.Context) error {
	d.begin(RunBackup)
	info := d.s.Info()
	folder := info.DefaultBackupPath
	if folder == "" {
		folder = info.DefaultDataPath
	}
	file := gosmo.JoinServerPath(folder, gosmo.FileNameSafe(d.there.Name)+time.Now().Format("-20060102-150405")+".bak")
	limited, cancel := within(ctx, d.o.LongCommandTimeout)
	defer cancel()
	if err := d.s.Backup(limited, gosmo.BackupOptions{Database: d.there.Name, Devices: []gosmo.BackupTarget{gosmo.DiskTarget(file)}}); err != nil {
		return err
	}
	d.res.Backup = file
	return nil
}

func (d *deployer) create(ctx context.Context) error {
	d.begin(RunDatabase)
	if d.there != nil {
		limited, cancel := within(ctx, d.o.LongCommandTimeout)
		defer cancel()
		if err := d.there.Drop(limited, gosmo.TerminationRollbackImmediate); err != nil {
			return err
		}
		d.res.Dropped = true
	}
	req := gosmo.CreateDatabaseRequest{Name: d.o.Database, Collation: d.collation}
	if d.p.platform.Azure {
		req.Edition, req.ServiceObjective, req.MaxSizeGB = d.o.Edition, d.o.ServiceObjective, d.o.MaxSizeGB
	}
	var err error
	d.res.Created, err = createDatabase(ctx, d.s, req, d.o.LongCommandTimeout)
	return err
}

// session does all that is in the database, on one session: with a single user there can be no other, and the scripts of the package may
// share a temporary table.
func (d *deployer) session(ctx context.Context) error {
	name := d.o.Database
	if d.there != nil {
		name = d.there.Name
	}
	db := d.s.DatabaseRef(name)
	on := func(ctx context.Context, f func(context.Context) error) error {
		return db.InSession(gosmo.WithMessages(ctx, func(m gosmo.ServerMessage) {
			if m.Number != 5701 && m.Number != 5703 { // the database or the language has changed: sqlcmd does not show these either
				d.tell(RunProgress{Message: m.Message})
			}
		}), func(ctx context.Context, conn *sql.Conn) error {
			d.conn = conn
			defer gosmo.DiscardConn(conn) // whatever the scripts did to it
			return f(ctx)
		})
	}
	err := on(ctx, func(ctx context.Context) error {
		err := d.run(ctx, name)
		if err != nil {
			late, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			_ = d.giveBack(late, name) // once more below, if need be
		}
		return err
	})
	if err == nil || !d.isSingle && !d.isOff {
		return err
	}
	// The session is gone. The server may take a while to see that, and lets nobody else in until then.
	late, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	for late.Err() == nil && (d.isSingle || d.isOff) {
		if on(late, func(ctx context.Context) error { return d.giveBack(ctx, name) }) != nil {
			pause(late)
		}
	}
	if d.isOff {
		d.note("The triggers of the database are still off: %s. ENABLE TRIGGER … ON DATABASE switches one on.", elementNames(d.p.Triggers))
	}
	if d.isSingle {
		d.note("The database is still in single-user mode: ALTER DATABASE %s SET MULTI_USER; opens it again.", tsql.QuoteName(name))
	}
	return err
}

// pause waits for a moment, or for the end of ctx.
func pause(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(500 * time.Millisecond):
	}
}

// reset is the settings that a session of ours has, whatever a script of the package left.
const reset = `SET NOEXEC OFF;
SET ANSI_NULLS, ANSI_PADDING, ANSI_WARNINGS, ARITHABORT, CONCAT_NULL_YIELDS_NULL, QUOTED_IDENTIFIER ON;
SET NUMERIC_ROUNDABORT, XACT_ABORT, IMPLICIT_TRANSACTIONS OFF;
SET ROWCOUNT 0;
SET TRANSACTION ISOLATION LEVEL READ COMMITTED;`

func (d *deployer) run(ctx context.Context, database string) error {
	d.begin(RunPrepare)
	if err := d.exec(ctx, reset); err != nil {
		return err
	}
	if d.o.SingleUser {
		err := d.access(ctx, "SINGLE_USER")
		if d.isSingle = !refusedByServer(err); err != nil { // or else the answer may be what got lost
			return err
		}
	}
	if d.o.SwitchOffTriggers && len(d.p.Triggers) > 0 {
		err := d.exec(ctx, "DISABLE TRIGGER "+elementNames(d.p.Triggers)+" ON DATABASE;")
		if d.isOff = !refusedByServer(err); err != nil {
			return err
		}
	}
	if err := d.theirs(ctx, RunPreDeploy, d.pre, database); err != nil {
		return err
	}
	if len(d.p.Statements) > 0 {
		d.begin(RunChanges)
		if err := d.statements(ctx); err != nil {
			return err
		}
	}
	for _, q := range d.p.noteRefactorings() {
		if err := d.exec(ctx, q); err != nil {
			return fmt.Errorf("note the renames in dbo.__RefactorLog: %w", err)
		}
	}
	if err := d.theirs(ctx, RunPostDeploy, d.post, database); err != nil {
		return err
	}
	if d.toLoad != nil { // before the checks, which rows that go need not pass, and with the triggers of the database still off
		if d.isSingle {
			if err := d.access(ctx, "MULTI_USER"); err != nil { // it takes several sessions
				return err
			}
		}
		d.begin(RunRows)
		if err := d.rows(ctx); err != nil {
			return err
		}
	}
	if len(d.p.Checks) > 0 {
		d.begin(RunConstraints)
		for _, x := range d.p.Checks { // before the triggers, as in a script
			if err := d.statement(ctx, x); err != nil {
				return fmt.Errorf("%s: %w", x.Element.Name, err)
			}
		}
	}
	if !d.isOff && !d.isSingle {
		return nil
	}
	d.begin(RunFinish)
	return d.giveBack(ctx, database)
}

func refusedByServer(err error) bool {
	_, ok := gosmo.AsSQLError(err)
	return ok
}

func (d *deployer) exec(ctx context.Context, q string) error {
	ctx, cancel := within(ctx, d.o.LongCommandTimeout)
	defer cancel()
	_, err := gosmo.ExecMessages(ctx, d.conn, q)
	return err
}

// crowded is what the server says when another session is in the database, or its own tasks, while the access to it changes.
var crowded = []int32{924, 1205, 5061, 5064, 5070}

// access lets one user into the database, or all.
func (d *deployer) access(ctx context.Context, mode string) error {
	for try := 1; ; try++ {
		err := d.exec(ctx, "SET DEADLOCK_PRIORITY HIGH;\nALTER DATABASE CURRENT SET "+mode+" WITH ROLLBACK IMMEDIATE;\nSET DEADLOCK_PRIORITY NORMAL;")
		if err == nil {
			d.isSingle = mode == "SINGLE_USER"
			return nil
		}
		e, ok := gosmo.AsSQLError(err)
		if !ok || try == 20 || ctx.Err() != nil || !slices.Contains(crowded, e.Number) && !slices.ContainsFunc(e.All, func(m gosmo.SQLError) bool { return slices.Contains(crowded, m.Number) }) {
			return err
		}
		pause(ctx)
	}
}

// giveBack switches the triggers on that are to be on, and lets all users in. After a failure it ends the transaction first.
func (d *deployer) giveBack(ctx context.Context, database string) error {
	if err := d.exec(ctx, reset+"\nIF @@TRANCOUNT > 0 ROLLBACK;"); err != nil {
		return err
	}
	if err := d.exec(ctx, "USE "+tsql.QuoteName(database)+";"); err != nil {
		return err
	}
	var problems []error
	if d.isOff {
		for _, e := range d.p.Triggers {
			// One that the plan drops or switches off is as it was until that is done.
			if !d.p.Stays[e] && slices.ContainsFunc(d.res.Applied, func(x ddl.Statement) bool {
				return x.Element.Type == e.Type && strings.EqualFold(x.Element.Name, e.Name)
			}) {
				continue
			}
			// A script of the package may have dropped it.
			problems = append(problems, d.exec(ctx, "IF EXISTS (SELECT 1 FROM sys.triggers WHERE parent_class = 0 AND name = "+tsql.QuoteLiteral(tsql.UnquoteName(e.Name))+
				")\n\tEXEC ("+tsql.QuoteLiteral("ENABLE TRIGGER "+e.Name+" ON DATABASE;")+");"))
		}
		d.isOff = errors.Join(problems...) != nil
	}
	if d.isSingle {
		problems = append(problems, d.access(ctx, "MULTI_USER"))
	}
	return errors.Join(problems...)
}

// placedError is an error of the server that says where in the batch it came from.
type placedError interface {
	error
	SQLErrorLineNo() int32
	SQLErrorProcName() string
}

// theirs runs a script of the package.
func (d *deployer) theirs(ctx context.Context, phase RunPhase, batches []sqlBatch, database string) error {
	if len(batches) == 0 {
		return nil
	}
	d.begin(phase)
	if err := d.set(ctx, defaultSettings); err != nil {
		return err
	}
	for _, b := range batches {
		for range b.count {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := d.exec(ctx, b.text); err != nil {
				line := b.line
				if e, ok := errors.AsType[placedError](err); ok && e.SQLErrorProcName() == "" {
					line += max(int(e.SQLErrorLineNo()), 1) - 1
				}
				return fmt.Errorf("line %d of the script: %w", line, err)
			}
		}
	}
	d.settings = defaultSettings
	var open int
	limited, cancel := within(ctx, d.o.CommandTimeout)
	defer cancel()
	switch err := d.conn.QueryRowContext(limited, "SELECT @@TRANCOUNT").Scan(&open); {
	case errors.Is(err, sql.ErrNoRows) && phase == RunPreDeploy:
		// Whoever writes that does not want the rest to run.
		return errors.New("the script has switched execution off (SET NOEXEC ON): nothing after it was run")
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return err
	case open > 0:
		return errors.New("the script leaves a transaction open, which is rolled back")
	}
	if err := d.exec(ctx, reset); err != nil {
		return err
	}
	return d.exec(ctx, "USE "+tsql.QuoteName(database)+";")
}

func (d *deployer) set(ctx context.Context, to model.ScriptSettings) error {
	if to == d.settings {
		return nil
	}
	if err := d.exec(ctx, setSettings(to)); err != nil {
		return err
	}
	d.settings = to
	return nil
}

// statement runs one of the plan. That of a transaction counts once it is committed.
func (d *deployer) statement(ctx context.Context, x ddl.Statement) error {
	d.tell(RunProgress{Statement: &x})
	same := func(y ddl.Statement) bool { return y.Element == x.Element && y.SQL == x.SQL }
	err := d.set(ctx, x.Settings)
	if err == nil {
		// The values of the package's own variables are in it already.
		q := anyVariable.ReplaceAllStringFunc(x.SQL, func(v string) string {
			if value, ok := d.own[strings.ToLower(v[2:len(v)-1])]; ok {
				return value
			}
			return v
		})
		if x.Master {
			err = d.s.DatabaseRef("master").InSession(ctx, func(ctx context.Context, conn *sql.Conn) error {
				limited, cancel := within(ctx, d.o.LongCommandTimeout)
				defer cancel()
				_, err := gosmo.ExecMessages(limited, conn, q)
				return err
			})
		} else {
			err = d.exec(ctx, q)
		}
	}
	if x.Guard {
		err = guardError(err)
	}
	d.res.Failed = slices.DeleteFunc(d.res.Failed, same)
	if err != nil {
		d.res.Failed = append(d.res.Failed, x)
		return err
	}
	switch {
	case x.Guard:
	case d.isOpen && !x.Master:
		d.pending = append(d.pending, x)
	default:
		d.res.Applied = append(d.res.Applied, x)
	}
	return nil
}

func (d *deployer) statements(ctx context.Context) error {
	one := func(ctx context.Context, x ddl.Statement) error {
		if d.isSingle && x.Element.Type == "SqlFullTextIndex" && x.Action != ddl.Drop {
			if err := d.access(ctx, "MULTI_USER"); err != nil { // the server fills none with a single user (7656)
				return err
			}
		}
		return d.statement(ctx, x)
	}
	if !d.o.Transaction {
		return ddl.Run(ctx, d.p.Statements, one)
	}
	// An error ends the transaction, so that nothing can be tried again.
	for _, x := range d.p.Statements {
		if err := d.transaction(ctx, !x.Alone && !x.Master); err != nil {
			return err
		}
		if err := one(ctx, x); err != nil {
			return fmt.Errorf("%s %s %s: %w", x.Action, kindName(x.Element.Type), x.Element.Name, err)
		}
	}
	return d.transaction(ctx, false)
}

// transaction opens one or commits it, if need be.
func (d *deployer) transaction(ctx context.Context, open bool) error {
	if open == d.isOpen {
		return nil
	}
	if err := d.set(ctx, defaultSettings); err != nil {
		return err
	}
	q := "COMMIT TRANSACTION;\nSET XACT_ABORT OFF;"
	if open {
		q = "SET XACT_ABORT ON;\nBEGIN TRANSACTION;"
	}
	if err := d.exec(ctx, q); err != nil {
		return err
	}
	if d.isOpen = open; !open {
		d.res.Applied, d.pending = append(d.res.Applied, d.pending...), nil
	}
	return nil
}
