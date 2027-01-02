package model

// DatabaseOptions is the element of type SqlDatabaseOptions. The permissions and
// extended properties of the database refer to it by its number.
//
// A field that is a pointer is nil when the file does not say. What the server
// then does depends on its version, or for the settings of secondary replicas on
// that of the primary.
type DatabaseOptions struct {
	*Element
	Collation                                 string `dac:"required"`
	CompatibilityMode                         int    // 0: that of the platform
	DefaultFilegroup                          *Reference
	DefaultLanguage                           string
	DefaultFullTextLanguage                   string
	Containment                               Containment
	RecoveryMode                              RecoveryModel       `dac:"default=3"`
	PageVerifyMode                            PageVerify          `dac:"default=1"`
	ParameterizationOption                    Parameterization    `dac:"default=1"`
	ServiceBrokerOption                       ServiceBrokerOption `dac:"default=2"`
	DelayedDurabilityMode                     DelayedDurability
	TargetRecoveryTimePeriod                  int // in seconds
	IsAnsiNullDefaultOn                       bool
	IsAnsiNullsOn                             bool
	IsAnsiPaddingOn                           bool `dac:"default=True"`
	IsAnsiWarningsOn                          bool
	IsArithAbortOn                            bool
	IsConcatNullYieldsNullOn                  bool
	IsNumericRoundAbortOn                     bool
	IsQuotedIdentifierOn                      bool `dac:"default=True"`
	IsRecursiveTriggersOn                     bool
	IsCursorCloseOnCommitOn                   bool
	IsCursorDefaultScopeGlobal                bool
	IsAutoCloseOn                             bool
	IsAutoShrinkOn                            bool
	IsAutoCreateStatisticsOn                  bool `dac:"default=True"`
	IsAutoCreateStatisticsIncrementalOn       bool
	IsAutoUpdateStatisticsOn                  bool `dac:"default=True"`
	IsAutoUpdateStatisticsAsyncOn             bool
	IsDateCorrelationOptimizationOn           bool
	IsTornPageProtectionOn                    bool `dac:"default=True"` // PageVerifyMode says it better
	IsFullTextEnabled                         bool
	IsDBChainingOn                            bool
	IsTrustworthyOn                           bool
	IsBrokerPriorityHonored                   bool
	IsMemoryOptimizedElevatedToSnapshot       bool
	IsAllowSnapshotIsolation                  bool
	IsReadCommittedSnapshot                   bool
	IsAcceleratedDatabaseRecoveryOn           *bool
	IsOptimizedLockingOn                      bool // it needs the one above
	TemporalHistoryRetentionEnabled           bool `dac:"default=True"`
	IsChangeTrackingOn                        bool
	IsChangeTrackingAutoCleanupOn             bool `dac:"default=True"`
	ChangeTrackingRetentionPeriod             int  `dac:"default=2"`
	QueryStoreDesiredState                    *QueryStoreState
	QueryStoreCaptureMode                     *QueryStoreCapture
	QueryStoreMaxStorageSize                  *int // in MB
	QueryStoreFlushInterval                   *int // in seconds
	QueryStoreIntervalLength                  *int // in minutes
	QueryStoreMaxPlansPerQuery                *int
	QueryStoreStaleQueryThreshold             *int // in days; 367 in the packages of projects
	MaxDop                                    int
	MaxDopForSecondary                        *int
	LegacyCardinalityEstimation               bool
	LegacyCardinalityEstimationForSecondary   *bool
	ParameterSniffing                         bool `dac:"default=True"`
	ParameterSniffingForSecondary             *bool
	QueryOptimizerHotfixes                    bool
	QueryOptimizerHotfixesForSecondary        *bool
	GenericDatabaseScopedConfigurationOptions []Reference // to each ScopedConfiguration
}

// ScopedConfiguration is an element of type SqlGenericDatabaseScopedConfigurationOptions: a
// scoped configuration that [DatabaseOptions] has no field for. Its name is that of T-SQL.
type ScopedConfiguration struct {
	*Element
	GenericValueType      ScopedValue
	GenericValue          string // empty when it is the server's default, and only the secondaries have another
	GenericSecondaryValue string
}

// Schema is an element of type SqlSchema.
type Schema struct {
	*Element
	Authorizer *Reference
}

// Role is an element of type SqlRole.
type Role struct {
	*Element
	Authorizer *Reference
}

// ApplicationRole is an element of type SqlApplicationRole. Password is a random
// one that Microsoft puts there, not the role's.
type ApplicationRole struct {
	*Element
	Password      string
	DefaultSchema Entry // as that of a User
}

// RoleMembership is an element of type SqlRoleMembership.
type RoleMembership struct {
	*Element
	Role   Reference `dac:"required"`
	Member Reference `dac:"required"`
}

// User is an element of type SqlUser.
type User struct {
	*Element
	Login                 Entry  // unresolved when the server had no login of that name, or a disabled system one
	LoginIdentifierScript Script // the name of the login
	IsWithoutLogin        bool
	AuthenticationType    AuthenticationType
	DefaultSchema         Entry  // unresolved when there is no such schema, which the server allows
	Password              string // only of a contained user; in a package from a project it is the real one
	DefaultLanguage       string
}

// Login is an element of type SqlLogin. Password is a random one that Microsoft
// puts there, not the login's, but in a package from a project it is the author's.
// What else a login can have, only such a package tells of a SQL login: Extract says no
// more than IsDisabled.
type Login struct {
	*Element
	Password               string
	IsPasswordMustChange   bool
	IsMappedToWindowsLogin bool
	IsDisabled             bool
	Sid                    string // a T-SQL literal
	DefaultDatabase        string
	DefaultLanguage        string
	IsCheckPolicyOn        bool `dac:"default=True"` // False for each Windows login
	IsCheckExpirationOn    bool
}

// Permission is an element of type SqlPermissionStatement. Permission is a number
// of PermissionType in Microsoft.SqlServer.Dac.Model, 2 for SELECT.
type Permission struct {
	*Element
	Permission        int        `dac:"required"`
	Grantee           Reference  `dac:"required"`
	SecuredObject     Reference  `dac:"required"`
	Grantor           *Reference // nil: dbo
	PermissionAction  PermissionAction
	IsWithGrantOption bool
}

// ExtendedProperty is an element of type SqlExtendedProperty. Value is a T-SQL
// literal.
type ExtendedProperty struct {
	*Element
	Host  Reference `dac:"required"`
	Value Script    `dac:"required"`
}

// SecurityPolicy is an element of type SqlSecurityPolicy.
type SecurityPolicy struct {
	*Element
	Schema            Reference `dac:"required"`
	Predicates        []SecurityPredicate
	Enabled           bool `dac:"default=True"`
	NotForReplication bool
	IsSchemaBound     bool `dac:"default=True"`
}

// SecurityPredicate is an element of type SqlSecurityPredicate.
type SecurityPredicate struct {
	*Element
	TargetObject     Reference `dac:"required"`
	BodyScript       Script    `dac:"required"`
	BodyDependencies []Entry
	PredicateType    PredicateType
	Operation        PredicateOperation
}

// MessageType is an element of type SqlMessageType.
type MessageType struct {
	*Element
	Authorizer          *Reference
	ValidationMethod    MessageValidation
	XmlSchemaCollection *Reference // of ValidXML
}

// Contract is an element of type SqlContract.
type Contract struct {
	*Element
	Authorizer *Reference
	Messages   []ContractMessage `dac:"required"`
}

// ContractMessage is an element of type SqlContractMessageSpecifier. IsDefault is that it is the
// message type [DEFAULT], which every database has.
type ContractMessage struct {
	*Element
	MessageType Reference `dac:"required"`
	SentBy      MessageSender
	IsDefault   bool
}

// Queue is an element of type SqlQueue. Its columns are the same for every queue.
type Queue struct {
	*Element
	Schema                         Reference `dac:"required"`
	Columns                        []Column
	IsStatusOn                     bool `dac:"default=True"`
	IsRetentionOn                  bool
	IsPoisonMessageHandlingEnabled bool  `dac:"default=True"`
	IsActivationOn                 *bool // this and MaxQueueReaders are there when there is a procedure
	ActivationProcedure            Entry // unresolved when the procedure is gone, which the server allows
	MaxQueueReaders                *int
	IsOwner, IsSelf                bool       // EXECUTE AS; Extract has the User for SELF
	User                           *Reference // EXECUTE AS this one
	Filegroup                      *Reference
}

// Service is an element of type SqlService.
type Service struct {
	*Element
	Authorizer         *Reference
	Queue              Reference `dac:"required"`
	Contracts          []Reference
	UseDefaultContract bool // the contract [DEFAULT] is not among Contracts
}

// BrokerPriority is an element of type SqlBrokerPriority. What is missing of the contract and the
// services stands for any.
type BrokerPriority struct {
	*Element
	Contract      *Reference
	LocalService  *Reference
	RemoteService string
	PriorityLevel int `dac:"default=5"`
}

// RemoteServiceBinding is an element of type SqlRemoteServiceBinding.
type RemoteServiceBinding struct {
	*Element
	Authorizer    *Reference
	WithUser      Reference `dac:"required"`
	Service       string    `dac:"required"`
	IsAnonymousOn bool
}

// Route is an element of type SqlRoute. Extract writes one only with what is of the server too;
// a package from a project has those of its author. In the first Lifetime is the seconds that are left.
type Route struct {
	*Element
	Authorizer               *Reference
	Service                  string
	BrokerInstanceIdentifier string
	Lifetime                 int
	Address                  string `dac:"required"`
	MirrorAddress            string
}
