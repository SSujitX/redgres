package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/SSujitX/redgres/internal/changes"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/go-chi/chi/v5"
)

// Handler bounds plus the detached work that may follow them (outcome checks,
// compensation, vault save, post-drop cleanup) stay below 90 seconds, inside the
// response budget of longRequest.
const postgresCreateTimeout = 45 * time.Second
const postgresRotateTimeout = 45 * time.Second
const postgresRowsDeleteTimeout = 75 * time.Second

// The duplicate POST only validates and enqueues. It is not a long request, so
// it must answer before the ordinary 30 second write timeout.
const postgresDuplicateTimeout = 20 * time.Second
const postgresRowsDeleteOffMessage = "Row delete is turned off."
const postgresRowsDeleteConfirmMessage = "Type the exact table name to confirm deletion"
const postgresRowsDeletePKValuesMessage = "Select between 1 and 500 primary key values."
const postgresRotateConfirmMessage = "Type the database name exactly to confirm rotation"
const postgresRotateInProgressMessage = "A password rotation is already in progress for this role."
const postgresRotateVaultUnsyncedMessage = "The PostgreSQL password was changed but the vault could not be saved. Rotate again."
const postgresDuplicateInProgressMessage = "A database duplicate is already in progress."
const postgresDuplicateIsolationMessage = "The source database ownership or CONNECT ACL changed during duplicate. The clone was rolled back."
const postgresDuplicateSameNameMessage = "The copy must use a new database name."
const postgresTruncateTimeout = 75 * time.Second
const postgresTruncateOffMessage = "Emptying tables is turned off."
const postgresTruncateConfirmMessage = "Type the exact database name to confirm"
const postgresTruncateInProgressMessage = "The tables are already being emptied."
const postgresTruncateTableListMessage = "This database has more tables than Redgres can list, so it cannot empty them all at once."
const postgresDropTimeout = 50 * time.Second

// postgresBackupVerifyTimeout leaves time inside postgresDropTimeout to re-read
// the target and end its sessions after the artifact was hashed.
const postgresBackupVerifyTimeout = 45 * time.Second
const postgresDropOffMessage = "Deleting databases is turned off."
const postgresDropConfirmMessage = "Type the exact database name to confirm"
const postgresDropInProgressMessage = "The database is already being deleted."
const postgresDropUnfinishedMessage = "PostgreSQL is still deleting this database and will finish on its own. It cannot be stopped any more. Refresh the list in a few minutes."
const postgresDropRoleFailedMessage = "The database was deleted, but its user could not be removed."
const postgresDropVaultFailedMessage = "The database and its user were deleted, but the saved password could not be removed."

type postgresListBody struct {
	postgresadmin.ListResult
	RequestID string `json:"request_id"`
}

type postgresDetailsBody struct {
	Database  postgresadmin.DatabaseDetails `json:"database"`
	RequestID string                        `json:"request_id"`
}

// doesNotWait says that the caller takes what is known now and asks again, instead of waiting
// until every database is measured or asked. The console does, and a key only when it says so.
func doesNotWait(r *http.Request) bool {
	if wait := r.URL.Query().Get("wait"); wait != "" {
		return wait == "false"
	}
	_, byKey := keyFrom(r)
	return !byKey
}

func (s *Server) handlePostgresDatabases(w http.ResponseWriter, r *http.Request) {
	if s.postgres == nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	list := s.postgres.List
	if doesNotWait(r) {
		list = s.postgres.ListReady
	}
	result, err := list(r.Context())
	if err != nil {
		s.writePostgresError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, postgresListBody{ListResult: result, RequestID: requestID(r)})
}

type postgresCreateRequest struct {
	Database string `json:"database" jsonschema:"Name of the new database: letters, digits and underscores"`
	Owner    string `json:"owner" jsonschema:"Name of the new role that owns it"`
}

func (s *Server) handlePostgresDatabasesCreate(w http.ResponseWriter, r *http.Request) {
	var body postgresCreateRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	fields := map[string]string{}
	if err := postgresadmin.ValidateIdentifier(body.Database); err != nil {
		fields["database"] = "invalid"
	}
	if err := postgresadmin.ValidateIdentifier(body.Owner); err != nil {
		fields["owner"] = "invalid"
	}
	if len(fields) > 0 {
		msg := "Invalid database name"
		if _, ok := fields["database"]; !ok {
			msg = "Invalid role name."
		}
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, msg, fields)
		return
	}
	policy := postgresadmin.NewPolicy(s.liveConfig())
	if policy.DatabaseDenied(body.Database) || policy.OwnerDenied(body.Owner) {
		s.writeError(w, r, http.StatusForbidden, CodeProtectedResource, "This PostgreSQL name is protected")
		return
	}
	actor := actorFrom(r)
	meta := map[string]any{"database": body.Database, "owner": body.Owner}
	if s.postgres == nil {
		_ = s.audit.Record(actor, "postgres.database.create", body.Database, "failure", requestID(r), requestClientIP(r), meta)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), postgresCreateTimeout)
	defer cancel()
	created, err := s.postgres.Create(ctx, body.Database, body.Owner)
	if err != nil {
		s.writePostgresError(w, r, err)
		return
	}
	cred := postgresRevealCredential{
		Username: created.Owner,
		Password: created.Password,
		OneTime:  false,
		URLs:     s.postgresPlace(r.Context()).urls(created.Owner, created.Password, created.Database),
	}
	if err := s.audit.Record(actor, "postgres.database.create", created.Database, "success", requestID(r), requestClientIP(r), map[string]any{"database": created.Database, "owner": created.Owner}); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	s.writeJSON(w, r, http.StatusCreated, postgresRevealResponse{
		Resource:   postgresRevealResource{Type: "postgres_database", Name: created.Database},
		Credential: cred,
		RequestID:  requestID(r),
	})
}

func (s *Server) handlePostgresDatabase(w http.ResponseWriter, r *http.Request) {
	name, err := decodePathIdentifier(chi.URLParam(r, "db"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid database name")
		return
	}
	if s.postgres == nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	details, err := s.postgres.Details(r.Context(), name)
	if err != nil {
		s.writePostgresError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, postgresDetailsBody{Database: details, RequestID: requestID(r)})
}

type postgresConnectionBody struct {
	postgresadmin.Connection
	MaskedDirectURL string `json:"masked_direct_url,omitempty"`
	MaskedPooledURL string `json:"masked_pooled_url,omitempty"`
	Reach           reach  `json:"reach,omitempty"`
	RequestID       string `json:"request_id"`
}

func (s *Server) handlePostgresConnection(w http.ResponseWriter, r *http.Request) {
	name, err := decodePathIdentifier(chi.URLParam(r, "db"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid database name")
		return
	}
	if s.postgres == nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	conn, err := s.postgres.Connection(r.Context(), name)
	if err != nil {
		s.writePostgresError(w, r, err)
		return
	}
	body := postgresConnectionBody{Connection: conn, RequestID: requestID(r)}
	if conn.SavedCredential.Status == "present" {
		place := s.postgresPlace(r.Context())
		body.Reach = place.reach
		body.MaskedDirectURL, _ = postgresadmin.MaskedProjectConnectionURL(place.host, place.direct, conn.Owner, conn.Database)
		if place.pooled != "" {
			body.MaskedPooledURL, _ = postgresadmin.MaskedProjectConnectionURL(place.host, place.pooled, conn.Owner, conn.Database)
		}
	}
	s.writeJSON(w, r, http.StatusOK, body)
}

type postgresRevealResource struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

type postgresRevealURLs struct {
	Direct string `json:"direct,omitempty"`
	Pooled string `json:"pooled,omitempty"`
	Reach  reach  `json:"reach" jsonschema:"server when the addresses work for programs on this server only, network when other computers can use them"`
}

type postgresRevealCredential struct {
	Username string              `json:"username"`
	Password string              `json:"password"`
	OneTime  bool                `json:"one_time"`
	URLs     *postgresRevealURLs `json:"urls,omitempty"`
}

type postgresRevealResponse struct {
	Resource   postgresRevealResource   `json:"resource"`
	Credential postgresRevealCredential `json:"credential"`
	RequestID  string                   `json:"request_id"`
}

func (s *Server) handlePostgresConnectionReveal(w http.ResponseWriter, r *http.Request) {
	name, err := decodePathIdentifier(chi.URLParam(r, "db"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid database name")
		return
	}
	if s.postgres == nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	revealed, err := s.postgres.Reveal(r.Context(), name)
	if err != nil {
		s.writePostgresError(w, r, err)
		return
	}
	cred := postgresRevealCredential{
		Username: revealed.Owner,
		Password: revealed.Password,
		OneTime:  false,
		URLs:     s.postgresPlace(r.Context()).urls(revealed.Owner, revealed.Password, revealed.Database),
	}
	actor := actorFrom(r)
	meta := map[string]any{"database": revealed.Database, "owner": revealed.Owner}
	if err := s.audit.Record(actor, "postgres.credential.reveal", revealed.Database, "success", requestID(r), requestClientIP(r), meta); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	s.writeJSON(w, r, http.StatusOK, postgresRevealResponse{
		Resource:   postgresRevealResource{Type: "postgres_database", Name: revealed.Database},
		Credential: cred,
		RequestID:  requestID(r),
	})
}

type postgresRotateRequest struct {
	Confirmation string `json:"confirmation" jsonschema:"The name of the database again, to confirm"`
}

func (s *Server) handlePostgresCredentialsRotate(w http.ResponseWriter, r *http.Request) {
	name, err := decodePathIdentifier(chi.URLParam(r, "db"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid database name")
		return
	}
	var body postgresRotateRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if body.Confirmation != name {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, postgresRotateConfirmMessage, map[string]string{"confirmation": "invalid"})
		return
	}
	actor := actorFrom(r)
	meta := map[string]any{"database": name}
	if s.postgres == nil {
		_ = s.audit.Record(actor, "postgres.credential.rotate", name, "failure", requestID(r), requestClientIP(r), meta)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), postgresRotateTimeout)
	defer cancel()
	rotated, err := s.postgres.Rotate(ctx, name)
	if err != nil {
		var unsynced postgresadmin.VaultUnsynced
		if errors.As(err, &unsynced) {
			_ = s.audit.Record(actor, "postgres.credential.rotate", unsynced.Database, "failure", requestID(r), requestClientIP(r), map[string]any{"database": unsynced.Database, "owner": unsynced.Owner})
		}
		s.writePostgresError(w, r, err)
		return
	}
	cred := postgresRevealCredential{
		Username: rotated.Owner,
		Password: rotated.Password,
		OneTime:  false,
		URLs:     s.postgresPlace(r.Context()).urls(rotated.Owner, rotated.Password, rotated.Database),
	}
	if err := s.audit.Record(actor, "postgres.credential.rotate", rotated.Database, "success", requestID(r), requestClientIP(r), map[string]any{"database": rotated.Database, "owner": rotated.Owner}); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	s.writeJSON(w, r, http.StatusOK, postgresRevealResponse{
		Resource:   postgresRevealResource{Type: "postgres_database", Name: rotated.Database},
		Credential: cred,
		RequestID:  requestID(r),
	})
}

const postgresLimitTimeout = 20 * time.Second

type postgresConnectionLimitRequest struct {
	ConnectionLimit numberOrNull `json:"connection_limit" jsonschema:"From 2 to 500, or null for no limit"`
}

// numberOrNull knows a null that was sent from a field that is missing: one removes the
// limit, the other is a mistake.
type numberOrNull struct {
	sent  bool
	value *int
}

func (n *numberOrNull) UnmarshalJSON(raw []byte) error {
	n.sent = true
	return json.Unmarshal(raw, &n.value)
}

type postgresConnectionLimitResponse struct {
	Database        string `json:"database"`
	Owner           string `json:"owner"`
	ConnectionLimit *int   `json:"connection_limit"`
	RequestID       string `json:"request_id"`
}

func (s *Server) handlePostgresConnectionLimit(w http.ResponseWriter, r *http.Request) {
	name, err := decodePathIdentifier(chi.URLParam(r, "db"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid database name")
		return
	}
	var body postgresConnectionLimitRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if !body.ConnectionLimit.sent {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Send connection_limit: a number, or null for no limit.", map[string]string{"connection_limit": "required"})
		return
	}
	limit := body.ConnectionLimit.value
	answer := postgresConnectionLimitResponse{Database: name, ConnectionLimit: limit, RequestID: requestID(r)}
	meta := map[string]any{"database": name, "limit": "none"}
	if limit != nil {
		meta["limit"] = *limit
	}
	if s.changeTable(w, r, "postgres.role.limit", name, meta, postgresLimitTimeout, func(ctx context.Context) (map[string]any, error) {
		var err error
		answer.Owner, err = s.postgres.SetConnectionLimit(ctx, name, limit)
		return map[string]any{"owner": answer.Owner}, err
	}) {
		s.writeJSON(w, r, http.StatusOK, answer)
	}
}

type postgresTablesBody struct {
	postgresadmin.TableListResult
	RequestID string `json:"request_id"`
}

func (s *Server) handlePostgresTables(w http.ResponseWriter, r *http.Request) {
	name, err := decodePathIdentifier(chi.URLParam(r, "db"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid database name")
		return
	}
	if s.postgres == nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	result, err := s.postgres.Tables(r.Context(), name)
	if err != nil {
		s.writePostgresError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, postgresTablesBody{TableListResult: result, RequestID: requestID(r)})
}

type postgresSecurityBody struct {
	postgresadmin.SecurityOverview
	RequestID string `json:"request_id"`
}

type postgresPrimaryKeyBody struct {
	PrimaryKey []string `json:"primary_key"`
	RequestID  string   `json:"request_id"`
}

func (s *Server) handlePostgresPrimaryKey(w http.ResponseWriter, r *http.Request) {
	database, schema, table, ok := s.tablePath(w, r)
	if !ok {
		return
	}
	if s.postgres == nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	cols, err := s.postgres.PrimaryKey(r.Context(), database, schema, table)
	if err != nil {
		s.writePostgresError(w, r, err)
		return
	}
	if cols == nil {
		cols = []string{}
	}
	s.writeJSON(w, r, http.StatusOK, postgresPrimaryKeyBody{PrimaryKey: cols, RequestID: requestID(r)})
}

type postgresRowsDeleteRequest struct {
	TableConfirmation string        `json:"table_confirmation" jsonschema:"The name of the table again, to confirm"`
	OwnerPassword     string        `json:"owner_password"`
	PrimaryKeyValues  []rowKeyValue `json:"primary_key_values,omitempty" jsonschema:"Values of a primary key of one column, 1 to 500. Send either this or refs"`
	Refs              []string      `json:"refs,omitempty" jsonschema:"References from the answer that listed the rows, 1 to 500. A row that changed since then is not deleted"`
}

// rowKeyValue keeps a JSON scalar as its exact text. Decoding numbers to
// float64 would round large keys and address another row.
type rowKeyValue struct {
	text  string
	valid bool
}

func (v *rowKeyValue) UnmarshalJSON(raw []byte) error {
	*v = rowKeyValue{}
	switch raw[0] {
	case '"':
		if err := json.Unmarshal(raw, &v.text); err != nil {
			return err
		}
	case 'n', '{', '[':
		return nil
	default: // number, true, false
		v.text = string(raw)
	}
	v.valid = true
	return nil
}

type postgresRowsDeleteResponse struct {
	Deleted   int64  `json:"deleted"`
	RequestID string `json:"request_id"`
}

func (s *Server) handlePostgresRowsDelete(w http.ResponseWriter, r *http.Request) {
	if !s.changeAllowed(changes.RowDelete) {
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, postgresRowsDeleteOffMessage)
		return
	}
	database, schema, table, ok := s.tablePath(w, r)
	if !ok {
		return
	}
	var body postgresRowsDeleteRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if body.TableConfirmation != table {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, postgresRowsDeleteConfirmMessage, map[string]string{"table_confirmation": "invalid"})
		return
	}
	if body.Refs != nil && body.PrimaryKeyValues != nil {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, postgresRowsDeleteOneKindMessage, map[string]string{"refs": "invalid"})
		return
	}
	var remove func(ctx context.Context) (int64, error)
	if body.Refs != nil {
		refs, ok := parseRowRefs(body.Refs, postgresadmin.MaxRowDeleteValues)
		if !ok {
			s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, postgresRowsDeleteRefsMessage, map[string]string{"refs": "invalid"})
			return
		}
		remove = func(ctx context.Context) (int64, error) {
			return s.postgres.DeleteRowVersions(ctx, database, schema, table, refs)
		}
	} else {
		keys, ok := rowDeleteKeys(body.PrimaryKeyValues)
		if !ok {
			s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, postgresRowsDeletePKValuesMessage, map[string]string{"primary_key_values": "invalid"})
			return
		}
		remove = func(ctx context.Context) (int64, error) {
			return s.postgres.DeleteRows(ctx, database, schema, table, keys)
		}
	}
	meta := postgresTableMeta(database, schema, table)
	if !s.reauthenticate(w, r, body.OwnerPassword, "postgres.rows.delete", database, meta) {
		return
	}
	var deleted int64
	if s.changeTable(w, r, "postgres.rows.delete", database, meta, postgresRowsDeleteTimeout, func(ctx context.Context) (map[string]any, error) {
		var err error
		deleted, err = remove(ctx)
		return map[string]any{"deleted": deleted}, err
	}) {
		s.writeJSON(w, r, http.StatusOK, postgresRowsDeleteResponse{Deleted: deleted, RequestID: requestID(r)})
	}
}

type postgresTruncateRequest struct {
	DatabaseConfirmation string `json:"database_confirmation" jsonschema:"The name of the database again, to confirm"`
	OwnerPassword        string `json:"owner_password"`
}

type postgresTruncateResponse struct {
	Truncated   int      `json:"truncated"`
	Failed      []string `json:"failed"`
	TotalTables int      `json:"total_tables"`
	RequestID   string   `json:"request_id"`
}

func (s *Server) handlePostgresDatabaseTruncate(w http.ResponseWriter, r *http.Request) {
	if !s.changeAllowed(changes.Truncate) {
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, postgresTruncateOffMessage)
		return
	}
	database, err := decodePathIdentifier(chi.URLParam(r, "db"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid database name")
		return
	}
	var body postgresTruncateRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if body.DatabaseConfirmation != database {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, postgresTruncateConfirmMessage, map[string]string{"database_confirmation": "invalid"})
		return
	}
	actor := actorFrom(r)
	meta := map[string]any{"database": database}
	if !s.reauthenticate(w, r, body.OwnerPassword, "postgres.database.truncate", database, meta) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), postgresTruncateTimeout)
	defer cancel()
	if s.postgres == nil {
		_ = s.audit.Record(actor, "postgres.database.truncate", database, "failure", requestID(r), requestClientIP(r), meta)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	result, err := s.postgres.Truncate(ctx, database)
	if err != nil {
		_ = s.audit.Record(actor, "postgres.database.truncate", database, "failure", requestID(r), requestClientIP(r), meta)
		s.writePostgresError(w, r, err)
		return
	}
	failed := result.Failed
	if failed == nil {
		failed = []string{}
	}
	successMeta := map[string]any{"database": database, "truncated": result.Truncated, "total_tables": result.TotalTables}
	if err := s.audit.Record(actor, "postgres.database.truncate", database, "success", requestID(r), requestClientIP(r), successMeta); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	s.writeJSON(w, r, http.StatusOK, postgresTruncateResponse{
		Truncated:   result.Truncated,
		Failed:      failed,
		TotalTables: result.TotalTables,
		RequestID:   requestID(r),
	})
}

// rowDeleteKeys returns the keys as text, which PostgreSQL parses with the type
// of the key column.
func rowDeleteKeys(values []rowKeyValue) ([]any, bool) {
	if len(values) < 1 || len(values) > postgresadmin.MaxRowDeleteValues {
		return nil, false
	}
	keys := make([]any, 0, len(values))
	for _, value := range values {
		if !value.valid {
			return nil, false
		}
		keys = append(keys, value.text)
	}
	return keys, true
}

func (s *Server) handlePostgresSecurity(w http.ResponseWriter, r *http.Request) {
	if s.postgres == nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	result, err := s.postgres.SecurityOverview(r.Context())
	if err != nil {
		s.writePostgresError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, postgresSecurityBody{SecurityOverview: result, RequestID: requestID(r)})
}

func parseOptionalInt(raw string, fallback int) (int, bool) {
	if raw == "" {
		return fallback, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	return value, true
}

func decodePathIdentifier(raw string) (string, error) {
	name, err := url.PathUnescape(raw)
	if err != nil {
		return "", postgresadmin.ErrInvalidIdentifier
	}
	if err := postgresadmin.ValidateIdentifier(name); err != nil {
		return "", err
	}
	return name, nil
}

func (s *Server) writePostgresError(w http.ResponseWriter, r *http.Request, err error) {
	var dropInProgress postgresadmin.DropInProgress
	if errors.As(err, &dropInProgress) {
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, postgresDropInProgressMessage)
		return
	}
	var truncateInProgress postgresadmin.TruncateInProgress
	if errors.As(err, &truncateInProgress) {
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, postgresTruncateInProgressMessage)
		return
	}
	var mutationInProgress postgresadmin.MutationInProgress
	if errors.As(err, &mutationInProgress) {
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, mutationInProgress.Error())
		return
	}
	var blocked postgresadmin.MutationBlocked
	if errors.As(err, &blocked) {
		s.writeError(w, r, http.StatusConflict, CodeConflict, blocked.Error())
		return
	}
	var login postgresadmin.LoginRefused
	if errors.As(err, &login) {
		s.writeError(w, r, http.StatusConflict, CodeConflict, login.Error())
		return
	}
	var foreign postgresadmin.NotManaged
	if errors.As(err, &foreign) {
		s.writeError(w, r, http.StatusConflict, CodeConflict, foreign.Error())
		return
	}
	var refusal postgresadmin.Unavailable
	if errors.As(err, &refusal) {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, refusal.Message)
		return
	}
	var roleDropFailed postgresadmin.RoleDropFailed
	if errors.As(err, &roleDropFailed) {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, postgresDropRoleFailedMessage)
		return
	}
	var vaultDeleteFailed postgresadmin.VaultDeleteFailed
	if errors.As(err, &vaultDeleteFailed) {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, postgresDropVaultFailedMessage)
		return
	}
	var tableListTruncated postgresadmin.TableListTruncated
	if errors.As(err, &tableListTruncated) {
		s.writeError(w, r, http.StatusConflict, CodeConflict, postgresTruncateTableListMessage)
		return
	}
	var duplicateInProgress postgresadmin.DuplicateInProgress
	if errors.As(err, &duplicateInProgress) {
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, postgresDuplicateInProgressMessage)
		return
	}
	var isolation postgresadmin.IsolationChanged
	if errors.As(err, &isolation) {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, postgresDuplicateIsolationMessage)
		return
	}
	var refused postgresadmin.RowRefusal
	if errors.As(err, &refused) {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, refused.Message, refused.Fields)
		return
	}
	var unknown postgresadmin.OutcomeUnknown
	if errors.As(err, &unknown) {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeOutcomeUnknown, unknown.Error())
		return
	}
	var tooSlow postgresadmin.ReadTooSlow
	if errors.As(err, &tooSlow) {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, tooSlow.Error())
		return
	}
	var field postgresadmin.FieldError
	if errors.As(err, &field) {
		key := field.Field
		if key == "" {
			key = "database"
		}
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, field.Error(), map[string]string{key: "invalid"})
		return
	}
	switch {
	case errors.Is(err, postgresadmin.ErrInvalidIdentifier):
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid database name")
	case errors.Is(err, postgresadmin.ErrProtected):
		s.writeError(w, r, http.StatusForbidden, CodeProtectedResource, "This PostgreSQL name is protected")
	case errors.Is(err, postgresadmin.ErrOperationInProgress):
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, postgresRotateInProgressMessage)
	case errors.Is(err, postgresadmin.ErrVaultUnsynced):
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, postgresRotateVaultUnsyncedMessage)
	case errors.Is(err, postgresadmin.ErrConflict):
		var conflict postgresadmin.Conflict
		if errors.As(err, &conflict) && conflict.Field != "" {
			s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, conflict.Error(), map[string]string{conflict.Field: "exists"})
			return
		}
		s.writeError(w, r, http.StatusConflict, CodeConflict, "Conflict")
	case errors.Is(err, postgresadmin.ErrNotFound):
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
	case errors.Is(err, postgresadmin.ErrUnavailable):
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
	default:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
	}
}
