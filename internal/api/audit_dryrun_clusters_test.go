package api

// LO-34 (epic no-leftovers): a preview (dry run) of add, remove, change
// add-ons or change secret path for one cluster used to write a normal audit
// row, for example "clusters_created success" for a register preview. A
// preview changes nothing, so its line must say so.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

func dryRunRequest(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.ContentLength = int64(len(body))
	r.Header.Set("X-Sharko-User", "admin-user")
	r.Header.Set("X-Sharko-Role", "admin")
	return r
}

// noRouteNamedLine fails when the audit log holds a line named after the
// route (what a handler gets when it says nothing), which is the old bug.
func noRouteNamedLine(t *testing.T, srv *Server) {
	t.Helper()
	for _, e := range srv.AuditLog().List(0) {
		if e.Event == "clusters_created" || e.Event == "clusters_patched" || e.Event == "clusters_deleted" {
			t.Errorf("a dry run was logged as the real thing: event %q result %q", e.Event, e.Result)
		}
	}
}

func checkDryRunLine(t *testing.T, srv *Server, event string) {
	t.Helper()
	e := findEntry(srv, event)
	if e == nil {
		t.Fatalf("no %q line in the audit log", event)
	}
	if e.Changes != audit.ChangesNone {
		t.Errorf("the dry-run line says changes %q, want none", e.Changes)
	}
	if !strings.Contains(e.Detail, "without changing anything") {
		t.Errorf("detail = %q, want it to say it changed nothing", e.Detail)
	}
	if e.Resource != "cluster:prod-eu" {
		t.Errorf("resource = %q, want cluster:prod-eu", e.Resource)
	}
	noRouteNamedLine(t, srv)
}

func TestAuditDryRun_SecretPathPreview(t *testing.T) {
	gp := newSecretPathFakeGP(map[string][]byte{
		orchestrator.BootstrapRootAppPath:  []byte("kind: Application\n"),
		orchestrator.V4ManagedClustersPath: []byte("clusters:\n  - name: prod-eu\n"),
	})
	srv, router, fake := secretPathTestServer(t, gp)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, dryRunRequest(http.MethodPatch, "/api/v1/clusters/prod-eu", `{"secret_path":"clusters/prod/prod-eu","dry_run":true}`))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if fake.wrote(orchestrator.V4ManagedClustersPath) {
		t.Fatal("the preview wrote a file")
	}
	checkDryRunLine(t, srv, clusterUpdateCheckedEvent)
}

func TestAuditDryRun_AddonsPreview(t *testing.T) {
	catalogBody, err := config.SaveAddonCatalog(config.AddonCatalogSpec{
		Addons: map[string]config.AddonCatalogEntry{
			"cert-manager": {RepoURL: "https://charts.example.invalid", Chart: "cert-manager", Version: "1.0.0", Namespace: "cert-manager"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	gp := newSecretPathFakeGP(map[string][]byte{
		orchestrator.EnginePinPath:         []byte("kind: Application\n"),
		orchestrator.V4ManagedClustersPath: []byte("clusters:\n  - name: prod-eu\n"),
		config.AddonCatalogPath:            catalogBody,
	})
	srv, router, fake := secretPathTestServer(t, gp)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, dryRunRequest(http.MethodPatch, "/api/v1/clusters/prod-eu", `{"addons":{"cert-manager":true},"dry_run":true}`))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if len(fake.written) != 0 {
		t.Fatalf("the preview wrote files: %v", fake.written)
	}
	checkDryRunLine(t, srv, clusterUpdateCheckedEvent)
}

func TestAuditDryRun_RemovePreview(t *testing.T) {
	gp := newSecretPathFakeGP(map[string][]byte{
		orchestrator.BootstrapRootAppPath:  []byte("kind: Application\n"),
		orchestrator.V4ManagedClustersPath: []byte("clusters:\n  - name: prod-eu\n"),
	})
	srv, router, _ := secretPathTestServer(t, gp)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, dryRunRequest(http.MethodDelete, "/api/v1/clusters/prod-eu", `{"yes":true,"dry_run":true}`))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	checkDryRunLine(t, srv, clusterRemoveCheckedEvent)
}

func TestAuditDryRun_RegisterPreview(t *testing.T) {
	srv, w := registerDryRunForAudit(t)
	if w.Code >= 500 && w.Code != http.StatusMultiStatus {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	e := findEntry(srv, clusterRegisterCheckedEvent)
	if e == nil {
		t.Fatalf("no %q line in the audit log", clusterRegisterCheckedEvent)
	}
	if e.Changes != audit.ChangesNone || !strings.Contains(e.Detail, "without changing anything") {
		t.Errorf("line = %+v, want a no-change line", *e)
	}
	noRouteNamedLine(t, srv)
}

func registerDryRunForAudit(t *testing.T) (*Server, *httptest.ResponseRecorder) {
	t.Helper()
	srv := newKillSwitchTestServer(t)
	srv.publishProviders(&batchEKSBackend{}, nil, nil)
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, dryRunRequest(http.MethodPost, "/api/v1/clusters",
		`{"name":"eks-one","creds_source":"eks-token","region":"us-east-1","dry_run":true}`))
	return srv, w
}
