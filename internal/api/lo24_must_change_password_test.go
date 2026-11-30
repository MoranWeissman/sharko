package api

// lo24_must_change_password_test.go — leftover LO-24. A user whose password
// someone else knows (a new user, a password an admin reset, the first admin
// from the install) must pick a new one before Sharko does anything else for
// them. Every call from that login is refused, except change the password,
// log out and read who they are.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The exact refusal. The old answer was no refusal at all.
const lo24Refusal = "You must pick a new password before Sharko does anything else for you. Log in to the Sharko web page to change it, or run: sharko user passwd"

func TestLO24_TheSentencesSayWhatHappens(t *testing.T) {
	if MustChangePasswordSentence != lo24Refusal {
		t.Errorf("MustChangePasswordSentence = %q, want %q", MustChangePasswordSentence, lo24Refusal)
	}
	const wantCreate = "User created. Share the temporary password with them. They must pick a new password when they log in."
	if CreateUserMessage != wantCreate {
		t.Errorf("CreateUserMessage = %q, want %q", CreateUserMessage, wantCreate)
	}
	const wantReset = "Password reset. Share the new temporary password with the user. They must pick a new password when they log in."
	if ResetPasswordMessage != wantReset {
		t.Errorf("ResetPasswordMessage = %q, want %q", ResetPasswordMessage, wantReset)
	}
	// The old words said the change was up to the user.
	for _, old := range []string{
		"They should change it after they log in, on the Account page.",
		"Password reset. Share the new temporary password.",
	} {
		for _, s := range []string{CreateUserMessage, ResetPasswordMessage} {
			if strings.Contains(s, old) {
				t.Errorf("%q still holds the old words %q", s, old)
			}
		}
	}
}

// lo24Login logs in through the router and returns the token and whether
// the answer says the user must pick a new password.
func lo24Login(t *testing.T, h http.Handler, user, password string) (string, bool) {
	t.Helper()
	rw := walkCCall(t, h, "", http.MethodPost, "/api/v1/auth/login", map[string]string{"username": user, "password": password})
	if rw.Code != http.StatusOK {
		t.Fatalf("login %s: %d %s", user, rw.Code, rw.Body.String())
	}
	var got struct {
		Token              string `json:"token"`
		MustChangePassword *bool  `json:"must_change_password"`
	}
	if err := json.Unmarshal(rw.Body.Bytes(), &got); err != nil {
		t.Fatalf("login answer: %v", err)
	}
	if got.MustChangePassword == nil {
		t.Fatalf("the login answer has no must_change_password: %s", rw.Body.String())
	}
	t.Cleanup(func() { deleteSessionForTest(got.Token) })
	return got.Token, *got.MustChangePassword
}

// assertRefusedUntilNewPassword checks rw is the LO-24 refusal.
func assertRefusedUntilNewPassword(t *testing.T, what string, rw *httptest.ResponseRecorder) {
	t.Helper()
	if rw.Code != http.StatusForbidden {
		t.Errorf("%s: %d %s, want 403", what, rw.Code, rw.Body.String())
		return
	}
	var body map[string]any
	_ = json.Unmarshal(rw.Body.Bytes(), &body)
	if body["code"] != "must_change_password" || body["error"] != lo24Refusal {
		t.Errorf("%s: body = %s, want code must_change_password and the exact sentence", what, rw.Body.String())
	}
}

// lo24StreamCall calls a streaming route and gives up after two seconds, so
// a stream that is not refused ends the test with a failure, not a hang.
func lo24StreamCall(h http.Handler, path string) *httptest.ResponseRecorder {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, req)
	return rw
}

func isRefusedUntilNewPassword(rw *httptest.ResponseRecorder) bool {
	return rw.Code == http.StatusForbidden && strings.Contains(rw.Body.String(), "must_change_password")
}

func meSaysMustChange(t *testing.T, h http.Handler, token string) bool {
	t.Helper()
	rw := walkCCall(t, h, token, http.MethodGet, "/api/v1/users/me", nil)
	if rw.Code != http.StatusOK {
		t.Fatalf("GET /users/me: %d %s", rw.Code, rw.Body.String())
	}
	var me struct {
		MustChangePassword *bool `json:"must_change_password"`
	}
	_ = json.Unmarshal(rw.Body.Bytes(), &me)
	if me.MustChangePassword == nil {
		t.Fatalf("GET /users/me has no must_change_password: %s", rw.Body.String())
	}
	return *me.MustChangePassword
}

func TestLO24_NewUserIsRefusedUntilANewPassword(t *testing.T) {
	srv, h := walkCServer(t, "viewer")
	admin := walkCLogin(t, srv, "root-admin")

	rw := walkCCall(t, h, admin, http.MethodPost, "/api/v1/users", map[string]string{"username": "carol", "role": "operator"})
	if rw.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rw.Code, rw.Body.String())
	}
	var created map[string]any
	_ = json.Unmarshal(rw.Body.Bytes(), &created)
	temp, _ := created["temp_password"].(string)
	if created["message"] != CreateUserMessage {
		t.Errorf("message = %v, want %q", created["message"], CreateUserMessage)
	}

	token, must := lo24Login(t, h, "carol", temp)
	if !must {
		t.Fatal("the login answer says a new user need not pick a new password")
	}
	if !meSaysMustChange(t, h, token) {
		t.Error("GET /users/me says a new user need not pick a new password")
	}

	assertRefusedUntilNewPassword(t, "GET /clusters", walkCCall(t, h, token, http.MethodGet, "/api/v1/clusters", nil))
	assertRefusedUntilNewPassword(t, "POST /tokens", walkCCall(t, h, token, http.MethodPost, "/api/v1/tokens", map[string]string{"name": "carols-key"}))
	assertRefusedUntilNewPassword(t, "PUT /users/me/github-token", walkCCall(t, h, token, http.MethodPut, "/api/v1/users/me/github-token", map[string]string{"token": "x"}))
	// The audit stream takes its token in the address. If it is let through
	// it streams until the client goes away, so the call has a time limit.
	assertRefusedUntilNewPassword(t, "GET /audit/stream", lo24StreamCall(h, "/api/v1/audit/stream?token="+token))

	// A wrong current password changes nothing and keeps the refusal.
	if rw := walkCCall(t, h, token, http.MethodPost, "/api/v1/auth/update-password",
		map[string]string{"current_password": "not-the-temp-password", "new_password": "carol-own-password-1"}); rw.Code != http.StatusUnauthorized {
		t.Fatalf("change with a wrong current password: %d %s", rw.Code, rw.Body.String())
	}
	assertRefusedUntilNewPassword(t, "GET /clusters after a wrong change", walkCCall(t, h, token, http.MethodGet, "/api/v1/clusters", nil))

	if rw := walkCCall(t, h, token, http.MethodPost, "/api/v1/auth/update-password",
		map[string]string{"current_password": temp, "new_password": "carol-own-password-1"}); rw.Code != http.StatusOK {
		t.Fatalf("change the password: %d %s", rw.Code, rw.Body.String())
	}

	// The same login goes on, and is no longer refused.
	if rw := walkCCall(t, h, token, http.MethodGet, "/api/v1/clusters", nil); isRefusedUntilNewPassword(rw) {
		t.Errorf("after the change GET /clusters is still refused: %s", rw.Body.String())
	}
	if meSaysMustChange(t, h, token) {
		t.Error("after the change GET /users/me still says a new password is needed")
	}
	if _, must := lo24Login(t, h, "carol", "carol-own-password-1"); must {
		t.Error("after the change the login answer still says a new password is needed")
	}
}

func TestLO24_ResetUserIsRefusedAndMayLogOut(t *testing.T) {
	srv, h := walkCServer(t, "viewer")
	admin := walkCLogin(t, srv, "root-admin")

	rw := walkCCall(t, h, admin, http.MethodPost, "/api/v1/users/bob/reset-password", nil)
	if rw.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rw.Code, rw.Body.String())
	}
	var reset map[string]any
	_ = json.Unmarshal(rw.Body.Bytes(), &reset)
	if reset["message"] != ResetPasswordMessage {
		t.Errorf("message = %v, want %q", reset["message"], ResetPasswordMessage)
	}
	temp, _ := reset["temp_password"].(string)

	token, must := lo24Login(t, h, "bob", temp)
	if !must {
		t.Fatal("the login answer says a reset user need not pick a new password")
	}
	assertRefusedUntilNewPassword(t, "GET /clusters", walkCCall(t, h, token, http.MethodGet, "/api/v1/clusters", nil))

	if rw := walkCCall(t, h, token, http.MethodPost, "/api/v1/auth/logout", nil); rw.Code != http.StatusOK {
		t.Fatalf("log out: %d %s", rw.Code, rw.Body.String())
	}
	if rw := walkCCall(t, h, token, http.MethodGet, "/api/v1/users/me", nil); rw.Code != http.StatusUnauthorized {
		t.Errorf("after log out GET /users/me: %d, want 401", rw.Code)
	}
}

func TestLO24_AnAPIKeyIsNotRefused(t *testing.T) {
	// A key has no password, and the user cannot make one while marked. A
	// key the admin chose to keep at the reset goes on working.
	srv, h := walkCServer(t, "operator")
	admin := walkCLogin(t, srv, "root-admin")
	bob := walkCLogin(t, srv, "bob")

	rw := walkCCall(t, h, bob, http.MethodPost, "/api/v1/tokens", map[string]string{"name": "bobs-key"})
	if rw.Code != http.StatusCreated && rw.Code != http.StatusOK {
		t.Fatalf("create key: %d %s", rw.Code, rw.Body.String())
	}
	var key map[string]any
	_ = json.Unmarshal(rw.Body.Bytes(), &key)
	plain, _ := key["token"].(string)
	if plain == "" {
		t.Fatalf("no key in the answer: %s", rw.Body.String())
	}

	if rw := walkCCall(t, h, admin, http.MethodPost, "/api/v1/users/bob/reset-password", map[string]bool{"revoke_api_keys": false}); rw.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rw.Code, rw.Body.String())
	}
	if !srv.authStore.MustChangePassword("bob") {
		t.Fatal("the reset did not mark bob")
	}

	if rw := walkCCall(t, h, plain, http.MethodGet, "/api/v1/clusters", nil); isRefusedUntilNewPassword(rw) {
		t.Errorf("the kept key is refused: %s", rw.Body.String())
	}
	if meSaysMustChange(t, h, plain) {
		t.Error("GET /users/me for a key says it must pick a new password")
	}
}

func TestLO24_OthersAreNotRefused(t *testing.T) {
	srv, h := walkCServer(t, "viewer")
	admin := walkCLogin(t, srv, "root-admin")
	if rw := walkCCall(t, h, admin, http.MethodPost, "/api/v1/users/bob/reset-password", nil); rw.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rw.Code, rw.Body.String())
	}
	// The admin who did the reset is not marked.
	if rw := walkCCall(t, h, admin, http.MethodGet, "/api/v1/clusters", nil); isRefusedUntilNewPassword(rw) {
		t.Errorf("the admin is refused after resetting someone else: %s", rw.Body.String())
	}
	if _, must := lo24Login(t, h, "root-admin", walkCPassword); must {
		t.Error("the admin's login says they must pick a new password")
	}
}

func TestLO24_TheRefusalOnlyLooksAtLogins(t *testing.T) {
	// Today a key can never carry a user's name (AuthenticateToken refuses
	// one that does), so the key test above would pass even without the
	// login-only rule. This test checks that rule by itself: a call that came
	// in with a key is never refused, even when the name on it is a marked
	// user's.
	srv, _ := walkCServer(t, "viewer")
	if _, err := srv.authStore.ResetPassword("bob"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if !srv.authStore.MustChangePassword("bob") {
		t.Fatal("the reset did not mark bob")
	}
	for _, c := range []struct {
		kind    string
		refused bool
	}{
		{authKindAPIKey, false},
		{authKindLogin, true},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/clusters", nil)
		req.Header.Set("X-Sharko-User", "bob")
		req.Header.Set(authKindHeader, c.kind)
		rw := httptest.NewRecorder()
		if got := srv.refuseUntilNewPassword(rw, req); got != c.refused {
			t.Errorf("kind %q: refused = %v, want %v", c.kind, got, c.refused)
		}
	}
}
