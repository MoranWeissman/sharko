package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestTestCluster_NoSecretsBackend_BUG035 asserts that POST /clusters/{name}/test
// returns a structured 503 body with `error_code: "no_secrets_backend"` and an
// actionable error message when no credentials provider is configured.
//
// Background (BUG-035): the previous code returned a 503 with the bare
// message "no credentials provider configured". The UI surfaced that as the
// cluster being "Unreachable" — but the cluster wasn't unreachable, the
// *test feature* was unavailable because no secrets backend was wired up.
// The UI now keys off `error_code` to render a distinct "test unavailable"
// state with a path to Settings → Secrets Provider; this test pins the contract.
func TestTestCluster_NoSecretsBackend_BUG035(t *testing.T) {
	srv := newIsolatedTestServer(t)
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(map[string]bool{"deep": false})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/any-cluster/test", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	var resp map[string]string
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if resp["error_code"] != "no_secrets_backend" {
		t.Errorf("error_code = %q, want %q (BUG-035: UI keys off this field)", resp["error_code"], "no_secrets_backend")
	}
	if resp["error"] == "" {
		t.Errorf("error message should be non-empty (BUG-035: must be actionable, not bare 'no credentials provider configured')")
	}
	// The message names the real Settings item that holds the secrets
	// backend (Secrets Provider) and only backends Sharko really has (I2:
	// it used to say Settings → Connections and list Vault and file-store).
	const wantErr = "Cluster connectivity test needs a secrets backend (ArgoCD, AWS Secrets Manager or Kubernetes Secrets). Choose one in Settings → Secrets Provider to turn testing on."
	const wantHint = "choose a secrets backend in Settings → Secrets Provider"
	if resp["error"] != wantErr {
		t.Errorf("error = %q, want exactly %q", resp["error"], wantErr)
	}
	if resp["hint"] != wantHint {
		t.Errorf("hint = %q, want exactly %q", resp["hint"], wantHint)
	}
	for _, old := range []string{"Settings → Connections", "Vault", "file-store"} {
		if strings.Contains(resp["error"]+resp["hint"], old) {
			t.Errorf("message still carries the old words %q: %q / %q", old, resp["error"], resp["hint"])
		}
	}
}
