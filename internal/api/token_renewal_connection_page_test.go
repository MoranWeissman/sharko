package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/clusterreconciler"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"k8s.io/client-go/kubernetes/fake"
)

// LO-122: the renewal warning on the connection page, through the real
// endpoint. The function-level test (token_renewal_everywhere_test.go) builds
// the view by hand; this one goes through GET
// /clusters/{name}/connection-reconciliation, so a handler that stopped
// passing the reconciler's mark on would fail here.
//
// ArgoCD says "Successful" for the cluster (the old token still works) while
// the renewal is failing: the page says connected, carries the fixed renewal
// sentence as a warning, and does not say ArgoCD cannot use the connection.
func TestConnectionReconciliation_RenewalWarningThroughTheEndpoint(t *testing.T) {
	const name = "prod-eu" // argoListFailingSrv(200) reports it as Successful
	const wantWarning = "Sharko could not get a new sign-in token for this cluster, so ArgoCD will lose its connection to it soon. Check that Sharko can reach your secrets provider and AWS, then click Refresh EKS connection."

	recon := startFailingRenewal(t, name, refusingEKSBackend{})
	argo := argoListFailingSrv(t, http.StatusOK)
	gp := &comparisonGP{
		managedYAML: []byte("clusters:\n- name: prod-eu\n  credsSource: eks-token\n  region: us-east-1\n  labels: {}\n"),
		headSHA:     "1111111111111111111111111111111111111111",
	}
	srv, router := reconcileTestServer(t, gp, argo.URL)
	srv.clusterRecon = recon
	installCredProvider(srv, refusingEKSBackend{}, nil, nil)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, reconciliationReq(name))
	out := decodeRecon(t, w)

	if out.Health.State != healthStateConnected {
		t.Errorf("health state = %q, want %q: the old token still works", out.Health.State, healthStateConnected)
	}
	if out.Health.Message != "" {
		t.Errorf("health message = %q, want none: ArgoCD reported no failure", out.Health.Message)
	}
	if out.Health.Warning != wantWarning {
		t.Errorf("health warning = %q, want %q", out.Health.Warning, wantWarning)
	}
	if out.Health.Warning != clusterreconciler.TokenRenewalFailedSentence {
		t.Errorf("the warning is not the reconciler's fixed sentence: %q", out.Health.Warning)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if got, want := string(raw["health"]), `{"state":"connected","warning":`+mustJSON(t, wantWarning)+`}`; got != want {
		t.Errorf("health JSON = %s, want %s", got, want)
	}
	found := false
	for _, c := range out.Conditions {
		if c.Detail == condArgoCDUnavailable {
			t.Errorf("condition %q says %q while the old token still works", c.ID, c.Detail)
		}
		if c.ID == conditionArgoCDConnection {
			found = true
			if c.Status != conditionStatusAttention || c.Detail != wantWarning {
				t.Errorf("ArgoCD condition = %q / %q, want attention with the renewal sentence", c.Status, c.Detail)
			}
		}
	}
	if !found {
		t.Fatal("no ArgoCD connection condition in the answer")
	}

	// The same cluster, same ArgoCD, but the reconciler has no failing
	// renewal: the page must not warn.
	healthy := startHealthyReconciler(t, name, gp)
	if _, failing := healthy.TokenRenewalTrouble(name); failing {
		t.Fatal("the second reconciler is already marked as failing")
	}
	srv.clusterRecon = healthy
	w = httptest.NewRecorder()
	router.ServeHTTP(w, reconciliationReq(name))
	okView := decodeRecon(t, w)
	if okView.Health.State != healthStateConnected || okView.Health.Warning != "" {
		t.Errorf("no renewal trouble: health = %+v, want connected with no warning", okView.Health)
	}
}

// startHealthyReconciler is a reconciler that has never marked a renewal as
// failing (it ran one pass; there was no old token to renew).
func startHealthyReconciler(t *testing.T, name string, gp gitprovider.GitProvider) *clusterreconciler.Reconciler {
	t.Helper()
	recon := clusterreconciler.New(clusterreconciler.Deps{
		GitProvider:  func() gitprovider.GitProvider { return gp },
		ArgoClient:   fake.NewSimpleClientset(),
		Vault:        staticVault(refusingEKSBackend{}),
		AuditFn:      func(audit.Entry) {},
		Namespace:    "argocd",
		TickInterval: time.Hour,
	})
	ctx, cancel := context.WithCancel(context.Background())
	recon.Start(ctx)
	t.Cleanup(func() { recon.Stop(); cancel() })
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, ok := recon.LastReconcile(name); ok {
			return recon
		}
		if time.Now().After(deadline) {
			t.Fatal("the pass never recorded a result for the cluster")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
