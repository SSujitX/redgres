package httpapi

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/apikeys"
)

const pooledWarning = `"pooled_unsafe_for":["php_pdo","go_lib_pq","python_pg8000"]`

// Whoever gets the pooled address hears which drivers lose rows there.
func TestThePooledAddressNamesTheDriversThatLoseRowsThere(t *testing.T) {
	const at = postgresCreatePath + "/project_a"
	calls := map[string]struct{ method, path, body string }{
		"redgres_database_connection":      {"GET", at + "/connection", ""},
		"redgres_reveal_database_password": {"POST", at + "/connection/reveal", ""},
		"redgres_rotate_database_password": {"POST", at + "/credentials/rotate", `{"confirmation":"project_a"}`},
		"redgres_create_database":          {"POST", postgresCreatePath, `{"database":"shop_new","owner":"shop_new_role"}`},
	}
	f := projectAFixture(t)
	f.pg.SavedRoles = []string{"project_a_role"}
	f.srv.cfg.PostgresHost, f.srv.cfg.PostgresPort, f.srv.cfg.PostgresPooledPort = "127.0.0.1", "5432", "6432"
	cookie, csrf := login(t, f.h)
	send := asOwner(f.h, cookie, csrf)
	_, tools := toolNames(t, f.assistant(f.key("everything", apikeys.Grantable...)))
	for tool, call := range calls {
		if status, answer := send(call.method, call.path, call.body); status >= 300 || !strings.Contains(answer, ":6432/") || !strings.Contains(answer, pooledWarning) {
			t.Errorf("%s = %d %s", tool, status, answer)
		}
		if text := tools[tool].Description; !strings.Contains(text, "binary_parameters=yes") || !strings.Contains(text, "php_pdo") {
			t.Errorf("%s says nothing about it: %s", tool, text)
		}
	}

	f = projectAFixture(t)
	f.pg.SavedRoles = []string{"project_a_role"}
	f.srv.cfg.PostgresHost, f.srv.cfg.PostgresPort = "127.0.0.1", "5432"
	cookie, csrf = login(t, f.h)
	send = asOwner(f.h, cookie, csrf)
	for tool, call := range calls {
		if status, answer := send(call.method, call.path, call.body); status >= 300 || !strings.Contains(answer, "postgresql://") || strings.Contains(answer, "pooled") {
			t.Errorf("%s without PgBouncer = %d %s", tool, status, answer)
		}
	}

	// A new answer with that address cannot leave it out.
	seen := map[string]bool{}
	for _, e := range f.srv.endpoints() {
		for names := range structsOf(e.answer, map[reflect.Type]bool{}) {
			if !slices.Contains(names, "masked_pooled_url") && !(slices.Contains(names, "pooled") && slices.Contains(names, "direct")) {
				continue
			}
			seen[e.tool] = true
			if !slices.Contains(names, "pooled_unsafe_for") || !strings.Contains(e.detail, pooledNeeds) {
				t.Errorf("%s %s hands out the pooled address and does not say who loses rows there", e.method, e.path)
			}
		}
	}
	if got, want := slices.Sorted(maps.Keys(seen)), slices.Sorted(maps.Keys(calls)); !slices.Equal(got, want) {
		t.Errorf("answers with that address: %q, want %q", got, want)
	}
}

// structsOf are the names of the fields of every object in an answer.
func structsOf(of reflect.Type, seen map[reflect.Type]bool) func(yield func([]string) bool) {
	return func(yield func([]string) bool) {
		for of != nil && (of.Kind() == reflect.Pointer || of.Kind() == reflect.Slice || of.Kind() == reflect.Map) {
			of = of.Elem()
		}
		if of == nil || of.Kind() != reflect.Struct || seen[of] || of.Implements(reflect.TypeFor[json.Marshaler]()) {
			return
		}
		seen[of] = true
		var names []string
		for field := range of.Fields() {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			names = append(names, name)
		}
		if !yield(names) {
			return
		}
		for field := range of.Fields() {
			for more := range structsOf(field.Type, seen) {
				if !yield(more) {
					return
				}
			}
		}
	}
}
