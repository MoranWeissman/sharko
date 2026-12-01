package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// LO-86: a known path asked with the wrong method is 405 with an Allow list;
// a path that does not exist stays 404.
func TestWrongMethodIs405NotFound404_LO86(t *testing.T) {
	srv := newTestServer()
	h := NewRouter(srv, nil)
	do := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		r.Header.Set("X-Sharko-User", "admin")
		r.Header.Set("X-Sharko-Role", "admin")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := do(http.MethodPatch, "/api/v1/users/me")
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PATCH on a real path: status %d, want 405: %s", w.Code, w.Body.String())
	}
	if allow := w.Header().Get("Allow"); !strings.Contains(allow, "GET") {
		t.Errorf("Allow = %q, want it to list GET", allow)
	}
	if !strings.Contains(w.Body.String(), "does not accept PATCH") {
		t.Errorf("body: %s", w.Body.String())
	}
	if w := do(http.MethodGet, "/api/v1/no-such-thing"); w.Code != http.StatusNotFound {
		t.Errorf("unknown path: status %d, want 404", w.Code)
	}
}

// LO-86: page=abc is refused with 400, not read as page 1.
func TestBadPaginationIs400_LO86(t *testing.T) {
	srv := newTestServer()
	h := NewRouter(srv, nil)
	for _, q := range []string{"page=abc", "page=0", "page=-2", "per_page=abc", "per_page=0"} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/notifications?"+q, nil)
		r.Header.Set("X-Sharko-User", "admin")
		r.Header.Set("X-Sharko-Role", "admin")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400: %s", q, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "must be a whole number of 1 or more") {
			t.Errorf("%s: body %s", q, w.Body.String())
		}
	}
	for _, q := range []string{"page=2", "per_page=500", ""} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/notifications?"+q, nil)
		r.Header.Set("X-Sharko-User", "admin")
		r.Header.Set("X-Sharko-Role", "admin")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Errorf("%s: status %d, want 200", q, w.Code)
		}
	}
}

// PRE-SV-5: the Allow list names every method the server really answers on
// that path. HEAD works wherever GET does and OPTIONS works everywhere, so
// both are in it, and both really are answered.
func TestAllowHeaderListsHeadAndOptions_PRESV5(t *testing.T) {
	srv := newTestServer()
	h := NewRouter(srv, nil)
	do := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		r.Header.Set("X-Sharko-User", "admin")
		r.Header.Set("X-Sharko-Role", "admin")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := do(http.MethodPatch, "/api/v1/users/me")
	if got := w.Header().Get("Allow"); got != "GET, HEAD, PUT, DELETE, OPTIONS" {
		t.Errorf("Allow = %q, want %q", got, "GET, HEAD, PUT, DELETE, OPTIONS")
	}
	if !strings.Contains(w.Body.String(), "it accepts GET, HEAD, PUT, DELETE, OPTIONS") {
		t.Errorf("body: %s", w.Body.String())
	}
	// A path that takes POST only does not claim HEAD.
	w = do(http.MethodGet, "/api/v1/auth/hash")
	if got := w.Header().Get("Allow"); got != "POST, OPTIONS" {
		t.Errorf("Allow = %q, want %q", got, "POST, OPTIONS")
	}
	// What the header promises is true.
	if w := do(http.MethodHead, "/api/v1/users/me"); w.Code == http.StatusMethodNotAllowed || w.Code == http.StatusNotFound {
		t.Errorf("HEAD on a GET path answered %d", w.Code)
	}
	if w := do(http.MethodOptions, "/api/v1/users/me"); w.Code != http.StatusOK {
		t.Errorf("OPTIONS answered %d", w.Code)
	}
	// An unknown path still has no Allow header.
	if w := do(http.MethodGet, "/api/v1/no-such-thing"); w.Header().Get("Allow") != "" {
		t.Errorf("a 404 carries an Allow header: %q", w.Header().Get("Allow"))
	}
}

// PRE-SV-9: a 404 for an unknown path and a 405 for a wrong method did
// nothing, so they leave no audit row. Before, each wrote a row named after
// the route ("addons_created", "no_such_thing_deleted").
func TestUnknownRouteAndWrongMethodLeaveNoAuditRow_PRESV9(t *testing.T) {
	cases := []struct {
		name, method, path string
		want               int
	}{
		{"unknown path, POST", http.MethodPost, "/api/v1/no-such-thing", http.StatusNotFound},
		{"unknown path, DELETE", http.MethodDelete, "/api/v1/no-such-thing/x", http.StatusNotFound},
		{"wrong method on a real path", http.MethodPatch, "/api/v1/auth/hash", http.StatusMethodNotAllowed},
		{"wrong method, DELETE on a POST path", http.MethodDelete, "/api/v1/addons", http.StatusMethodNotAllowed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := newIsolatedTestServer(t)
			r := httptest.NewRequest(c.method, c.path, strings.NewReader(`{}`))
			r.Header.Set("X-Sharko-User", "admin")
			r.Header.Set("X-Sharko-Role", "admin")
			w := httptest.NewRecorder()
			NewRouter(srv, nil).ServeHTTP(w, r)
			if w.Code != c.want {
				t.Fatalf("status %d, want %d: %s", w.Code, c.want, w.Body.String())
			}
			if rows := srv.AuditLog().List(0); len(rows) != 0 {
				t.Errorf("a request that did nothing left audit rows: %+v", rows)
			}
		})
	}
	// A real refusal by a real handler still leaves its row.
	srv := newIsolatedTestServer(t)
	r := httptest.NewRequest(http.MethodPost, "/api/v1/connections/test-credentials", strings.NewReader(`{}`))
	r.Header.Set("X-Sharko-User", "vera")
	r.Header.Set("X-Sharko-Role", "viewer")
	NewRouter(srv, nil).ServeHTTP(httptest.NewRecorder(), r)
	if len(srv.AuditLog().List(0)) == 0 {
		t.Error("a refused real request left no row")
	}
}
