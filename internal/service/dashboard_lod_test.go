package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/argocd"
)

// LO-40: when ArgoCD refuses Sharko's token, the cluster list cannot be read.
// The Git clusters must then count as "unknown", so the pie's total is not 0.
func TestGetStats_ArgoCDRefusesToken_ClustersCountAsUnknown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	ac := argocd.NewClient(srv.URL, "refused-token", true)

	svc := NewDashboardService(NewConnectionService(&inMemoryConnStore{}), "")
	resp, err := svc.GetStats(context.Background(), dashboardClassificationFixture(t), ac)
	if err != nil {
		t.Fatalf("GetStats returned error: %v", err)
	}
	if resp.Clusters.Total != 2 {
		t.Errorf("Total = %d, want 2 (both clusters are in Git)", resp.Clusters.Total)
	}
	if resp.Clusters.Unknown != 2 {
		t.Errorf("Unknown = %d, want 2: with no answer from ArgoCD every Git cluster has an unknown state", resp.Clusters.Unknown)
	}
	sum := resp.Clusters.Connected + resp.Clusters.Pending + resp.Clusters.Untested +
		resp.Clusters.Missing + resp.Clusters.Failed + resp.Clusters.Unknown
	if sum != resp.Clusters.Total {
		t.Errorf("state counts add up to %d, want the total %d", sum, resp.Clusters.Total)
	}
}

// LO-40: a cluster ArgoCD knows but Git does not list is counted apart, and
// ArgoCD's own in-cluster entry is not counted.
func TestGetStats_ArgoCDOnlyClustersAreCounted(t *testing.T) {
	ac := argocdClustersStub(t, map[string]string{
		"with-addon": "Successful",
		"no-addons":  "Unknown",
		"unmanaged":  "Successful",
		"in-cluster": "Successful",
	})
	svc := NewDashboardService(NewConnectionService(&inMemoryConnStore{}), "")
	resp, err := svc.GetStats(context.Background(), dashboardClassificationFixture(t), ac)
	if err != nil {
		t.Fatalf("GetStats returned error: %v", err)
	}
	if resp.Clusters.ArgocdOnly != 1 {
		t.Errorf("ArgocdOnly = %d, want 1 (the in-cluster entry must not count)", resp.Clusters.ArgocdOnly)
	}
	if resp.Clusters.Total != 2 || resp.Clusters.Unknown != 0 {
		t.Errorf("Total=%d Unknown=%d, want 2 and 0", resp.Clusters.Total, resp.Clusters.Unknown)
	}
}

// LO-126: Sharko's own apps are not add-on apps. The Dashboard and
// Observability must count the same add-on apps.
func TestIsInfrastructureApp_LeavesOutSharkosOwnApps(t *testing.T) {
	for _, name := range []string{"connectivity-check-prod-eu", "sharko-engine", "cluster-addons-bootstrap"} {
		if !isInfrastructureApp(name) {
			t.Errorf("%q is Sharko's own app and must not be counted as an add-on app", name)
		}
	}
	for _, name := range []string{"cert-manager-prod-eu", "podinfo-legacy-1"} {
		if isInfrastructureApp(name) {
			t.Errorf("%q is an add-on app and must be counted", name)
		}
	}
}
