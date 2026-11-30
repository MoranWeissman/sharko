package api

// SERVER-11: a connection test that Sharko turned away early (a body it could
// not read, or a saved-credential test with no name) was logged as
// "connections_created", the name taken from the route.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEarlyRefusedCredentialsTest_IsLoggedAsATest_SERVER11(t *testing.T) {
	cases := []struct{ name, body string }{
		{"body that is not JSON", `{not json`},
		{"saved test with no name", `{"use_saved":true}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := newIsolatedTestServer(t)
			r := httptest.NewRequest(http.MethodPost, "/api/v1/connections/test-credentials", strings.NewReader(c.body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			NewRouter(srv, nil).ServeHTTP(w, withRole(r, "admin"))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status %d, want 400: %s", w.Code, w.Body.String())
			}
			if e := findEntry(srv, "connections_created"); e != nil {
				t.Errorf("a refused test was logged as connections_created: %+v", *e)
			}
			if findEntry(srv, "credentials_tested") == nil {
				t.Errorf("no credentials_tested line in the audit log: %+v", srv.AuditLog().List(0))
			}
		})
	}
}
