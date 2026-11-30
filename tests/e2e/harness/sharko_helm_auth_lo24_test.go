//go:build e2e

package harness

// Leftover LO-24: the first admin from a helm install must pick a new
// password before Sharko does anything else for them. The harness reads the
// mark from the login answer and picks one, the way a real admin would.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLO24_LoginToHelmSharkoReadsTheMark(t *testing.T) {
	for _, want := range []bool{true, false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok", "must_change_password": want})
		}))
		token, must, err := loginToHelmSharko(srv.URL, "admin", "pw")
		srv.Close()
		if err != nil {
			t.Fatalf("login: %v", err)
		}
		if token != "tok" || must != want {
			t.Errorf("got token %q must %v, want tok %v", token, must, want)
		}
	}
}

func TestLO24_ChangeHelmSharkoPasswordSendsTheChange(t *testing.T) {
	var got map[string]string
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/auth/update-password" {
			t.Errorf("called %s %s", r.Method, r.URL.Path)
		}
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"status":"password updated"}`))
	}))
	defer srv.Close()
	if err := changeHelmSharkoPassword(srv.URL, "tok", "old-pw", "new-pw"); err != nil {
		t.Fatalf("change: %v", err)
	}
	if auth != "Bearer tok" || got["current_password"] != "old-pw" || got["new_password"] != "new-pw" {
		t.Errorf("auth %q body %v", auth, got)
	}
}

func TestLO24_ChangeHelmSharkoPasswordReportsARefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"current password is incorrect"}`))
	}))
	defer srv.Close()
	if err := changeHelmSharkoPassword(srv.URL, "tok", "old-pw", "new-pw"); err == nil {
		t.Fatal("a refused change returned no error")
	}
}
