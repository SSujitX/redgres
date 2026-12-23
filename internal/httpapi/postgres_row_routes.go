package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SSujitX/redgres/internal/changes"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/go-chi/chi/v5"
)

const (
	postgresRowsEditTimeout = 75 * time.Second

	postgresRowsEditOffMessage          = "Row edit is turned off."
	postgresRowRefMessage               = "This row reference is not valid. Load the rows again."
	postgresRowValuesMessage            = "Send the values of the new row."
	postgresRowChangesMessage           = "Change between 1 and 100 rows, each of them once."
	postgresRowsDeleteRefsMessage       = "Select between 1 and 500 rows, each of them once."
	postgresRowsDeleteOneKindMessage    = "Send either refs or primary_key_values."
	postgresTableTruncateConfirmMessage = "Type the exact table name to confirm truncate"
	postgresChangeUnauditedMessage      = "The change was saved, but the audit log could not be written."
)

// tablePath reads the path of one table. It answers the request and returns
// false when a name is not valid.
func (s *Server) tablePath(w http.ResponseWriter, r *http.Request) (database, schema, table string, ok bool) {
	names := make([]string, 3)
	for i, part := range [3]struct{ param, message string }{
		{"db", "Invalid database name"},
		{"schema", "Invalid schema name"},
		{"table", "Invalid table name"},
	} {
		name, err := decodePathIdentifier(chi.URLParam(r, part.param))
		if err != nil {
			s.writeError(w, r, http.StatusBadRequest, CodeValidationError, part.message)
			return "", "", "", false
		}
		names[i] = name
	}
	return names[0], names[1], names[2], true
}

func postgresTableMeta(database, schema, table string) map[string]any {
	return map[string]any{"database": database, "schema": schema, "table": table}
}

type postgresRowsBody struct {
	postgresadmin.RowPage
	RequestID string `json:"request_id"`
}

func (s *Server) handlePostgresRows(w http.ResponseWriter, r *http.Request) {
	database, schema, table, ok := s.tablePath(w, r)
	if !ok {
		return
	}
	params := r.URL.Query()
	query := postgresadmin.RowQuery{Search: params.Get("q"), Column: params.Get("column"), Sort: params.Get("sort")}
	if utf8.RuneCountInString(query.Search) > postgresadmin.MaxRowQueryRunes {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Query is too long", map[string]string{"q": "too_long"})
		return
	}
	if !utf8.ValidString(query.Search) || strings.ContainsRune(query.Search, 0) {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid query", map[string]string{"q": "invalid"})
		return
	}
	switch params.Get("dir") {
	case "", "asc":
	case "desc":
		query.Descending = true
	default:
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid sort direction", map[string]string{"dir": "invalid"})
		return
	}
	if query.Offset, ok = parseOptionalInt(params.Get("offset"), 0); !ok {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid offset", map[string]string{"offset": "invalid"})
		return
	}
	if query.Limit, ok = parseOptionalInt(params.Get("limit"), 0); !ok {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid limit", map[string]string{"limit": "invalid"})
		return
	}
	if s.postgres == nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	result, err := s.postgres.Rows(r.Context(), database, schema, table, query)
	if err != nil {
		s.writePostgresError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, postgresRowsBody{RowPage: result, RequestID: requestID(r)})
}

type postgresRowBody struct {
	postgresadmin.RowDetail
	RequestID string `json:"request_id"`
}

func (s *Server) handlePostgresRow(w http.ResponseWriter, r *http.Request) {
	database, schema, table, ok := s.tablePath(w, r)
	if !ok {
		return
	}
	ref, err := postgresadmin.ParseRowRef(r.URL.Query().Get("ref"))
	if err != nil {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, postgresRowRefMessage, map[string]string{"ref": "invalid"})
		return
	}
	if s.postgres == nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	row, err := s.postgres.Row(r.Context(), database, schema, table, ref)
	if err != nil {
		s.writePostgresError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, postgresRowBody{RowDetail: row, RequestID: requestID(r)})
}

// changeTable runs one change of table data with its bound and its audit. A
// failure is recorded without the columns, because PostgreSQL did not confirm
// them. It answers the request and returns false unless the change is saved.
func (s *Server) changeTable(w http.ResponseWriter, r *http.Request, action, database string, meta map[string]any, timeout time.Duration, change func(ctx context.Context) (map[string]any, error)) bool {
	record := func(outcome string) error {
		return s.audit.Record(actorFrom(r), action, database, outcome, requestID(r), requestClientIP(r), meta)
	}
	if s.postgres == nil {
		_ = record("failure")
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	result, err := change(ctx)
	if err != nil {
		_ = record("failure")
		s.writePostgresError(w, r, err)
		return false
	}
	for key, value := range result {
		meta[key] = value
	}
	if err := record("success"); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, postgresChangeUnauditedMessage)
		return false
	}
	return true
}

type postgresRowInsertRequest struct {
	Values map[string]*string `json:"values" jsonschema:"Column name to value, as text. null stores NULL. A column that is left out gets its default"`
}

type postgresRowInsertResponse struct {
	Inserted  int    `json:"inserted"`
	RequestID string `json:"request_id"`
}

func (s *Server) handlePostgresRowInsert(w http.ResponseWriter, r *http.Request) {
	if !s.changeAllowed(changes.RowEdit) {
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, postgresRowsEditOffMessage)
		return
	}
	database, schema, table, ok := s.tablePath(w, r)
	if !ok {
		return
	}
	var body postgresRowInsertRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	// An empty object is a row of defaults; a missing one is a mistake.
	if body.Values == nil {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, postgresRowValuesMessage, map[string]string{"values": "required"})
		return
	}
	meta := postgresTableMeta(database, schema, table)
	if s.changeTable(w, r, "postgres.rows.insert", database, meta, postgresRowsEditTimeout, func(ctx context.Context) (map[string]any, error) {
		columns, err := s.postgres.InsertRow(ctx, database, schema, table, body.Values)
		return map[string]any{"inserted": 1, "columns": auditColumns(columns)}, err
	}) {
		s.writeJSON(w, r, http.StatusCreated, postgresRowInsertResponse{Inserted: 1, RequestID: requestID(r)})
	}
}

type postgresRowChange struct {
	Ref string             `json:"ref" jsonschema:"Reference from the answer that listed the row. If the row changed since then, nothing is saved"`
	Set map[string]*string `json:"set" jsonschema:"Column name to new value, as text. null stores NULL"`
}

type postgresRowsUpdateRequest struct {
	OwnerPassword string              `json:"owner_password"`
	Changes       []postgresRowChange `json:"changes" jsonschema:"1 to 100 rows. All of them are saved, or none"`
}

type postgresRowsUpdateResponse struct {
	Updated   int    `json:"updated"`
	RequestID string `json:"request_id"`
}

func (s *Server) handlePostgresRowsUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.changeAllowed(changes.RowEdit) {
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, postgresRowsEditOffMessage)
		return
	}
	database, schema, table, ok := s.tablePath(w, r)
	if !ok {
		return
	}
	var body postgresRowsUpdateRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	rowChanges, ok := parseRowChanges(body.Changes)
	if !ok {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, postgresRowChangesMessage, map[string]string{"changes": "invalid"})
		return
	}
	meta := postgresTableMeta(database, schema, table)
	if !s.reauthenticate(w, r, body.OwnerPassword, "postgres.rows.update", database, meta) {
		return
	}
	if s.changeTable(w, r, "postgres.rows.update", database, meta, postgresRowsEditTimeout, func(ctx context.Context) (map[string]any, error) {
		columns, err := s.postgres.UpdateRows(ctx, database, schema, table, rowChanges)
		return map[string]any{"updated": len(rowChanges), "columns": auditColumns(columns)}, err
	}) {
		s.writeJSON(w, r, http.StatusOK, postgresRowsUpdateResponse{Updated: len(rowChanges), RequestID: requestID(r)})
	}
}

func parseRowChanges(items []postgresRowChange) ([]postgresadmin.RowChange, bool) {
	raw := make([]string, len(items))
	for i, item := range items {
		if len(item.Set) == 0 {
			return nil, false
		}
		raw[i] = item.Ref
	}
	refs, ok := parseRowRefs(raw, postgresadmin.MaxRowChanges)
	if !ok {
		return nil, false
	}
	out := make([]postgresadmin.RowChange, len(items))
	for i, item := range items {
		out[i] = postgresadmin.RowChange{Ref: refs[i], Set: item.Set}
	}
	return out, true
}

// parseRowRefs refuses a row that is named twice: after its first change it is
// another version, so the second one could only fail.
func parseRowRefs(raw []string, most int) ([]postgresadmin.RowRef, bool) {
	if len(raw) < 1 || len(raw) > most {
		return nil, false
	}
	seen := make(map[postgresadmin.RowRef]struct{}, len(raw))
	refs := make([]postgresadmin.RowRef, len(raw))
	for i, item := range raw {
		ref, err := postgresadmin.ParseRowRef(item)
		if err != nil {
			return nil, false
		}
		if _, twice := seen[ref]; twice {
			return nil, false
		}
		seen[ref] = struct{}{}
		refs[i] = ref
	}
	return refs, true
}

type postgresTableTruncateRequest struct {
	TableConfirmation string `json:"table_confirmation" jsonschema:"The name of the table again, to confirm"`
	OwnerPassword     string `json:"owner_password"`
}

type okResponse struct {
	OK        bool   `json:"ok"`
	RequestID string `json:"request_id"`
}

func (s *Server) handlePostgresTableTruncate(w http.ResponseWriter, r *http.Request) {
	if !s.changeAllowed(changes.Truncate) {
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, postgresTruncateOffMessage)
		return
	}
	database, schema, table, ok := s.tablePath(w, r)
	if !ok {
		return
	}
	var body postgresTableTruncateRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if body.TableConfirmation != table {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, postgresTableTruncateConfirmMessage, map[string]string{"table_confirmation": "invalid"})
		return
	}
	meta := postgresTableMeta(database, schema, table)
	if !s.reauthenticate(w, r, body.OwnerPassword, "postgres.table.truncate", database, meta) {
		return
	}
	if s.changeTable(w, r, "postgres.table.truncate", database, meta, postgresTruncateTimeout, func(ctx context.Context) (map[string]any, error) {
		return nil, s.postgres.TruncateTable(ctx, database, schema, table)
	}) {
		s.writeJSON(w, r, http.StatusOK, okResponse{OK: true, RequestID: requestID(r)})
	}
}

const maxAuditColumns = 500

// auditColumns joins column names for the audit, which refuses long strings and
// anything that looks like a connection URL.
func auditColumns(columns []string) string {
	var out strings.Builder
	for i, column := range columns {
		column = strings.ReplaceAll(column, "://", " ")
		if out.Len()+len(column) > maxAuditColumns {
			out.WriteString(" and " + strconv.Itoa(len(columns)-i) + " more")
			break
		}
		if i > 0 {
			out.WriteString(", ")
		}
		out.WriteString(column)
	}
	return out.String()
}
