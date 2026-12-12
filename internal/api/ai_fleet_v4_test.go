package api

// ai_fleet_v4_test.go — walk C4, finding 1.
//
// On a v4 repo (sharko-engine.yaml, catalog.yaml, cluster-addons/) the six
// assistant read tools list_clusters, list_addons, get_cluster_addons,
// find_addon_deployments, get_addon_on_cluster and search_addons all failed:
// they parsed the old v3 files themselves. And get_platform_info said
// 4 clusters / 1 connected / 1 application where the dashboard said 3 / 0 / 0,
// because it counted ArgoCD's in-cluster entry and Sharko's engine app.
//
// These tests drive every tool through the REAL adapter (aiFleetReader) and
// the REAL services on a v4 fake repo, and compare with what the dashboard
// service says for the same repo.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/ai"
	"github.com/MoranWeissman/sharko/internal/argocd"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/service"
)

// v4RepoGP is an in-memory v4 repo. A path it does not hold answers
// gitprovider.ErrFileNotFound, like a real provider.
type v4RepoGP struct {
	gitprovider.GitProvider
	files map[string][]byte
	reads []string
}

func (g *v4RepoGP) GetFileContent(_ context.Context, path, _ string) ([]byte, error) {
	g.reads = append(g.reads, path)
	if b, ok := g.files[path]; ok {
		return b, nil
	}
	return nil, fmt.Errorf("v4RepoGP %s: %w", path, gitprovider.ErrFileNotFound)
}

func (g *v4RepoGP) ListDirectory(_ context.Context, dir, _ string) ([]string, error) {
	prefix := strings.TrimSuffix(dir, "/") + "/"
	var names []string
	for p := range g.files {
		if rest, ok := strings.CutPrefix(p, prefix); ok && rest != "" && !strings.Contains(rest, "/") {
			names = append(names, rest)
		}
	}
	return names, nil
}

func (g *v4RepoGP) ListPullRequests(context.Context, string) ([]gitprovider.PullRequest, error) {
	return nil, nil
}

// newV4RepoFixture: three clusters in Git (prod-eu connected with podinfo
// on, staging-us known to ArgoCD but never tested, legacy-1 not in ArgoCD
// at all), plus ArgoCD's own in-cluster entry and a cluster only ArgoCD
// knows. ArgoCD also runs Sharko's engine app. The dashboard for this repo
// says 3 clusters, 1 connected, 1 add-on application.
func newV4RepoFixture(t *testing.T) (*v4RepoGP, *httptest.Server) {
	t.Helper()
	prodEU, err := models.SaveClusterAddons(models.ClusterAddonsSpec{
		Cluster: "prod-eu",
		Addons: map[string]models.ClusterAddonsAddon{
			"podinfo": {Enabled: true, Version: "6.5.0"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := config.SaveAddonCatalog(config.AddonCatalogSpec{
		Addons: map[string]config.AddonCatalogEntry{
			"podinfo":      {RepoURL: "https://stefanprodan.github.io/podinfo", Chart: "podinfo", Version: "6.6.0"},
			"cert-manager": {RepoURL: "https://charts.jetstack.io", Chart: "cert-manager", Version: "1.14.5"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	gp := &v4RepoGP{files: map[string][]byte{
		orchestrator.EnginePinPath:         []byte("apiVersion: argoproj.io/v1alpha1\nkind: Application\n"),
		orchestrator.V4ManagedClustersPath: []byte("apiVersion: sharko.dev/v1\nkind: ManagedClusters\nclusters:\n  - name: prod-eu\n  - name: staging-us\n  - name: legacy-1\n"),
		config.AddonCatalogPath:            catalog,
		"cluster-addons/prod-eu.yaml":      prodEU,
	}}

	cluster := func(name, server, state string) map[string]interface{} {
		return map[string]interface{}{"name": name, "server": server,
			"info": map[string]interface{}{"connectionState": map[string]interface{}{"status": state}}}
	}
	app := func(name, dest, health, sync string) map[string]interface{} {
		return map[string]interface{}{
			"metadata": map[string]interface{}{"name": name, "namespace": "argocd"},
			"spec":     map[string]interface{}{"destination": map[string]interface{}{"name": dest}},
			"status": map[string]interface{}{
				"sync":   map[string]interface{}{"status": sync},
				"health": map[string]interface{}{"status": health},
			},
		}
	}
	apps := []map[string]interface{}{
		app("sharko-engine", "in-cluster", "Healthy", "Synced"),
		app("podinfo-prod-eu", "prod-eu", "Healthy", "Synced"),
	}
	argo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/version":
			_ = json.NewEncoder(w).Encode(map[string]string{"Version": "v3.5.3"})
		case r.URL.Path == "/api/v1/clusters":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"items": []map[string]interface{}{
				cluster("in-cluster", "https://kubernetes.default.svc", "Successful"),
				cluster("prod-eu", "https://prod-eu.example.test", "Successful"),
				cluster("staging-us", "https://staging-us.example.test", "Unknown"),
				cluster("old-hub", "https://old-hub.example.test", "Successful"),
			}})
		case r.URL.Path == "/api/v1/applications":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"items": apps})
		case strings.HasPrefix(r.URL.Path, "/api/v1/applications/"):
			name := strings.TrimPrefix(r.URL.Path, "/api/v1/applications/")
			for _, a := range apps {
				if a["metadata"].(map[string]interface{})["name"] == name {
					_ = json.NewEncoder(w).Encode(a)
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(argo.Close)
	return gp, argo
}

// newFleetTestServer builds a Server whose config store lives in the test's
// own temp folder.
func newFleetTestServer(t *testing.T) *Server {
	t.Helper()
	store := config.NewFileStore(filepath.Join(t.TempDir(), "config.yaml"))
	connSvc := service.NewConnectionService(store)
	clusterSvc := service.NewClusterService("")
	return withLegacyOpenAuthForTests(NewServer(connSvc, clusterSvc, service.NewAddonService(""),
		service.NewDashboardService(connSvc, ""), service.NewObservabilityService(clusterSvc),
		service.NewUpgradeService(ai.NewClient(ai.Config{}), nil, ""), ai.NewClient(ai.Config{})))
}

func runFleetTool(t *testing.T, e *ai.ToolExecutor, name, args string) string {
	t.Helper()
	out, err := e.ExecuteTool(context.Background(), name, json.RawMessage(args), authz.RoleViewer)
	if err != nil {
		t.Fatalf("%s on a v4 repo returned an error (the walk C4 bug): %v", name, err)
	}
	return out
}

func TestAIReadTools_V4Repo_AnswerFromTheSameServicesAsTheScreens(t *testing.T) {
	gp, argo := newV4RepoFixture(t)
	srv := newFleetTestServer(t)
	ac := argocd.NewClient(argo.URL, "fake-token", false)

	e := ai.NewToolExecutor(gp, ac, nil, nil, "")
	e.SetFleetReader(&aiFleetReader{s: srv, gp: gp, ac: ac})

	cases := []struct {
		tool, args string
		want       []string
		notWant    []string
	}{
		{"list_clusters", `{}`,
			[]string{"Clusters managed by Sharko: 3 (1 connected)", "- prod-eu: connected, 1 addons enabled", "- staging-us: not checked by ArgoCD yet, 0 addons enabled", "- legacy-1: missing from ArgoCD", "Clusters only ArgoCD knows (not managed by Sharko): 1", "- old-hub"},
			[]string{"in-cluster"}},
		{"list_addons", `{}`,
			[]string{"- cert-manager: chart=cert-manager, version=1.14.5", "- podinfo: chart=podinfo, version=6.6.0, repo=https://stefanprodan.github.io/podinfo, enabled on 1 cluster(s)"},
			nil},
		{"search_addons", `{"query":"pod"}`,
			[]string{"Found 1 addons matching 'pod'", "- podinfo:"},
			[]string{"cert-manager"}},
		{"get_cluster_addons", `{"cluster_name":"prod-eu"}`,
			[]string{"- podinfo: version=6.5.0, enabled, health=Healthy, sync=Synced"},
			nil},
		{"get_cluster_addons", `{"cluster_name":"nope"}`,
			[]string{"Cluster 'nope' is not one of the clusters Sharko manages."},
			nil},
		{"find_addon_deployments", `{"addon_name":"podinfo"}`,
			[]string{"Addon 'podinfo' is ENABLED on 1 cluster(s):", "- prod-eu (version: 6.5.0), status=healthy"},
			nil},
		{"find_addon_deployments", `{"addon_name":"cert-manager"}`,
			[]string{"Addon 'cert-manager' is in the catalog but is not enabled on any cluster."},
			nil},
		{"get_addon_on_cluster", `{"addon_name":"podinfo","cluster_name":"prod-eu"}`,
			[]string{"Enabled: true", "Version: 6.5.0", "ArgoCD Health: Healthy", "ArgoCD Sync: Synced"},
			nil},
		{"get_platform_info", `{}`,
			[]string{"ArgoCD Version: v3.5.3", "Clusters managed by Sharko: 3 (1 connected, 0 pending, 1 not tested yet, 0 failed, 1 missing from ArgoCD)", "Clusters only ArgoCD knows (not managed by Sharko): 1", "Addon applications: 1\n", "Addons in the catalog: 2 (1 enabled on a cluster)"},
			[]string{"Total Clusters: 4"}},
	}
	for _, c := range cases {
		out := runFleetTool(t, e, c.tool, c.args)
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s %s: missing %q\ngot:\n%s", c.tool, c.args, w, out)
			}
		}
		for _, nw := range c.notWant {
			if strings.Contains(out, nw) {
				t.Errorf("%s %s: must not contain %q\ngot:\n%s", c.tool, c.args, nw, out)
			}
		}
		if strings.Contains(out, "chain=") || strings.Contains(out, "did not complete") {
			t.Errorf("%s: a failure text reached the model on a healthy v4 repo:\n%s", c.tool, out)
		}
	}

	// The tools must not have gone looking for the v3 files on their own:
	// every read is the services' (which try the v3 managed-clusters path
	// once before the v4 one — that is the service's own fallback, so it is
	// allowed; the v3 catalog file is not).
	for _, p := range gp.reads {
		if p == "configuration/addons-catalog.yaml" {
			t.Errorf("a tool read the v3 catalog file on a v4 repo: %v", gp.reads)
			break
		}
	}
}

// The assistant's numbers are the dashboard's numbers, read side by side
// from the same repo.
func TestAIPlatformInfo_V4Repo_MatchesDashboardStats(t *testing.T) {
	gp, argo := newV4RepoFixture(t)
	srv := newFleetTestServer(t)
	ac := argocd.NewClient(argo.URL, "fake-token", false)

	stats, err := srv.dashboardSvc.GetStats(context.Background(), gp, ac)
	if err != nil {
		t.Fatal(err)
	}
	e := ai.NewToolExecutor(gp, ac, nil, nil, "")
	e.SetFleetReader(&aiFleetReader{s: srv, gp: gp, ac: ac})
	out := runFleetTool(t, e, "get_platform_info", `{}`)

	want := []string{
		fmt.Sprintf("Clusters managed by Sharko: %d (%d connected,", stats.Clusters.Total, stats.Clusters.Connected),
		fmt.Sprintf("Addon applications: %d\n", stats.Applications.Total),
	}
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("assistant and dashboard disagree: want %q in\n%s", w, out)
		}
	}
	if stats.Clusters.Total != 3 || stats.Clusters.Connected != 1 || stats.Applications.Total != 1 {
		t.Fatalf("fixture drifted: dashboard says %+v / %+v", stats.Clusters, stats.Applications)
	}
}

// A tool failure reaches the model as a plain sentence, never as
// "[unclassified chain=...]" (walk C4).
func TestAIReadTools_FailureIsAPlainSentence(t *testing.T) {
	srv := newFleetTestServer(t)
	gp := &v4RepoGP{files: map[string][]byte{}} // Git answers nothing at all
	argo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer argo.Close()
	ac := argocd.NewClient(argo.URL, "fake-token", false)

	e := ai.NewToolExecutor(gp, ac, nil, nil, "")
	e.SetFleetReader(&aiFleetReader{s: srv, gp: gp, ac: ac})
	_, err := e.ExecuteTool(context.Background(), "get_cluster_status", json.RawMessage(`{}`), authz.RoleViewer)
	if err == nil {
		t.Fatal("ArgoCD answered 403; the tool was expected to fail")
	}
	// The sentence the agent loop builds from that error.
	got := ai.ToolFailureSentence(err)
	const want = "That step did not complete: ArgoCD did not allow Sharko's ArgoCD account to read this. The server log has more detail."
	if got != want {
		t.Errorf("tool failure sentence\n got: %q\nwant: %q", got, want)
	}
	if strings.Contains(got, "chain=") || strings.Contains(got, "unclassified") {
		t.Errorf("Go type names reached the model: %q", got)
	}
}
