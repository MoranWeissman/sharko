package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// PRE-CL-3: un-adopt wrote its "cluster_unadopted" audit line before it
// looked at what happened. A preview read as a real un-adopt, and a failed
// one did not say that nothing changed.

func unadoptAuditRun(t *testing.T, gp gitprovider.GitProvider, body map[string]interface{}) (*Server, int) {
	t.Helper()
	srv, router, _ := takeoverTestServer(t, gp, []*corev1.Secret{adoptedSecretForUnadopt("prod-eu")}, fakeAppSetReader{})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, roleReq(http.MethodPost, "/api/v1/clusters/prod-eu/unadopt", "admin", body))
	return srv, w.Code
}

func unadoptFakeGP() *takeoverFakeGP {
	gp := newTakeoverFakeGP()
	gp.files[orchestrator.V4ManagedClustersPath] = []byte("clusters:\n  - name: prod-eu\n")
	return gp
}

func TestUnadoptAudit_PreviewHasItsOwnLine_PRECL3(t *testing.T) {
	srv, code := unadoptAuditRun(t, unadoptFakeGP(), map[string]interface{}{"dry_run": true})
	if code != http.StatusOK {
		t.Fatalf("status %d, want 200", code)
	}
	if e := findEntry(srv, "cluster_unadopted"); e != nil {
		t.Fatalf("a preview was written as a real un-adopt: %+v", *e)
	}
	e := findEntry(srv, "cluster_unadopt_checked")
	if e == nil {
		t.Fatal("no cluster_unadopt_checked line for the preview")
	}
	if e.Changes != audit.ChangesNone || e.Resource != "cluster:prod-eu" ||
		e.Detail != "checked un-adopting this cluster without changing anything" {
		t.Fatalf("preview line = %+v", *e)
	}
}

func TestUnadoptAudit_FailedSaysNothingChanged_PRECL3(t *testing.T) {
	srv, code := unadoptAuditRun(t, failingBranchGP{unadoptFakeGP()}, map[string]interface{}{"yes": true})
	if code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", code)
	}
	e := findEntry(srv, "cluster_unadopted")
	if e == nil {
		t.Fatal("no audit line for the failed un-adopt")
	}
	if e.Result != "failure" || e.Changes != audit.ChangesNone {
		t.Fatalf("result %q changes %q, want failure and none", e.Result, e.Changes)
	}
}

func TestUnadoptAudit_RealRunIsWrittenAsUnadopted_PRECL3(t *testing.T) {
	srv, code := unadoptAuditRun(t, unadoptFakeGP(), map[string]interface{}{"yes": true})
	if code != http.StatusOK {
		t.Fatalf("status %d, want 200", code)
	}
	e := findEntry(srv, "cluster_unadopted")
	if e == nil {
		t.Fatal("no cluster_unadopted line for a real un-adopt")
	}
	if e.Result != "success" || e.Resource != "cluster:prod-eu" {
		t.Fatalf("line = %+v", *e)
	}
	if findEntry(srv, "cluster_unadopt_checked") != nil {
		t.Fatal("a real un-adopt was written as a preview")
	}
}
