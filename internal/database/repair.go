package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// RepairIndexes builds the indexes again when their entries do not fit the rows, and
// says whether it did. Up to version 1.3.0 a second redgres command could delete the
// write-ahead log of the running service; a new password made on the server after that
// left the audit log with a wrong index. No row is lost by it, but a copy of such a
// state counts as damaged, so every backup would fail. Any other damage is an error,
// and nothing is changed.
func RepairIndexes(ctx context.Context, db *sql.DB) (bool, error) {
	found, err := integrityProblems(ctx, db)
	if err != nil || len(found) == 0 {
		return false, err
	}
	for _, problem := range found {
		if !strings.Contains(problem, " index ") {
			return false, fmt.Errorf("sqlite integrity check: %s", problem)
		}
	}
	if _, err := db.ExecContext(ctx, `REINDEX`); err != nil {
		return false, fmt.Errorf("rebuild sqlite indexes: %w", err)
	}
	if found, err = integrityProblems(ctx, db); err != nil {
		return false, err
	} else if len(found) > 0 {
		return false, fmt.Errorf("sqlite integrity check after the rebuild: %s", found[0])
	}
	return true, nil
}

// integrityProblems names tables, indexes and row numbers, never a value.
func integrityProblems(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA integrity_check`)
	if err != nil {
		return nil, fmt.Errorf("sqlite integrity check: %w", err)
	}
	defer rows.Close()
	var found []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return nil, fmt.Errorf("sqlite integrity check: %w", err)
		}
		if line != "ok" {
			found = append(found, line)
		}
	}
	return found, rows.Err()
}
