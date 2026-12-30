package postgresadmin

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/operations"
	"github.com/SSujitX/redgres/internal/platform"
	"github.com/SSujitX/redgres/internal/secrets"
)

type Service struct {
	catalog  Catalog
	policy   Policy
	vaultKey string
	dropWait time.Duration
	// extensionWait is how long one database has to say which extensions it has.
	extensionWait time.Duration
	rooms         roomLook

	lockMu         sync.Mutex
	held           map[operations.ResourceLock]*heldResource
	operationLocks OperationLocks
}

func NewService(catalog Catalog, policy Policy) *Service {
	return NewServiceWithVaultKey(catalog, policy, "")
}

func NewServiceWithVaultKey(catalog Catalog, policy Policy, vaultKey string) *Service {
	return &Service{catalog: catalog, policy: policy, vaultKey: vaultKey, dropWait: DropWait, extensionWait: ExtensionWait}
}

func (s *Service) Ping(ctx context.Context) error {
	if s == nil || s.catalog == nil {
		return ErrNotConfigured
	}
	if err := s.catalog.Ping(ctx); err != nil {
		return mapCatalogError(err)
	}
	return nil
}

func (s *Service) PingPooled(ctx context.Context) error {
	if s == nil || s.catalog == nil {
		return ErrNotConfigured
	}
	if err := s.catalog.PingPooled(ctx); err != nil {
		return mapCatalogError(err)
	}
	return nil
}

// List returns the project databases with all their sizes.
func (s *Service) List(ctx context.Context) (ListResult, error) {
	return s.list(ctx, func(ctx context.Context, names []string) (map[string]DatabaseRoom, bool, error) {
		rooms, err := roomsOf(ctx, s.catalog, names)
		return rooms, false, err
	})
}

// ListReady does not wait until every database is measured. It gives the sizes that are
// known, and SizesPending says that more follow.
func (s *Service) ListReady(ctx context.Context) (ListResult, error) {
	return s.list(ctx, func(ctx context.Context, names []string) (map[string]DatabaseRoom, bool, error) {
		rooms, pending := s.rooms.ready(ctx, s.catalog, names)
		return rooms, pending, nil
	})
}

func (s *Service) list(ctx context.Context, measure func(context.Context, []string) (map[string]DatabaseRoom, bool, error)) (ListResult, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if s == nil || s.catalog == nil {
		return ListResult{}, ErrUnavailable
	}
	rows, err := s.catalog.List(ctx)
	if err != nil {
		return ListResult{}, mapCatalogError(err)
	}
	out, names := ListResult{Databases: make([]ListItem, 0, len(rows))}, make([]string, 0, len(rows))
	for _, row := range rows {
		if !s.policy.Manageable(row) {
			continue
		}
		if len(out.Databases) >= listCap {
			out.Truncated = true
			break
		}
		out.Databases = append(out.Databases, ListItem{
			Name:            row.Name,
			Owner:           row.Owner,
			ConnectionCount: row.ConnectionCount,
			Managed:         row.Managed(),
		})
		names = append(names, row.Name)
	}
	if len(names) == 0 {
		return out, nil
	}
	rooms, pending, err := measure(ctx, names)
	if err != nil {
		return ListResult{}, mapCatalogError(err)
	}
	for i := range out.Databases {
		if room, known := rooms[out.Databases[i].Name]; known {
			out.Databases[i].Size, out.Databases[i].SizeBytes = room.Pretty, &room.Bytes
		}
	}
	out.SizesPending = pending
	return out, nil
}

func (s *Service) Search(ctx context.Context, q string, limit int) (SearchResult, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if s == nil || s.catalog == nil {
		return SearchResult{}, ErrUnavailable
	}
	rows, _, err := s.catalog.Projects(ctx)
	if err != nil {
		return SearchResult{}, mapCatalogError(err)
	}
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		if s.policy.Manageable(row) {
			names = append(names, row.Name)
		}
	}
	best, more := platform.BestNames(names, q, limit)
	out := SearchResult{Hits: make([]SearchHit, 0, len(best)), Truncated: more}
	for _, name := range best {
		out.Hits = append(out.Hits, SearchHit{Name: name})
	}
	return out, nil
}

func (s *Service) Details(ctx context.Context, name string) (DatabaseDetails, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if err := ValidateIdentifier(name); err != nil {
		return DatabaseDetails{}, err
	}
	if s == nil || s.catalog == nil {
		return DatabaseDetails{}, ErrUnavailable
	}
	if s.policy.DatabaseDenied(name) {
		return DatabaseDetails{}, ErrNotFound
	}
	row, err := s.catalog.Lookup(ctx, name)
	if err != nil {
		return DatabaseDetails{}, mapCatalogError(err)
	}
	if !s.policy.Manageable(row) {
		return DatabaseDetails{}, ErrNotFound
	}
	facts, err := s.catalog.RoleFacts(ctx, row.Owner)
	if err != nil {
		return DatabaseDetails{}, mapCatalogError(err)
	}
	rooms, err := roomsOf(ctx, s.catalog, []string{row.Name})
	if err != nil {
		return DatabaseDetails{}, mapCatalogError(err)
	}
	room, size := rooms[row.Name], (*int64)(nil)
	if _, known := rooms[row.Name]; known {
		size = &room.Bytes
	}
	var limit *int
	if row.OwnerConnectionLimit >= 0 {
		limit = &row.OwnerConnectionLimit
	}
	return DatabaseDetails{
		Name:             row.Name,
		Owner:            row.Owner,
		Size:             room.Pretty,
		SizeBytes:        size,
		Managed:          row.Managed(),
		CanTakeOver:      !row.Managed() && facts.CanTakeOver,
		ConnectionLimit:  limit,
		OwnerConnections: facts.Connections,
		Collation:        row.Collation,
		CType:            row.CType,
		LocaleProvider:   row.LocaleProvider,
		Locale:           row.Locale,
		ConnectionCount:  row.ConnectionCount,
		Security: SecurityStatus{
			PublicCanConnect: row.PublicCanConnect,
			OwnerIsSuperuser: row.OwnerIsSuperuser,
			OwnerCanLogin:    row.OwnerCanLogin,
			OwnerCreatedb:    row.OwnerCreatedb,
			OwnerCreaterole:  row.OwnerCreaterole,
			OwnerReplication: row.OwnerReplication,
		},
		SavedCredential: s.savedCredential(ctx, row.Owner),
	}, nil
}

func (s *Service) Connection(ctx context.Context, name string) (Connection, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if err := ValidateIdentifier(name); err != nil {
		return Connection{}, err
	}
	if s == nil || s.catalog == nil {
		return Connection{}, ErrUnavailable
	}
	if s.policy.DatabaseDenied(name) {
		return Connection{}, ErrNotFound
	}
	row, err := s.catalog.Lookup(ctx, name)
	if err != nil {
		return Connection{}, mapCatalogError(err)
	}
	if !s.policy.Manageable(row) {
		return Connection{}, ErrNotFound
	}
	return Connection{
		Database:        row.Name,
		Owner:           row.Owner,
		SavedCredential: s.savedCredential(ctx, row.Owner),
	}, nil
}

// Reveal shows a password only while PostgreSQL takes it: somebody may have changed it by
// hand, and a backup can bring back a role and its saved password from two moments.
func (s *Service) Reveal(ctx context.Context, name string) (RevealedConnection, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if err := ValidateIdentifier(name); err != nil {
		return RevealedConnection{}, err
	}
	if s == nil || s.catalog == nil {
		return RevealedConnection{}, ErrUnavailable
	}
	if s.policy.DatabaseDenied(name) {
		return RevealedConnection{}, ErrNotFound
	}
	row, err := s.catalog.Lookup(ctx, name)
	if err != nil {
		return RevealedConnection{}, mapCatalogError(err)
	}
	if !s.policy.Manageable(row) {
		return RevealedConnection{}, ErrNotFound
	}
	if row.Owner == "" {
		return RevealedConnection{}, ErrNotFound
	}
	for refused := ""; ; {
		token, err := s.catalog.EncryptedPassword(ctx, row.Owner)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return RevealedConnection{}, ErrNotFound
			}
			return RevealedConnection{}, unavailable(err)
		}
		if token == refused {
			return RevealedConnection{}, passwordOutdated(row)
		}
		if s.vaultKey == "" {
			return RevealedConnection{}, ErrUnavailable
		}
		plain, err := secrets.Decrypt(s.vaultKey, token)
		if err != nil || len(plain) == 0 {
			return RevealedConnection{}, ErrUnavailable
		}
		login := ProjectLogin{Database: row.Name, Role: row.Owner, Password: string(plain)}
		err = s.catalog.TryPassword(ctx, login)
		if errors.Is(err, errPasswordEnded) {
			return RevealedConnection{}, passwordEnded(row.Owner)
		}
		if errors.Is(err, errPasswordRefused) {
			// A rotation may have ended since the vault was read, so look again.
			refused = token
			continue
		}
		return RevealedConnection{Database: row.Name, Owner: row.Owner, Password: login.Password, Unchecked: err != nil}, nil
	}
}

func (s *Service) Tables(ctx context.Context, name string) (TableListResult, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if err := ValidateIdentifier(name); err != nil {
		return TableListResult{}, err
	}
	if s == nil || s.catalog == nil {
		return TableListResult{}, ErrUnavailable
	}
	if s.policy.DatabaseDenied(name) {
		return TableListResult{}, ErrNotFound
	}
	row, err := s.catalog.Lookup(ctx, name)
	if err != nil {
		return TableListResult{}, mapCatalogError(err)
	}
	if !s.policy.Manageable(row) {
		return TableListResult{}, ErrNotFound
	}
	items, err := s.catalog.ListTables(ctx, row.Name)
	if err != nil {
		return TableListResult{}, mapCatalogError(err)
	}
	out := TableListResult{Tables: make([]TableItem, 0, len(items))}
	for _, item := range items {
		if len(out.Tables) >= listCap {
			out.Truncated = true
			break
		}
		out.Tables = append(out.Tables, item)
	}
	if len(out.Tables) > 0 {
		if err := s.catalog.TableSizes(ctx, row.Name, out.Tables); err != nil {
			return TableListResult{}, mapCatalogError(err)
		}
	}
	return out, nil
}

func (s *Service) Rows(ctx context.Context, database, schema, table string, query RowQuery) (RowPage, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	login, err := s.openProjectTable(ctx, database, schema, table)
	if err != nil {
		return RowPage{}, err
	}
	query.Limit, query.Offset = clampRowPage(query.Limit, query.Offset)
	page, err := s.catalog.ListRows(ctx, login, schema, table, query)
	if err != nil {
		return RowPage{}, mapCatalogError(err)
	}
	page.Offset = query.Offset
	page.Limit = query.Limit
	if page.Columns == nil {
		page.Columns = []string{}
	}
	if page.ColumnDetails == nil {
		page.ColumnDetails = []ColumnDetail{}
	}
	if page.Rows == nil {
		page.Rows, page.Refs, page.Cut = []map[string]any{}, []string{}, [][]string{}
	}
	return page, nil
}

func (s *Service) Row(ctx context.Context, database, schema, table string, ref RowRef) (RowDetail, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	login, err := s.openProjectTable(ctx, database, schema, table)
	if err != nil {
		return RowDetail{}, err
	}
	row, err := s.catalog.GetRow(ctx, login, schema, table, ref)
	if err != nil {
		return RowDetail{}, mapCatalogError(err)
	}
	return row, nil
}

func validateTablePath(database, schema, table string) error {
	for _, name := range []string{database, schema, table} {
		if err := ValidateIdentifier(name); err != nil {
			return err
		}
	}
	if catalogSchemaDenied(schema) {
		return ErrNotFound
	}
	return nil
}

// manageableTable checks the path and returns a database whose data Redgres
// may show and change.
func (s *Service) manageableTable(ctx context.Context, database, schema, table string) (CatalogRow, error) {
	if err := validateTablePath(database, schema, table); err != nil {
		return CatalogRow{}, err
	}
	if s == nil || s.catalog == nil {
		return CatalogRow{}, ErrUnavailable
	}
	if s.policy.DatabaseDenied(database) {
		return CatalogRow{}, ErrNotFound
	}
	row, err := s.catalog.Lookup(ctx, database)
	if err != nil {
		return CatalogRow{}, mapCatalogError(err)
	}
	if !s.policy.Manageable(row) {
		return CatalogRow{}, ErrNotFound
	}
	return row, nil
}

func (s *Service) openProjectTable(ctx context.Context, database, schema, table string) (ProjectLogin, error) {
	row, err := s.manageableTable(ctx, database, schema, table)
	if err != nil {
		return ProjectLogin{}, err
	}
	return s.projectLogin(ctx, row)
}

// lockTable holds the database for one change and then re-reads it, so that a
// drop or a rename in between cannot slip through.
func (s *Service) lockTable(ctx context.Context, by mutation, held resource, database, schema, table string) (ProjectLogin, func(), error) {
	if err := validateTablePath(database, schema, table); err != nil {
		return ProjectLogin{}, nil, err
	}
	if s == nil || s.catalog == nil {
		return ProjectLogin{}, nil, ErrUnavailable
	}
	if s.policy.DatabaseDenied(database) {
		return ProjectLogin{}, nil, ErrNotFound
	}
	unlock, err := s.lock(ctx, by, held)
	if err != nil {
		return ProjectLogin{}, nil, err
	}
	login, err := s.openProjectTable(ctx, database, schema, table)
	if err != nil {
		unlock()
		return ProjectLogin{}, nil, err
	}
	return login, unlock, nil
}

func (s *Service) InsertRow(ctx context.Context, database, schema, table string, values map[string]*string) ([]string, error) {
	login, unlock, err := s.lockTable(ctx, mutationRowEdit, sharedDatabaseResource(database), database, schema, table)
	if err != nil {
		return nil, err
	}
	defer unlock()
	columns, err := s.catalog.InsertRow(ctx, login, schema, table, values)
	if err != nil {
		return nil, mapCatalogError(err)
	}
	return columns, nil
}

func (s *Service) UpdateRows(ctx context.Context, database, schema, table string, changes []RowChange) ([]string, error) {
	login, unlock, err := s.lockTable(ctx, mutationRowEdit, sharedDatabaseResource(database), database, schema, table)
	if err != nil {
		return nil, err
	}
	defer unlock()
	columns, err := s.catalog.UpdateRows(ctx, login, schema, table, changes)
	if err != nil {
		return nil, mapCatalogError(err)
	}
	return columns, nil
}

func (s *Service) DeleteRowVersions(ctx context.Context, database, schema, table string, refs []RowRef) (int64, error) {
	login, unlock, err := s.lockTable(ctx, mutationRowDelete, sharedDatabaseResource(database), database, schema, table)
	if err != nil {
		return 0, err
	}
	defer unlock()
	deleted, err := s.catalog.DeleteRowVersions(ctx, login, schema, table, refs)
	if err != nil {
		return 0, mapCatalogError(err)
	}
	return deleted, nil
}

func (s *Service) TruncateTable(ctx context.Context, database, schema, table string) error {
	login, unlock, err := s.lockTable(ctx, mutationTruncate, databaseResource(database), database, schema, table)
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.catalog.TruncateTable(ctx, login, schema, table); err != nil {
		return mapCatalogError(err)
	}
	return nil
}

func (s *Service) PrimaryKey(ctx context.Context, database, schema, table string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	row, err := s.manageableTable(ctx, database, schema, table)
	if err != nil {
		return nil, err
	}
	cols, err := s.catalog.PrimaryKey(ctx, row.Name, schema, table)
	if err != nil {
		return nil, mapCatalogError(err)
	}
	if cols == nil {
		cols = []string{}
	}
	return cols, nil
}

func (s *Service) DeleteRows(ctx context.Context, database, schema, table string, values []any) (int64, error) {
	login, unlock, err := s.lockTable(ctx, mutationRowDelete, sharedDatabaseResource(database), database, schema, table)
	if err != nil {
		return 0, err
	}
	defer unlock()
	cols, err := s.catalog.PrimaryKey(ctx, login.Database, schema, table)
	if err != nil {
		return 0, mapCatalogError(err)
	}
	if len(cols) != 1 {
		return 0, FieldError{Field: "primary_key", Message: missingSingleColumnPKMessage}
	}
	deleted, err := s.catalog.DeleteRows(ctx, login, schema, table, cols[0], values)
	if err != nil {
		return 0, mapCatalogError(err)
	}
	return deleted, nil
}

func (s *Service) SecurityOverview(ctx context.Context) (SecurityOverview, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if s == nil || s.catalog == nil {
		return SecurityOverview{}, ErrUnavailable
	}
	rows, err := s.catalog.List(ctx)
	if err != nil {
		return SecurityOverview{}, mapCatalogError(err)
	}
	groups, err := s.catalog.ListConnectionGroups(ctx)
	if err != nil {
		return SecurityOverview{}, mapCatalogError(err)
	}
	databases := make([]SecurityDatabase, 0, len(rows))
	publicConnect := 0
	for _, row := range rows {
		protected := !s.policy.Manageable(row)
		if row.IsTemplate && protected {
			continue
		}
		// PostgreSQL's own database is open to every role on any server, so
		// only project databases count as something to look at.
		if row.PublicCanConnect && !protected {
			publicConnect++
		}
		databases = append(databases, SecurityDatabase{
			Name:              row.Name,
			Owner:             row.Owner,
			Protected:         protected,
			PublicCanConnect:  row.PublicCanConnect,
			OwnerIsSuperuser:  row.OwnerIsSuperuser,
			OwnerCanLogin:     row.OwnerCanLogin,
			OwnerCreatedb:     row.OwnerCreatedb,
			OwnerCreaterole:   row.OwnerCreaterole,
			OwnerReplication:  row.OwnerReplication,
			ActiveConnections: row.ConnectionCount,
			RotationEligible:  rotationEligible(row, protected),
		})
	}
	sort.Slice(databases, func(i, j int) bool { return databases[i].Name < databases[j].Name })

	connections := make([]ConnectionGroup, 0, len(groups))
	active := 0
	for _, group := range groups {
		group = displayConnectionGroup(group)
		active += group.Count
		connections = append(connections, group)
	}
	sort.Slice(connections, func(i, j int) bool {
		a, b := connections[i], connections[j]
		if a.Database != b.Database {
			return a.Database < b.Database
		}
		if a.User != b.User {
			return a.User < b.User
		}
		if a.Client != b.Client {
			return a.Client < b.Client
		}
		if a.Application != b.Application {
			return a.Application < b.Application
		}
		return a.State < b.State
	})

	out := SecurityOverview{
		Summary: SecuritySummary{
			DatabaseCount:         len(databases),
			PublicConnectCount:    publicConnect,
			ActiveConnectionCount: active,
			ConnectionGroupCount:  len(connections),
		},
		Databases:   databases,
		Connections: connections,
		Truncated:   len(databases) > listCap || len(connections) > listCap,
	}
	s.applyVaultExistence(ctx, &out)
	if len(out.Databases) > listCap {
		out.Databases = out.Databases[:listCap]
	}
	if len(out.Connections) > listCap {
		out.Connections = out.Connections[:listCap]
	}
	return out, nil
}

func (s *Service) savedCredential(ctx context.Context, owner string) SavedCredential {
	names, err := s.catalog.SavedRoleNames(ctx, []string{owner})
	if err != nil {
		return vaultUnavailable()
	}
	if _, ok := names[owner]; ok {
		return SavedCredential{Status: "present", Reason: ""}
	}
	return SavedCredential{Status: "missing", Reason: ""}
}

func (s *Service) applyVaultExistence(ctx context.Context, out *SecurityOverview) {
	owners := make([]string, 0, len(out.Databases))
	for _, db := range out.Databases {
		owners = append(owners, db.Owner)
	}
	names, err := s.catalog.SavedRoleNames(ctx, uniqueRoleNames(owners, listCap))
	if err != nil {
		out.SavedCredential = vaultUnavailable()
		return
	}
	out.SavedCredential = SavedCredential{Status: "ok", Reason: ""}
	missing := 0
	for _, db := range out.Databases {
		// Nobody saves a password for a protected database here.
		if _, ok := names[db.Owner]; !ok && !db.Protected {
			missing++
		}
	}
	out.Summary.MissingPasswordCount = &missing
}

func displayConnectionGroup(group ConnectionGroup) ConnectionGroup {
	if group.Database == "" {
		group.Database = "(none)"
	}
	if group.User == "" {
		group.User = "(unknown)"
	}
	if group.Client == "" {
		group.Client = "local"
	}
	if group.Application == "" {
		group.Application = "—"
	}
	if group.State == "" {
		group.State = "unknown"
	}
	return group
}

func clampRowPage(limit, offset int) (int, int) {
	if limit <= 0 || limit > listCap {
		limit = defaultRowLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func catalogSchemaDenied(schema string) bool {
	return schema == "pg_catalog" || schema == "information_schema"
}

func mapCatalogError(err error) error {
	var field FieldError
	var refused RowRefusal
	if errors.As(err, &field) || errors.As(err, &refused) {
		return err
	}
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidIdentifier) || errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNotConfigured) || errors.Is(err, ErrVaultUnavailable) || errors.Is(err, ErrProtected) || errors.Is(err, ErrConflict) || errors.Is(err, ErrOperationInProgress) {
		return err
	}
	return ErrUnavailable
}
