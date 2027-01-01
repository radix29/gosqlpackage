package catalog

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// objectTypes are the element types of what sys.objects has, by its type there. DT is ours, for
// a trigger of the database.
var objectTypes = map[string]string{
	"U": "SqlTable", "V": "SqlView", "P": "SqlProcedure", "RF": "SqlProcedure", "FN": "SqlScalarFunction", "IF": "SqlInlineTableValuedFunction", "TF": "SqlMultiStatementTableValuedFunction",
	"TR": "SqlDmlTrigger", "DT": "SqlDatabaseDdlTrigger", "R": "SqlRule", "D": "SqlDefault", "SO": "SqlSequence", "SN": "SqlSynonym", "SP": "SqlSecurityPolicy",
	"AF": "SqlAggregate", "FS": "SqlScalarFunction", "FT": "SqlMultiStatementTableValuedFunction", "PC": "SqlProcedure", "TA": "SqlDmlTrigger", "SQ": "SqlQueue",
}

// search finds something that Read does not carry. Its query gives the type of the element, or
// that of the object as in sys.objects, the schema (0 for none), the name, the name of a part
// or NULL, and what the problem is.
type search struct {
	needs string // views and columns that not every version has; without them there is nothing to find
	kind  finding
	query string
}

type finding int

const (
	whole finding = iota // it cannot be in the model
	held                 // an attribute that Extract writes, or may: its object stays without it, if that is allowed
	lost                 // an attribute that Extract was seen to lose: a warning
)

// The attributes have the value that a new object has, or else are listed.
var searches = []search{
	// Objects.
	{"", whole, `SELECT RTRIM(o.type), o.schema_id, o.name, NULL, LOWER(REPLACE(o.type_desc, '_', ' ')) FROM sys.objects o WHERE o.is_ms_shipped = 0
	AND o.type NOT IN ('U', 'V', 'P', 'FN', 'IF', 'TF', 'TR', 'R', 'D', 'C', 'F', 'PK', 'UQ', 'EC', 'SO', 'SN', 'SP', 'RF', 'TT', 'S', 'IT', 'ST')`},
	{"", whole, `SELECT 'SqlDatabaseDdlTrigger', 0, g.name, NULL, 'clr trigger' FROM sys.triggers g WHERE g.parent_class = 0 AND g.type = 'TA' AND g.is_ms_shipped = 0`},
	{"", whole, `SELECT 'SqlAssembly', 0, a.name, NULL, '' FROM sys.assemblies a WHERE a.is_user_defined = 1`},
	{"", whole, `SELECT 'SqlUserDefinedType', t.schema_id, t.name, NULL, 'clr type' FROM sys.types t WHERE t.is_assembly_type = 1 AND t.is_user_defined = 1`},
	{"", whole, `SELECT 'SqlExternalTable', t.schema_id, t.name, NULL, 'an external table' FROM sys.tables t WHERE t.is_external = 1`},
	{"", whole, `SELECT 'SqlFileTable', t.schema_id, t.name, NULL, 'a FileTable' FROM sys.tables t WHERE t.is_filetable = 1`},
	{"tables.ledger_type", whole, `SELECT 'SqlTable', t.schema_id, t.name, NULL, 'a table of the ledger' FROM sys.tables t WHERE t.ledger_type <> 0`},
	{"views.ledger_view_type", whole, `SELECT 'SqlView', v.schema_id, v.name, NULL, 'a view of the ledger' FROM sys.views v WHERE v.ledger_view_type <> 0`},
	{"", whole, `SELECT 'SqlTable', t.schema_id, t.name, NULL, 'the column ' + QUOTENAME(MIN(c.name)) + ' is encrypted' FROM sys.columns c JOIN sys.tables t ON t.object_id = c.object_id
	WHERE c.encryption_type IS NOT NULL GROUP BY t.schema_id, t.name`},
	// The text of a module has it, but not the scoped configuration that lets the server take it.
	{"parameters.vector_base_type", whole, `SELECT RTRIM(o.type), o.schema_id, o.name, NULL, 'the parameter ' + MIN(p.name) + ' is a vector of ' + LOWER(MIN(p.vector_base_type_desc)) FROM sys.parameters p JOIN sys.objects o ON o.object_id = p.object_id
	WHERE p.vector_base_type <> 0 AND o.is_ms_shipped = 0 GROUP BY o.type, o.schema_id, o.name`},
	{"columns.vector_base_type", whole, `SELECT RTRIM(o.type), o.schema_id, o.name, NULL, 'the column ' + QUOTENAME(MIN(c.name)) + ' is a vector of ' + LOWER(MIN(c.vector_base_type_desc)) FROM sys.columns c JOIN sys.objects o ON o.object_id = c.object_id
	WHERE c.vector_base_type <> 0 AND o.type IN ('V', 'IF', 'TF') AND o.is_ms_shipped = 0 GROUP BY o.type, o.schema_id, o.name`},
	{"", whole, `SELECT 'SqlFilegroup', 0, g.name, NULL, 'a filegroup of FILESTREAM data' FROM sys.filegroups g WHERE g.type = 'FD'`},
	{"", whole, `SELECT 'SqlPartitionFunction', 0, f.name, NULL, 'the collation ' + p.collation_name + ' of its parameter' FROM sys.partition_functions f JOIN sys.partition_parameters p ON p.function_id = f.function_id
	WHERE p.collation_name <> CONVERT(sysname, DATABASEPROPERTYEX(DB_NAME(), 'Collation'))`},
	{"", whole, `SELECT 'SqlMessageType', 0, m.name, NULL, '' FROM sys.service_message_types m WHERE m.message_type_id >= 65536`},
	{"", whole, `SELECT 'SqlContract', 0, c.name, NULL, '' FROM sys.service_contracts c WHERE c.service_contract_id >= 65536`},
	{"", whole, `SELECT 'SqlService', 0, s.name, NULL, '' FROM sys.services s WHERE s.service_id >= 65536`},
	{"", whole, `SELECT 'SqlRoute', 0, r.name, NULL, '' FROM sys.routes r WHERE r.name <> N'AutoCreatedLocal' OR r.address <> N'LOCAL' OR r.remote_service_name IS NOT NULL`},
	{"", whole, `SELECT 'SqlRemoteServiceBinding', 0, b.name, NULL, '' FROM sys.remote_service_bindings b`},
	{"", whole, `SELECT 'SqlBrokerPriority', 0, p.name, NULL, '' FROM sys.conversation_priorities p`},
	{"", whole, `SELECT IIF(n.parent_class = 0, 'SqlDatabaseEventNotification', 'SqlQueueEventNotification'), 0, n.name, NULL, '' FROM sys.event_notifications n`},
	{"", whole, `SELECT 'SqlFullTextCatalog', 0, c.name, NULL, '' FROM sys.fulltext_catalogs c`},
	{"", whole, `SELECT 'SqlFullTextStopList', 0, l.name, NULL, '' FROM sys.fulltext_stoplists l`},
	{"", whole, `SELECT 'SqlSearchPropertyList', 0, l.name, NULL, '' FROM sys.registered_search_property_lists l`},
	{"", whole, `SELECT 'SqlFullTextIndex', o.schema_id, o.name, NULL, '' FROM sys.fulltext_indexes f JOIN sys.objects o ON o.object_id = f.object_id`},
	{"", whole, `SELECT 'SqlCertificate', 0, c.name, NULL, '' FROM sys.certificates c`},
	{"", whole, `SELECT 'SqlAsymmetricKey', 0, k.name, NULL, '' FROM sys.asymmetric_keys k`},
	{"", whole, `SELECT IIF(k.symmetric_key_id = 101, 'SqlMasterKey', 'SqlSymmetricKey'), 0, k.name, NULL, '' FROM sys.symmetric_keys k`},
	{"", whole, `SELECT 'SqlDatabaseCredential', 0, c.name, NULL, '' FROM sys.database_scoped_credentials c`},
	{"", whole, `SELECT 'SqlColumnMasterKey', 0, k.name, NULL, '' FROM sys.column_master_keys k`},
	{"", whole, `SELECT 'SqlColumnEncryptionKey', 0, k.name, NULL, '' FROM sys.column_encryption_keys k`},
	{"", whole, `SELECT 'SqlSignature', o.schema_id, o.name, NULL, 'the ' + LOWER(p.crypt_type_desc COLLATE DATABASE_DEFAULT) FROM sys.crypt_properties p JOIN sys.objects o ON o.object_id = p.major_id
	WHERE p.class = 1 AND o.is_ms_shipped = 0`},
	{"", whole, `SELECT 'SqlSignature', 0, g.name, NULL, 'the ' + LOWER(p.crypt_type_desc COLLATE DATABASE_DEFAULT) FROM sys.crypt_properties p JOIN sys.triggers g ON g.object_id = p.major_id
	WHERE p.class NOT IN (1, 5) AND g.parent_class = 0`},
	{"", whole, `SELECT 'SqlExternalDataSource', 0, s.name, NULL, '' FROM sys.external_data_sources s`},
	{"", whole, `SELECT 'SqlExternalFileFormat', 0, f.name, NULL, '' FROM sys.external_file_formats f`},
	{"external_libraries", whole, `SELECT 'SqlExternalLibrary', 0, l.name, NULL, '' FROM sys.external_libraries l`},
	{"external_languages", whole, `SELECT 'SqlExternalLanguage', 0, l.language, NULL, '' FROM sys.external_languages l WHERE l.language NOT IN (N'R', N'Python')`},
	{"external_streams", whole, `SELECT 'SqlExternalStream', 0, s.name, NULL, '' FROM sys.external_streams s`},
	{"external_streaming_jobs", whole, `SELECT 'SqlExternalStreamingJob', 0, j.name, NULL, '' FROM sys.external_streaming_jobs j`},
	{"external_models", whole, `SELECT 'SqlExternalModel', 0, m.name, NULL, '' FROM sys.external_models m`},
	{"", whole, `SELECT 'SqlDatabaseAuditSpecification', 0, a.name, NULL, '' FROM sys.database_audit_specifications a`},
	{"database_event_sessions", whole, `SELECT 'SqlEventSession', 0, s.name, NULL, '' FROM sys.database_event_sessions s`},
	{"", whole, `SELECT 'SqlPlanGuide', 0, g.name, NULL, '' FROM sys.plan_guides g`},

	// Attributes of tables and columns.
	{"", held, `SELECT 'SqlTable', t.schema_id, t.name, NULL, a.problem FROM sys.tables t CROSS APPLY (VALUES
	(t.text_in_row_limit, 'the option text in row'), (CONVERT(int, t.large_value_types_out_of_row), 'the option large value types out of row'), (CONVERT(int, t.lock_on_bulk_load), 'the option table lock on bulk load'),
	(CONVERT(int, t.is_tracked_by_cdc), 'change data capture'), (CONVERT(int, t.is_remote_data_archive_enabled), 'Stretch Database'),
	(IIF(t.is_published = 1 OR t.is_schema_published = 1 OR t.is_replicated = 1 OR t.is_merge_published = 1 OR t.is_sync_tran_subscribed = 1 OR t.has_replication_filter = 1, 1, 0), 'replication')) a (is_on, problem) WHERE t.is_ms_shipped = 0 AND a.is_on <> 0`},
	{"", held, `SELECT RTRIM(o.type), o.schema_id, o.name, NULL, 'replication' FROM sys.objects o LEFT JOIN sys.views v ON v.object_id = o.object_id
	WHERE o.is_ms_shipped = 0 AND o.type <> 'U' AND o.parent_object_id = 0 AND (o.is_published = 1 OR o.is_schema_published = 1 OR v.is_replicated = 1 OR v.has_replication_filter = 1)`},
	{"tables.data_retention_period", held, `SELECT 'SqlTable', t.schema_id, t.name, NULL, 'a data retention period' FROM sys.tables t WHERE t.data_retention_period <> -1`},
	{"", held, `SELECT 'SqlTable', t.schema_id, t.name, c.name, 'FILESTREAM' FROM sys.columns c JOIN sys.tables t ON t.object_id = c.object_id WHERE c.is_filestream = 1`},
	{"", lost, `SELECT IIF(o.type = 'U', 'SqlTable', 'SqlTableType'), ISNULL(tt.schema_id, o.schema_id), ISNULL(tt.name, o.name), c.name, a.problem
	FROM sys.columns c JOIN sys.objects o ON o.object_id = c.object_id JOIN sys.types y ON y.user_type_id = c.user_type_id LEFT JOIN sys.table_types tt ON tt.type_table_object_id = o.object_id CROSS APPLY (VALUES
	(IIF(o.type = 'U' AND c.is_ansi_padded = 0 AND c.system_type_id IN (165, 167, 173, 175), 1, 0), 'ANSI_PADDING OFF'),
	(IIF(y.is_user_defined = 1 AND c.collation_name <> y.collation_name, 1, 0), 'another collation than that of its type')) a (is_on, problem)
	WHERE o.type IN ('U', 'TT') AND (o.is_ms_shipped = 0 OR tt.name IS NOT NULL) AND a.is_on = 1`},
	{"columns.vector_base_type", held, `SELECT 'SqlTable', t.schema_id, t.name, c.name, 'a vector of ' + LOWER(c.vector_base_type_desc) FROM sys.columns c JOIN sys.tables t ON t.object_id = c.object_id WHERE c.vector_base_type <> 0`},
	{"columns.vector_base_type", held, `SELECT 'SqlTableType', t.schema_id, t.name, c.name, 'a vector of ' + LOWER(c.vector_base_type_desc) FROM sys.columns c JOIN sys.table_types t ON t.type_table_object_id = c.object_id
	WHERE c.vector_base_type <> 0`},
	{"sensitivity_classifications", held, `SELECT 'SqlTable', o.schema_id, o.name, c.name, 'a sensitivity classification' FROM sys.sensitivity_classifications s JOIN sys.objects o ON o.object_id = s.major_id
	JOIN sys.columns c ON c.object_id = s.major_id AND c.column_id = s.minor_id WHERE s.class = 1`},

	// Of keys, indexes and statistics.
	{"", lost, `SELECT IIF(i.is_primary_key = 1, 'SqlPrimaryKeyConstraint', 'SqlUniqueConstraint'), o.schema_id, i.name, NULL, 'it is disabled' FROM sys.indexes i JOIN sys.objects o ON o.object_id = i.object_id
	WHERE (i.is_primary_key = 1 OR i.is_unique_constraint = 1) AND i.is_disabled = 1 AND o.is_ms_shipped = 0`},
	{"", lost, `SELECT IIF(i.is_primary_key = 1, 'SqlPrimaryKeyConstraint', 'SqlUniqueConstraint'), o.schema_id, i.name, NULL, 'the extended property ' + QUOTENAME(p.name) + ' of its index'
	FROM sys.extended_properties p JOIN sys.indexes i ON i.object_id = p.major_id AND i.index_id = p.minor_id JOIN sys.key_constraints k ON k.parent_object_id = i.object_id AND k.unique_index_id = i.index_id
	JOIN sys.objects o ON o.object_id = i.object_id WHERE p.class = 7 AND k.is_system_named = 0`},
	{"indexes.suppress_dup_key_messages", lost, `SELECT 'SqlIndex', o.schema_id, o.name, i.name, 'SUPPRESS_MESSAGES' FROM sys.indexes i JOIN sys.objects o ON o.object_id = i.object_id WHERE i.suppress_dup_key_messages = 1 AND o.is_ms_shipped = 0`},
	{"index_columns.column_store_order_ordinal", held, `SELECT DISTINCT 'SqlColumnStoreIndex', o.schema_id, o.name, i.name, 'the order of its rows' FROM sys.index_columns c JOIN sys.indexes i ON i.object_id = c.object_id AND i.index_id = c.index_id
	JOIN sys.objects o ON o.object_id = c.object_id WHERE c.column_store_order_ordinal > 0`},
	{"partitions.xml_compression", held, `SELECT DISTINCT IIF(p.index_id = 0, 'SqlTable', 'SqlIndex'), o.schema_id, o.name, i.name, 'XML_COMPRESSION' FROM sys.partitions p JOIN sys.indexes i ON i.object_id = p.object_id AND i.index_id = p.index_id
	JOIN sys.objects o ON o.object_id = p.object_id WHERE p.xml_compression = 1 AND o.is_ms_shipped = 0`},
	{"computed_columns.is_index_column_expression", held, `SELECT 'SqlTable', o.schema_id, o.name, c.name, 'an index on an expression' FROM sys.computed_columns c JOIN sys.objects o ON o.object_id = c.object_id WHERE c.is_index_column_expression = 1`},
	{"", lost, `SELECT DISTINCT 'SqlTableType', t.schema_id, t.name, i.name, a.problem FROM sys.indexes i JOIN sys.table_types t ON t.type_table_object_id = i.object_id
	LEFT JOIN sys.index_columns c ON c.object_id = i.object_id AND c.index_id = i.index_id AND c.is_included_column = 1 CROSS APPLY (VALUES
	(IIF(i.type = 1, 1, 0), 'the index is clustered'), (CONVERT(int, i.has_filter), 'the filter of the index'), (IIF(c.column_id IS NULL, 0, 1), 'the included columns of the index'),
	(CONVERT(int, i.ignore_dup_key), 'IGNORE_DUP_KEY of the index')) a (is_on, problem)
	WHERE i.is_primary_key = 0 AND i.is_unique_constraint = 0 AND i.index_id > 0 AND t.is_memory_optimized = 0 AND a.is_on = 1`},
	{"", held, `SELECT IIF(s.user_created = 1, 'SqlStatistic', 'SqlIndex'), o.schema_id, o.name, s.name, 'incremental statistics' FROM sys.stats s JOIN sys.objects o ON o.object_id = s.object_id WHERE s.is_incremental = 1 AND s.auto_created = 0 AND o.is_ms_shipped = 0`},
	{"stats.has_persisted_sample", lost, `SELECT IIF(s.user_created = 1, 'SqlStatistic', 'SqlIndex'), o.schema_id, o.name, s.name, 'PERSIST_SAMPLE_PERCENT' FROM sys.stats s JOIN sys.objects o ON o.object_id = s.object_id
	WHERE s.has_persisted_sample = 1 AND s.auto_created = 0 AND o.is_ms_shipped = 0`},
	{"stats.auto_drop", held, `SELECT 'SqlStatistic', o.schema_id, o.name, s.name, 'AUTO_DROP' FROM sys.stats s JOIN sys.objects o ON o.object_id = s.object_id WHERE s.auto_drop = 1 AND s.user_created = 1 AND o.is_ms_shipped = 0`},

	// Owners and permissions.
	{"", lost, `SELECT RTRIM(o.type), o.schema_id, o.name, NULL, 'its owner ' + QUOTENAME(u.name) FROM sys.objects o JOIN sys.database_principals u ON u.principal_id = o.principal_id WHERE o.is_ms_shipped = 0 AND o.type <> 'TT'`},
	{"", lost, `SELECT IIF(t.is_table_type = 1, 'SqlTableType', 'SqlUserDefinedDataType'), t.schema_id, t.name, NULL, 'its owner ' + QUOTENAME(u.name) FROM sys.types t JOIN sys.database_principals u ON u.principal_id = t.principal_id
	WHERE t.is_user_defined = 1`},
	{"", lost, `SELECT 'SqlXmlSchemaCollection', x.schema_id, x.name, NULL, 'its owner ' + QUOTENAME(u.name) FROM sys.xml_schema_collections x JOIN sys.database_principals u ON u.principal_id = x.principal_id`},
	{"", lost, `SELECT 'SqlSchema', 0, s.name, NULL, 'its owner ' + QUOTENAME(u.name) FROM sys.schemas s JOIN sys.database_principals u ON u.principal_id = s.principal_id
	WHERE (s.schema_id < 5 OR s.schema_id >= 16384) AND s.principal_id <> s.schema_id`},
	{"", lost, `SELECT 'SqlUser', 0, u.name, NULL, 'ALLOW_ENCRYPTED_VALUE_MODIFICATIONS' FROM sys.database_principals u WHERE u.allow_encrypted_value_modifications = 1`},
	// Every new database lets public read the views in sys. The server's objects outside of sys are of
	// replication and change data capture, which are refused.
	{"", lost, `SELECT 'SqlPermissionStatement', 0, u.name, NULL, CASE p.state WHEN 'D' THEN 'DENY ' WHEN 'R' THEN 'REVOKE ' ELSE 'GRANT ' END + p.permission_name + ' on ' + QUOTENAME(OBJECT_SCHEMA_NAME(p.major_id)) + '.' + QUOTENAME(OBJECT_NAME(p.major_id))
	FROM sys.database_permissions p JOIN sys.database_principals u ON u.principal_id = p.grantee_principal_id
	WHERE p.class = 1 AND p.major_id < 0 AND NOT (p.grantee_principal_id = 0 AND p.state = 'G' AND p.permission_name = 'SELECT')`},

	// Of the database.
	{"", held, `SELECT 'SqlFilegroup', 0, g.name, NULL, 'it is read-only' FROM sys.filegroups g WHERE g.is_read_only = 1`},
	{"", lost, `SELECT 'SqlFilegroup', 0, g.name, NULL, 'AUTOGROW_ALL_FILES' FROM sys.filegroups g WHERE g.is_autogrow_all_files = 1`},
	{"", lost, `SELECT 'SqlDatabaseOptions', 0, '', NULL, a.problem FROM sys.databases d CROSS APPLY (VALUES
	(IIF(d.is_mixed_page_allocation_on = 1, 1, 0), 'MIXED_PAGE_ALLOCATION'), (IIF(d.is_cdc_enabled = 1, 1, 0), 'change data capture')) a (is_on, problem)
	WHERE d.database_id = DB_ID() AND a.is_on = 1`},
	{"", held, `SELECT 'SqlDatabaseOptions', 0, '', NULL, a.problem FROM sys.databases d CROSS APPLY (VALUES
	(IIF(d.is_auto_create_stats_incremental_on = 1, 1, 0), 'AUTO_CREATE_STATISTICS with INCREMENTAL'),
	(IIF(d.is_remote_data_archive_enabled = 1, 1, 0), 'REMOTE_DATA_ARCHIVE'), (IIF(d.is_encrypted = 1, 1, 0), 'ENCRYPTION'),
	(IIF(d.is_nested_triggers_on = 0, 1, 0), 'NESTED_TRIGGERS'), (IIF(d.is_transform_noise_words_on = 1, 1, 0), 'TRANSFORM_NOISE_WORDS'), (IIF(d.two_digit_year_cutoff <> 2049, 1, 0), 'TWO_DIGIT_YEAR_CUTOFF')) a (is_on, problem)
	WHERE d.database_id = DB_ID() AND a.is_on = 1`},
	{"databases.is_ledger_on", held, `SELECT 'SqlDatabaseOptions', 0, '', NULL, 'LEDGER' FROM sys.databases d WHERE d.database_id = DB_ID() AND d.is_ledger_on = 1`},
	{"databases.is_change_feed_enabled", held, `SELECT 'SqlDatabaseOptions', 0, '', NULL, 'the change feed' FROM sys.databases d WHERE d.database_id = DB_ID() AND d.is_change_feed_enabled = 1`},
	{"databases.is_event_stream_enabled", held, `SELECT 'SqlDatabaseOptions', 0, '', NULL, 'event streaming' FROM sys.databases d WHERE d.database_id = DB_ID() AND d.is_event_stream_enabled = 1`},
	{"databases.is_optimized_locking_on", held, `SELECT 'SqlDatabaseOptions', 0, '', NULL, 'OPTIMIZED_LOCKING' FROM sys.databases d WHERE d.database_id = DB_ID() AND d.is_optimized_locking_on = 1 AND CONVERT(int, SERVERPROPERTY('EngineEdition')) NOT IN (5, 8)`},
	{"databases.catalog_collation_type", held, `SELECT 'SqlDatabaseOptions', 0, '', NULL, 'CATALOG_COLLATION' FROM sys.databases d WHERE d.database_id = DB_ID() AND d.catalog_collation_type = 2 AND CONVERT(int, SERVERPROPERTY('EngineEdition')) <> 5`},
	{"", held, `SELECT 'SqlDatabaseOptions', 0, '', NULL, 'FILESTREAM' FROM sys.database_filestream_options f WHERE f.database_id = DB_ID() AND (f.non_transacted_access <> 0 OR f.directory_name IS NOT NULL)`},
	{"", lost, `SELECT 'SqlDatabaseOptions', 0, '', NULL, 'SIZE_BASED_CLEANUP_MODE of the Query Store' FROM sys.database_query_store_options q WHERE q.size_based_cleanup_mode <> 1`},
	{"database_query_store_options.wait_stats_capture_mode", lost, `SELECT 'SqlDatabaseOptions', 0, '', NULL, 'WAIT_STATS_CAPTURE_MODE of the Query Store' FROM sys.database_query_store_options q WHERE q.wait_stats_capture_mode <> 1`},
	{"", held, `SELECT 'SqlDatabaseOptions', 0, '', NULL, 'QUERY_CAPTURE_MODE = CUSTOM of the Query Store' FROM sys.database_query_store_options q WHERE q.query_capture_mode = 4`},
	{"database_automatic_tuning_options", lost, `SELECT 'SqlDatabaseOptions', 0, '', NULL, 'AUTOMATIC_TUNING of ' + t.name FROM sys.database_automatic_tuning_options t
	WHERE t.desired_state_desc = 'ON' OR t.desired_state_desc = 'OFF' AND CONVERT(int, SERVERPROPERTY('EngineEdition')) = 5`},
	{"database_scoped_configurations.is_value_default", held, `SELECT 'SqlDatabaseOptions', 0, '', NULL, 'the scoped configuration ' + c.name FROM sys.database_scoped_configurations c
	WHERE c.name NOT IN (N'MAXDOP', N'LEGACY_CARDINALITY_ESTIMATION', N'PARAMETER_SNIFFING', N'QUERY_OPTIMIZER_HOTFIXES') AND (c.is_value_default = 0 OR c.value_for_secondary IS NOT NULL)`},
}

// inventory looks for all that the other queries pass over, and refuses it. The live test of the
// columns of the catalog tells what is missing here.
func (r *reader) inventory() error {
	there := map[string]bool{}
	var views []string
	for _, s := range searches {
		if view, _, _ := strings.Cut(s.needs, "."); view != "" {
			views = append(views, "N'"+view+"'")
		}
	}
	err := r.query("columns of the catalog", `
SELECT v.name, c.name FROM sys.all_objects v JOIN sys.all_columns c ON c.object_id = v.object_id WHERE v.schema_id = 4 AND v.name IN (`+strings.Join(views, ", ")+`)`,
		func(scan func(...any) error) error {
			var view, column string
			err := scan(&view, &column)
			there[view], there[view+"."+column] = true, true
			return err
		})
	if err != nil {
		return err
	}
	// One statement for each: SQL Server 2025 compiled their UNION ALL anew each time, for 1.4 s.
	var parts []string
	for i, s := range searches {
		if s.needs == "" || there[s.needs] {
			// The names have the collation of the database, the words of the server another.
			parts = append(parts, fmt.Sprintf(`SELECT %d, x.t COLLATE DATABASE_DEFAULT, ISNULL(x.s, 0), x.n COLLATE DATABASE_DEFAULT, CONVERT(nvarchar(130), x.p) COLLATE DATABASE_DEFAULT, x.d COLLATE DATABASE_DEFAULT FROM (%s) x (t, s, n, p, d) ORDER BY 3, 4, 5, 6;`, i, s.query))
		}
	}
	return r.query("objects that are not supported", strings.Join(parts, "\n"), func(scan func(...any) error) error {
		var number, schema int
		var typ, name, problem string
		var part sql.NullString
		if err := scan(&number, &typ, &schema, &name, &part, &problem); err != nil {
			return err
		}
		if t := objectTypes[typ]; t != "" {
			typ = t
		}
		var names []string
		if schema != 0 {
			names = append(names, r.schemaNames[schema])
		}
		if name != "" {
			names = append(names, name)
		}
		if part.Valid {
			names = append(names, part.String)
		}
		path := ""
		if len(names) > 0 {
			path = model.JoinName(names...)
		}
		if kind := searches[number].kind; kind == whole {
			r.refuse(typ, path, notKnown(problem))
		} else {
			r.lose(typ, path, problem, kind)
		}
		return nil
	})
}
