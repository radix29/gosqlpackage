package compare

import "slices"

// Options says which differences do not count. The names and what each covers are those of
// Microsoft's sqlpackage, as observed (testdata); the zero value lets every difference count.
//
// Three of its options have no field, as they never hide anything in a model:
// IgnoreFileSize and IgnoreFileAndLogFilePath, because a package has no files, and
// IgnoreTablePartitionOptions, which is of Azure Synapse.
type Options struct {
	// Of the text of modules. With one of them on, tokens are compared and not characters:
	// see [github.com/radix29/gosqlpackage/dac/internal/module.Same]. Expressions then
	// differ only in more than all of these.
	IgnoreWhitespace                 bool
	IgnoreComments                   bool
	IgnoreKeywordCasing              bool
	IgnoreSemicolonBetweenStatements bool

	IgnoreAnsiNulls                        bool
	IgnoreAuthorizer                       bool
	IgnoreColumnCollation                  bool
	IgnoreColumnOrder                      bool
	IgnoreDdlTriggerOrder                  bool
	IgnoreDdlTriggerState                  bool
	IgnoreDefaultSchema                    bool
	IgnoreDmlTriggerOrder                  bool
	IgnoreDmlTriggerState                  bool
	IgnoreExtendedProperties               bool
	IgnoreFilegroupPlacement               bool
	IgnoreFillFactor                       bool
	IgnoreIdentitySeed                     bool
	IgnoreIncrement                        bool
	IgnoreIndexOptions                     bool // those of the lock hints, fill factor and padding too
	IgnoreIndexPadding                     bool
	IgnoreLockHintsOnIndexes               bool
	IgnoreLoginSids                        bool
	IgnoreNotForReplication                bool
	IgnoreObjectPlacementOnPartitionScheme bool
	IgnorePartitionSchemes                 bool // and functions, but not that one is missing
	IgnorePermissions                      bool
	IgnoreQuotedIdentifiers                bool // the setting, not the quotes
	IgnoreRoleMembership                   bool
	IgnoreSensitivityClassifications       bool
	IgnoreTableOptions                     bool
	IgnoreUserSettingsObjects              bool // what differs in a user, but not that one is missing
	IgnoreWithNocheckOnCheckConstraints    bool // also that one is disabled
	IgnoreWithNocheckOnForeignKeys         bool

	// CompareUsingTargetCollation decides by the target's collation, not the source's,
	// whether names that differ in their case are the same.
	CompareUsingTargetCollation bool

	// Normalize, unless nil, is a server that is asked how it would write the expressions that
	// differ, as it keeps BETWEEN as two comparisons: see [Normalizer]. Without it, or where the
	// server does not take an expression, such a change is Uncertain.
	Normalize Normalizer
}

// DefaultOptions are the defaults of Microsoft's Publish and Script.
func DefaultOptions() Options {
	return Options{
		IgnoreWhitespace: true, IgnoreKeywordCasing: true, IgnoreSemicolonBetweenStatements: true,
		IgnoreAnsiNulls: true, IgnoreQuotedIdentifiers: true, IgnoreFilegroupPlacement: true, IgnoreFillFactor: true, IgnoreIndexPadding: true,
		IgnoreLoginSids: true, IgnoreObjectPlacementOnPartitionScheme: true,
	}
}

// what is a property or a relationship of a type of element. Without a name it is all that
// can differ in an element of the type, and everywhere stands for every type.
type what struct{ typ, name string }

const everywhere = ""

var (
	keys        = []string{"SqlIndex", "SqlPrimaryKeyConstraint", "SqlUniqueConstraint"}
	withOptions = append(slices.Clone(keys), "SqlSelectiveXmlIndex")
	constraint  = []string{"SqlPrimaryKeyConstraint", "SqlUniqueConstraint", "SqlForeignKeyConstraint", "SqlCheckConstraint", "SqlDefaultConstraint", "SqlEdgeConstraint"}
	modules     = []string{"SqlView", "SqlProcedure", "SqlScalarFunction", "SqlInlineTableValuedFunction", "SqlMultiStatementTableValuedFunction",
		"SqlDmlTrigger", "SqlDatabaseDdlTrigger"}
)

// notTrusted is the name that the annotation of an unchecked constraint has here.
const notTrusted = "IsNotTrusted"

func of(types []string, names ...string) (out []what) {
	for _, t := range types {
		for _, n := range names {
			out = append(out, what{t, n})
		}
	}
	return out
}

func only(typ string, names ...string) []what { return of([]string{typ}, names...) }

// hidden is what o leaves out.
func (o *Options) hidden() map[what]bool {
	m := map[what]bool{}
	for _, r := range []struct {
		on   bool
		what []what
	}{
		{o.IgnoreAnsiNulls, of(append(modules, "SqlTable"), "IsAnsiNullsOn")},
		{o.IgnoreQuotedIdentifiers, of(modules, "IsQuotedIdentifierOn")},
		{o.IgnoreAuthorizer, only(everywhere, "Authorizer")},
		{o.IgnoreColumnCollation, only("SqlSimpleColumn", "Collation")},
		{o.IgnoreDdlTriggerOrder, only("SqlTriggerEventTypeSpecifier", "Order")},
		{o.IgnoreDdlTriggerState, only("SqlDatabaseDdlTrigger", "IsDisabled")},
		{o.IgnoreDefaultSchema, only("SqlUser", "DefaultSchema")},
		{o.IgnoreDmlTriggerOrder, only("SqlDmlTrigger", "InsertOrderRestriction", "UpdateOrderRestriction", "DeleteOrderRestriction")},
		{o.IgnoreDmlTriggerState, only("SqlDmlTrigger", "IsDisabled")},
		{o.IgnoreFilegroupPlacement, only(everywhere, "Filegroup", "FilegroupForTextImage")},
		{o.IgnoreFillFactor || o.IgnoreIndexOptions, of(withOptions, "FillFactor")},
		{o.IgnoreIndexPadding || o.IgnoreIndexOptions, of(withOptions, "IsPadded")},
		{o.IgnoreLockHintsOnIndexes || o.IgnoreIndexOptions, of(withOptions, "DoAllowRowLocks", "DoAllowPageLocks")},
		{o.IgnoreIndexOptions, of(keys, "DoIgnoreDuplicateKey", "DoRecomputeStatistics", "DataCompressionOptions", "XmlCompressionOptions")},
		{o.IgnoreIndexOptions, only("SqlIndex", "DoIncrementalStatistics")},
		{o.IgnoreIdentitySeed, only("SqlSimpleColumn", "IdentitySeed")},
		{o.IgnoreIncrement, only("SqlSimpleColumn", "IdentityIncrement")},
		{o.IgnoreLoginSids, only("SqlLogin", "Sid")},
		{o.IgnoreNotForReplication, of([]string{"SqlCheckConstraint", "SqlForeignKeyConstraint", "SqlDmlTrigger"}, "IsNotForReplication")},
		{o.IgnoreNotForReplication, only("SqlSimpleColumn", "IdentityIsNotForReplication")},
		{o.IgnoreObjectPlacementOnPartitionScheme, of(append(keys, "SqlTable", "SqlColumnStoreIndex"), "PartitionScheme", "PartitionColumn")},
		{o.IgnorePartitionSchemes, of([]string{"SqlPartitionScheme", "SqlPartitionFunction"}, "")},
		{o.IgnoreUserSettingsObjects, only("SqlUser", "")},
		{o.IgnoreSensitivityClassifications, only("SqlSimpleColumn", "SensitivityLabel", "SensitivityLabelId", "SensitivityInformationType",
			"SensitivityInformationTypeId", "SensitivityRank")},
		{o.IgnoreTableOptions, only("SqlTable", "TextInRowSize", "IsLargeValueTypesOutOfRow", "IsTableLockOnBulkLoad", "DataCompressionOptions", "XmlCompressionOptions")},
		{o.IgnoreWithNocheckOnCheckConstraints, only("SqlCheckConstraint", "IsDisabled", notTrusted)},
		{o.IgnoreWithNocheckOnForeignKeys, only("SqlForeignKeyConstraint", "IsDisabled", notTrusted)},
	} {
		for _, w := range r.what {
			if r.on {
				m[w] = true
			}
		}
	}
	return m
}

// skipped reports whether o leaves out every object of a type, missing ones too.
func (o *Options) skipped(typ string) bool {
	return o.IgnorePermissions && typ == "SqlPermissionStatement" || o.IgnoreExtendedProperties && typ == "SqlExtendedProperty" ||
		o.IgnoreRoleMembership && typ == "SqlRoleMembership"
}

// derived is what follows from the rest of the model, or is not schema.
var derived = func() map[what]bool {
	m := map[what]bool{}
	for _, ws := range [][]what{
		only(everywhere, "BodyDependencies", "QueryDependencies", "ExpressionDependencies", "CheckExpressionDependencies", "DynamicObjects",
			"DynamicObjectForChangeTable", "IsAutoGeneratedHistoryTable"),
		// The query has them; those of a stale view are as the tables once were.
		of([]string{"SqlView", "SqlInlineTableValuedFunction", "SqlQueue"}, "Columns"),
		// ForObjectScript says it.
		only("SqlSynonym", "ForObject"),
		// The elements themselves are compared; PageVerifyMode says what the second does.
		only("SqlDatabaseOptions", "GenericDatabaseScopedConfigurationOptions", "IsTornPageProtectionOn"),
		// Random, or the real one in a package built from a project.
		of([]string{"SqlLogin", "SqlUser", "SqlApplicationRole"}, "Password"),
		// Extract does not say these of a SQL login, only a project does.
		only("SqlLogin", "IsPasswordMustChange", "DefaultDatabase", "DefaultLanguage", "IsCheckPolicyOn", "IsCheckExpirationOn"),
		only("SqlUser", "LoginIdentifierScript"), // Login says it
		only("SqlQueue", "IsSelf"),               // the list of User says it
		only("SqlRoute", ""),                     // one that is there stays as it is: onRoute
	} {
		for _, w := range ws {
			m[w] = true
		}
	}
	return m
}()
