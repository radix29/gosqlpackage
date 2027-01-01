package catalog

import (
	"database/sql"
	"errors"

	"github.com/radix29/gosqlpackage/dac/model"
)

// databaseOptions reads the options, which come after the filegroups: one of them is the
// default. The element has a number, by which permissions and extended properties refer to it.
func (r *reader) databaseOptions() error {
	e := r.options
	set(e, "Collation", r.collation)
	found := false
	err := r.query("options of the database", `
SELECT d.compatibility_level, d.is_ansi_null_default_on, d.is_ansi_nulls_on, d.is_ansi_padding_on, d.is_ansi_warnings_on, d.is_arithabort_on, d.is_concat_null_yields_null_on, d.is_numeric_roundabort_on,
	d.is_quoted_identifier_on, d.is_recursive_triggers_on, d.is_cursor_close_on_commit_on, d.is_local_cursor_default, d.is_auto_close_on, d.is_auto_shrink_on, d.is_auto_create_stats_on,
	d.is_auto_update_stats_on, d.is_auto_update_stats_async_on, d.is_date_correlation_on, d.is_fulltext_enabled, d.is_db_chaining_on, d.is_trustworthy_on, d.is_honor_broker_priority_on,
	d.is_memory_optimized_elevate_to_snapshot_on, d.is_read_committed_snapshot_on, d.is_broker_enabled, d.is_parameterization_forced, d.snapshot_isolation_state, d.recovery_model,
	d.page_verify_option, d.containment, ISNULL(d.default_language_lcid, 1033), ISNULL(d.default_language_name, N''), ISNULL(d.default_fulltext_language_lcid, 1033), ISNULL(d.default_fulltext_language_name, N''),
	ISNULL(d.target_recovery_time_in_seconds, 0), ISNULL(d.delayed_durability, 0), `+r.since(14, "ISNULL(d.is_temporal_history_retention_enabled, 1)", "CONVERT(bit, 1)")+`, `+
		r.since(15, "ISNULL(d.is_accelerated_database_recovery_on, 0)", "CONVERT(bit, 0)")+`, ISNULL(d.is_auto_create_stats_incremental_on, 0), `+r.since(17, "CONVERT(bit, IIF(d.is_optimized_locking_on = 1 AND CONVERT(int, SERVERPROPERTY('EngineEdition')) NOT IN (5, 8), 1, 0))", "CONVERT(bit, 0)")+`,
	CONVERT(bit, IIF(t.database_id IS NULL, 0, 1)), ISNULL(t.is_auto_cleanup_on, 1), ISNULL(t.retention_period, 2), ISNULL(t.retention_period_units, 3)
FROM sys.databases d LEFT JOIN sys.change_tracking_databases t ON t.database_id = d.database_id WHERE d.database_id = DB_ID()`, func(scan func(...any) error) error {
		found = true
		type option struct {
			name      string
			otherwise bool
			on        bool
		}
		options := []option{
			{name: "IsAnsiNullDefaultOn"}, {name: "IsAnsiNullsOn"}, {name: "IsAnsiPaddingOn", otherwise: true}, {name: "IsAnsiWarningsOn"}, {name: "IsArithAbortOn"},
			{name: "IsConcatNullYieldsNullOn"}, {name: "IsNumericRoundAbortOn"}, {name: "IsQuotedIdentifierOn", otherwise: true}, {name: "IsRecursiveTriggersOn"},
			{name: "IsCursorCloseOnCommitOn"}, {name: "IsCursorDefaultScopeGlobal"}, {name: "IsAutoCloseOn"}, {name: "IsAutoShrinkOn"},
			{name: "IsAutoCreateStatisticsOn", otherwise: true}, {name: "IsAutoUpdateStatisticsOn", otherwise: true}, {name: "IsAutoUpdateStatisticsAsyncOn"},
			{name: "IsDateCorrelationOptimizationOn"}, {name: "IsFullTextEnabled"}, {name: "IsDBChainingOn"}, {name: "IsTrustworthyOn"}, {name: "IsBrokerPriorityHonored"},
			{name: "IsMemoryOptimizedElevatedToSnapshot"}, {name: "IsReadCommittedSnapshot"},
		}
		var level, snapshot, recovery, verify, containment, language, textLanguage, recoveryTime, durability, retention, retentionUnit int
		var languageName, textLanguageName string
		var broker, forced, temporalRetention, accelerated, incremental, optimizedLocking, tracked, cleanup bool
		to := []any{&level}
		for i := range options {
			to = append(to, &options[i].on)
		}
		to = append(to, &broker, &forced, &snapshot, &recovery, &verify, &containment, &language, &languageName, &textLanguage, &textLanguageName,
			&recoveryTime, &durability, &temporalRetention, &accelerated, &incremental, &optimizedLocking, &tracked, &cleanup, &retention, &retentionUnit)
		if err := scan(to...); err != nil {
			return err
		}
		for _, o := range options {
			if o.name == "IsCursorDefaultScopeGlobal" {
				o.on = !o.on // the catalog says whether it is local
			}
			setBool(e, o.name, o.on, o.otherwise)
		}
		if r.azure || level != r.major*10 {
			setInt(e, "CompatibilityMode", level, 0)
		}
		const torn, checksum = 1, 2 // 0 is none
		setBool(e, "IsTornPageProtectionOn", verify == torn, true)
		verified := map[int]model.PageVerify{0: model.PageVerifyNone, torn: model.PageVerifyTornPage, checksum: model.PageVerifyChecksum}
		setInt(e, "PageVerifyMode", int(verified[verify]), int(model.PageVerifyChecksum))
		const full = 1 // the catalog counts the other way round
		setInt(e, "RecoveryMode", int(model.RecoveryFull)+full-recovery, int(model.RecoveryFull))
		if broker {
			setInt(e, "ServiceBrokerOption", int(model.BrokerEnabled), int(model.BrokerDisabled))
		}
		if forced {
			setInt(e, "ParameterizationOption", int(model.ParameterizationForced), int(model.ParameterizationSimple))
		}
		const on, turningOn = 1, 3
		setBool(e, "IsAllowSnapshotIsolation", snapshot == on || snapshot == turningOn, false)
		setInt(e, "Containment", containment, 0)
		if containment != int(model.ContainmentNone) { // the others have those of the server
			const english = 1033
			if language != english {
				set(e, "DefaultLanguage", languageName)
			}
			if textLanguage != english {
				set(e, "DefaultFullTextLanguage", textLanguageName)
			}
		}
		setInt(e, "TargetRecoveryTimePeriod", recoveryTime, 0)
		setInt(e, "DelayedDurabilityMode", durability, 0)
		setBool(e, "TemporalHistoryRetentionEnabled", temporalRetention, true)
		setBool(e, "IsAcceleratedDatabaseRecoveryOn", accelerated, false)
		setBool(e, "IsAutoCreateStatisticsIncrementalOn", incremental, false)
		setBool(e, "IsOptimizedLockingOn", optimizedLocking, false) // always on in Azure, where it is no setting
		if tracked {
			const days = 3
			set(e, "IsChangeTrackingOn", "True")
			setBool(e, "IsChangeTrackingAutoCleanupOn", cleanup, true)
			setInt(e, "ChangeTrackingRetentionPeriod", retention, 2)
			setInt(e, "ChangeTrackingRetentionUnit", retentionUnit, days)
		}
		relate(e, "DefaultFilegroup", r.filegroup(r.defaultFilegroup))
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return errors.New("sys.databases does not have the database")
	}
	if err := r.queryStore(); err != nil {
		return err
	}
	return r.scopedConfigurations()
}

func (r *reader) queryStore() error {
	found := false
	err := r.query("options of the Query Store", `
SELECT desired_state, query_capture_mode, CONVERT(int, max_storage_size_mb), CONVERT(int, flush_interval_seconds), CONVERT(int, interval_length_minutes),
	CONVERT(int, stale_query_threshold_days), CONVERT(int, max_plans_per_query) FROM sys.database_query_store_options`, func(scan func(...any) error) error {
		found = true
		var state, capture, size, flush, interval, stale, plans int
		if err := scan(&state, &capture, &size, &flush, &interval, &stale, &plans); err != nil {
			return err
		}
		e := r.options
		usual := model.QueryStoreOff
		if r.azure || r.major >= 16 {
			usual = model.QueryStoreReadWrite
		}
		setInt(e, "QueryStoreDesiredState", state, int(usual))
		if capture != 4 { // CUSTOM: its policy has no place, and Microsoft's Publish refuses the number
			setInt(e, "QueryStoreCaptureMode", capture, int(model.CaptureAll))
		}
		setInt(e, "QueryStoreMaxStorageSize", size, 100)
		setInt(e, "QueryStoreFlushInterval", flush, 900)
		setInt(e, "QueryStoreIntervalLength", interval, 60)
		setInt(e, "QueryStoreStaleQueryThreshold", stale, 30)
		setInt(e, "QueryStoreMaxPlansPerQuery", plans, 200)
		return nil
	})
	if err == nil && !found { // what the package leaves out would be taken for the default
		return errors.New("sys.database_query_store_options has no row")
	}
	return err
}

const usualConfigurations = "N'MAXDOP', N'LEGACY_CARDINALITY_ESTIMATION', N'PARAMETER_SNIFFING', N'QUERY_OPTIMIZER_HOTFIXES'"

// scopedConfigurations reads the four that are options of the package, and the others, each an
// element, where they are not the default. Those of the secondaries are there only if they were set.
func (r *reader) scopedConfigurations() error {
	err := r.query("scoped configurations", `
SELECT name, CONVERT(int, value), CONVERT(int, value_for_secondary) FROM sys.database_scoped_configurations
WHERE name IN (`+usualConfigurations+`) ORDER BY configuration_id`, func(scan func(...any) error) error {
		var name string
		var value int
		var secondary sql.NullInt64
		if err := scan(&name, &value, &secondary); err != nil {
			return err
		}
		if name == "MAXDOP" {
			setInt(r.options, "MaxDop", value, 0)
			if secondary.Valid {
				setInt(r.options, "MaxDopForSecondary", int(secondary.Int64), -1)
			}
			return nil
		}
		property := map[string]string{"LEGACY_CARDINALITY_ESTIMATION": "LegacyCardinalityEstimation", "PARAMETER_SNIFFING": "ParameterSniffing",
			"QUERY_OPTIMIZER_HOTFIXES": "QueryOptimizerHotfixes"}[name]
		setBool(r.options, property, value != 0, name == "PARAMETER_SNIFFING")
		if secondary.Valid {
			on := secondary.Int64 != 0
			setBool(r.options, property+"ForSecondary", on, !on)
		}
		return nil
	})
	if err != nil || r.major < 14 { // 2016 has no others
		return err
	}
	var all []model.Entry
	err = r.query("other scoped configurations", `
SELECT c.name, IIF(c.is_value_default = 1, NULL, CONVERT(nvarchar(4000), c.value)), CONVERT(nvarchar(4000), c.value_for_secondary), CONVERT(sysname, SQL_VARIANT_PROPERTY(c.value, 'BaseType'))
FROM sys.database_scoped_configurations c WHERE c.name NOT IN (`+usualConfigurations+`, N'LEDGER_DIGEST_STORAGE_ENDPOINT')
	AND (c.is_value_default = 0 OR c.value_for_secondary IS NOT NULL) ORDER BY c.configuration_id`, func(scan func(...any) error) error {
		var name, typ string
		var value, secondary sql.NullString
		if err := scan(&name, &value, &secondary, &typ); err != nil {
			return err
		}
		e := r.add("SqlGenericDatabaseScopedConfigurationOptions", model.JoinName(name))
		if typ != "int" { // the smallint of FULLTEXT_INDEX_VERSION is a word too
			setInt(e, "GenericValueType", int(model.ScopedWord), int(model.ScopedNumber))
		}
		for _, v := range []struct {
			property string
			sql.NullString
		}{{"GenericValue", value}, {"GenericSecondaryValue", secondary}} {
			if typ == "bit" {
				v.String = map[string]string{"0": "OFF", "1": "ON"}[v.String]
			}
			if v.Valid {
				set(e, v.property, v.String)
			}
		}
		all = append(all, refer(e.Name))
		return nil
	})
	relate(r.options, "GenericDatabaseScopedConfigurationOptions", all...)
	return err
}
