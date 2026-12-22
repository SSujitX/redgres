package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLongRequestOutlivesServerWriteTimeout(t *testing.T) {
	slow := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(250 * time.Millisecond)
		_, _ = io.WriteString(w, "done")
	})
	get := func(t *testing.T, handler http.Handler) (string, error) {
		t.Helper()
		srv := httptest.NewUnstartedServer(handler)
		srv.Config.WriteTimeout = 50 * time.Millisecond
		srv.Start()
		defer srv.Close()
		resp, err := srv.Client().Get(srv.URL)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return string(body), err
	}

	if body, err := get(t, slow); err == nil && body == "done" {
		t.Fatal("control: WriteTimeout did not cut the slow handler off")
	}
	s := &Server{}
	body, err := get(t, s.longRequest(slow))
	if err != nil || body != "done" {
		t.Fatalf("longRequest response = %q, %v", body, err)
	}
}

func TestLongRequestLimitStaysBelowCloudflareProxyTimeout(t *testing.T) {
	if longRequestWriteLimit >= 100*time.Second || longRequestWriteLimit <= 90*time.Second {
		t.Fatalf("longRequestWriteLimit = %s", longRequestWriteLimit)
	}
}
