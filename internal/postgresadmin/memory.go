package postgresadmin

import (
	"cmp"
	"context"
	"slices"
	"sync"

	"github.com/SSujitX/redgres/internal/secrets"
)

// Several databases are asked at the same time, and tests copy a MemoryCatalog.
var memoryAsked sync.Mutex

type MemoryTable struct {
	Extension bool
	// Details describes the columns; without it every column is plain text.
	Details    []ColumnDetail
	Columns    []string
	Rows       []map[string]any
	PrimaryKey []string
}

type MemoryCatalog struct {
	MemoryActivity
	// LastLogin is the role project data was last read or changed as.
	LastLogin ProjectLogin
	Rows      []CatalogRow
	// RoomOf are the sizes of the databases that the console may know. RoomsHold keeps
	// every look at them waiting until it is closed.
	RoomOf             map[string]DatabaseRoom
	RoomsErr           error
	RoomsHold          chan struct{}
	VersionNum         int
	Err                error
	PingErr            error
	Tables             map[string][]TableItem
	TablesErr          error
	LastTablesDB       string
	TableData          map[string]MemoryTable
	RowsErr            error
	LastRowsKey        string
	PrimaryKeyErr      error
	LastPrimaryKeyKey  string
	DeleteRowsCalls    int
	DeleteRowsErr      error
	LastDeleteKey      string
	LastDeleteColumn   string
	LastDeleteValues   []any
	DeletedCount       int64
	LastRowQuery       RowQuery
	RowErr             error
	ChangeErr          error
	LastChangeKey      string
	LastChanges        []RowChange
	LastDeleteRefs     []RowRef
	LastTruncateTable  string
	TruncateCalls      int
	TruncateErr        error
	LastTruncateDB     string
	LastTruncateTables []TableItem
	TruncateStarted    chan struct{}
	TruncateHold       chan struct{}
	Connections        []ConnectionGroup
	ConnectionsErr     error
	SavedRoles         []string
	VaultErr           error
	// RedisPasswords is the vault of the Redis users: ciphertext by name.
	RedisPasswords         map[string]string
	Ciphertexts            map[string]string
	CiphertextErr          error
	EncryptedPasswordCalls []string
	// Password is the one that PostgreSQL has for every role; empty takes any. It is
	// not asked when TryPasswordErr says that it cannot be.
	Password               string
	TryPasswordErr         error
	PooledConfigured       bool
	PingPooledErr          error
	StatusValue            ServerStatus
	StatusErr              error
	PoolerValue            PoolerStatus
	ExistingRoles          []string
	ExistsErr              error
	CreateRoleErr          error
	CreateDatabaseErr      error
	GrantSetRoleErr        error
	LockConnectErr         error
	HalfMade               []ProjectDatabase
	OwnedCount             int
	OwnedCountErr          error
	LastCreateRoleSQL      string
	LastGrantSQL           string
	CreateRoleCalls        int
	CreateDatabaseCalls    int
	GrantCalls             int
	LockConnectCalls       int
	AlterRolePasswordCalls int
	LastAlterRoleSQL       string
	AlterRolePasswordErr   error
	AlterStarted           chan struct{}
	AlterHold              chan struct{}
	DeleteCredentialCalls  int
	DeleteCredentialErr    error
	DropDatabaseCalls      int
	DropCalls              int
	LastDropSQL            string
	LastDropName           string
	DropErr                error
	DropStarted            chan struct{}
	DropHold               chan struct{}
	DropRoleCalls          int
	DropRoleErr            error
	CreatedRoles           []string
	RoleMarkers            map[string]string
	RoleMarkerErr          error
	RoleInUse              bool
	// Facts are the facts of the roles by name, and Limits what SetConnectionLimit
	// was last asked for.
	Facts    map[string]RoleFacts
	Limits   map[string]int
	LimitErr error
	// CreateRoleLost, AlterRolePasswordLost and CreateDatabaseLost apply the change
	// and then fail, like a lost reply whose outcome could not be established.
	CreateRoleLost                bool
	AlterRolePasswordLost         bool
	CreateDatabaseLost            bool
	CreatedDatabases              []string
	InsertedVault                 []string
	DroppedRoles                  []string
	DroppedDatabases              []string
	DeletedVault                  []string
	SnapshotSeq                   []OwnershipSnapshot
	snapshotN                     int
	SnapshotErr                   error
	SnapshotCalls                 int
	LastSnapshotName              string
	TerminateCalls                int
	LastTerminateName             string
	TerminatedDatabases           []string
	TerminateErr                  error
	CreateDatabaseTemplateCalls   int
	LastCreateDatabaseTemplateSQL string
	CreateDatabaseTemplateErr     error
	TemplateStarted               chan struct{}
	TemplateHold                  chan struct{}
	TransferCalls                 int
	LastTransferDB                string
	LastTransferOwner             string
	TransferErr                   error
	SkippedTransferOwners         []string
	SystemIdentifierValue         string
	SystemIdentifierErr           error
	// Offered is the version of every extension whose files are on the server.
	Offered    map[string]string
	OfferedErr error
	// ExtensionsOn are the extensions of each database, and ExtensionsSlow the
	// databases that do not answer for as long as anybody waits.
	ExtensionsOn      map[string][]ExtensionOn
	ExtensionsSlow    []string
	ExtensionsInCalls []string
}

func (m *MemoryCatalog) Ping(context.Context) error {
	if m.PingErr != nil {
		return m.PingErr
	}
	return nil
}

func (m *MemoryCatalog) PingPooled(context.Context) error {
	if !m.PooledConfigured {
		return ErrNotConfigured
	}
	if m.PingPooledErr != nil {
		return m.PingPooledErr
	}
	return nil
}

func (m *MemoryCatalog) ServerStatus(context.Context) (ServerStatus, error) {
	return m.StatusValue, m.StatusErr
}

func (m *MemoryCatalog) PoolerStatus(ctx context.Context) (PoolerStatus, error) {
	if err := m.PingPooled(ctx); err != nil {
		return PoolerStatus{}, err
	}
	return m.PoolerValue, nil
}

func (m *MemoryCatalog) List(context.Context) ([]CatalogRow, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	out := make([]CatalogRow, len(m.Rows))
	copy(out, m.Rows)
	return out, nil
}

func (m *MemoryCatalog) Rooms(ctx context.Context, names []string) (map[string]DatabaseRoom, error) {
	if m.RoomsHold != nil {
		select {
		case <-m.RoomsHold:
		case <-ctx.Done():
			return nil, ErrUnavailable
		}
	}
	if err := cmp.Or(m.RoomsErr, m.Err); err != nil {
		return nil, err
	}
	out := map[string]DatabaseRoom{}
	for _, name := range names {
		if room, known := m.RoomOf[name]; known {
			out[name] = room
		}
	}
	return out, nil
}

func (m *MemoryCatalog) Projects(context.Context) ([]CatalogRow, int, error) {
	if m.Err != nil {
		return nil, 0, m.Err
	}
	return m.Rows, m.VersionNum, nil
}

func (m *MemoryCatalog) OfferedExtensions(_ context.Context, names []string) (map[string]string, error) {
	if err := cmp.Or(m.OfferedErr, m.Err); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, name := range names {
		if version, ok := m.Offered[name]; ok {
			out[name] = version
		}
	}
	return out, nil
}

func (m *MemoryCatalog) ExtensionsIn(ctx context.Context, database string) ([]ExtensionOn, error) {
	memoryAsked.Lock()
	m.ExtensionsInCalls = append(m.ExtensionsInCalls, database)
	memoryAsked.Unlock()
	if slices.Contains(m.ExtensionsSlow, database) {
		<-ctx.Done()
		return nil, ErrUnavailable
	}
	if m.Err != nil {
		return nil, m.Err
	}
	return slices.Clone(m.ExtensionsOn[database]), nil
}

func (m *MemoryCatalog) Lookup(_ context.Context, name string) (CatalogRow, error) {
	if m.Err != nil {
		return CatalogRow{}, m.Err
	}
	for _, row := range m.Rows {
		if row.Name == name {
			return row, nil
		}
	}
	return CatalogRow{}, ErrNotFound
}

func (m *MemoryCatalog) RoleFacts(_ context.Context, name string) (RoleFacts, error) {
	return m.Facts[name], m.Err
}

func (m *MemoryCatalog) SetConnectionLimit(_ context.Context, role string, limit int) error {
	if m.LimitErr != nil {
		return m.LimitErr
	}
	if m.Limits == nil {
		m.Limits = map[string]int{}
	}
	m.Limits[role] = limit
	return nil
}

func (m *MemoryCatalog) ListTables(_ context.Context, database string) ([]TableItem, error) {
	if err := ValidateIdentifier(database); err != nil {
		return nil, err
	}
	m.LastTablesDB = database
	if m.TablesErr != nil {
		return nil, m.TablesErr
	}
	if m.Err != nil {
		return nil, m.Err
	}
	items := m.Tables[database]
	out := make([]TableItem, len(items))
	copy(out, items)
	return out, nil
}

func memoryTableKey(database, schema, table string) string {
	return database + "." + schema + "." + table
}

func (m *MemoryCatalog) TableSizes(_ context.Context, database string, _ []TableItem) error {
	return ValidateIdentifier(database)
}

// memoryRowRef is the version MemoryCatalog gives the row at index.
func memoryRowRef(index int) RowRef {
	return RowRef{database: 5, table: 16384, file: 16390, offset: uint16(index + 1), xmin: 700}
}

func (t MemoryTable) details() []ColumnDetail {
	if t.Details != nil {
		return t.Details
	}
	out := make([]ColumnDetail, len(t.Columns))
	for i, name := range t.Columns {
		out[i] = ColumnDetail{Name: name, Type: "text", Nullable: true, Editable: true, Sortable: true}
	}
	return out
}

// SaveLogins saves a password for the owner of every database and returns the
// key of that vault.
func (m *MemoryCatalog) SaveLogins() string {
	key := secrets.DeriveVaultKey("memory")
	if m.Ciphertexts == nil {
		m.Ciphertexts = map[string]string{}
	}
	for _, row := range m.Rows {
		if _, ok := m.Ciphertexts[row.Owner]; ok || row.Owner == "" {
			continue
		}
		token, err := secrets.Encrypt(key, []byte("password of "+row.Owner))
		if err != nil {
			panic(err)
		}
		m.Ciphertexts[row.Owner] = token
	}
	return key
}

func (m *MemoryCatalog) signIn(login ProjectLogin) string {
	m.LastLogin = login
	return login.Database
}

func (m *MemoryCatalog) memoryTable(database, schema, table string) (MemoryTable, error) {
	if err := validateTablePath(database, schema, table); err != nil {
		return MemoryTable{}, err
	}
	data, ok := m.TableData[memoryTableKey(database, schema, table)]
	if !ok || len(data.Columns) == 0 {
		return MemoryTable{}, ErrNotFound
	}
	return data, nil
}

func (m *MemoryCatalog) ListRows(_ context.Context, login ProjectLogin, schema, table string, query RowQuery) (RowPage, error) {
	database := m.signIn(login)
	m.LastRowsKey = memoryTableKey(database, schema, table)
	m.LastRowQuery = query
	if m.RowsErr != nil {
		return RowPage{}, m.RowsErr
	}
	if m.Err != nil {
		return RowPage{}, m.Err
	}
	data, err := m.memoryTable(database, schema, table)
	if err != nil {
		return RowPage{}, err
	}
	if _, _, err := rowSearchClause(data.details(), query); err != nil {
		return RowPage{}, err
	}
	if _, err := rowOrderClause("t", data.details(), query); err != nil {
		return RowPage{}, err
	}
	page := RowPage{
		Columns:       append([]string{}, data.Columns...),
		ColumnDetails: data.details(),
		Total:         int64(len(data.Rows)),
		TotalExact:    true,
		Offset:        query.Offset,
		Limit:         query.Limit,
	}
	for i := query.Offset; i < min(query.Offset+query.Limit, len(data.Rows)); i++ {
		page.Rows = append(page.Rows, data.Rows[i])
		page.Refs = append(page.Refs, memoryRowRef(i).String())
		page.Cut = append(page.Cut, []string{})
	}
	return page, nil
}

func (m *MemoryCatalog) GetRow(_ context.Context, login ProjectLogin, schema, table string, ref RowRef) (RowDetail, error) {
	database := m.signIn(login)
	if m.RowErr != nil {
		return RowDetail{}, m.RowErr
	}
	data, err := m.memoryTable(database, schema, table)
	if err != nil {
		return RowDetail{}, err
	}
	for i, row := range data.Rows {
		if memoryRowRef(i) == ref {
			return RowDetail{ColumnDetails: data.details(), Row: row, Ref: ref.String(), Cut: []string{}}, nil
		}
	}
	return RowDetail{}, MutationBlocked{Message: rowGoneMessage}
}

func (m *MemoryCatalog) saveRows(login ProjectLogin, schema, table string, changes []RowChange, versioned bool) ([]string, error) {
	database := m.signIn(login)
	data, err := m.memoryTable(database, schema, table)
	if err != nil {
		return nil, err
	}
	if data.Extension {
		return nil, ErrProtected
	}
	m.LastChangeKey = memoryTableKey(database, schema, table)
	m.LastChanges = changes
	columns, err := changedColumns(data.details(), changes)
	if err != nil {
		return nil, err
	}
	if m.ChangeErr != nil {
		return nil, m.ChangeErr
	}
	for _, change := range changes {
		if versioned && !data.holds(change.Ref) {
			return nil, MutationBlocked{Message: rowChangedMessage}
		}
	}
	return columns, nil
}

func (t MemoryTable) holds(ref RowRef) bool {
	for i := range t.Rows {
		if memoryRowRef(i) == ref {
			return true
		}
	}
	return false
}

func (m *MemoryCatalog) InsertRow(_ context.Context, login ProjectLogin, schema, table string, values map[string]*string) ([]string, error) {
	return m.saveRows(login, schema, table, []RowChange{{Set: values}}, false)
}

func (m *MemoryCatalog) UpdateRows(_ context.Context, login ProjectLogin, schema, table string, changes []RowChange) ([]string, error) {
	return m.saveRows(login, schema, table, changes, true)
}

func (m *MemoryCatalog) DeleteRowVersions(_ context.Context, login ProjectLogin, schema, table string, refs []RowRef) (int64, error) {
	database := m.signIn(login)
	data, err := m.memoryTable(database, schema, table)
	if err != nil {
		return 0, err
	}
	if data.Extension {
		return 0, ErrProtected
	}
	m.LastDeleteRefs = refs
	if m.DeleteRowsErr != nil {
		return 0, m.DeleteRowsErr
	}
	for _, ref := range refs {
		if !data.holds(ref) {
			return 0, MutationBlocked{Message: rowsChangedMessage}
		}
	}
	return int64(len(refs)), nil
}

func (m *MemoryCatalog) TruncateTable(_ context.Context, login ProjectLogin, schema, table string) error {
	database := m.signIn(login)
	data, err := m.memoryTable(database, schema, table)
	if err != nil {
		return err
	}
	if data.Extension {
		return ErrProtected
	}
	m.LastTruncateTable = memoryTableKey(database, schema, table)
	return m.TruncateErr
}

func (m *MemoryCatalog) PrimaryKey(_ context.Context, database, schema, table string) ([]string, error) {
	if err := ValidateIdentifier(database); err != nil {
		return nil, err
	}
	if err := ValidateIdentifier(schema); err != nil {
		return nil, err
	}
	if err := ValidateIdentifier(table); err != nil {
		return nil, err
	}
	if catalogSchemaDenied(schema) {
		return nil, ErrNotFound
	}
	key := memoryTableKey(database, schema, table)
	m.LastPrimaryKeyKey = key
	if m.PrimaryKeyErr != nil {
		return nil, m.PrimaryKeyErr
	}
	if m.Err != nil {
		return nil, m.Err
	}
	data, ok := m.TableData[key]
	if !ok || len(data.Columns) == 0 {
		return nil, ErrNotFound
	}
	if data.PrimaryKey == nil {
		return []string{}, nil
	}
	return append([]string{}, data.PrimaryKey...), nil
}

func (m *MemoryCatalog) DeleteRows(_ context.Context, login ProjectLogin, schema, table, pkColumn string, values []any) (int64, error) {
	database := m.signIn(login)
	if err := ValidateIdentifier(database); err != nil {
		return 0, err
	}
	if err := ValidateIdentifier(schema); err != nil {
		return 0, err
	}
	if err := ValidateIdentifier(table); err != nil {
		return 0, err
	}
	if catalogSchemaDenied(schema) {
		return 0, ErrNotFound
	}
	if m.TableData[memoryTableKey(database, schema, table)].Extension {
		return 0, ErrProtected
	}
	m.DeleteRowsCalls++
	m.LastDeleteKey = memoryTableKey(database, schema, table)
	m.LastDeleteColumn = pkColumn
	m.LastDeleteValues = append([]any{}, values...)
	if m.DeleteRowsErr != nil {
		return 0, m.DeleteRowsErr
	}
	if m.Err != nil {
		return 0, m.Err
	}
	if m.DeletedCount != 0 {
		return m.DeletedCount, nil
	}
	return int64(len(values)), nil
}

func (m *MemoryCatalog) Truncate(_ context.Context, login ProjectLogin, tables []TableItem) error {
	database := m.signIn(login)
	if err := ValidateIdentifier(database); err != nil {
		return err
	}
	if _, err := formatTruncateSQL(tables); err != nil {
		return err
	}
	m.TruncateCalls++
	m.LastTruncateDB = database
	m.LastTruncateTables = append([]TableItem{}, tables...)
	if m.TruncateStarted != nil {
		select {
		case m.TruncateStarted <- struct{}{}:
		default:
		}
	}
	if m.TruncateHold != nil {
		<-m.TruncateHold
	}
	if m.TruncateErr != nil {
		return m.TruncateErr
	}
	if m.Err != nil {
		return m.Err
	}
	return nil
}

func (m *MemoryCatalog) ListConnectionGroups(context.Context) ([]ConnectionGroup, error) {
	if m.ConnectionsErr != nil {
		return nil, m.ConnectionsErr
	}
	if m.Err != nil {
		return nil, m.Err
	}
	out := make([]ConnectionGroup, len(m.Connections))
	copy(out, m.Connections)
	return out, nil
}

func (m *MemoryCatalog) EncryptedPassword(_ context.Context, role string) (string, error) {
	m.EncryptedPasswordCalls = append(m.EncryptedPasswordCalls, role)
	if m.CiphertextErr != nil {
		return "", m.CiphertextErr
	}
	token, ok := m.Ciphertexts[role]
	if !ok {
		return "", ErrNotFound
	}
	return token, nil
}

func (m *MemoryCatalog) SavedRoleNames(_ context.Context, roles []string) (map[string]struct{}, error) {
	if len(roles) == 0 {
		return map[string]struct{}{}, nil
	}
	if m.VaultErr != nil {
		return nil, m.VaultErr
	}
	want := make(map[string]struct{}, len(roles))
	for _, role := range roles {
		want[role] = struct{}{}
	}
	out := make(map[string]struct{})
	for _, role := range m.SavedRoles {
		if _, ok := want[role]; ok {
			out[role] = struct{}{}
		}
	}
	return out, nil
}

func (m *MemoryCatalog) RedisPasswordSaved(_ context.Context, username string) (bool, error) {
	_, saved := m.RedisPasswords[username]
	return saved, m.VaultErr
}

func (m *MemoryCatalog) EncryptedRedisPassword(_ context.Context, username string) (string, error) {
	if m.VaultErr != nil {
		return "", m.VaultErr
	}
	token, saved := m.RedisPasswords[username]
	if !saved {
		return "", ErrNotFound
	}
	return token, nil
}

func (m *MemoryCatalog) SaveRedisPassword(_ context.Context, username, encrypted string) error {
	if m.VaultErr != nil {
		return m.VaultErr
	}
	if m.RedisPasswords == nil {
		m.RedisPasswords = map[string]string{}
	}
	m.RedisPasswords[username] = encrypted
	return nil
}

func (m *MemoryCatalog) DeleteRedisPassword(_ context.Context, username string) error {
	if m.VaultErr != nil {
		return m.VaultErr
	}
	delete(m.RedisPasswords, username)
	return nil
}

func (m *MemoryCatalog) SystemIdentifier(_ context.Context) (string, error) {
	if m.SystemIdentifierErr != nil {
		return "", m.SystemIdentifierErr
	}
	if m.SystemIdentifierValue != "" {
		return m.SystemIdentifierValue, nil
	}
	return "", ErrUnavailable
}

func (m *MemoryCatalog) DatabaseExists(_ context.Context, name string) (bool, error) {
	if m.ExistsErr != nil {
		return false, m.ExistsErr
	}
	if m.Err != nil {
		return false, m.Err
	}
	for _, row := range m.Rows {
		if row.Name == name {
			return true, nil
		}
	}
	for _, created := range m.CreatedDatabases {
		if created == name {
			return true, nil
		}
	}
	return false, nil
}

func (m *MemoryCatalog) RoleExists(_ context.Context, name string) (bool, error) {
	if m.ExistsErr != nil {
		return false, m.ExistsErr
	}
	if m.Err != nil {
		return false, m.Err
	}
	for _, role := range m.ExistingRoles {
		if role == name {
			return true, nil
		}
	}
	for _, role := range m.CreatedRoles {
		if role == name {
			return true, nil
		}
	}
	for _, row := range m.Rows {
		if row.Owner == name {
			return true, nil
		}
	}
	return false, nil
}

func (m *MemoryCatalog) DatabaseOwner(_ context.Context, name string) (string, bool, error) {
	if m.ExistsErr != nil {
		return "", false, m.ExistsErr
	}
	for _, row := range m.Rows {
		if row.Name == name {
			return row.Owner, true, nil
		}
	}
	return "", false, nil
}

func (m *MemoryCatalog) RoleMarker(ctx context.Context, name string) (string, bool, error) {
	if m.RoleMarkerErr != nil {
		return "", false, m.RoleMarkerErr
	}
	exists, err := m.RoleExists(ctx, name)
	if err != nil || !exists {
		return "", false, err
	}
	return m.RoleMarkers[name], true, nil
}

func (m *MemoryCatalog) RoleUnused(_ context.Context, name, _ string) (bool, error) {
	for _, row := range m.Rows {
		if row.Owner == name {
			return false, nil
		}
	}
	return !m.RoleInUse, nil
}

func (m *MemoryCatalog) CreateRole(_ context.Context, owner, password, encrypted, marker string) error {
	sql, err := formatCreateRole(owner, password)
	if err != nil {
		return err
	}
	m.LastCreateRoleSQL = sql
	m.CreateRoleCalls++
	if m.CreateRoleErr != nil {
		return m.CreateRoleErr
	}
	m.CreatedRoles = append(m.CreatedRoles, owner)
	if m.RoleMarkers == nil {
		m.RoleMarkers = map[string]string{}
	}
	m.RoleMarkers[owner] = marker
	m.saveCredential(owner, encrypted)
	if m.CreateRoleLost {
		return errOutcomeUnknown
	}
	return nil
}

func (m *MemoryCatalog) GrantSetRole(_ context.Context, owner, admin string) error {
	sql, err := formatGrantSetRole(owner, admin)
	if err != nil {
		return err
	}
	m.LastGrantSQL = sql
	m.GrantCalls++
	if m.GrantSetRoleErr != nil {
		return m.GrantSetRoleErr
	}
	return nil
}

func (m *MemoryCatalog) CreateDatabase(_ context.Context, database, owner string) error {
	m.CreateDatabaseCalls++
	if m.CreateDatabaseErr != nil {
		return m.CreateDatabaseErr
	}
	m.CreatedDatabases = append(m.CreatedDatabases, database)
	m.Rows = append(m.Rows, CatalogRow{Name: database, Owner: owner, AllowConn: true})
	if m.CreateDatabaseLost {
		return errOutcomeUnknown
	}
	return nil
}

func (m *MemoryCatalog) LockConnect(_ context.Context, database, owner string) error {
	m.LockConnectCalls++
	if m.LockConnectErr != nil {
		return m.LockConnectErr
	}
	m.HalfMade = slices.DeleteFunc(m.HalfMade, func(half ProjectDatabase) bool {
		return half == ProjectDatabase{Database: database, Owner: owner}
	})
	return nil
}

func (m *MemoryCatalog) HalfMadeDatabases(context.Context) ([]ProjectDatabase, error) {
	return slices.Clone(m.HalfMade), m.Err
}

func (m *MemoryCatalog) TryPassword(_ context.Context, login ProjectLogin) error {
	if m.TryPasswordErr != nil {
		return m.TryPasswordErr
	}
	if m.Password != "" && m.Password != login.Password {
		return errPasswordRefused
	}
	return nil
}

func (m *MemoryCatalog) saveCredential(role, encrypted string) {
	m.InsertedVault = append(m.InsertedVault, role)
	m.SavedRoles = append(m.SavedRoles, role)
	if m.Ciphertexts == nil {
		m.Ciphertexts = map[string]string{}
	}
	m.Ciphertexts[role] = encrypted
}

func (m *MemoryCatalog) ChangeRolePassword(_ context.Context, owner, password, encrypted string) error {
	sql, err := formatAlterRolePassword(owner, password)
	if err != nil {
		return err
	}
	m.LastAlterRoleSQL = sql
	m.AlterRolePasswordCalls++
	if m.AlterStarted != nil {
		select {
		case m.AlterStarted <- struct{}{}:
		default:
		}
	}
	if m.AlterHold != nil {
		<-m.AlterHold
	}
	if m.AlterRolePasswordErr != nil {
		return m.AlterRolePasswordErr
	}
	m.saveCredential(owner, encrypted)
	if m.AlterRolePasswordLost {
		return errOutcomeUnknown
	}
	return nil
}

func (m *MemoryCatalog) DeleteCredential(_ context.Context, role string) error {
	m.DeleteCredentialCalls++
	m.DeletedVault = append(m.DeletedVault, role)
	if m.DeleteCredentialErr != nil {
		return m.DeleteCredentialErr
	}
	m.SavedRoles = withoutString(m.SavedRoles, role)
	return nil
}

func (m *MemoryCatalog) TerminateAndDropDatabase(_ context.Context, database string) error {
	m.DropDatabaseCalls++
	m.DroppedDatabases = append(m.DroppedDatabases, database)
	filtered := m.Rows[:0]
	for _, row := range m.Rows {
		if row.Name != database {
			filtered = append(filtered, row)
		}
	}
	m.Rows = filtered
	return nil
}

func (m *MemoryCatalog) DropDatabase(_ context.Context, database string) error {
	sql, err := formatOperatorDropDatabase(database)
	if err != nil {
		return err
	}
	m.LastDropSQL = sql
	m.LastDropName = database
	m.DropCalls++
	if m.DropStarted != nil {
		select {
		case m.DropStarted <- struct{}{}:
		default:
		}
	}
	if m.DropHold != nil {
		<-m.DropHold
	}
	if m.DropErr != nil {
		return m.DropErr
	}
	filtered := m.Rows[:0]
	for _, row := range m.Rows {
		if row.Name != database {
			filtered = append(filtered, row)
		}
	}
	m.Rows = filtered
	return nil
}

func (m *MemoryCatalog) OwnedDatabaseCount(context.Context, string) (int, error) {
	if m.OwnedCountErr != nil {
		return 0, m.OwnedCountErr
	}
	if len(m.CreatedDatabases) > 0 && m.DropDatabaseCalls == 0 {
		return len(m.CreatedDatabases), nil
	}
	return m.OwnedCount, nil
}

func (m *MemoryCatalog) DropRole(_ context.Context, owner string) error {
	m.DropRoleCalls++
	m.DroppedRoles = append(m.DroppedRoles, owner)
	if m.DropRoleErr != nil {
		return m.DropRoleErr
	}
	m.CreatedRoles = withoutString(m.CreatedRoles, owner)
	m.ExistingRoles = withoutString(m.ExistingRoles, owner)
	delete(m.RoleMarkers, owner)
	return nil
}

func withoutString(values []string, drop string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value != drop {
			out = append(out, value)
		}
	}
	return out
}

func (m *MemoryCatalog) OwnershipSnapshot(_ context.Context, name string) (OwnershipSnapshot, error) {
	m.SnapshotCalls++
	m.LastSnapshotName = name
	if m.SnapshotErr != nil {
		return OwnershipSnapshot{}, m.SnapshotErr
	}
	if len(m.SnapshotSeq) > 0 {
		i := m.snapshotN
		if i >= len(m.SnapshotSeq) {
			i = len(m.SnapshotSeq) - 1
		}
		m.snapshotN++
		return m.SnapshotSeq[i], nil
	}
	row, err := m.Lookup(context.Background(), name)
	if err != nil {
		return OwnershipSnapshot{}, err
	}
	return OwnershipSnapshot{Owner: row.Owner}, nil
}

func (m *MemoryCatalog) TerminateSessions(_ context.Context, database string) error {
	m.TerminateCalls++
	m.LastTerminateName = database
	m.TerminatedDatabases = append(m.TerminatedDatabases, database)
	if m.TerminateErr != nil {
		return m.TerminateErr
	}
	return nil
}

func (m *MemoryCatalog) CreateDatabaseTemplate(_ context.Context, database, source, owner string) error {
	sql, err := formatCreateDatabaseTemplate(database, source, owner)
	if err != nil {
		return err
	}
	m.LastCreateDatabaseTemplateSQL = sql
	m.CreateDatabaseTemplateCalls++
	if m.TemplateStarted != nil {
		select {
		case m.TemplateStarted <- struct{}{}:
		default:
		}
	}
	if m.TemplateHold != nil {
		<-m.TemplateHold
	}
	if m.CreateDatabaseTemplateErr != nil {
		return m.CreateDatabaseTemplateErr
	}
	m.CreatedDatabases = append(m.CreatedDatabases, database)
	m.Rows = append(m.Rows, CatalogRow{Name: database, Owner: owner, AllowConn: true, OwnerCanLogin: true})
	if m.CreateDatabaseLost {
		return errOutcomeUnknown
	}
	return nil
}

func (m *MemoryCatalog) TransferCloneOwnership(_ context.Context, database, newOwner, _ string, skipOwner func(string) bool) error {
	m.TransferCalls++
	m.LastTransferDB = database
	m.LastTransferOwner = newOwner
	if skipOwner != nil {
		for _, row := range m.Rows {
			if row.Name == database {
				continue
			}
			if skipOwner(row.Owner) {
				m.SkippedTransferOwners = append(m.SkippedTransferOwners, row.Owner)
			}
		}
	}
	if m.TransferErr != nil {
		return m.TransferErr
	}
	return nil
}
