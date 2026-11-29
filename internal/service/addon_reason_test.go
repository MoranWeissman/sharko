package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/argocd"
	"github.com/MoranWeissman/sharko/internal/credsafe"
)

const reasonSecret = "sentinel-token-4471-not-real"

// An add-on with broken YAML sits at Unknown with ArgoCD's ComparisonError on
// it. ArgoCD's message quotes the repository (token inside) and the YAML
// parser's words. The page must get Sharko's own sentence and none of that.
func TestGetAddonDetail_BrokenYAMLGetsSharkosReason_NeverArgocdText(t *testing.T) {
	msg := "Failed to load target state: failed to generate manifest: rpc error: https://x-access-token:" +
		reasonSecret + "@github.com/acme/repo.git yaml: line 3: mapping values are not allowed in this context"
	apps := map[string]interface{}{"items": []map[string]interface{}{{
		"metadata": map[string]interface{}{"name": "podinfo-missing", "namespace": "argocd"},
		"spec": map[string]interface{}{"sources": []map[string]interface{}{
			{"repoURL": "https://git.example/repo", "targetRevision": "main", "ref": "values"},
			{"repoURL": "https://stefanprodan.github.io/podinfo", "chart": "podinfo", "targetRevision": "99.0.0"},
		}},
		"status": map[string]interface{}{
			"sync":       map[string]interface{}{"status": "Unknown"},
			"health":     map[string]interface{}{"status": "Healthy"},
			"conditions": []map[string]interface{}{{"type": "ComparisonError", "message": msg}},
		},
	}}}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(apps)
	}))
	t.Cleanup(ts.Close)
	ac := argocd.NewClient(ts.URL, "fake-token", false)

	resp, err := NewAddonService("").GetAddonDetail(context.Background(), "podinfo", walk4Repo(t), ac)
	if err != nil {
		t.Fatalf("GetAddonDetail: %v", err)
	}
	var reason string
	for _, d := range resp.Addon.Applications {
		if d.ClusterName == "missing" {
			reason = d.Reason
		}
	}
	if reason != credsafe.ArgocdReasonComparison {
		t.Errorf("reason = %q, want %q", reason, credsafe.ArgocdReasonComparison)
	}
	body, _ := json.Marshal(resp)
	for _, bad := range []string{reasonSecret, "x-access-token", "mapping values", "rpc error"} {
		if strings.Contains(string(body), bad) {
			t.Errorf("the response carries ArgoCD's own text %q: %s", bad, body)
		}
	}
}
