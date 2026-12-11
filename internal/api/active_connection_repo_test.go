package api

// active_connection_repo_test.go — init on a second connection used to pin
// the first connection's repo: serve.go sets RepoURL at start, and
// ReinitializeFromConnection only filled it when empty, so the engine pin
// and ArgoCD's repo entry named the old repo. The base branch and PR
// settings stuck the same way when the new connection left them out. Now
// the active connection always wins, and what it leaves out goes back to
// the default.

import (
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

const (
	repoA = "https://github.com/org-a/addons-a"
	repoB = "https://github.com/org-b/addons-b"
)

func TestReinitialize_ActiveConnectionRepoAndPRSettingsWin(t *testing.T) {
	srv := newIsolatedTestServer(t)
	autoMerge := true
	if err := srv.connSvc.Create(models.CreateConnectionRequest{
		Name: "conn-a",
		Git:  models.GitRepoConfig{Provider: models.GitProviderGitHub, RepoURL: repoA, Owner: "org-a", Repo: "addons-a"},
		GitOps: &models.GitOpsSettings{
			BaseBranch: "develop", BranchPrefix: "a/", CommitPrefix: "a:", PRAutoMerge: &autoMerge,
		},
	}); err != nil {
		t.Fatalf("create A: %v", err)
	}
	if err := srv.connSvc.Create(models.CreateConnectionRequest{
		Name: "conn-b",
		Git:  models.GitRepoConfig{Provider: models.GitProviderGitHub, RepoURL: repoB, Owner: "org-b", Repo: "addons-b"},
	}); err != nil {
		t.Fatalf("create B: %v", err)
	}
	if err := srv.connSvc.SetActive("conn-a"); err != nil {
		t.Fatal(err)
	}
	// What serve.go publishes at start, with A active.
	srv.SetWriteAPIDeps(nil, nil, nil, orchestrator.RepoPathsConfig{}, orchestrator.GitOpsConfig{
		RepoURL: repoA, BaseBranch: "develop", BranchPrefix: "a/", CommitPrefix: "a:", PRAutoMerge: true,
	})

	if err := srv.connSvc.SetActive("conn-b"); err != nil {
		t.Fatal(err)
	}
	srv.ReinitializeFromConnection()
	got := srv.gitopsConfig()
	want := orchestrator.GitOpsConfig{
		RepoURL: repoB, BaseBranch: orchestrator.DefaultBaseBranch, BranchPrefix: orchestrator.DefaultBranchPrefix,
		CommitPrefix: orchestrator.DefaultCommitPrefix, PRAutoMerge: false,
	}
	if got.RepoURL != want.RepoURL || got.BaseBranch != want.BaseBranch || got.BranchPrefix != want.BranchPrefix ||
		got.CommitPrefix != want.CommitPrefix || got.PRAutoMerge != want.PRAutoMerge {
		t.Errorf("after switching to B:\n got %+v\nwant %+v", got, want)
	}
	pin := string(orchestrator.BuildV4SeedFiles(got, srv.repoPaths)[orchestrator.BootstrapRootAppPath])
	if pin == "" {
		t.Fatal("no engine pin in the seed files")
	}
	if !strings.Contains(pin, repoB) || strings.Contains(pin, repoA) {
		t.Errorf("the engine pin must name repo B only:\n%s", pin)
	}

	if err := srv.connSvc.SetActive("conn-a"); err != nil {
		t.Fatal(err)
	}
	srv.ReinitializeFromConnection()
	got = srv.gitopsConfig()
	if got.RepoURL != repoA || got.BaseBranch != "develop" || got.BranchPrefix != "a/" || got.CommitPrefix != "a:" || !got.PRAutoMerge {
		t.Errorf("after switching back to A: %+v", got)
	}
}
