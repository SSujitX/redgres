package audit

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	maxMetadataFields = 16
	maxMetadataString = 1024
	maxMetadataDepth  = 4
)

var ErrUnsafeMetadata = errors.New("audit metadata is not allowed")

var allowedMetadataKeys = map[string]map[string]struct{}{
	"owner.create":                keySet("username", "how"),
	"owner.login":                 keySet("username", "second_step"),
	"owner.login.code":            keySet("username"),
	"owner.confirm":               keySet(),
	"owner.two_step.on":           keySet("how"),
	"owner.two_step.off":          keySet("how"),
	"owner.recovery_codes.new":    keySet("how"),
	"owner.logout":                keySet("username"),
	"owner.replace":               keySet("previous_username", "username"),
	"owner.password_change":       keySet("username"),
	"redis.user.create":           keySet("username", "preset", "key_pattern", "queue_kind", "persisted"),
	"redis.user.update":           keySet("username", "preset", "key_pattern", "queue_kind", "persisted"),
	"redis.user.enable":           keySet("username", "persisted"),
	"redis.user.disable":          keySet("username", "persisted", "connections_ended"),
	"redis.user.reveal":           keySet("username"),
	"redis.user.rotate":           keySet("username", "persisted", "connections_ended"),
	"redis.user.delete":           keySet("username", "persisted"),
	"redis.keys.update":           keySet("type", "set", "removed"),
	"redis.keys.expire":           keySet("type"),
	"redis.keys.delete":           keySet("requested", "deleted"),
	"redis.keys.clear":            keySet("username", "key_pattern", "deleted", "complete"),
	"postgres.access":             keySet("address", "sources", "reason"),
	"postgres.database.create":    keySet("database", "owner"),
	"postgres.credential.reveal":  keySet("database", "owner"),
	"postgres.credential.rotate":  keySet("database", "owner"),
	"postgres.role.limit":         keySet("database", "owner", "limit"),
	"postgres.database.duplicate": keySet("database", "owner", "source", "operation_id"),
	"postgres.rows.delete":        keySet("database", "schema", "table", "deleted"),
	"postgres.rows.update":        keySet("database", "schema", "table", "updated", "columns"),
	"postgres.rows.insert":        keySet("database", "schema", "table", "inserted", "columns"),
	"postgres.table.truncate":     keySet("database", "schema", "table"),
	"postgres.database.truncate":  keySet("database", "truncated", "total_tables"),
	"postgres.database.drop":      keySet("database", "owner", "dropped_role"),
	"postgres.extension.install":  keySet("extension", "failed"),
	"postgres.extension.on":       keySet("extension", "database", "failed"),
	"postgres.extension.off":      keySet("extension", "database", "failed"),
	"postgres.extension.load":     keySet("extension", "failed"),
	"postgres.extension.update":   keySet("extension", "version", "databases", "database_count", "refused", "failed"),
	"postgres.activity.cancel":    keySet("user", "seconds", "stopped"),
	"postgres.activity.end":       keySet("user", "seconds", "stopped"),
	"domain.token.set":            keySet("configured", "replaced"),
	"domain.apply":                keySet("zone", "hostname_count", "replaced_count", "leftover_count"),
	"domain.access.allow":         keySet("email_count", "leftover_count"),
	"domain.confirm_reachable":    keySet("bootstrap_closed", "how"),
	"domain.disconnect":           keySet("zone", "root_copy_removed"),
	"domain.oauth.client":         keySet("configured"),
	"domain.oauth.connect":        keySet("configured"),
	"domain.tls.issue":            keySet("hostname_count", "renewed"),
	"domain.manual.apply":         keySet("instruction_count"),
	"domain.manual.access":        keySet("confirmed"),
	"domain.manual.verify":        keySet(),
	"settings.change":             keySet("allowed"),
	"settings.storage":            keySet("from", "to"),
	"server.update":               keySet("databases", "updated", "failed"),
	"server.clean":                keySet("removed", "freed", "freed_memory", "failed"),
	"server.restart":              keySet("failed"),
	"server.reboot":               keySet("failed"),
	"server.upgrade":              keySet("failed"),
	"backup.run":                  keySet("backup", "remove", "failed"),
	"backup.schedule":             keySet("from", "keep_days_from"),
	"backup.stop":                 keySet(),
	"backup.restore":              keySet("backup", "made_at", "way", "name", "kept", "failed"),
	"backup.restore.everything":   keySet("backup", "made_at", "databases", "failed"),
	"backup.exchange":             keySet("of", "made_at", "state", "name", "kept", "failed"),
	"backup.kept.delete":          keySet("of", "made_at", "state", "name", "kept", "failed"),
	"backup.delete":               keySet("backup", "last_of"),
	"backup.download":             keySet("backup", "sent", "size"),
	"backup.file.send":            keySet(),
	"backup.file.forget":          keySet(),
	"backup.file.open":            keySet("backup", "failed"),
	"backup.copies":               keySet("kind", "keep_days", "after_own", "new_lock", "off", "reason"),
	"backup.copies.key":           keySet(),
	"backup.copies.test":          keySet("kind", "reason"),
	"backup.copies.send":          keySet("reason"),
	"backup.copies.password":      keySet(),
	"alerts.way.add":              keySet(),
	"alerts.way.change":           keySet(),
	"alerts.way.remove":           keySet(),
	"alerts.settings":             keySet(),
	"alerts.life":                 keySet(),
	"alerts.test":                 keySet(),
	"terminal.open":               keySet("resumed"),
	"terminal.end":                keySet(),
	"terminal.password":           keySet(),
	"apikey.create":               keySet("name", "capabilities", "expires_at"),
	"apikey.delete":               keySet("name"),
	"apikey.use":                  keySet("name"),
	"apikey.many_addresses":       keySet("name"),
	"apikey.refused":              keySet("name", "capability"),
	"tools.launch":                keySet("tool"),
	"tools.pgadmin.reveal":        keySet("tool"),
}

type Event struct {
	ID        int64
	Actor     string
	Action    string
	Target    string
	Outcome   string
	RequestID string
	ClientIP  string
	Metadata  map[string]any
	CreatedAt time.Time
}

type Store struct {
	DB *sql.DB
}

func (s Store) Record(actor, action, target, outcome, requestID, clientIP string, metadata map[string]any) error {
	return record(s.DB, actor, action, target, outcome, requestID, clientIP, metadata)
}

func RecordTx(tx *sql.Tx, actor, action, target, outcome, requestID, clientIP string, metadata map[string]any) error {
	return record(tx, actor, action, target, outcome, requestID, clientIP, metadata)
}

// RecordOnce is Record for something that is found again and again: it records nothing
// when the request has an event with this action, target and outcome already.
func (s Store) RecordOnce(actor, action, target, outcome, requestID, clientIP string, metadata map[string]any) error {
	var known bool
	err := s.DB.QueryRow(`SELECT EXISTS (SELECT 1 FROM audit_events WHERE request_id IS ? AND action = ? AND target = ? AND outcome = ?)`,
		nullIfEmpty(requestID), action, target, outcome).Scan(&known)
	if err != nil || known {
		return err
	}
	return s.Record(actor, action, target, outcome, requestID, clientIP, metadata)
}

// Recorded reports whether what a request did is in the log. That a key was used does not
// count, because that is written before anything is done.
func (s Store) Recorded(requestID string) (known bool, err error) {
	err = s.DB.QueryRow(`SELECT EXISTS (SELECT 1 FROM audit_events WHERE request_id = ? AND action NOT IN ('apikey.use', 'apikey.many_addresses'))`, requestID).Scan(&known)
	return known, err
}

// NoAnswer is the outcome of work that a job of root does and that nobody knows the
// end of. "success" or "failure" can still follow.
const NoAnswer = "no_answer"

const recordAgain = `INSERT INTO audit_events (actor, action, target, outcome, request_id, client_ip, metadata, created_at)
	SELECT actor, action, target, ?, request_id, client_ip, metadata, ? FROM audit_events AS begun WHERE outcome = 'started' AND `

// End records how work ended that was recorded as "started" under this request ID,
// with the same actor, target and metadata. It can be called again and again: work
// has one end. Without a start nothing is recorded.
func (s Store) End(action, requestID, outcome string) error {
	_, err := s.DB.Exec(recordAgain+`request_id = ? AND action = ? AND NOT EXISTS (SELECT 1 FROM audit_events
		WHERE request_id = begun.request_id AND action = begun.action AND outcome NOT IN ('started', ?)) LIMIT 1`,
		outcome, time.Now().UTC().Format(time.RFC3339Nano), requestID, action, NoAnswer)
	return err
}

// EndTx is End for work whose action this release does not know, because a later one began
// it: the request ID alone finds its start.
func EndTx(tx *sql.Tx, requestID, outcome string) error {
	_, err := tx.Exec(recordAgain+`request_id = ? LIMIT 1`, outcome, time.Now().UTC().Format(time.RFC3339Nano), requestID)
	return err
}

// EndUnanswered records NoAnswer once for all work of this action that has no end,
// except the request that still waits for one.
func (s Store) EndUnanswered(action, waiting string) error {
	_, err := s.DB.Exec(recordAgain+`action = ? AND request_id <> ? AND NOT EXISTS (SELECT 1 FROM audit_events
		WHERE request_id = begun.request_id AND action = begun.action AND outcome <> 'started')`,
		NoAnswer, time.Now().UTC().Format(time.RFC3339Nano), action, waiting)
	return err
}

type executor interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func record(exec executor, actor, action, target, outcome, requestID, clientIP string, metadata map[string]any) error {
	if metadata == nil {
		metadata = map[string]any{}
	}
	if err := validateMetadata(action, metadata); err != nil {
		return err
	}
	raw, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = exec.Exec(
		`INSERT INTO audit_events (actor, action, target, outcome, request_id, client_ip, metadata, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		nullIfEmpty(actor), action, nullIfEmpty(target), outcome, requestID, nullIfEmpty(clientIP), string(raw), time.Now().UTC().Format(time.RFC3339Nano),
	)
	return err
}

func validateMetadata(action string, in map[string]any) error {
	allowed, ok := allowedMetadataKeys[action]
	if !ok || len(in) > maxMetadataFields {
		return ErrUnsafeMetadata
	}
	for k, v := range in {
		if _, ok := allowed[k]; !ok || unsafeMetadataKey(k) {
			return ErrUnsafeMetadata
		}
		if unsafeMetadataValue(v, 0) || !metadataScalar(v) {
			return ErrUnsafeMetadata
		}
	}
	return nil
}

// Knows reports whether this release records this action.
func Knows(action string) bool {
	_, ok := allowedMetadataKeys[action]
	return ok
}

// Shows reports whether metadata can hold this text. One that looks like an address with
// a password in it is refused, also when it is only the name of something.
func Shows(text string) bool { return !unsafeMetadataValue(text, 0) }

func unsafeMetadataValue(value any, depth int) bool {
	if depth > maxMetadataDepth {
		return true
	}
	switch v := value.(type) {
	case string:
		lower := strings.ToLower(v)
		return len(v) > maxMetadataString ||
			strings.Contains(lower, "redis://") ||
			strings.Contains(lower, "rediss://") ||
			strings.Contains(lower, "postgres://") ||
			strings.Contains(lower, "postgresql://")
	case map[string]any:
		for key, nested := range v {
			if unsafeMetadataKey(key) || unsafeMetadataValue(nested, depth+1) {
				return true
			}
		}
	case []any:
		for _, nested := range v {
			if unsafeMetadataValue(nested, depth+1) {
				return true
			}
		}
	}
	return false
}

func unsafeMetadataKey(key string) bool {
	lower := strings.ToLower(key)
	return strings.Contains(lower, "password") ||
		strings.Contains(lower, "token") ||
		strings.Contains(lower, "csrf") ||
		strings.Contains(lower, "secret") ||
		strings.Contains(lower, "cookie") ||
		strings.Contains(lower, "authorization") ||
		strings.Contains(lower, "credential") ||
		strings.Contains(lower, "url")
}

func metadataScalar(value any) bool {
	switch value.(type) {
	case nil, string, bool,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64:
		return true
	default:
		return false
	}
}

func keySet(keys ...string) map[string]struct{} {
	out := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		out[key] = struct{}{}
	}
	return out
}

func ContainsSecret(blob string) bool {
	s := strings.ToLower(blob)
	if strings.Contains(s, "redis://") || strings.Contains(s, "rediss://") || strings.Contains(s, "postgresql://") {
		return true
	}
	if strings.Contains(s, `"password"`) || strings.Contains(s, "csrf_token") {
		return true
	}
	return false
}

func nullIfEmpty(v string) any {
	if v == "" {
		return nil
	}
	return v
}
