package ddl

import (
	"fmt"
	"strings"

	"github.com/radix29/gosqlpackage/dac/internal/permission"
	"github.com/radix29/gosqlpackage/dac/model"
)

func onOff(is bool) string {
	if is {
		return "ON"
	}
	return "OFF"
}

// databaseOptions sets first what the objects depend on and what the server gives only
// to one who is alone in the database, and Last what would change how the statements
// between run (NUMERIC_ROUNDABORT refuses an indexed view), slow them down or close the
// database. Nearly all are written, defaults too: a new database has the options of the
// server's database model.
//
// The collation is not here: it belongs to CREATE DATABASE.
func (b *builder) databaseOptions(o model.DatabaseOptions) {
	azure := b.target.Azure
	const alone = " WITH ROLLBACK IMMEDIATE;"
	set := func(option string) *Statement { return b.add("ALTER DATABASE CURRENT SET " + option + ";") }

	// A package does not say the level that is its platform's own. An older server takes
	// its highest one, as with Microsoft's Import.
	level := o.CompatibilityMode
	if level == 0 {
		level = b.source.Major * 10
	}
	if !azure && b.target.Major != 0 {
		level = min(level, b.target.Major*10)
	}
	if level != 0 {
		set(fmt.Sprintf("COMPATIBILITY_LEVEL = %d", level))
	}
	b.refuse(o.DefaultLanguage != "" || o.DefaultFullTextLanguage != "", "a default language of the database")
	if o.Containment != model.ContainmentNone && !azure {
		b.add("ALTER DATABASE CURRENT SET CONTAINMENT = " + keyword(b, "containment", o.Containment, map[model.Containment]string{model.ContainmentPartial: "PARTIAL"}) + alone)
	}
	if f := o.DefaultFilegroup; f != nil && !strings.EqualFold(f.Name, "[PRIMARY]") {
		b.checkFilegroup(f.Name)
		b.add("ALTER DATABASE CURRENT MODIFY FILEGROUP " + b.name(f.Name, 1) + " DEFAULT;")
	}
	b.add("ALTER DATABASE CURRENT SET READ_COMMITTED_SNAPSHOT " + onOff(o.IsReadCommittedSnapshot) + alone)
	set("ALLOW_SNAPSHOT_ISOLATION " + onOff(o.IsAllowSnapshotIsolation))
	// Azure SQL Database has none of these to set.
	if !azure {
		b.add("ALTER DATABASE CURRENT SET DATE_CORRELATION_OPTIMIZATION " + onOff(o.IsDateCorrelationOptimizationOn) + alone)
		b.add("ALTER DATABASE CURRENT SET " + keyword(b, "Service Broker option", o.ServiceBrokerOption,
			map[model.ServiceBrokerOption]string{model.BrokerEnabled: "ENABLE_BROKER", model.BrokerDisabled: "DISABLE_BROKER"}) + alone)
		set("PAGE_VERIFY " + keyword(b, "page verification", o.PageVerifyMode,
			map[model.PageVerify]string{model.PageVerifyChecksum: "CHECKSUM", model.PageVerifyTornPage: "TORN_PAGE_DETECTION", model.PageVerifyNone: "NONE"}))
		if adr := o.IsAcceleratedDatabaseRecoveryOn; adr != nil && (*adr || b.target.Major == 0 || b.target.Major >= 15) {
			b.since(15, "2019", "accelerated database recovery")
			b.add("ALTER DATABASE CURRENT SET ACCELERATED_DATABASE_RECOVERY = " + onOff(*adr) + alone)
		}
	}
	if o.IsChangeTrackingOn {
		set(fmt.Sprintf("CHANGE_TRACKING = ON (AUTO_CLEANUP = %s, CHANGE_RETENTION = %d DAYS)", onOff(o.IsChangeTrackingAutoCleanupOn), o.ChangeTrackingRetentionPeriod))
	}
	b.scopedConfiguration(o)
	for _, n := range b.granted.public {
		b.add("REVOKE " + permission.Name(n) + " FROM public;")
	}

	b.afterRows = true
	first := len(b.out)
	set(strings.Join([]string{
		"ANSI_NULL_DEFAULT " + onOff(o.IsAnsiNullDefaultOn), "ANSI_NULLS " + onOff(o.IsAnsiNullsOn), "ANSI_PADDING " + onOff(o.IsAnsiPaddingOn),
		"ANSI_WARNINGS " + onOff(o.IsAnsiWarningsOn), "ARITHABORT " + onOff(o.IsArithAbortOn), "CONCAT_NULL_YIELDS_NULL " + onOff(o.IsConcatNullYieldsNullOn),
		"NUMERIC_ROUNDABORT " + onOff(o.IsNumericRoundAbortOn), "QUOTED_IDENTIFIER " + onOff(o.IsQuotedIdentifierOn),
		"RECURSIVE_TRIGGERS " + onOff(o.IsRecursiveTriggersOn), "CURSOR_CLOSE_ON_COMMIT " + onOff(o.IsCursorCloseOnCommitOn),
		"CURSOR_DEFAULT " + map[bool]string{true: "GLOBAL", false: "LOCAL"}[o.IsCursorDefaultScopeGlobal],
		"PARAMETERIZATION " + keyword(b, "parameterization", o.ParameterizationOption,
			map[model.Parameterization]string{model.ParameterizationSimple: "SIMPLE", model.ParameterizationForced: "FORCED"}),
		"AUTO_CREATE_STATISTICS " + onOff(o.IsAutoCreateStatisticsOn), "AUTO_UPDATE_STATISTICS " + onOff(o.IsAutoUpdateStatisticsOn),
		"AUTO_UPDATE_STATISTICS_ASYNC " + onOff(o.IsAutoUpdateStatisticsAsyncOn),
		"MEMORY_OPTIMIZED_ELEVATE_TO_SNAPSHOT = " + onOff(o.IsMemoryOptimizedElevatedToSnapshot),
		"DELAYED_DURABILITY = " + keyword(b, "delayed durability", o.DelayedDurabilityMode,
			map[model.DelayedDurability]string{model.DelayedDisabled: "DISABLED", model.DelayedAllowed: "ALLOWED", model.DelayedForced: "FORCED"}),
	}, ", "))
	set(fmt.Sprintf("TARGET_RECOVERY_TIME = %d SECONDS", o.TargetRecoveryTimePeriod))
	if !o.TemporalHistoryRetentionEnabled {
		b.since(14, "2017", "TEMPORAL_HISTORY_RETENTION")
		set("TEMPORAL_HISTORY_RETENTION OFF")
	}
	b.queryStore(o)
	set("AUTO_SHRINK " + onOff(o.IsAutoShrinkOn))
	if !azure {
		set("RECOVERY " + keyword(b, "recovery model", o.RecoveryMode,
			map[model.RecoveryModel]string{model.RecoverySimple: "SIMPLE", model.RecoveryBulkLogged: "BULK_LOGGED", model.RecoveryFull: "FULL"}))
		// These need rights on the server, and are off in every new database.
		if o.IsTrustworthyOn {
			set("TRUSTWORTHY ON")
		}
		if o.IsDBChainingOn {
			set("DB_CHAINING ON")
		}
		if o.IsBrokerPriorityHonored {
			set("HONOR_BROKER_PRIORITY ON")
		}
		set("AUTO_CLOSE " + onOff(o.IsAutoCloseOn))
	}
	for i := range b.out[first:] {
		b.out[first+i].Last = true
	}
}

// scopedConfiguration writes a setting of the secondaries only when the package has
// one: they follow the primary otherwise.
func (b *builder) scopedConfiguration(o model.DatabaseOptions) {
	var sql []string
	add := func(name, primary string, secondary string) {
		sql = append(sql, "ALTER DATABASE SCOPED CONFIGURATION SET "+name+" = "+primary+";")
		if secondary != "" {
			sql = append(sql, "ALTER DATABASE SCOPED CONFIGURATION FOR SECONDARY SET "+name+" = "+secondary+";")
		}
	}
	addSwitch := func(name string, primary bool, secondary *bool) {
		s := ""
		if secondary != nil {
			s = onOff(*secondary)
		}
		add(name, onOff(primary), s)
	}
	dop := ""
	if o.MaxDopForSecondary != nil {
		dop = fmt.Sprint(*o.MaxDopForSecondary)
	}
	add("MAXDOP", fmt.Sprint(o.MaxDop), dop)
	addSwitch("LEGACY_CARDINALITY_ESTIMATION", o.LegacyCardinalityEstimation, o.LegacyCardinalityEstimationForSecondary)
	addSwitch("PARAMETER_SNIFFING", o.ParameterSniffing, o.ParameterSniffingForSecondary)
	addSwitch("QUERY_OPTIMIZER_HOTFIXES", o.QueryOptimizerHotfixes, o.QueryOptimizerHotfixesForSecondary)
	b.add(strings.Join(sql, "\n"))
}

// queryStore fills in what the package leaves out. For the state that is the default of
// the version that it is from, not of the one that it goes to; for the others it is the
// same in every package, whatever the server's own default.
func (b *builder) queryStore(o model.DatabaseOptions) {
	state, capture, size := model.QueryStoreOff, model.CaptureAll, 100
	if b.source.Azure || b.source.Major >= 16 {
		state = model.QueryStoreReadWrite
	}
	flush, interval, stale, plans := 900, 60, 30, 200
	override(&state, o.QueryStoreDesiredState)
	override(&capture, o.QueryStoreCaptureMode)
	override(&size, o.QueryStoreMaxStorageSize)
	override(&flush, o.QueryStoreFlushInterval)
	override(&interval, o.QueryStoreIntervalLength)
	override(&stale, o.QueryStoreStaleQueryThreshold)
	override(&plans, o.QueryStoreMaxPlansPerQuery)
	options := fmt.Sprintf("QUERY_CAPTURE_MODE = %s, MAX_STORAGE_SIZE_MB = %d, DATA_FLUSH_INTERVAL_SECONDS = %d, INTERVAL_LENGTH_MINUTES = %d, "+
		"CLEANUP_POLICY = (STALE_QUERY_THRESHOLD_DAYS = %d), MAX_PLANS_PER_QUERY = %d)",
		keyword(b, "query capture mode", capture, map[model.QueryStoreCapture]string{model.CaptureAll: "ALL", model.CaptureAuto: "AUTO", model.CaptureNone: "NONE"}),
		size, flush, interval, stale, plans)
	if state != model.QueryStoreOff {
		b.add("ALTER DATABASE CURRENT SET QUERY_STORE = ON (OPERATION_MODE = " + keyword(b, "query store state", state,
			map[model.QueryStoreState]string{model.QueryStoreReadOnly: "READ_ONLY", model.QueryStoreReadWrite: "READ_WRITE"}) + ", " + options + ";")
		return
	}
	b.add("ALTER DATABASE CURRENT SET QUERY_STORE (" + options + ";")
	if !b.target.Azure { // where it is always on
		b.add("ALTER DATABASE CURRENT SET QUERY_STORE = OFF;")
	}
}

func override[T any](v *T, by *T) {
	if by != nil {
		*v = *by
	}
}
