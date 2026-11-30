package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/ai"
	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/engineversion"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// cancelOnPRGit is a Git host that, the moment a pull request is opened,
// does what closing the browser tab does: it cancels the request. It records
// whether the context the work was running on survived that.
type cancelOnPRGit struct {
	*upgradeFakeGit
	cancel      context.CancelFunc
	opened      int
	ctxSurvived bool
}

func (g *cancelOnPRGit) CreatePullRequest(ctx context.Context, title, body, head, base string) (*gitprovider.PullRequest, error) {
	pr, err := g.upgradeFakeGit.CreatePullRequest(ctx, title, body, head, base)
	g.opened++
	g.cancel() // the person closes the tab
	g.ctxSurvived = ctx.Err() == nil
	return pr, err
}

// SERVER-7: a write that is made of several steps (open the pull request,
// then record it) must run to the end when the tab closes after the pull
// request is open. Each route below cancels the request inside
// CreatePullRequest and then asks whether the work context was cut with it.
//
// The list holds every write route that opens a pull request and then does
// more with it: removing a cluster, changing its add-ons, the catalog add,
// edit and remove, the values edits, the AI notes and their opt-out, the
// engine pin upgrade, the repo migration and the old values unwrap.
func TestMultiStepWrites_SurviveTheTabClosing_SERVER7(t *testing.T) {
	allowThisMachineChartReposForTest(t)
	kedaRepo := localChartRepo(t, "keda", "6.8.0", "replicaCount: 1\n")

	// withKedaInTheCatalog adds a second add-on that no cluster runs, so it
	// can be removed from the catalog and its chart is on this machine.
	withKedaInTheCatalog := func(t *testing.T, _ *Server, inner *upgradeFakeGit) {
		body, err := config.SaveAddonCatalog(config.AddonCatalogSpec{Addons: map[string]config.AddonCatalogEntry{
			"podinfo": {RepoURL: walkPodinfoRepo, Chart: "podinfo", Version: "6.7.1", Namespace: "podinfo"},
			"keda":    {RepoURL: kedaRepo, Chart: "keda", Version: "6.8.0", Namespace: "keda"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		inner.files[config.AddonCatalogPath] = body
	}
	// oldValuesLayout is a repo with the old values folders and neither
	// format's marker file, the only repo the old values routes write to.
	oldValuesLayout := func(_ *testing.T, _ *Server, inner *upgradeFakeGit) {
		delete(inner.files, orchestrator.EnginePinPath)
		inner.files["configuration/addons-global-values/podinfo.yaml"] = []byte("podinfo:\n  replicaCount: 1\n")
		inner.files["configuration/addons-catalog.yaml"] = []byte("applicationsets:\n  - name: podinfo\n    repoURL: " + walkPodinfoRepo + "\n    chart: podinfo\n    version: 6.7.1\n")
	}

	cases := []struct {
		name, method, path, body string
		setup                    func(t *testing.T, srv *Server, inner *upgradeFakeGit)
	}{
		{"remove a cluster", http.MethodDelete, "/api/v1/clusters/spoke-1", `{"yes":true,"cleanup":"all"}`, nil},
		{"change a cluster's add-ons", http.MethodPatch, "/api/v1/clusters/spoke-1", `{"addons":{"podinfo":false}}`, nil},
		{"turn an add-on off on a cluster (v4)", http.MethodDelete, "/api/v1/v4/clusters/spoke-1/addons/podinfo", `{"yes":true}`, nil},
		{"add an add-on to the catalog", http.MethodPost, "/api/v1/catalog/addons",
			`{"addons":[{"name":"keda","chart":"keda","repo_url":"` + kedaRepo + `","version":"6.8.0","namespace":"keda"}]}`, nil},
		{"edit a catalog entry", http.MethodPatch, "/api/v1/catalog/addons/podinfo", `{"namespace":"podinfo-two"}`, nil},
		{"remove an add-on from the catalog", http.MethodDelete, "/api/v1/catalog/addons/keda", `{"yes":true}`, withKedaInTheCatalog},
		{"write the AI notes into the values", http.MethodPost, "/api/v1/addons/keda/values/annotate", ``,
			func(t *testing.T, srv *Server, inner *upgradeFakeGit) {
				withKedaInTheCatalog(t, srv, inner)
				// A closed port on this machine: the AI call fails and the
				// route goes on without the notes, as it does for real.
				srv.aiClient = ai.NewClient(ai.Config{Provider: ai.ProviderCustomOpenAI, BaseURL: "http://127.0.0.1:1", CloudModel: "test-model"})
			}},
		{"turn the AI notes off for an add-on", http.MethodPut, "/api/v1/addons/podinfo/values/ai-opt-out", `{"opt_out":true}`, nil},
		{"upgrade the engine pin", http.MethodPost, "/api/v1/engine/pin/upgrade", `{}`,
			func(_ *testing.T, _ *Server, inner *upgradeFakeGit) {
				inner.files[orchestrator.EnginePinPath] = []byte("apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata:\n  name: sharko-engine\n  namespace: argocd\nspec:\n  project: default\n  sources:\n    - repoURL: ghcr.io/example-org/charts\n      chart: " + engineversion.BundledChartName + "\n      targetRevision: 0.0.1\n    - repoURL: https://git.example/fleet-gitops.git\n      targetRevision: main\n      ref: values\n  destination:\n    server: https://kubernetes.default.svc\n    namespace: argocd\n")
			}},
		{"migrate the repo to the new format", http.MethodPost, "/api/v1/migration/migrate", `{"yes":true}`,
			func(_ *testing.T, _ *Server, inner *upgradeFakeGit) {
				inner.files = migrationV3Files()
				inner.files["configuration/managed-clusters.yaml"] = []byte("clusters: []\n")
			}},
		{"change an add-on's values for every cluster", http.MethodPut, "/api/v1/addons/podinfo/values", `{"values":"replicaCount: 2\n"}`, oldValuesLayout},
		{"change an add-on's values on one cluster", http.MethodPut, "/api/v1/clusters/spoke-1/addons/podinfo/values", `{"values":"replicaCount: 3\n"}`, oldValuesLayout},
		{"unwrap the old values files", http.MethodPost, "/api/v1/addons/unwrap-globals", `{}`, oldValuesLayout},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			srv, inner := newUpgradeWalkServerWithArgoClusters(t, []argocdStubCluster{{Name: "spoke-1", Server: "https://spoke-1.example.test"}})
			if c.setup != nil {
				c.setup(t, srv, inner)
			}
			reqCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			git := &cancelOnPRGit{upgradeFakeGit: inner, cancel: cancel}
			srv.connSvc.SetGitProviderOverride(git)

			req := httptest.NewRequest(c.method, c.path, bytes.NewReader([]byte(c.body))).WithContext(reqCtx)
			req.Header.Set("Content-Type", "application/json")
			withRole(req, "admin")
			w := httptest.NewRecorder()
			NewRouter(srv, nil).ServeHTTP(w, req)

			if git.opened == 0 {
				t.Fatalf("no pull request was opened, so this route does not test anything: %d %s", w.Code, w.Body.String())
			}
			if !git.ctxSurvived {
				t.Errorf("closing the tab cut the work in two: the context the work ran on was cancelled with the request")
			}
		})
	}
}
