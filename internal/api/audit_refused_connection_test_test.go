package api

// LO-35 (epic no-leftovers): a viewer's refused Test Git click was logged as
// "connections_created", the name taken from the route.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAudit_RefusedConnectionTestKeepsItsOwnName(t *testing.T) {
	cases := []struct {
		path, event string
	}{
		{"/api/v1/connections/test-credentials", "credentials_tested"},
		{"/api/v1/connections/test", "connection_tested"},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			srv := newIsolatedTestServer(t)
			r := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(`{}`))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Sharko-User", "vera")
			r.Header.Set("X-Sharko-Role", "viewer")
			w := httptest.NewRecorder()
			NewRouter(srv, nil).ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Fatalf("status %d, want 403: %s", w.Code, w.Body.String())
			}
			if e := findEntry(srv, "connections_created"); e != nil {
				t.Errorf("a refused test was logged as connections_created: %+v", *e)
			}
			e := findEntry(srv, c.event)
			if e == nil {
				t.Fatalf("no %q line in the audit log", c.event)
			}
			if e.Result != "rejected" {
				t.Errorf("result = %q, want rejected", e.Result)
			}
		})
	}
}
