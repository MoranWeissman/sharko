package api

// mf_review2_init_wrong_kind_test.go — MF review 2, findings 14 and 22, at
// the API side: the init operation's failed step and its error carry the
// sentence that names sharko-engine.yaml, never root-app.yaml.

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/MoranWeissman/sharko/internal/operations"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// wrongKindPinGit hands back an engine pin that holds a ConfigMap.
type wrongKindPinGit struct{ initFakeGit }

func (g *wrongKindPinGit) GetFileContent(_ context.Context, path, _ string) ([]byte, error) {
	if path == orchestrator.BootstrapRootAppPath {
		return []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n"), nil
	}
	return g.initFakeGit.GetFileContent(context.Background(), path, "")
}

func TestRunBootstrapSteps_WrongKindInEnginePin_NamesTheRealFile(t *testing.T) {
	s := newInitTestServer()
	sess := s.opsStore.Create("init", []string{"Bootstrapping ArgoCD", "Waiting for sync"})
	s.opsStore.Start(sess.ID)
	gitops := orchestrator.GitOpsConfig{BaseBranch: "main", RepoURL: "https://example.com/org/addons.git"}
	ac := &initFakeArgocd{}
	var mu sync.Mutex
	orch := orchestrator.New(&mu, nil, ac, &wrongKindPinGit{}, gitops, orchestrator.RepoPathsConfig{}, nil)

	if s.runBootstrapSteps(context.Background(), sess.ID, orch, orchestrator.InitRepoRequest{}, gitops, ac) {
		t.Fatal("runBootstrapSteps went on with an engine pin that holds a ConfigMap")
	}
	got, ok := s.opsStore.Get(sess.ID)
	if !ok {
		t.Fatal("the init operation is gone")
	}
	want := "Sharko can only apply an Application or an AppProject from sharko-engine.yaml in Git, " +
		"but the file holds a resource of kind \"ConfigMap\". Fix the file in Git, then try again."
	if want != orchestrator.BootstrapFileWrongKindError("ConfigMap") {
		t.Fatalf("the sentence itself changed: %q", orchestrator.BootstrapFileWrongKindError("ConfigMap"))
	}
	if got.Status != operations.StatusFailed {
		t.Errorf("status = %q, want failed", got.Status)
	}
	if d := got.Steps[0].Detail; d != want {
		t.Errorf("failed step detail:\n got %q\nwant %q", d, want)
	}
	if e := got.Error; e != "ArgoCD bootstrap failed: "+want {
		t.Errorf("operation error:\n got %q\nwant %q", e, "ArgoCD bootstrap failed: "+want)
	}
	for _, text := range []string{got.Steps[0].Detail, got.Error} {
		for _, bad := range []string{"root-app.yaml", "unexpected resource kind"} {
			if strings.Contains(text, bad) {
				t.Errorf("the init answer says %q: %q", bad, text)
			}
		}
	}
}
