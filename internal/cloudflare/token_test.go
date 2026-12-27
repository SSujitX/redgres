package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// tokenAPI answers for one token that may do what is listed, as Cloudflare does: the
// list of domains is empty without a right to them, everything else is refused.
type tokenAPI struct {
	zones  []map[string]any
	refuse map[string][2]int // "METHOD /path-part" to status and code
	gone   string            // a part of a path that is not there any more
	calls  []string
	wrote  map[string]any
}

func (a *tokenAPI) client(t *testing.T) *HTTPClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer new-token" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		a.calls = append(a.calls, r.Method+" "+r.URL.Path)
		fail := func(status, code int, message string) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []map[string]any{{"code": code, "message": message}}})
		}
		for what, how := range a.refuse {
			method, part, _ := strings.Cut(what, " ")
			if r.Method == method && strings.Contains(r.URL.Path, part) {
				fail(how[0], how[1], "refused")
				return
			}
		}
		if a.gone != "" && strings.Contains(r.URL.Path, a.gone) {
			fail(http.StatusNotFound, 81044, "Record does not exist.")
			return
		}
		var result any = map[string]any{"id": "x", "comment": "redgres tun-1"}
		if r.URL.Path == "/zones" {
			result = a.zones
		}
		if r.Method == http.MethodPatch {
			_ = json.NewDecoder(r.Body).Decode(&a.wrote)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
	}))
	t.Cleanup(srv.Close)
	return &HTTPClient{Token: "new-token", BaseURL: srv.URL, Client: srv.Client()}
}

func exampleZone() []map[string]any {
	return []map[string]any{{"id": "zone-1", "name": "example.com", "status": "active", "account": map[string]any{"id": "acct-1"}}}
}

func exampleReach() Reach {
	return Reach{ZoneID: "zone-1", ZoneName: "example.com", AccountID: "acct-1", RecordIDs: []string{"rec-1", "rec-2"}, TunnelID: "tun-1", AppID: "app-1"}
}

func TestCheckTokenAsksOnlyWhatRedgresNeeds(t *testing.T) {
	api := &tokenAPI{zones: exampleZone()}
	if err := CheckToken(context.Background(), api.client(t), exampleReach(), false); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /zones", "GET /zones/zone-1/dns_records/rec-1", "GET /accounts/acct-1/cfd_tunnel/tun-1", "GET /accounts/acct-1/access/apps/app-1"}
	if !slices.Equal(api.calls, want) {
		t.Fatalf("calls = %q", api.calls)
	}
}

func TestCheckTokenTriesAWriteThatChangesNothing(t *testing.T) {
	api := &tokenAPI{zones: exampleZone()}
	if err := CheckToken(context.Background(), api.client(t), exampleReach(), true); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(api.calls, "PATCH /zones/zone-1/dns_records/rec-1") || len(api.wrote) != 1 || api.wrote["comment"] != "redgres tun-1" {
		t.Fatalf("calls = %q, wrote = %v", api.calls, api.wrote)
	}
	for _, call := range api.calls {
		if !strings.HasPrefix(call, "GET ") && call != "PATCH /zones/zone-1/dns_records/rec-1" {
			t.Errorf("the check changes something: %s", call)
		}
	}
}

func TestCheckTokenSaysWhatIsWrong(t *testing.T) {
	otherAccount := exampleZone()
	otherAccount[0]["account"] = map[string]any{"id": "acct-2"}
	otherZone := exampleZone()
	otherZone[0]["id"] = "zone-9"
	for name, tc := range map[string]struct {
		api   tokenAPI
		write bool
		want  error
		right string
	}{
		"ended or deleted":        {api: tokenAPI{refuse: map[string][2]int{"GET /zones": {403, 9109}}}, want: ErrTokenRefused},
		"not signed in":           {api: tokenAPI{refuse: map[string][2]int{"GET /zones": {401, 10000}}}, want: ErrTokenRefused},
		"does not look like one":  {api: tokenAPI{refuse: map[string][2]int{"GET /zones": {400, 6003}}}, want: ErrTokenRefused},
		"no domain":               {api: tokenAPI{zones: []map[string]any{}}, want: ErrTokenZone},
		"the same name elsewhere": {api: tokenAPI{zones: otherZone}, want: ErrTokenZone},
		"another account":         {api: tokenAPI{zones: otherAccount}, want: ErrTokenZone},
		"no DNS":                  {api: tokenAPI{zones: exampleZone(), refuse: map[string][2]int{"GET /dns_records": {403, 10000}}}, right: RightDNS},
		"DNS only to read":        {api: tokenAPI{zones: exampleZone(), refuse: map[string][2]int{"PATCH /dns_records": {403, 10000}}}, write: true, right: RightDNS},
		"no tunnel":               {api: tokenAPI{zones: exampleZone(), refuse: map[string][2]int{"GET /cfd_tunnel": {403, 10000}}}, right: RightTunnel},
		"no Access":               {api: tokenAPI{zones: exampleZone(), refuse: map[string][2]int{"GET /access/": {403, 10000}}}, right: RightAccess},
	} {
		t.Run(name, func(t *testing.T) {
			err := CheckToken(context.Background(), tc.api.client(t), exampleReach(), tc.write)
			var lacks *MissingRightError
			if tc.right != "" {
				if !errors.As(err, &lacks) || lacks.Right != tc.right {
					t.Fatalf("err = %v, want a lack of %q", err, tc.right)
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// What somebody deleted at Cloudflare, and a Cloudflare that is down, are no fault of the token.
func TestCheckTokenDoesNotBlameTheToken(t *testing.T) {
	api := &tokenAPI{zones: exampleZone(), gone: "rec-1"}
	if err := CheckToken(context.Background(), api.client(t), exampleReach(), true); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(api.calls, "PATCH /zones/zone-1/dns_records/rec-2") {
		t.Fatalf("the next record was not tried: %q", api.calls)
	}
	api = &tokenAPI{zones: exampleZone(), gone: "/a"}
	if err := CheckToken(context.Background(), api.client(t), exampleReach(), false); err != nil {
		t.Fatal(err)
	}
	for _, what := range []string{"GET /zones", "GET /dns_records", "GET /cfd_tunnel", "GET /access/"} {
		api := &tokenAPI{zones: exampleZone(), refuse: map[string][2]int{what: {502, 0}}}
		err := CheckToken(context.Background(), api.client(t), exampleReach(), false)
		var lacks *MissingRightError
		if err == nil || errors.Is(err, ErrTokenRefused) || errors.Is(err, ErrTokenZone) || errors.As(err, &lacks) {
			t.Errorf("%s is down: %v", what, err)
		}
	}
}

func TestZones(t *testing.T) {
	zones := exampleZone()
	zones[0]["status"], zones[0]["name_servers"] = "pending", []string{"ada.ns.cloudflare.com", "bob.ns.cloudflare.com"}
	api := &tokenAPI{zones: zones}
	client := api.client(t)
	got, err := client.Zones(context.Background())
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	if z := got[0]; z.Active() || z.AccountID != "acct-1" || !slices.Equal(z.NameServers, []string{"ada.ns.cloudflare.com", "bob.ns.cloudflare.com"}) {
		t.Fatalf("%+v", z)
	}
	for status, active := range map[string]bool{"active": true, "Active": true, "pending": false, "initializing": false, "moved": false} {
		zones[0]["status"] = status
		if z, err := client.DiscoverZone(context.Background(), "example.com"); err != nil || z.Active() != active {
			t.Errorf("%s: active = %v, %v", status, z.Active(), err)
		}
	}
}

func TestAccessNotSetUp(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{&APIError{StatusCode: 403, Code: 9999, Message: "access.api.error.not_enabled"}, true},
		{&APIError{StatusCode: 403, Code: 9999, Message: "Access is not enabled. Visit the Access dashboard"}, true},
		{&APIError{StatusCode: 403, Code: 10000, Message: "Authentication error"}, false},
		{ErrNotFound, false},
	} {
		if got := AccessNotSetUp(tc.err); got != tc.want {
			t.Errorf("%v: %v", tc.err, got)
		}
		if tc.want && TokenRefused(tc.err) {
			t.Errorf("%v counts as a refused token", tc.err)
		}
	}
}
