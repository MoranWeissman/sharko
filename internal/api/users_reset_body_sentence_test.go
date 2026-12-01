package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/audit"
)

// The password reset takes an optional body with the "also turn off this
// user's keys" choice (LO-21). A bad body gets the same plain sentence as
// every other handler (LO-81), never the old "invalid request body". No body
// at all is still fine: the keys are turned off.
func TestHandleResetPassword_BadBodyGetsThePlainSentence_LO81(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"not JSON", "{nope", "request body is not valid JSON"},
		{"wrong kind of value", `{"revoke_api_keys": "yes"}`, `the "revoke_api_keys" field in the request body has the wrong kind of value: Sharko needs true or false there and found text`},
	}
	for _, c := range cases {
		st, _ := newTestAuthStoreWithClient(t)
		s := &Server{authStore: st, auditLog: audit.NewLog(100)}
		if code, msg := doCreateUser(t, s, "dana"); code != http.StatusCreated {
			t.Fatalf("%s: create: %d %q", c.name, code, msg)
		}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/users/dana/reset-password", strings.NewReader(c.body))
		req.SetPathValue("username", "dana")
		req.Header.Set("X-Sharko-User", "admin")
		req.Header.Set("X-Sharko-Role", "admin")
		w := httptest.NewRecorder()
		s.handleResetPassword(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (body=%s)", c.name, w.Code, w.Body.String())
		}
		got := errorField(t, w)
		if got != c.want {
			t.Errorf("%s: error = %q, want %q", c.name, got, c.want)
		}
		for _, banned := range []string{"invalid request body", "json:", "cannot unmarshal", "invalid character"} {
			if strings.Contains(got, banned) {
				t.Errorf("%s: answer still has %q: %q", c.name, banned, got)
			}
		}
	}

	// No body is still a good reset.
	st, _ := newTestAuthStoreWithClient(t)
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	if code, msg := doCreateUser(t, s, "dana"); code != http.StatusCreated {
		t.Fatalf("no body: create: %d %q", code, msg)
	}
	if code, msg, _ := doResetPassword(t, s, "dana"); code != http.StatusOK {
		t.Errorf("a reset with no body must work, got %d (%q)", code, msg)
	}
}
