package audit

import (
	"database/sql"
	"encoding/json"
	"time"
)

// ImportTx puts the log of another server before everything that is here. old begins
// with its newest event, and only the RetentionRows newest are taken. Metadata that this
// version would not have written stays behind.
func ImportTx(tx *sql.Tx, old []Event) error {
	old = old[:min(len(old), RetentionRows)]
	if len(old) == 0 {
		return nil
	}
	// The log is read by its numbers, so the present events move behind the old ones. By
	// at least the largest number, so that no two have the same meanwhile.
	if _, err := tx.Exec(`UPDATE audit_events SET id = id + (SELECT max(max(id), ?) FROM audit_events)`, RetentionRows); err != nil {
		return err
	}
	insert, err := tx.Prepare(`INSERT INTO audit_events (id, actor, action, target, outcome, request_id, client_ip, metadata, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	for i, e := range old {
		metadata := []byte("{}")
		if e.Metadata != nil && validateMetadata(e.Action, e.Metadata) == nil {
			if metadata, err = json.Marshal(e.Metadata); err != nil {
				return err
			}
		}
		if _, err := insert.Exec(RetentionRows-i, nullIfEmpty(e.Actor), e.Action, nullIfEmpty(e.Target), e.Outcome, e.RequestID, nullIfEmpty(e.ClientIP),
			string(metadata), e.CreatedAt.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	return nil
}
