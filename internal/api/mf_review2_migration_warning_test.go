package api

// mf_review2_migration_warning_test.go — MF review 2, finding 11.
//
// An auto-merged migration whose ArgoCD side could not be finished used to
// put the raw error into its warning ("... could not finish the ArgoCD side
// (<Kubernetes' own words>)"). The warning now names the step in Sharko's
// words, and the error goes to the server log as a value.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/MoranWeissman/sharko/internal/appsets"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// mergingGit is handlerFakeGitProvider whose merge really lands: what the
// migration wrote on its branch reaches the base files, the way a merged
// pull request does.
type mergingGit struct {
	handlerFakeGitProvider
	mu      sync.Mutex
	writes  map[string][]byte
	deletes []string
}

func (g *mergingGit) GetFileContent(ctx context.Context, path, ref string) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.handlerFakeGitProvider.GetFileContent(ctx, path, ref)
}

func (g *mergingGit) BatchCreateFiles(_ context.Context, files map[string][]byte, _, _ string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.writes == nil {
		g.writes = map[string][]byte{}
	}
	for p, b := range files {
		g.writes[p] = b
	}
	return nil
}

func (g *mergingGit) DeleteFile(_ context.Context, path, _, _ string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.deletes = append(g.deletes, path)
	return nil
}

func (g *mergingGit) CreatePullRequest(context.Context, string, string, string, string) (*gitprovider.PullRequest, error) {
	return &gitprovider.PullRequest{ID: 7, URL: "https://example.com/org/addons/pull/7"}, nil
}

func (g *mergingGit) MergePullRequest(context.Context, int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	for p, b := range g.writes {
		g.files[p] = b
	}
	for _, p := range g.deletes {
		delete(g.files, p)
	}
	return nil
}

// refusingAppSets is a live v3 fleet whose ApplicationSets Sharko may
// prepare but not delete: the delete answers Forbidden, with Kubernetes'
// own words in it.
type refusingAppSets struct {
	mu   sync.Mutex
	sets map[string]*appsets.ApplicationSetInfo
}

func (f *refusingAppSets) List(context.Context) ([]appsets.ApplicationSetInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []appsets.ApplicationSetInfo
	for _, s := range f.sets {
		out = append(out, *s)
	}
	return out, nil
}

func (f *refusingAppSets) Preserve(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.sets[name]; ok {
		s.PreserveResourcesOnDeletion = true
	}
	return nil
}

func (f *refusingAppSets) ReleaseGeneratedApplications(context.Context, string) ([]string, error) {
	return nil, nil
}

func (f *refusingAppSets) Delete(_ context.Context, name string) error {
	return apierrors.NewForbidden(schema.GroupResource{Group: "argoproj.io", Resource: "applicationsets"}, name,
		errors.New(`User "system:serviceaccount:zz-ns-11:sharko" cannot delete resource "applicationsets" in the namespace "zz-ns-11"`))
}

func TestMigrate_AutoMergedHandoffFailure_WarningIsSharkoWords(t *testing.T) {
	srv := newIsolatedTestServer(t)
	argoStub := startArgocdStub(t, nil)
	seedActiveConnectionWithArgo(t, srv, argoStub.URL)
	git := &mergingGit{handlerFakeGitProvider: handlerFakeGitProvider{files: migrationV3Files()}}
	srv.connSvc.SetGitProviderOverride(git)
	srv.SetApplicationSetManager(&refusingAppSets{sets: map[string]*appsets.ApplicationSetInfo{
		"cert-manager": {
			Name: "cert-manager", Namespace: "argocd", HasClusterGenerator: true,
			ClusterSelectorLabels: []string{"argocd.argoproj.io/secret-type", "cert-manager"},
			ClusterSelectorMatchLabels: map[string]string{
				"argocd.argoproj.io/secret-type": "cluster", "cert-manager": "enabled",
			},
		},
	}})

	body := bytes.NewBufferString(`{"yes":true,"auto_merge":true}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/migration/migrate", body)
	req.Header.Set("Content-Type", "application/json")
	withRole(req, "admin")
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	// The answer is wrapped, because the test connection has no personal
	// Git token (withAttributionWarning).
	var wrapped struct {
		Result struct {
			Git      *orchestrator.GitResult `json:"git"`
			Warnings []string                `json:"warnings"`
		} `json:"result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wrapped); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, w.Body.String())
	}
	res := wrapped.Result
	if res.Git == nil || !res.Git.Merged {
		t.Fatalf("the migration did not merge, so the handoff never ran (body=%s)", w.Body.String())
	}
	want := "The migration merged, but Sharko could not finish the ArgoCD side. " +
		"Sharko could not remove the old ApplicationSet \"cert-manager\". " + orchestrator.ApplicationSetsNotAllowedReason +
		" Nothing was removed — your addons are still running. Press Finish migration to try again."
	found := false
	for _, warn := range res.Warnings {
		if warn == want {
			found = true
		}
	}
	if !found {
		t.Errorf("no warning is the whole sentence\nwant %q\n got %q", want, res.Warnings)
	}
	raw := w.Body.String()
	for _, bad := range []string{"zz-ns-11", "system:serviceaccount", "cannot delete resource", "forbidden",
		"could not finish the ArgoCD side ("} {
		if strings.Contains(raw, bad) {
			t.Errorf("the answer carries %q, Kubernetes' own words: %s", bad, raw)
		}
	}
}
