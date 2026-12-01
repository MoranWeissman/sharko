package api

// MF-REVIEW2 1/17. Two ArgoCD connections called "prod". Every answer that
// reads the cluster's connection must say so, with the rename advice, and
// keep its status code. Before, the take over checks answered "Sharko could
// not read the cluster's ArgoCD connection", which tells the person nothing
// they can fix. The answer names neither Secret: an ArgoCD-made Secret name
// carries the server address.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

const wantTwoProdConnections = "ArgoCD has 2 connections called \"prod\", so Sharko will not guess which one you mean. Rename the cluster in one of them (the name field inside the ArgoCD cluster Secret), then try again."

// twoProdConnections is two ArgoCD cluster Secrets whose name field is
// both "prod".
func twoProdConnections() []*corev1.Secret {
	a := brownfieldSecret("prod", map[string]string{"env": "prod"}, nil)
	a.Name = "cluster-10.0.0.7-1"
	b := brownfieldSecret("prod", map[string]string{"env": "prod"}, nil)
	b.Name = "cluster-10.0.0.8-2"
	return []*corev1.Secret{a, b}
}

func assertTwoProdAnswer(t *testing.T, w *httptest.ResponseRecorder, wantStatus int) {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("got %d, want %d (body=%s)", w.Code, wantStatus, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["error"] != wantTwoProdConnections {
		t.Errorf("error:\n got %q\nwant %q", body["error"], wantTwoProdConnections)
	}
	for _, banned := range []string{"10.0.0.7", "10.0.0.8", "cluster-10", orchestrator.ConnectionReadFailedError, "error Kubernetes gave", "files in Git"} {
		if strings.Contains(w.Body.String(), banned) {
			t.Errorf("the answer carries %q: %s", banned, w.Body.String())
		}
	}
}

func TestTakeoverPreflight_TwoConnectionsSameName_SaysRename(t *testing.T) {
	_, router, _ := takeoverTestServer(t, newTakeoverFakeGP(), twoProdConnections(), fakeAppSetReader{})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/prod/takeover/preflight", "admin", nil))
	assertTwoProdAnswer(t, w, http.StatusServiceUnavailable)
}

func TestTakeoverDropLabels_TwoConnectionsSameName_SaysRename(t *testing.T) {
	_, router, _ := takeoverTestServer(t, newTakeoverFakeGP(), twoProdConnections(), fakeAppSetReader{})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod/takeover/legacy-labels/drop", "admin", nil))
	assertTwoProdAnswer(t, w, http.StatusBadGateway)
}
