package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
)

func getBackup(t *testing.T, srv *Server) *httptest.ResponseRecorder {
	t.Helper()
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/backup", cookie, csrf, ""))
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	return rec
}

// withoutRequestID drops the only variable part of the body.
func withoutRequestID(body string) string {
	head, _, _ := strings.Cut(body, `,"request_id":`)
	return head
}

func TestBackupRequiresSession(t *testing.T) {
	srv, _ := testServer(t, nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/backup", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestBackupStates(t *testing.T) {
	const succeeded = `{"last_run":{"started_at":"2026-12-22T02:30:00Z","finished_at":"2026-12-22T02:41:00Z","outcome":"succeeded","failure_code":null},` +
		`"last_backup":{"completed_at":"2026-12-22T02:35:00Z","database_count":3,"size_bytes":12345},` +
		`"last_restore_test":{"completed_at":"2026-12-22T02:40:00Z","outcome":"succeeded"},` +
		`"off_host":{"completed":true,"copied_at":"2026-12-22T02:41:00Z"}}`
	cases := map[string]struct {
		catalog bool
		command string
		status  string
		code    int
		want    string
	}{
		"not configured": {code: 200, want: `{"configured":false,"last_run":null,"last_backup":null,"last_restore_test":null,"off_host":{"configured":false,"command_at":null,"completed":false,"copied_at":null,"last_good_at":null,"failed":""},"overdue":false,"outside":[],"copy_late":false`},
		"never run":      {catalog: true, code: 200, want: `{"configured":true,"last_run":null,"last_backup":null,"last_restore_test":null,"off_host":{"configured":false,"command_at":null,"completed":false,"copied_at":null,"last_good_at":null,"failed":""},"overdue":false,"outside":[],"copy_late":false`},
		"succeeded": {catalog: true, command: "/etc/redgres/off-host", status: succeeded, code: 200,
			want: `{"configured":true,"last_run":{"finished_at":"2026-12-22T02:41:00Z","outcome":"succeeded","failure_code":null},` +
				`"last_backup":{"completed_at":"2026-12-22T02:35:00Z","database_count":3,"size_bytes":12345,"failed_databases":[],"without":[],"untested":[]},` +
				`"last_restore_test":{"completed_at":"2026-12-22T02:40:00Z","outcome":"succeeded"},` +
				`"off_host":{"configured":true,"command_at":"2026-12-22T02:41:00Z","completed":true,"copied_at":"2026-12-22T02:41:00Z","last_good_at":"2026-12-22T02:41:00Z","failed":""},"overdue":false,"outside":[],"copy_late":false`},
		"cut off by a crash": {catalog: true, status: `{"last_run":{"started_at":"2020-01-01T00:00:00Z","finished_at":null,"outcome":"running","failure_code":null},"off_host":{"completed":false,"copied_at":null}}`,
			code: 200, want: `{"configured":true,"last_run":{"finished_at":null,"outcome":"failed","failure_code":"interrupted"},"last_backup":null,"last_restore_test":null,"off_host":{"configured":false,"command_at":null,"completed":false,"copied_at":null,"last_good_at":null,"failed":""},"overdue":false,"outside":[],"copy_late":false`},
		"unknown code": {catalog: true, status: `{"last_run":{"started_at":"2026-12-22T02:30:00Z","finished_at":"2026-12-22T02:41:00Z","outcome":"failed","failure_code":"/etc/secret"}}`, code: 503},
		"not JSON":     {catalog: true, status: `oops`, code: 503},
		"oversized":    {catalog: true, status: succeeded + strings.Repeat(" ", 1<<20), code: 503},
		"failed databases": {catalog: true, status: `{"last_backup":{"completed_at":"2026-12-22T02:35:00Z","database_count":1,"size_bytes":5,"failed_databases":[` +
			`{"name":"shop","reason":"restore_failed","last_good_at":"2026-12-20T02:35:00Z"},{"name":"closed","reason":"no_connections","last_good_at":null}]}}`,
			code: 200, want: `{"configured":true,"last_run":null,"last_backup":{"completed_at":"2026-12-22T02:35:00Z","database_count":1,"size_bytes":5,"failed_databases":[` +
				`{"name":"shop","reason":"restore_failed","last_good_at":"2026-12-20T02:35:00Z"},{"name":"closed","reason":"no_connections","last_good_at":null}],"without":[],"untested":[]},` +
				`"last_restore_test":null,"off_host":{"configured":false,"command_at":null,"completed":false,"copied_at":null,"last_good_at":null,"failed":""},"overdue":false,"outside":[],"copy_late":false`},
		"parts that are missing": {catalog: true, status: `{"last_backup":{"completed_at":"2026-12-22T02:35:00Z","database_count":1,"size_bytes":5,"failed_databases":[],` +
			`"without":[{"part":"redis","reason":"redis_unavailable"},{"part":"redis","reason":"FATAL: /etc/secret"},{"part":"of 1.7","reason":"disk_full"}],` +
			`"untested":[{"part":"database","name":"shop","reason":"no_room"},{"part":"databases","reason":"of 1.7"}]}}`,
			code: 200, want: `{"configured":true,"last_run":null,"last_backup":{"completed_at":"2026-12-22T02:35:00Z","database_count":1,"size_bytes":5,"failed_databases":[],` +
				`"without":[{"part":"redis","reason":"redis_unavailable"}],"untested":[{"part":"database","name":"shop","reason":"no_room"}]},` +
				`"last_restore_test":null,"off_host":{"configured":false,"command_at":null,"completed":false,"copied_at":null,"last_good_at":null,"failed":""},"overdue":false,"outside":[],"copy_late":false`},
		"unknown reason":    {catalog: true, status: `{"last_backup":{"completed_at":"2026-12-22T02:35:00Z","failed_databases":[{"name":"shop","reason":"FATAL: /etc/secret"}]}}`, code: 503},
		"copy without time": {catalog: true, status: `{"off_host":{"completed":true,"copied_at":null}}`, code: 503},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// A copy counts as late after a few days, so the day in the cases stands for yesterday.
			yesterday := time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly)
			tc.status, tc.want = strings.ReplaceAll(tc.status, "2026-12-22", yesterday), strings.ReplaceAll(tc.want, "2026-12-22", yesterday)
			srv, _ := testServer(t, nil)
			if tc.catalog {
				srv.cfg.BackupCatalogDir = t.TempDir()
			}
			srv.cfg.BackupOffHostCommand = tc.command
			if tc.status != "" {
				if err := os.WriteFile(filepath.Join(srv.cfg.BackupCatalogDir, backup.StatusName), []byte(tc.status), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			rec := getBackup(t, srv)
			body := rec.Body.String()
			if rec.Code != tc.code {
				t.Fatalf("status = %d body = %s", rec.Code, body)
			}
			if tc.want != "" && withoutRequestID(body) != tc.want {
				t.Fatalf("body = %s\nwant   %s", body, tc.want)
			}
			if strings.Contains(body, "/etc/") || (tc.catalog && strings.Contains(body, filepath.Base(srv.cfg.BackupCatalogDir)+string(filepath.Separator))) {
				t.Fatalf("body leaks a path or command: %s", body)
			}
		})
	}
}
