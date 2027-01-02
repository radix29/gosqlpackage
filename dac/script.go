package dac

import (
	"bufio"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/ddl"
	"github.com/radix29/gosqlpackage/dac/model"
)

// ScriptOptions is what a script has beside the statements of its plan.
type ScriptOptions struct {
	Database string // the name of the target
	// DataPath and LogPath are the default folders of the server, for the variables DefaultDataPath and DefaultLogPath, which a script of the
	// package may use. Ours do not.
	DataPath, LogPath string

	// Create makes the database first, with the collation of the source, for a plan with [NewDatabase]. With Drop, one that is there is
	// dropped before.
	Create, Drop bool

	// PreDeploy and PostDeploy are the scripts of the package, with their GO lines.
	PreDeploy, PostDeploy string

	Backup           bool // BackupDatabaseBeforeChanges
	SingleUser       bool // DeployDatabaseInSingleUserMode
	StateChecks      bool // ScriptDeployStateChecks
	CommentVariables bool // CommentOutSetVarDeclarations
	// Transaction is IncludeTransactionalScripts: what the server takes in a transaction is in one. The scripts of the package are not.
	Transaction bool
	// SwitchOffTriggers is DisableAndReenableDdlTriggers.
	SwitchOffTriggers bool
}

// Names of variables that every script has.
const (
	varDatabase   = "DatabaseName"
	varFilePrefix = "DefaultFilePrefix"
	varDataPath   = "DefaultDataPath"
	varLogPath    = "DefaultLogPath"
	varMode       = "__IsSqlCmdEnabled"
)

var ownVariables = []string{varDatabase, varFilePrefix, varDataPath, varLogPath, varMode}

// Unset is the SQLCMD variables of the source that have no value.
func Unset(source *model.Model, values map[string]string) []string {
	return slices.DeleteFunc(source.Variables(), func(name string) bool {
		_, ok := valueOf(values, name)
		return ok
	})
}

func valueOf(values map[string]string, name string) (string, bool) {
	for k, v := range values {
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return "", false
}

// Script writes the plan as a script for sqlcmd, or for SSMS in its SQLCMD mode, which ends at the first error. Nothing in it depends on what the
// database is when it runs: it is for the one that the plan was made from. A login in it has the password that the package has.
func (p *Plan) Script(w io.Writer, o ScriptOptions) error {
	s := &scripter{Writer: bufio.NewWriter(w), p: p, o: o, known: map[string]bool{}, settings: defaultSettings}
	err := s.write()
	if err == nil {
		err = s.Flush()
	}
	if err != nil {
		return fmt.Errorf("dac: script: %w", err)
	}
	return nil
}

type scripter struct {
	*bufio.Writer
	p        *Plan
	o        ScriptOptions
	known    map[string]bool // the variables that the script sets, in lower case
	settings model.ScriptSettings
	isSingle bool // the database is in single-user mode
}

var collationName = regexp.MustCompile(`^\w+$`)

func (s *scripter) write() error {
	if s.o.Create && s.p.platform.Azure {
		return fmt.Errorf("%w: a script that creates a database in Azure SQL Database, where none can go from one database to another", ddl.ErrUnsupported)
	}
	s.head()
	if err := s.variables(); err != nil {
		return err
	}
	s.batch(":on error exit")
	s.WriteString("/*\nWithout SQLCMD mode nothing of this runs. To switch execution on again in such a session: SET NOEXEC OFF;\n*/\n")
	s.batch(":setvar " + varMode + ` "True"`)
	s.batch("IF N'$(" + varMode + ")' NOT LIKE N'True'\nBEGIN\n\tPRINT N'SQLCMD mode must be enabled to successfully execute this script.';\n\tSET NOEXEC ON;\nEND")
	if s.o.StateChecks && !s.o.Create {
		s.stateChecks()
	}
	if s.o.Backup && !s.o.Create {
		s.backup()
	}
	if s.o.Create {
		if err := s.create(); err != nil {
			return err
		}
	}
	switch {
	case s.p.platform.Azure:
		s.batch("IF DB_NAME() <> " + s.nameText() + "\n\tRAISERROR (N'Connect to the database that this script is for.', 16, 127) WITH NOWAIT;")
	default:
		s.batch("USE " + s.nameQuoted() + ";")
	}
	if s.isSingle = s.o.SingleUser; s.isSingle {
		s.batch("ALTER DATABASE CURRENT SET SINGLE_USER WITH ROLLBACK IMMEDIATE;")
	}
	off := s.o.SwitchOffTriggers && len(s.p.Triggers) > 0
	if off {
		s.say("Disabling the DDL triggers of the database...")
		// By their names, where Microsoft's has ALL: one that we could not read would stay off.
		s.batch(s.text("DISABLE TRIGGER "+elementNames(s.p.Triggers)+" ON DATABASE;", nil))
	}
	s.theirs(s.o.PreDeploy)
	for _, r := range s.p.Skipped {
		s.say(fmt.Sprintf("The rename operation %s is skipped: %s: %s.", r.Key, r.Refactoring, r.Why))
	}
	s.statements()
	s.refactorLog()
	s.theirs(s.o.PostDeploy)
	// Before the triggers, unlike Microsoft's: one for ALTER_TABLE can refuse it.
	if len(s.p.Checks) > 0 {
		s.say("Checking the rows that were there against the new constraints...")
		for _, x := range s.p.Checks {
			s.statement(x)
		}
	}
	if on := slices.DeleteFunc(slices.Clone(s.p.Triggers), func(e *model.Element) bool { return !s.p.Stays[e] }); off && len(on) > 0 {
		s.say("Enabling the DDL triggers of the database...")
		s.batch(s.text("ENABLE TRIGGER "+elementNames(on)+" ON DATABASE;", nil))
	}
	s.multiUser()
	s.say("Update complete.")
	return nil
}

func elementNames(es []*model.Element) string {
	var out []string
	for _, e := range es {
		out = append(out, e.Name)
	}
	return strings.Join(out, ", ")
}

func (s *scripter) multiUser() {
	if s.isSingle {
		// A task of the server can have the database at that moment (924, seen once on 2025).
		s.batch(`DECLARE @tries int = 0;
WHILE 1 = 1
BEGIN TRY
	ALTER DATABASE CURRENT SET MULTI_USER WITH ROLLBACK IMMEDIATE;
	BREAK;
END TRY
BEGIN CATCH
	IF @tries >= 20 THROW;
	SET @tries += 1;
	WAITFOR DELAY '00:00:00.500';
END CATCH;`)
		s.isSingle = false
	}
}

// batch writes a batch as it is.
func (s *scripter) batch(text string) {
	s.WriteString(strings.TrimRight(text, " \t\r\n") + "\nGO\n")
}

// literal is text as a literal in which sqlcmd sees no variable.
func literal(text string) string {
	return strings.ReplaceAll(tsql.QuoteLiteral(text), "$(", "$' + N'(")
}

func (s *scripter) say(text string) { s.batch("PRINT " + literal(text) + ";") }

// comment keeps text from ending the comment that it is in, and a name in it from being one of a variable.
func comment(text string) string {
	return strings.NewReplacer("*/", "* /", "/*", "/ *", "$(", "$ (", "\r", " ", "\n", " ").Replace(text)
}

func (s *scripter) head() {
	s.WriteString("/*\nDeployment script for " + comment(s.o.Database) + "\n\nThis script was generated by gosqlpackage. It is for the database as it was then.\n")
	section := func(title string, lines []string) {
		if len(lines) == 0 {
			return
		}
		s.WriteString("\n" + title + "\n")
		for _, l := range lines {
			s.WriteString("  - " + comment(l) + "\n")
		}
	}
	var alerts, kept []string
	for _, a := range s.p.Alerts {
		alerts = append(alerts, a.Message)
	}
	for _, k := range s.p.Kept {
		kept = append(kept, k.String())
	}
	section("To know before it runs:", alerts)
	section("Left as it is:", kept)
	s.WriteString("*/\nGO\nSET ANSI_NULLS, ANSI_PADDING, ANSI_WARNINGS, ARITHABORT, CONCAT_NULL_YIELDS_NULL, QUOTED_IDENTIFIER ON;\nSET NUMERIC_ROUNDABORT OFF;\nGO\n")
}

var variableName = regexp.MustCompile(`^[^()\s"]+$`)

type scriptVariable struct{ name, value string }

// scriptVariables is the variables that a script of the package can use, but for varMode, with their values.
func (p *Plan) scriptVariables(o ScriptOptions) []scriptVariable {
	own := map[string]string{varDatabase: o.Database, varFilePrefix: o.Database, varDataPath: o.DataPath, varLogPath: o.LogPath}
	all := []scriptVariable{{varDatabase, o.Database}}
	for _, name := range []string{varFilePrefix, varDataPath, varLogPath} {
		value, ok := valueOf(p.variables, name)
		if !ok {
			value = own[name]
		}
		all = append(all, scriptVariable{name, value})
	}
	for _, name := range p.source.Variables() {
		value, _ := valueOf(p.variables, name)
		if !isOwn(name) {
			all = append(all, scriptVariable{name, value})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.variables)) {
		if !isOwn(name) && !slices.ContainsFunc(all, func(x scriptVariable) bool { return strings.EqualFold(x.name, name) }) {
			all = append(all, scriptVariable{name, p.variables[name]})
		}
	}
	return all
}

// isOwn reports whether a variable is one that every script has.
func isOwn(name string) bool {
	return slices.ContainsFunc(ownVariables, func(x string) bool { return strings.EqualFold(x, name) })
}

func (s *scripter) variables() error {
	if s.o.CommentVariables {
		s.WriteString("/*\n")
	}
	for _, p := range s.p.scriptVariables(s.o) {
		if !variableName.MatchString(p.name) || strings.ContainsAny(p.value, "\r\n") || s.o.CommentVariables && strings.Contains(p.value, "*/") {
			return fmt.Errorf("%w: the variable %q has a name or a value that a script cannot have", ErrOptions, p.name)
		}
		s.known[strings.ToLower(p.name)] = true
		s.WriteString(":setvar " + p.name + ` "` + strings.ReplaceAll(p.value, `"`, `""`) + "\"\n")
	}
	if s.o.CommentVariables {
		s.WriteString("*/\n")
	}
	s.WriteString("GO\n")
	return nil
}

// nameQuoted is the name of the database as a variable, where the brackets around that will do.
func (s *scripter) nameQuoted() string {
	if strings.Contains(s.o.Database, "]") {
		return tsql.QuoteName(s.o.Database)
	}
	return "[$(" + varDatabase + ")]"
}

func (s *scripter) nameText() string {
	if strings.Contains(s.o.Database, "'") {
		return literal(s.o.Database)
	}
	return "N'$(" + varDatabase + ")'"
}

func (s *scripter) stateChecks() {
	name := s.nameText()
	s.batch("IF DB_ID(" + name + ") IS NULL\n\tRAISERROR (N'The database that this script is for does not exist on this server.', 16, 127) WITH NOWAIT;")
	s.batch("IF CONVERT(nvarchar(128), DATABASEPROPERTYEX(" + name + ", N'Status')) <> N'ONLINE'\n\tRAISERROR (N'The database that this script is for is not online.', 16, 127) WITH NOWAIT;")
	s.batch("IF CONVERT(nvarchar(128), DATABASEPROPERTYEX(" + name + ", N'Updateability')) <> N'READ_WRITE'\n\tRAISERROR (N'The database that this script is for is read-only.', 16, 127) WITH NOWAIT;")
}

// backup goes into the default folder of the server, under a name with the time, as with Microsoft's.
func (s *scripter) backup() {
	s.say("Backing up the database...")
	s.batch(`IF DB_ID(` + s.nameText() + `) IS NOT NULL
BEGIN
	DECLARE @folder nvarchar(4000), @file nvarchar(4000);
	EXEC master.dbo.xp_instance_regread N'HKEY_LOCAL_MACHINE', N'Software\Microsoft\MSSQLServer\MSSQLServer', N'BackupDirectory', @folder OUTPUT, 'no_output';
	SET @folder = COALESCE(@folder, CONVERT(nvarchar(4000), SERVERPROPERTY('InstanceDefaultDataPath')));
	IF RIGHT(@folder, 1) NOT IN (N'\', N'/') SET @folder += CASE WHEN @folder LIKE N'/%' THEN N'/' ELSE N'\' END;
	SET @file = @folder + ` + s.nameText() + ` + N'-' + CONVERT(nchar(8), GETDATE(), 112) + N'-' + REPLACE(CONVERT(nchar(8), GETDATE(), 108), N':', N'') + N'.bak';
	BACKUP DATABASE ` + s.nameQuoted() + ` TO DISK = @file;
END`)
}

// databaseCollation is the collation of the database that m is of, or nothing.
func databaseCollation(m *model.Model) (string, error) {
	for _, e := range m.Elements {
		if p := e.Property("Collation"); e.Type == "SqlDatabaseOptions" && p != nil {
			if !collationName.MatchString(p.Value) {
				return "", fmt.Errorf("%w: the collation %q", model.ErrFormat, p.Value)
			}
			return p.Value, nil
		}
	}
	return "", nil
}

func (s *scripter) create() error {
	collation, err := databaseCollation(s.p.source)
	if err != nil {
		return err
	}
	if collation != "" {
		collation = " COLLATE " + collation
	}
	s.batch("USE [master];")
	if s.o.Drop {
		s.batch("IF DB_ID(" + s.nameText() + ") IS NOT NULL\nBEGIN\n\tPRINT N'Dropping the database...';\n\tALTER DATABASE " + s.nameQuoted() +
			" SET SINGLE_USER WITH ROLLBACK IMMEDIATE;\n\tDROP DATABASE " + s.nameQuoted() + ";\nEND")
	}
	s.say("Creating the database...")
	s.batch("CREATE DATABASE " + s.nameQuoted() + collation + ";")
	return nil
}

// lastGo is the end of a script that has a GO there, as [scripter.batch] adds one.
var lastGo = regexp.MustCompile(`(?i)\n[ \t]*GO[ \t]*$`)

// theirs writes a script of the package, whose variables are for sqlcmd.
func (s *scripter) theirs(script string) {
	script = strings.TrimPrefix(script, "\ufeff")
	if strings.TrimSpace(script) == "" {
		return
	}
	s.restoreSettings()
	script = strings.TrimRight(strings.ReplaceAll(script, "\r\n", "\n"), " \t\n")
	s.batch(lastGo.ReplaceAllString(script, ""))
	// Whatever it did to these.
	s.WriteString("SET ANSI_NULLS, QUOTED_IDENTIFIER ON;\nGO\n")
}

func (s *scripter) set(to model.ScriptSettings) {
	if to == s.settings {
		return
	}
	s.settings = to
	s.batch(setSettings(to))
}

func setSettings(to model.ScriptSettings) string {
	onOff := map[bool]string{true: "ON", false: "OFF"}
	return "SET QUOTED_IDENTIFIER " + onOff[to.QuotedIdentifiers] + ";\nSET ANSI_NULLS " + onOff[to.AnsiNulls] + ";"
}

func (s *scripter) restoreSettings() { s.set(defaultSettings) }

func (s *scripter) statements() {
	open := false
	begin := func(is bool) {
		switch {
		case is == open || !s.o.Transaction:
		case is:
			s.restoreSettings()
			s.batch("SET XACT_ABORT ON;\nBEGIN TRANSACTION;")
			open = true
		default:
			s.restoreSettings()
			s.batch("COMMIT TRANSACTION;\nSET XACT_ABORT OFF;")
			open = false
		}
	}
	var last *model.Element
	var action ddl.Action
	for _, x := range s.p.Statements {
		begin(!x.Alone)
		if x.Element.Type == "SqlFullTextIndex" && x.Action != ddl.Drop {
			s.multiUser() // the server fills none with a single user (7656), and little comes after them
		}
		if !x.Guard && (x.Element != last || x.Action != action) {
			last, action = x.Element, x.Action
			s.say(s.doing(x))
		}
		s.statement(x)
	}
	begin(false)
	s.restoreSettings()
}

// doing says what a statement does.
func (s *scripter) doing(x ddl.Statement) string {
	what, name := kindName(x.Element.Type), itemName(x.Element)
	switch x.Element.Type {
	case "SqlPermissionStatement":
		what, name = "Permission", x.Element.Name
	case "SqlDatabaseOptions":
		what, name = "the options of", "the database"
	}
	switch {
	case x.Rename:
		for _, r := range s.p.Renames {
			if strings.Contains(x.SQL, tsql.QuoteLiteral(r.From)) || strings.HasSuffix(x.SQL, r.From+";") {
				return fmt.Sprintf("Renaming %s %s to %s...", kindName(r.Type), r.From, r.To)
			}
		}
		return "Renaming " + what + " " + name + "..."
	case slices.Contains(s.p.Refreshed, x.Element):
		return "Refreshing " + what + " " + name + "..."
	}
	return map[ddl.Action]string{ddl.Create: "Creating ", ddl.Alter: "Altering ", ddl.Drop: "Dropping "}[x.Action] + what + " " + name + "..."
}

var capital = regexp.MustCompile(`([a-z])([A-Z])`)

// kindName is a type in words: Foreign Key Constraint.
func kindName(typ string) string {
	return capital.ReplaceAllString(strings.TrimPrefix(typ, "Sql"), "$1 $2")
}

func (s *scripter) statement(x ddl.Statement) {
	s.set(x.Settings)
	if x.Master {
		s.WriteString("-- In the database master:\n")
	}
	s.batch(s.text(x.SQL, s.p.written[x.Element]))
}

var anyVariable = regexp.MustCompile(`\$\(([^()\s"]+)\)`)

// text is a batch with the names of variables in the place of their values. One that has the beginning of a variable in itself, as the source of a
// module in a database can, goes to the server as a literal: sqlcmd would look for a value.
func (s *scripter) text(sql string, written [][2]string) string {
	foreign := strings.Count(sql, "$(")
	for _, m := range anyVariable.FindAllStringSubmatch(sql, -1) {
		if s.known[strings.ToLower(m[1])] {
			foreign--
		}
	}
	if foreign > 0 {
		return "DECLARE @sql nvarchar(max) = CONVERT(nvarchar(max), N'') + " + literal(sql) + ";\nEXEC (@sql);"
	}
	for _, x := range written {
		if x[0] != "" {
			sql = strings.Replace(sql, x[0], x[1], 1)
		}
	}
	return sql
}

func (s *scripter) refactorLog() {
	for _, b := range s.p.noteRefactorings() {
		s.batch(b)
	}
}

// noteRefactorings is the batches that note what of the rename log is done, where Microsoft's tools look for it.
func (p *Plan) noteRefactorings() []string {
	keys := p.RefactorKeys()
	if len(keys) == 0 {
		return nil
	}
	var out []string
	for _, k := range keys {
		out = append(out, "IF NOT EXISTS (SELECT * FROM [dbo].[__RefactorLog] WHERE OperationKey = '"+k+"')\n\tINSERT [dbo].[__RefactorLog] (OperationKey) VALUES ('"+k+"');")
	}
	return []string{"IF OBJECT_ID(N'dbo.__RefactorLog') IS NULL\nBEGIN\n\tCREATE TABLE [dbo].[__RefactorLog] (OperationKey uniqueidentifier NOT NULL PRIMARY KEY);\n" +
		"\tEXEC sp_addextendedproperty N'microsoft_database_tools_support', N'refactoring log', N'schema', N'dbo', N'table', N'__RefactorLog';\nEND",
		strings.Join(out, "\n")}
}
