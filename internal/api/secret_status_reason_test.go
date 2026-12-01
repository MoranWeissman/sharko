package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MoranWeissman/sharko/internal/secrets"
)

// LO-84: "Errors: 1" must come with the reason, in the safe sentence only.
func TestReconcileStatus_ErrorsComeWithTheReason_LO84(t *testing.T) {
	srv := newTestServer()
	srv.SetSecretReconciler(&fakeReconciler{
		stats:            secrets.ReconcileStats{Checked: 3, Errors: 1, Duration: "1s", LastRun: time.Now()},
		lastError:        "Sharko could not read the credentials for this cluster.",
		lastErrorCluster: "prod-eu",
	})
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/secrets/status", nil))
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body["last_error"] != "Sharko could not read the credentials for this cluster." || body["last_error_cluster"] != "prod-eu" {
		t.Errorf("reason missing: %s", w.Body.String())
	}
}

// A run with no errors carries no reason, even if an old one is remembered.
func TestReconcileStatus_NoErrorsNoReason_LO84(t *testing.T) {
	srv := newTestServer()
	srv.SetSecretReconciler(&fakeReconciler{stats: secrets.ReconcileStats{Checked: 3, LastRun: time.Now()}, lastError: "old"})
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/secrets/status", nil))
	if strings.Contains(w.Body.String(), "last_error") {
		t.Errorf("reason shown for a clean run: %s", w.Body.String())
	}
}
