package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// The console says in its own words what these messages mean for the page they belong to. It knows them by
// their text, so a message that changes here has to change there too.
func TestConsoleKnowsTheseMessages(t *testing.T) {
	client, err := os.ReadFile("../../web/src/api/client.ts")
	if err != nil {
		t.Fatal(err)
	}
	// PostgreSQL has no constant for it, so this asks a server without PostgreSQL.
	rec := httptest.NewRecorder()
	(&Server{}).handlePostgresDatabases(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	var answer errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{
		answer.Error.Message, redisUnavailableMessage, storageUnavailable, backupStatusUnavailable, logsUnavailable,
	} {
		if !strings.Contains(string(client), `"`+message+`.": "`) {
			t.Errorf("web/src/api/client.ts does not know %q", message)
		}
	}
}
