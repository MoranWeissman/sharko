package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// mf_review2_provider_list_test.go — MF review 2, finding 5.
//
// GET /api/v1/providers/clusters answered a failed list of the credentials
// backend with credsafe.Sentence(err), which is the backend's own text for
// any error that is not marked as a credentials error. The raw answer guard
// did not look at credsafe.Sentence. Now the answer is Sharko's sentence,
// and the guard flags credsafe.Sentence inside an answer.
func TestProviderClusters_ListFails_AnswerIsSharkoWords(t *testing.T) {
	srv := newDoctorTestServer(t)
	srv.connSvc.SetArgocdClientOverride(&discoverFakeArgocd{})
	installCredProvider(srv, failingCredProvider{err: errors.New("zz9-provider-words dial tcp 10.9.9.9:443")}, nil, nil)

	req := withRole(httptest.NewRequest(http.MethodGet, "/api/v1/providers/clusters", nil), "operator")
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body %s", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if got, want := body["error"], "failed to list provider clusters: "+orchestrator.ServerLogHasMoreReason; got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
	for _, bad := range []string{"zz9", "10.9.9.9", "dial tcp"} {
		if strings.Contains(w.Body.String(), bad) {
			t.Errorf("the answer carries the backend's words %q: %s", bad, w.Body.String())
		}
	}
}
