package api

// last_admin_test.go — the API refuses to delete, switch off or demote the
// only enabled admin (409, the store's exact sentence). A refused delete
// keeps the admin's API keys: the check runs before any key is revoked.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/auth"
)

func lastAdminAPISetup(t *testing.T) (*Server, *auth.Store, string) {
	t.Helper()
	st, _ := newTestAuthStoreWithClient(t)
	if err := st.InitTokenPersistence(context.Background()); err != nil {
		t.Fatalf("InitTokenPersistence: %v", err)
	}
	s := &Server{authStore: st, auditLog: audit.NewLog(100)}
	body, _ := json.Marshal(map[string]string{"username": "boss", "role": "admin"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/users", bytes.NewReader(body))
	req.Header.Set("X-Sharko-User", "admin")
	req.Header.Set("X-Sharko-Role", "admin")
	w := httptest.NewRecorder()
	s.handleCreateUser(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create boss: %d %s", w.Code, w.Body.String())
	}
	key, err := st.CreateTokenFor("boss", "boss-key", "admin", 30)
	if err != nil {
		t.Fatalf("CreateTokenFor: %v", err)
	}
	return s, st, key
}

func lastAdminPut(t *testing.T, s *Server, name, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/users/"+name, bytes.NewReader([]byte(body)))
	req.SetPathValue("username", name)
	req.Header.Set("X-Sharko-User", "admin")
	req.Header.Set("X-Sharko-Role", "admin")
	w := httptest.NewRecorder()
	s.handleUpdateUser(w, req)
	return w.Code, errorField(t, w)
}

func TestLastAdminAPI_DeleteRefusedAndKeysKept(t *testing.T) {
	s, st, key := lastAdminAPISetup(t)
	code, body := lo22Delete(t, s, "boss")
	if code != http.StatusConflict {
		t.Fatalf("status %d, want 409: %v", code, body)
	}
	want := `Sharko did not delete "boss": it is the only admin who can log in. Make another user an admin first, then try again.`
	if body["error"] != want {
		t.Errorf("sentence:\n got %q\nwant %q", body["error"], want)
	}
	if _, _, err := st.AuthenticateToken(key); err != nil {
		t.Errorf("a refused delete revoked the admin's API key: %v", err)
	}
	if u := st.GetUser("boss"); u == nil || !u.Enabled || u.Role != "admin" {
		t.Errorf("boss changed: %+v", u)
	}
}

func TestLastAdminAPI_SwitchOffAndDemoteRefused(t *testing.T) {
	s, st, _ := lastAdminAPISetup(t)
	cases := []struct{ body, want string }{
		{`{"enabled":false}`, `Sharko did not switch off "boss": it is the only admin who can log in. Make another user an admin first, then try again.`},
		{`{"role":"viewer"}`, `Sharko did not change the role of "boss": it is the only admin who can log in. Make another user an admin first, then try again.`},
		{`{"enabled":false,"role":"operator"}`, `Sharko did not switch off "boss": it is the only admin who can log in. Make another user an admin first, then try again.`},
	}
	for _, c := range cases {
		code, msg := lastAdminPut(t, s, "boss", c.body)
		if code != http.StatusConflict || msg != c.want {
			t.Errorf("%s: got %d %q, want 409 %q", c.body, code, msg, c.want)
		}
	}
	if u := st.GetUser("boss"); u == nil || !u.Enabled || u.Role != "admin" {
		t.Errorf("boss changed: %+v", u)
	}
}

func TestLastAdminAPI_AllowedWithASecondAdmin(t *testing.T) {
	s, _, _ := lastAdminAPISetup(t)
	body, _ := json.Marshal(map[string]string{"username": "erin", "role": "admin"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/users", bytes.NewReader(body))
	req.Header.Set("X-Sharko-User", "admin")
	req.Header.Set("X-Sharko-Role", "admin")
	w := httptest.NewRecorder()
	s.handleCreateUser(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create erin: %d", w.Code)
	}
	if code, msg := lastAdminPut(t, s, "boss", `{"role":"viewer"}`); code != http.StatusOK {
		t.Fatalf("demote with a second admin: %d %q", code, msg)
	}
	// boss is a viewer now, so erin is the only admin left.
	if code, body := lo22Delete(t, s, "erin"); code != http.StatusConflict {
		t.Errorf("erin is the last admin now, delete answered %d %v", code, body)
	}
	if code, body := lo22Delete(t, s, "boss"); code != http.StatusOK {
		t.Errorf("deleting a viewer: %d %v", code, body)
	}
}
