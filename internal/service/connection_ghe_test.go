package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/models"
)

// The sentence is pinned word for word. A wrong promise about GitHub
// Enterprise survived review before; the old wording is banned too.
const wantGHESentence = "GitHub Enterprise Server is not supported yet. Sharko can only use GitHub with an address on github.com, so it did not send your token anywhere. Use a github.com address, or choose Gitea if this is a Gitea server."

func TestCheckGitHubHost_SentenceAndHosts(t *testing.T) {
	t.Setenv("SHARKO_E2E_GIT_HOSTS_ALLOWLIST", "")
	if GitHubHostNotSupportedSentence != wantGHESentence {
		t.Fatalf("sentence changed:\n got %q\nwant %q", GitHubHostNotSupportedSentence, wantGHESentence)
	}
	for _, old := range []string{"including GitHub Enterprise", "a server you run yourself"} {
		if strings.Contains(GitHubHostNotSupportedSentence, old) {
			t.Errorf("old words %q came back", old)
		}
	}

	refused := []string{
		"https://github.example.com/acme/addons",
		"https://ghe.corp.test:8443/acme/addons.git",
		"https://notgithub.com/acme/addons",
		"https://github.com.evil.test/acme/addons",
	}
	for _, u := range refused {
		err := CheckGitHubHost(models.GitRepoConfig{Provider: models.GitProviderGitHub, RepoURL: u})
		if err == nil || err.Error() != wantGHESentence {
			t.Errorf("%s: got %v, want the pinned sentence", u, err)
			continue
		}
		if !errors.Is(err, ErrValidation) {
			t.Errorf("%s: want ErrValidation so the API answers 400", u)
		}
		if strings.Contains(err.Error(), "ghe.corp") || strings.Contains(err.Error(), "example.com") {
			t.Errorf("%s: the sentence must not repeat the address", u)
		}
	}

	allowed := []models.GitRepoConfig{
		{Provider: models.GitProviderGitHub, RepoURL: "https://github.com/acme/addons"},
		{Provider: models.GitProviderGitHub, RepoURL: "https://www.github.com/acme/addons"},
		{Provider: models.GitProviderGitHub},                                                   // no address
		{Provider: models.GitProviderGitea, RepoURL: "https://gitea.example.test/acme/addons"}, // other provider
		{Provider: models.GitProviderAzureDevOps, RepoURL: "https://dev.azure.com/o/p/_git/r"}, // other provider
	}
	for _, g := range allowed {
		if err := CheckGitHubHost(g); err != nil {
			t.Errorf("%+v: unexpected refusal %v", g, err)
		}
	}

	t.Setenv("SHARKO_E2E_GIT_HOSTS_ALLOWLIST", "gitfake.test:3000")
	if err := CheckGitHubHost(models.GitRepoConfig{Provider: models.GitProviderGitHub, RepoURL: "http://gitfake.test:3000/o/r"}); err != nil {
		t.Errorf("test allowlist host refused: %v", err)
	}
}

func TestCreateAndTestCredentials_RefuseGitHubOnOtherHost(t *testing.T) {
	t.Setenv("SHARKO_E2E_GIT_HOSTS_ALLOWLIST", "")
	store := config.NewFileStore(t.TempDir() + "/c.yaml")
	svc := NewConnectionService(store)

	err := svc.Create(models.CreateConnectionRequest{
		Name: "ghe",
		Git: models.GitRepoConfig{
			Provider: models.GitProviderGitHub,
			RepoURL:  "https://ghe.corp.test/acme/addons",
			Token:    "secret-token-value",
		},
	})
	if err == nil || err.Error() != wantGHESentence || !errors.Is(err, ErrValidation) {
		t.Fatalf("Create: got %v, want the pinned sentence as a validation error", err)
	}
	if strings.Contains(err.Error(), "secret-token-value") {
		t.Fatal("token leaked in the answer")
	}

	gitErr, argoErr, _ := svc.TestCredentials(context.Background(), &models.Connection{
		Git:    models.GitRepoConfig{Provider: models.GitProviderGitHub, RepoURL: "https://ghe.corp.test/acme/addons", Token: "t"},
		Argocd: models.ArgocdConfig{ServerURL: "http://127.0.0.1:1", Token: "t"},
	})
	if gitErr == nil || gitErr.Error() != wantGHESentence {
		t.Fatalf("TestCredentials git result: got %v, want the pinned sentence", gitErr)
	}
	if !errors.Is(argoErr, ErrArgocdNotTested) {
		t.Fatalf("ArgoCD result = %v, want ErrArgocdNotTested", argoErr)
	}

	// buildGitProvider is the last door: nothing is built for such a host.
	if _, err := svc.buildGitProvider(&models.Connection{Git: models.GitRepoConfig{Provider: models.GitProviderGitHub, RepoURL: "https://ghe.corp.test/acme/addons", Owner: "acme", Repo: "addons", Token: "t"}}); err == nil || err.Error() != wantGHESentence {
		t.Fatalf("buildGitProvider: got %v", err)
	}
}
