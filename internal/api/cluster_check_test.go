package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"k8s.io/client-go/kubernetes/fake"

	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/notifications"
	"github.com/MoranWeissman/sharko/internal/observations"
	"github.com/MoranWeissman/sharko/internal/verify"
)

func argoClustersServer(t *testing.T, items []map[string]any) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/clusters" {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func probeServer(t *testing.T, items []map[string]any, results map[string]verify.Result) *Server {
	t.Helper()
	ts := argoClustersServer(t, items)
	s := newServerWithArgocdAddress(t, ts.URL, "tok")
	store := observations.NewStore(fake.NewSimpleClientset(), "sharko")
	for name, r := range results {
		if err := store.RecordTestResult(context.Background(), name, r); err != nil {
			t.Fatal(err)
		}
	}
	s.SetObservationsStore(store)
	return s
}

func problemFor(res notifications.ClusterConnectionResult, name string) (notifications.ClusterProblem, bool) {
	for _, p := range res.Failing {
		if p.Cluster == name {
			return p, true
		}
	}
	return notifications.ClusterProblem{}, false
}

// The probe's three cases: a saved Sharko failure with ArgoCD happy, ArgoCD
// failing with a saved pass, and neither.
func TestClusterConnectionProbe_Cases(t *testing.T) {
	items := []map[string]any{
		{"name": "bad-login", "server": "https://a", "info": map[string]any{"connectionState": map[string]any{"status": "Successful"}}},
		{"name": "argo-down", "server": "https://b", "info": map[string]any{"connectionState": map[string]any{"status": "Failed"}}},
		{"name": "fine", "server": "https://c", "info": map[string]any{"connectionState": map[string]any{"status": "Successful"}}},
	}
	s := probeServer(t, items, map[string]verify.Result{
		"bad-login": {Stage: "stage1", Success: false, ErrorCode: verify.ERR_AUTH},
		"argo-down": {Stage: "stage1", Success: true},
		"fine":      {Stage: "stage1", Success: true},
	})
	res := s.ClusterConnectionProbe(context.Background())
	if !res.Determined {
		t.Fatal("probe came back undetermined")
	}
	if p, ok := problemFor(res, "bad-login"); !ok || p.Reason != notifications.ReasonCredentials {
		t.Errorf("bad-login: got %+v ok=%v, want failing with credentials", p, ok)
	}
	if p, ok := problemFor(res, "argo-down"); !ok || p.Reason != notifications.ReasonUnreachable {
		t.Errorf("argo-down: got %+v ok=%v, want failing with unreachable", p, ok)
	}
	if _, ok := problemFor(res, "fine"); ok {
		t.Errorf("fine: reported as failing")
	}
}

func TestClusterConnectionProbe_ArgoUnreadableIsUndetermined(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }))
	defer ts.Close()
	s := newServerWithArgocdAddress(t, ts.URL, "tok")
	if res := s.ClusterConnectionProbe(context.Background()); res.Determined {
		t.Fatal("an unreadable cluster list must be undetermined")
	}
}

func lastOutcome(t *testing.T, s *Server, name string) (string, string) {
	t.Helper()
	o, err := s.obsStore.GetObservation(context.Background(), name)
	if err != nil || o == nil {
		t.Fatalf("no observation for %s: %v", name, err)
	}
	return o.LastTestOutcome, o.LastTestErrorCode
}

func TestRecordReadOnlyCheck_Rules(t *testing.T) {
	ctx := context.Background()
	fail := verify.Result{Stage: "stage1", Success: false, ErrorCode: verify.ERR_AUTH}
	pass := verify.Result{Stage: "stage1", Success: true}

	t.Run("a failure is always saved", func(t *testing.T) {
		s := probeServer(t, nil, nil)
		s.recordReadOnlyCheck(ctx, "c1", fail)
		if o, code := lastOutcome(t, s, "c1"); o != "failure" || code != "ERR_AUTH" {
			t.Fatalf("got %s/%s", o, code)
		}
	})
	t.Run("a pass after an auth failure is saved (the fix clears it)", func(t *testing.T) {
		s := probeServer(t, nil, map[string]verify.Result{"c1": fail})
		s.recordReadOnlyCheck(ctx, "c1", pass)
		if o, _ := lastOutcome(t, s, "c1"); o != "success" {
			t.Fatalf("outcome = %s, want success", o)
		}
	})
	t.Run("a pass never wipes a write-permission failure", func(t *testing.T) {
		s := probeServer(t, nil, map[string]verify.Result{"c1": {Stage: "stage1", Success: false, ErrorCode: verify.ERR_RBAC}})
		s.recordReadOnlyCheck(ctx, "c1", pass)
		if o, code := lastOutcome(t, s, "c1"); o != "failure" || code != "ERR_RBAC" {
			t.Fatalf("got %s/%s, want the RBAC failure kept", o, code)
		}
	})
	t.Run("a pass with nothing saved saves nothing", func(t *testing.T) {
		s := probeServer(t, nil, nil)
		s.recordReadOnlyCheck(ctx, "c1", pass)
		if o, _ := s.obsStore.GetObservation(ctx, "c1"); o != nil {
			t.Fatalf("saved %+v", o)
		}
	})
}

// A cluster page tells "Reachable" next to a red badge unless a failed test
// with no healthy addon counts as failing.
func TestApplyObsFields_FailedTestNoHealthyAddonIsTestFailing(t *testing.T) {
	c := &models.Cluster{Name: "new-one"}
	applyObsFields(c, &observations.Observation{LastTestStage: "stage1", LastTestOutcome: "failure", LastTestErrorCode: "ERR_NETWORK"}, false)
	if !c.TestFailing {
		t.Fatal("test_failing = false for a failed test on a cluster with no healthy addon")
	}
	if c.SharkoStatus != "Unreachable" || c.TestErrorCode != "ERR_NETWORK" {
		t.Fatalf("got status=%q code=%q", c.SharkoStatus, c.TestErrorCode)
	}
}
