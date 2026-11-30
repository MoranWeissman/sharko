package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// LO-86: good logins never use up the login allowance, so a first login is
// not refused because of earlier good ones. Only failed logins count.
func TestLogin_OnlyFailedAttemptsCount(t *testing.T) {
	srv := newTestServer()
	if err := srv.authStore.AddUser("alice", "correct-horse-battery-staple", "admin"); err != nil {
		t.Fatalf("AddUser: %v", err)
	}
	h := NewRouter(srv, nil)
	try := func(pw string) (int, string) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
			strings.NewReader(`{"username":"alice","password":"`+pw+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "198.51.100.77:4000"
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr.Code, rr.Body.String()
	}
	for i := 0; i < 12; i++ {
		if code, body := try("correct-horse-battery-staple"); code != http.StatusOK {
			t.Fatalf("good login %d: got %d (%s), want 200", i, code, body)
		}
	}
	for i := 0; i < 5; i++ {
		if code, _ := try("wrong"); code != http.StatusUnauthorized {
			t.Fatalf("bad login %d: got %d want 401", i, code)
		}
	}
	code, body := try("correct-horse-battery-staple")
	if code != http.StatusTooManyRequests {
		t.Fatalf("after 5 failures: got %d want 429", code)
	}
	if !strings.Contains(body, "too many failed login attempts, please try again later") {
		t.Fatalf("429 text wrong: %s", body)
	}
	if strings.Contains(body, `"too many login attempts, please try again later"`) {
		t.Fatalf("old 429 text came back: %s", body)
	}
}
