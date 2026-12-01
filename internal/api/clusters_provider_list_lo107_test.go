package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/providers"
)

// LO-107: `sharko add-clusters --from-provider` registers every cluster that
// GET /providers/clusters marks as not registered. The list matched ArgoCD's
// cluster names only, so it missed a cluster Sharko already has:
//   - under another name, whose secret path points at this secret;
//   - in Git, with no ArgoCD connection yet;
//   - with its register pull request still open;
//   - in ArgoCD under another name, with the same address.
// Each one was marked not registered, so add-clusters registered the same
// cluster a second time.

// lo107Backend is a credentials backend with a fixed cluster list.
type lo107Backend struct {
	stubClusterCredProvider
	clusters []providers.ClusterInfo
}

func (b lo107Backend) ListClusters() ([]providers.ClusterInfo, error) { return b.clusters, nil }

const lo107ManagedClustersYAML = `
clusters:
  - name: prod
    secretPath: prod-eu
    labels: {}
  - name: payments
    secretPath: clusters/payments-live
    labels: {}
  - name: staging
    labels: {}
  - name: qa
    secretPath: qa-login-v2
    labels: {}
`

type lo107Entry struct {
	Name         string `json:"name"`
	Registered   bool   `json:"registered"`
	RegisteredAs string `json:"registered_as"`
}

func lo107List(t *testing.T, backend []providers.ClusterInfo, argo []models.ArgocdCluster, prs []gitprovider.PullRequest) map[string]lo107Entry {
	t.Helper()
	srv := newDoctorTestServer(t)
	srv.connSvc.SetGitProviderOverride(&handlerFakeGitProvider{
		files: map[string][]byte{srv.repoPaths.ManagedClusters: []byte(lo107ManagedClustersYAML)},
		prs:   prs,
	})
	srv.connSvc.SetArgocdClientOverride(&discoverFakeArgocd{clusters: argo})
	installCredProvider(srv, lo107Backend{clusters: backend}, nil, nil)

	req := withRole(httptest.NewRequest(http.MethodGet, "/api/v1/providers/clusters", nil), "operator")
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	var body struct {
		Clusters []lo107Entry `json:"clusters"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	out := map[string]lo107Entry{}
	for _, c := range body.Clusters {
		out[c.Name] = c
	}
	return out
}

func TestProviderClusters_KnowsAClusterUnderAnotherName_LO107(t *testing.T) {
	prefix := strings.TrimSpace(newDoctorTestServer(t).gitopsConfig().CommitPrefix)
	got := lo107List(t,
		[]providers.ClusterInfo{
			{Name: "prod-eu"}, // the secret behind fleet cluster "prod"
			{Name: "payments-live", SecretName: "clusters/payments-live"}, // the full secret name is the secret path
			{Name: "staging"},
			{Name: "qa"},  // a cluster in Git has this name, though its login is another secret // in Git, no ArgoCD connection yet
			{Name: "dev"}, // its register pull request is open
			{Name: "legacy", Server: "https://10.0.0.5:6443/"},   // in ArgoCD as "old-legacy", same address
			{Name: "brand-new", Server: "https://10.0.0.9:6443"}, // nobody has it
		},
		[]models.ArgocdCluster{{Name: "old-legacy", Server: "https://10.0.0.5:6443"}},
		[]gitprovider.PullRequest{{ID: 3, Title: prefix + " register cluster dev"}},
	)

	want := map[string]lo107Entry{
		"prod-eu":       {Name: "prod-eu", Registered: true, RegisteredAs: "prod"},
		"payments-live": {Name: "payments-live", Registered: true, RegisteredAs: "payments"},
		"staging":       {Name: "staging", Registered: true},
		"qa":            {Name: "qa", Registered: true},
		"dev":           {Name: "dev", Registered: true},
		"legacy":        {Name: "legacy", Registered: true, RegisteredAs: "old-legacy"},
		"brand-new":     {Name: "brand-new", Registered: false},
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: got %+v, want %+v", name, got[name], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d clusters, want %d: %+v", len(got), len(want), got)
	}
}

// A cluster ArgoCD has under the same name is still registered, and says no
// other name.
func TestProviderClusters_SameNameInArgoCD_LO107(t *testing.T) {
	got := lo107List(t,
		[]providers.ClusterInfo{{Name: "edge-1"}},
		[]models.ArgocdCluster{{Name: "edge-1", Server: "https://10.0.0.7:6443"}},
		nil,
	)
	if w := (lo107Entry{Name: "edge-1", Registered: true}); got["edge-1"] != w {
		t.Errorf("got %+v, want %+v", got["edge-1"], w)
	}
}

// When Git cannot be read the list is not sent: a list that marks clusters
// as new when Sharko could not check would register them twice.
func TestProviderClusters_GitDown_SendsNoList_LO107(t *testing.T) {
	srv := newDoctorTestServer(t)
	srv.connSvc.SetGitProviderOverride(&handlerFakeGitProvider{getErr: context.DeadlineExceeded})
	srv.connSvc.SetArgocdClientOverride(&discoverFakeArgocd{})
	installCredProvider(srv, lo107Backend{clusters: []providers.ClusterInfo{{Name: "brand-new"}}}, nil, nil)

	req := withRole(httptest.NewRequest(http.MethodGet, "/api/v1/providers/clusters", nil), "operator")
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, req)
	if w.Code == http.StatusOK {
		t.Fatalf("Git could not be read, but the list went out: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "brand-new") {
		t.Errorf("the answer still lists clusters: %s", w.Body.String())
	}
}
