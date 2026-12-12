package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/gitprovider"
)

func repoStatusReasonFor(t *testing.T, gp gitprovider.GitProvider) string {
	t.Helper()
	srv := newTestServer()
	srv.connSvc.SetGitProviderOverride(gp)
	router := NewRouter(srv, nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/repo/status", nil))
	var body map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["initialized"] != false {
		t.Fatalf("initialized must be false, got %v", body["initialized"])
	}
	r, _ := body["reason"].(string)
	return r
}

// Each way a Git read can fail gets its own reason, and the TLS reason is kept
// for certificate problems only.
func TestRepoStatus_GitReadFailureReasons(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"host said 401", &gitprovider.HTTPStatusError{Status: 401, Err: errors.New("x")}, "git_auth_failed"},
		{"host did not answer", errors.New("dial tcp 10.0.0.1:443: connect: connection refused"), "git_unreachable"},
		{"certificate problem", errors.New("tls: failed to verify certificate: x509: certificate signed by unknown authority"), "connection_error"},
		{"something else", errors.New("the host said a strange thing"), "git_error"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := repoStatusReasonFor(t, &handlerFakeGitProvider{files: map[string][]byte{}, getErr: c.err})
			if got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

// The real Gitea provider with a wrong token: every call answers 401, and the
// status must say the Git host did not accept the token, not "no connection".
func TestRepoStatus_GiteaWrongToken_IsGitAuthFailed(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"message":"user does not exist [uid: 0, name: ]"}`))
	}))
	defer fake.Close()
	gp, err := gitprovider.NewGiteaProvider(fake.URL, "o", "r", "bad")
	if err != nil {
		t.Fatalf("building the provider must not fail on a bad token: %v", err)
	}
	if got := repoStatusReasonFor(t, gp); got != "git_auth_failed" {
		t.Fatalf("got %q, want git_auth_failed", got)
	}
}

// Nothing saved at all stays no_connection.
func TestRepoStatus_NothingSaved_IsNoConnection(t *testing.T) {
	srv := newTestServer()
	router := NewRouter(srv, nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/repo/status", nil))
	var body map[string]interface{}
	_ = json.NewDecoder(w.Body).Decode(&body)
	if body["reason"] != "no_connection" {
		t.Fatalf("got %v", body["reason"])
	}
}
