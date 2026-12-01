package orchestrator

// MF review 2, finding 21: the list of cluster files is the first thing a
// catalog removal reads. When Git does not give it back, the answer says
// Sharko could not read that folder and changed nothing, not that it could
// not make the change in Git.

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-github/v68/github"
)

type clusterListRefusedGit struct {
	*catalogDeleteFakeGit
	err error
}

func (g *clusterListRefusedGit) ListDirectory(ctx context.Context, dir, ref string) ([]string, error) {
	if dir == V4ClustersDir {
		return nil, g.err
	}
	return g.catalogDeleteFakeGit.ListDirectory(ctx, dir, ref)
}

func TestDeleteFromCatalog_ClusterListNotRead_SaysTheFolderAndWhy(t *testing.T) {
	git := newCatalogDeleteFakeGit()
	seedTwoAddonCatalog(t, git)
	git.files[EnginePinPath] = []byte("apiVersion: argoproj.io/v1alpha1\nkind: Application\n")
	u, _ := url.Parse("https://git.example.invalid/repos/acme/gitops/contents/cluster-addons")
	refused := &clusterListRefusedGit{catalogDeleteFakeGit: git, err: &github.ErrorResponse{
		Response: &http.Response{StatusCode: http.StatusForbidden, Request: &http.Request{Method: http.MethodGet, URL: u}},
		Message:  "zz-host-words",
	}}
	o := New(nil, nil, newMockArgocd(), refused,
		GitOpsConfig{BranchPrefix: "sharko/", CommitPrefix: "sharko:", BaseBranch: "main"}, RepoPathsConfig{}, nil)

	for _, req := range []DeleteFromCatalogRequest{{Name: "reloader", DryRun: true}, {Name: "reloader", Yes: true}, {Name: "reloader"}} {
		_, err := o.DeleteFromCatalog(context.Background(), req)
		if err == nil {
			t.Fatalf("%+v: a cluster list Git did not give back must stop the removal", req)
		}
		const want = "Sharko could not read the cluster-addons/ folder from the main branch, so it could not check which clusters use reloader. Nothing was changed. " +
			"The Git host says Sharko's Git token is not allowed to do this. Check what the token may do in the repository."
		got, ok := OwnWords(err)
		if !ok || got != want {
			t.Errorf("%+v: answer =\n  %q (own words %v)\nwant\n  %q", req, got, ok, want)
		}
		if strings.Contains(got, "zz-host-words") || strings.Contains(got, "could not make the change") {
			t.Errorf("%+v: the answer carries the host's words or the old sentence: %q", req, got)
		}
	}
	if len(git.prs) != 0 {
		t.Errorf("no pull request may be opened, got %d", len(git.prs))
	}
}
