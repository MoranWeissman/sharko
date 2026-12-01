package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// failingBranchGP is the takeover fake whose branch create fails, so an
// un-adopt cannot open its pull request.
type failingBranchGP struct{ *takeoverFakeGP }

func (f failingBranchGP) CreateBranch(context.Context, string, string) error {
	return errors.New("git host refused the branch")
}

func adoptedSecretForUnadopt(name string) *corev1.Secret {
	s := brownfieldSecret(name, map[string]string{"app.kubernetes.io/managed-by": "sharko"},
		map[string]string{orchestrator.AnnotationAdopted: "true"})
	return s
}

// LO-91: an un-adopt that did not happen answered 200 with status "failed",
// so a script reading only the status code took it as done.
func TestUnadopt_GitFails_IsNotA200(t *testing.T) {
	gp := newTakeoverFakeGP()
	gp.files[orchestrator.V4ManagedClustersPath] = []byte("clusters:\n  - name: prod-eu\n")
	_, router, _ := takeoverTestServer(t, failingBranchGP{gp}, []*corev1.Secret{adoptedSecretForUnadopt("prod-eu")}, fakeAppSetReader{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/unadopt", "admin",
		map[string]interface{}{"yes": true}))
	if w.Code != http.StatusBadGateway {
		t.Fatalf("got %d, want 502 (body=%s)", w.Code, w.Body.String())
	}
	var body unadoptFailedResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "failed" || body.Name != "prod-eu" {
		t.Fatalf("result fields lost: %+v", body)
	}
	// "error" is the plain sentence both the CLI and the UI print.
	if body.Error != orchestrator.UnadoptGitFailedMessage || body.Message != orchestrator.UnadoptGitFailedMessage {
		t.Fatalf("error = %q, message = %q", body.Error, body.Message)
	}
	if body.Detail == "" {
		t.Fatal("the technical reason is gone")
	}
}

func TestUnadoptFailedHTTPStatus(t *testing.T) {
	if got := unadoptFailedHTTPStatus(&orchestrator.UnadoptClusterResult{Status: "failed", Code: orchestrator.UnadoptCodeOtherRemovalWaiting}); got != http.StatusConflict {
		t.Fatalf("another removal waiting: %d, want 409", got)
	}
	if got := unadoptFailedHTTPStatus(&orchestrator.UnadoptClusterResult{Status: "failed"}); got != http.StatusBadGateway {
		t.Fatalf("git or mark failed: %d, want 502", got)
	}
}
