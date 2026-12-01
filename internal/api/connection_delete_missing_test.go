package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// LO-85: deleting a connection that does not exist is a 404, not a 500.
func TestDeleteConnection_UnknownNameAnswers404_LO85(t *testing.T) {
	srv := newIsolatedTestServer(t)
	r := httptest.NewRequest(http.MethodDelete, "/api/v1/connections/no-such-connection", nil)
	r.Header.Set("X-Sharko-User", "admin")
	r.Header.Set("X-Sharko-Role", "admin")
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `connection \"no-such-connection\" does not exist`) {
		t.Errorf("body should name the connection: %s", w.Body.String())
	}
}
