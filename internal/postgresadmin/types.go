package postgresadmin

import "context"

const listCap = 500

type CatalogRow struct {
	Name             string
	Owner            string
	Collation        string
	CType            string
	LocaleProvider   string
	Locale           *string
	AllowConn        bool
	IsTemplate       bool
	ConnectionCount  int
	PublicCanConnect bool
	OwnerIsSuperuser bool
	OwnerCanLogin    bool
	OwnerCreatedb    bool
	OwnerCreaterole  bool
	OwnerReplication bool
	// OwnerForeign is true when the console may not act as the owner or change it,
	// which is so for every role that was made by hand.
	OwnerForeign bool
	// OwnerConnectionLimit is -1 for a role without a limit.
	OwnerConnectionLimit int
}

// Managed says whether the owner of the database belongs to Redgres. Without that,
// PostgreSQL refuses a new password, a copy, a deletion and a download.
func (r CatalogRow) Managed() bool { return !r.OwnerForeign && !r.OwnerIsSuperuser }

// RoleFacts is what the page of a database shows about its user.
type RoleFacts struct {
	Connections int
	// CanTakeOver is false for a role whose rights would come to the console with it.
	CanTakeOver bool
}

type Catalog interface {
	RedisVault
	ActivitySource
	List(ctx context.Context) ([]CatalogRow, error)
	// Rooms measures these databases. One whose size the console may not know is missing.
	Rooms(ctx context.Context, names []string) (map[string]DatabaseRoom, error)
	Lookup(ctx context.Context, name string) (CatalogRow, error)
	// Projects returns every database without its size, and server_version_num.
	Projects(ctx context.Context) ([]CatalogRow, int, error)
	// OfferedExtensions returns, for each of the names whose files are on the
	// server, the version that PostgreSQL would make.
	OfferedExtensions(ctx context.Context, names []string) (map[string]string, error)
	// ExtensionsIn returns the extensions of one database in the versions they have
	// there, without plpgsql.
	ExtensionsIn(ctx context.Context, database string) ([]ExtensionOn, error)
	ListTables(ctx context.Context, database string) ([]TableItem, error)
	// TableSizes fills in the sizes it can read and leaves the others empty.
	TableSizes(ctx context.Context, database string, tables []TableItem) error
	ListRows(ctx context.Context, login ProjectLogin, schema, table string, query RowQuery) (RowPage, error)
	GetRow(ctx context.Context, login ProjectLogin, schema, table string, ref RowRef) (RowDetail, error)
	InsertRow(ctx context.Context, login ProjectLogin, schema, table string, values map[string]*string) ([]string, error)
	UpdateRows(ctx context.Context, login ProjectLogin, schema, table string, changes []RowChange) ([]string, error)
	DeleteRowVersions(ctx context.Context, login ProjectLogin, schema, table string, refs []RowRef) (int64, error)
	TruncateTable(ctx context.Context, login ProjectLogin, schema, table string) error
	PrimaryKey(ctx context.Context, database, schema, table string) ([]string, error)
	DeleteRows(ctx context.Context, login ProjectLogin, schema, table, pkColumn string, values []any) (int64, error)
	Truncate(ctx context.Context, login ProjectLogin, tables []TableItem) error
	ListConnectionGroups(ctx context.Context) ([]ConnectionGroup, error)
	SavedRoleNames(ctx context.Context, roles []string) (map[string]struct{}, error)
	SystemIdentifier(ctx context.Context) (string, error)
	EncryptedPassword(ctx context.Context, role string) (string, error)
	// TryPassword is nil when PostgreSQL takes the password, and errPasswordRefused
	// when it does not.
	TryPassword(ctx context.Context, login ProjectLogin) error
	DatabaseExists(ctx context.Context, name string) (bool, error)
	RoleExists(ctx context.Context, name string) (bool, error)
	// DatabaseOwner returns the owner name, or false when the database is missing.
	DatabaseOwner(ctx context.Context, name string) (string, bool, error)
	// RoleMarker returns the comment CreateRole stored, or false when the role is missing.
	RoleMarker(ctx context.Context, name string) (string, bool, error)
	RoleFacts(ctx context.Context, name string) (RoleFacts, error)
	// SetConnectionLimit takes -1 for no limit.
	SetConnectionLimit(ctx context.Context, role string, limit int) error
	// RoleUnused reports an ordinary login role without databases, sessions, or
	// memberships other than the one of admin.
	RoleUnused(ctx context.Context, name, admin string) (bool, error)
	// CreateRole also saves the encrypted password, in the same transaction.
	CreateRole(ctx context.Context, owner, password, encrypted, marker string) error
	GrantSetRole(ctx context.Context, owner, admin string) error
	CreateDatabase(ctx context.Context, database, owner string) error
	LockConnect(ctx context.Context, database, owner string) error
	HalfMadeDatabases(ctx context.Context) ([]ProjectDatabase, error)
	// ChangeRolePassword also saves the encrypted password, in the same transaction.
	ChangeRolePassword(ctx context.Context, owner, password, encrypted string) error
	DeleteCredential(ctx context.Context, role string) error
	TerminateAndDropDatabase(ctx context.Context, database string) error
	DropDatabase(ctx context.Context, database string) error
	OwnedDatabaseCount(ctx context.Context, owner string) (int, error)
	DropRole(ctx context.Context, owner string) error
	OwnershipSnapshot(ctx context.Context, database string) (OwnershipSnapshot, error)
	TerminateSessions(ctx context.Context, database string) error
	CreateDatabaseTemplate(ctx context.Context, database, source, owner string) error
	TransferCloneOwnership(ctx context.Context, database, newOwner, admin string, skipOwner func(string) bool) error
	Ping(ctx context.Context) error
	PingPooled(ctx context.Context) error
	ServerStatus(ctx context.Context) (ServerStatus, error)
	PoolerStatus(ctx context.Context) (PoolerStatus, error)
}

// ProjectDatabase is a database and the role that owns it.
type ProjectDatabase struct {
	Database string
	Owner    string
}

type OwnershipSnapshot struct {
	Owner  string
	Datacl string
}

type Inventory interface {
	ActivityInventory
	List(ctx context.Context) (ListResult, error)
	ListReady(ctx context.Context) (ListResult, error)
	Search(ctx context.Context, q string, limit int) (SearchResult, error)
	Details(ctx context.Context, name string) (DatabaseDetails, error)
	Tables(ctx context.Context, name string) (TableListResult, error)
	Rows(ctx context.Context, database, schema, table string, query RowQuery) (RowPage, error)
	Row(ctx context.Context, database, schema, table string, ref RowRef) (RowDetail, error)
	InsertRow(ctx context.Context, database, schema, table string, values map[string]*string) ([]string, error)
	UpdateRows(ctx context.Context, database, schema, table string, changes []RowChange) ([]string, error)
	DeleteRowVersions(ctx context.Context, database, schema, table string, refs []RowRef) (int64, error)
	TruncateTable(ctx context.Context, database, schema, table string) error
	PrimaryKey(ctx context.Context, database, schema, table string) ([]string, error)
	DeleteRows(ctx context.Context, database, schema, table string, values []any) (int64, error)
	Truncate(ctx context.Context, database string) (TruncateResult, error)
	Drop(ctx context.Context, database string) (DropResult, error)
	SecurityOverview(ctx context.Context) (SecurityOverview, error)
	Connection(ctx context.Context, name string) (Connection, error)
	Reveal(ctx context.Context, name string) (RevealedConnection, error)
	Create(ctx context.Context, database, owner string) (CreatedDatabase, error)
	Rotate(ctx context.Context, name string) (CreatedDatabase, error)
	// SetConnectionLimit changes how many connections the user of a database may
	// hold. nil removes the limit. It returns the user.
	SetConnectionLimit(ctx context.Context, name string, limit *int) (string, error)
	Duplicate(ctx context.Context, source, database, owner string) (CreatedDatabase, error)
	Ping(ctx context.Context) error
	PingPooled(ctx context.Context) error
	Status(ctx context.Context) (ServerStatus, error)
	PoolerStatus(ctx context.Context) (PoolerStatus, error)
	RedisPasswordSaved(ctx context.Context, username string) SavedCredential
	RedisPassword(ctx context.Context, username string) (string, error)
	SaveRedisPassword(ctx context.Context, username, password string) error
	ForgetRedisPassword(ctx context.Context, username string) error
}

type CreatedDatabase struct {
	Database string
	Owner    string
	Password string
}

type SearchHit struct {
	Name string
}

type SearchResult struct {
	Hits      []SearchHit
	Truncated bool
}

type ListItem struct {
	Name  string `json:"name"`
	Owner string `json:"owner"`
	// Size is empty and SizeBytes null for a database that the console may not open.
	Size            string `json:"size"`
	SizeBytes       *int64 `json:"size_bytes"`
	ConnectionCount int    `json:"connection_count"`
	// Managed is false for a database whose user was made by hand.
	Managed bool `json:"managed"`
}

type ListResult struct {
	Databases []ListItem `json:"databases"`
	Truncated bool       `json:"truncated"`
	// SizesPending is true while sizes are still being measured.
	SizesPending bool `json:"sizes_pending,omitempty" jsonschema:"Only with wait=false: sizes are still being measured, so some are missing or a little old. Ask again after a second"`
}

type SecurityStatus struct {
	PublicCanConnect bool `json:"public_can_connect"`
	OwnerIsSuperuser bool `json:"owner_is_superuser"`
	OwnerCanLogin    bool `json:"owner_can_login"`
	OwnerCreatedb    bool `json:"owner_createdb"`
	OwnerCreaterole  bool `json:"owner_createrole"`
	OwnerReplication bool `json:"owner_replication"`
}

type SavedCredential struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type Connection struct {
	Database        string          `json:"database"`
	Owner           string          `json:"owner"`
	SavedCredential SavedCredential `json:"saved_credential"`
}

type RevealedConnection struct {
	Database string
	Owner    string
	Password string
	// Unchecked is true when PostgreSQL could not be asked whether the password works.
	Unchecked bool
}

type DatabaseDetails struct {
	Name            string  `json:"name"`
	Owner           string  `json:"owner"`
	Size            string  `json:"size"`
	SizeBytes       *int64  `json:"size_bytes"`
	Collation       string  `json:"collation"`
	CType           string  `json:"ctype"`
	LocaleProvider  string  `json:"locale_provider"`
	Locale          *string `json:"locale"`
	ConnectionCount int     `json:"connection_count"`
	Managed         bool    `json:"managed"`
	// CanTakeOver says that the owner of the server can hand the user of this
	// database over to Redgres with one command.
	CanTakeOver bool `json:"can_take_over"`
	// ConnectionLimit is null for a user without a limit. OwnerConnections are the
	// connections it holds now, over all databases.
	ConnectionLimit  *int            `json:"connection_limit"`
	OwnerConnections int             `json:"owner_connections"`
	Security         SecurityStatus  `json:"security"`
	SavedCredential  SavedCredential `json:"saved_credential"`
}

type TableItem struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
	Owner  string `json:"owner"`
	// Readable is false when the user of the database has no rights on the table.
	Readable bool `json:"readable"`
	// EstimatedRows is null when PostgreSQL has neither an estimate nor a count.
	EstimatedRows *int64 `json:"estimated_rows"`
	// SizeBytes includes indexes. It is null while the table is locked.
	SizeBytes *int64 `json:"size_bytes"`
	// Extension marks a table an extension owns. It can be browsed but not changed.
	Extension bool `json:"-"`
}

type TableListResult struct {
	Tables    []TableItem `json:"tables"`
	Truncated bool        `json:"truncated"`
}

type TruncateResult struct {
	Truncated   int
	Failed      []string
	TotalTables int
}

type DropResult struct {
	Dropped     string
	Owner       string
	DroppedRole string
}

const (
	defaultRowLimit    = 50
	MaxRowQueryRunes   = 128
	MaxRowDeleteValues = 500
	MaxRowChanges      = 100
)

// RowQuery selects one page of rows. Sort and Column are column names.
type RowQuery struct {
	Search     string
	Column     string
	Sort       string
	Descending bool
	Offset     int
	Limit      int
}

type RowPage struct {
	Columns       []string         `json:"columns"`
	ColumnDetails []ColumnDetail   `json:"column_details"`
	Rows          []map[string]any `json:"rows"`
	Refs          []string         `json:"refs"`
	Cut           [][]string       `json:"cut"`
	Total         int64            `json:"total"`
	TotalExact    bool             `json:"total_exact"`
	Offset        int              `json:"offset"`
	Limit         int              `json:"limit"`
}

type RowDetail struct {
	ColumnDetails []ColumnDetail `json:"column_details"`
	Row           map[string]any `json:"row"`
	Ref           string         `json:"ref"`
	Cut           []string       `json:"cut"`
}

// RowChange sets columns of one row version. A nil value is NULL.
type RowChange struct {
	Ref RowRef
	Set map[string]*string
}

func vaultUnavailable() SavedCredential {
	return SavedCredential{Status: "not_available", Reason: "vault_unavailable"}
}

// NoVault is for an installation without PostgreSQL or without the key of the vault: it
// can never save a password, which is something else than a vault that does not answer.
func NoVault() SavedCredential {
	return SavedCredential{Status: "not_available", Reason: "not_configured"}
}

type SecuritySummary struct {
	DatabaseCount         int  `json:"database_count"`
	PublicConnectCount    int  `json:"public_connect_count"`
	ActiveConnectionCount int  `json:"active_connection_count"`
	ConnectionGroupCount  int  `json:"connection_group_count"`
	MissingPasswordCount  *int `json:"missing_password_count,omitempty"`
}

type SecurityDatabase struct {
	Name              string `json:"name"`
	Owner             string `json:"owner"`
	Protected         bool   `json:"protected"`
	PublicCanConnect  bool   `json:"public_can_connect"`
	OwnerIsSuperuser  bool   `json:"owner_is_superuser"`
	OwnerCanLogin     bool   `json:"owner_can_login"`
	OwnerCreatedb     bool   `json:"owner_createdb"`
	OwnerCreaterole   bool   `json:"owner_createrole"`
	OwnerReplication  bool   `json:"owner_replication"`
	ActiveConnections int    `json:"active_connections"`
	RotationEligible  bool   `json:"rotation_eligible"`
}

// hiddenClient stands in place of an address that PostgreSQL does not show to the console.
const hiddenClient = "(hidden)"

type ConnectionGroup struct {
	Database string `json:"database"`
	User     string `json:"user"`
	// Client is an address, "local" or hiddenClient.
	Client      string `json:"client"`
	Application string `json:"application"`
	State       string `json:"state"`
	Count       int    `json:"count"`
}

type SecurityOverview struct {
	Summary         SecuritySummary    `json:"summary"`
	SavedCredential SavedCredential    `json:"saved_credential"`
	Databases       []SecurityDatabase `json:"databases"`
	Connections     []ConnectionGroup  `json:"connections"`
	Truncated       bool               `json:"truncated"`
}
