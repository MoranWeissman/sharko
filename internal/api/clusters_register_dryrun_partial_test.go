package api

// clusters_register_dryrun_partial_test.go — LO-7 R5 (epic video-leftovers,
// 2026-10-18).
//
// A register dry run whose Git read fails (not "file not found") used to
// answer 502 with a Go error, while the real registration answers 207 with a
// "partial" result and failed step read_cluster_registry. The dry run now
// answers the same way.

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/providers"
)

func TestRegisterCluster_DryRunGitReadErrorAnswers207Partial(t *testing.T) {
	fake := &recordingCredProvider{kc: &providers.Kubeconfig{Server: "https://fetched.example.com"}}
	srv := newRegisterBackendTestServer(t, fake)
	srv.connSvc.SetGitProviderOverride(&handlerFakeGitProvider{getErr: errors.New("the git host did not answer")})
	router := NewRouter(srv, nil)

	body, _ := json.Marshal(map[string]interface{}{
		"name":         "prod-eu",
		"creds_source": "secret-kubeconfig",
		"dry_run":      true,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusMultiStatus {
		t.Fatalf("status = %d, want 207 (body=%s)", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp["status"] != "partial" || resp["failed_step"] != "read_cluster_registry" {
		t.Errorf("status %v failed_step %v, want partial / read_cluster_registry", resp["status"], resp["failed_step"])
	}
	const want = "Sharko could not read the cluster registry from Git, so it could not show what registering this cluster would change. Nothing was changed. Try again once Git is reachable."
	if resp["message"] != want {
		t.Errorf("message:\n got: %v\nwant: %q", resp["message"], want)
	}
	if _, ok := resp["dry_run"]; ok {
		t.Errorf("a preview came back for a registry Sharko could not read: %v", resp["dry_run"])
	}
	// LO L3: the error names the file and the cluster in Sharko's own
	// words; the Git host's words stay in the server log. This test server
	// has no base branch set, so Git reads the repository's default branch
	// and the sentence says so.
	const wantErr = "Sharko could not read configuration/managed-clusters.yaml from the repository's default branch, so it could not show what registering cluster prod-eu would change. The server log has more detail."
	e, _ := resp["error"].(string)
	if e != wantErr {
		t.Errorf("error:\n got: %q\nwant: %q", e, wantErr)
	}
	if strings.Contains(e, "the git host did not answer") || strings.Contains(e, "from the  branch") {
		t.Errorf("the error still carries the Git host's words or an empty branch name: %q", e)
	}
}
