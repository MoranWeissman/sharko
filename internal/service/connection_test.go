package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/models"
)

// TestDeriveProviderFromURL exercises the production whitelist plus the
// V125-1-13.x.3 SHARKO_E2E_GIT_HOSTS_ALLOWLIST test-only escape hatch.
//
// Each subtest uses t.Setenv (auto-cleaned at subtest end) so empty/unset
// cases see a clean environment.
func TestDeriveProviderFromURL(t *testing.T) {
	tests := []struct {
		name         string
		envAllowlist string // empty = unset (we explicitly clear it)
		repoURL      string
		wantProvider string
		wantErr      bool
		errContains  string // substring assertion on the error message
	}{
		// Production-path cases — env unset, behaviour must be identical to
		// pre-V125-1-13.x.3 code.
		{
			name:         "github.com → github (env unset)",
			envAllowlist: "",
			repoURL:      "https://github.com/foo/bar",
			wantProvider: string(models.GitProviderGitHub),
		},
		{
			name:         "github enterprise subdomain → github",
			envAllowlist: "",
			repoURL:      "https://ghe.github.com/foo/bar",
			wantProvider: string(models.GitProviderGitHub),
		},
		{
			name:         "dev.azure.com → azuredevops",
			envAllowlist: "",
			repoURL:      "https://dev.azure.com/foo/bar/_git/baz",
			wantProvider: string(models.GitProviderAzureDevOps),
		},
		{
			name:         "visualstudio.com legacy → azuredevops",
			envAllowlist: "",
			repoURL:      "https://foo.visualstudio.com/bar/_git/baz",
			wantProvider: string(models.GitProviderAzureDevOps),
		},
		{
			name:         "unknown host rejected when env unset",
			envAllowlist: "",
			repoURL:      "http://gitfake.default.svc.cluster.local/repo.git",
			wantErr:      true,
			errContains:  "Set the Git provider to one of the three Sharko works with: github, azuredevops or gitea.",
		},
		{
			name:         "malformed URL rejected",
			envAllowlist: "",
			repoURL:      "://not-a-url",
			wantErr:      true,
			errContains:  "Sharko cannot read the Git repository address. Check that it looks like https://host/owner/repo.",
		},

		// V125-1-13.x.3 — env-var allowlist cases.
		{
			name:         "env allowlist: single host accepted",
			envAllowlist: "gitfake.default.svc.cluster.local",
			repoURL:      "http://gitfake.default.svc.cluster.local/repo.git",
			wantProvider: string(models.GitProviderGitHub),
		},
		{
			name:         "env allowlist: multi-host, second entry matches",
			envAllowlist: "host1,host2",
			repoURL:      "http://host2/repo.git",
			wantProvider: string(models.GitProviderGitHub),
		},
		{
			name:         "env allowlist: whitespace + empty entries tolerated",
			envAllowlist: " , host3 , , host4 ,",
			repoURL:      "http://host4/repo.git",
			wantProvider: string(models.GitProviderGitHub),
		},
		{
			name:         "env allowlist: only commas/spaces → still rejects",
			envAllowlist: "  ,, , ",
			repoURL:      "http://gitfake/repo.git",
			wantErr:      true,
			errContains:  "Set the Git provider to one of the three Sharko works with: github, azuredevops or gitea.",
		},
		{
			name:         "env allowlist: case insensitive match",
			envAllowlist: "GitFake.Local",
			repoURL:      "http://gitfake.local/repo.git",
			wantProvider: string(models.GitProviderGitHub),
		},
		{
			name:         "env allowlist: does not divert already-allowed github",
			envAllowlist: "gitfake.local",
			repoURL:      "https://github.com/foo/bar",
			wantProvider: string(models.GitProviderGitHub),
		},
		{
			name:         "env allowlist: wildcards NOT supported",
			envAllowlist: "*.local",
			repoURL:      "http://gitfake.local/repo.git",
			wantErr:      true,
			errContains:  "Set the Git provider to one of the three Sharko works with: github, azuredevops or gitea.",
		},
		{
			name:         "env allowlist: empty env is a true no-op",
			envAllowlist: "",
			repoURL:      "http://anything.invalid/repo.git",
			wantErr:      true,
			errContains:  "Set the Git provider to one of the three Sharko works with: github, azuredevops or gitea.",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			// t.Setenv handles per-subtest cleanup. Setting to "" replicates an
			// unset env from the function's perspective (os.Getenv returns "").
			t.Setenv("SHARKO_E2E_GIT_HOSTS_ALLOWLIST", tc.envAllowlist)

			got, err := deriveProviderFromURL(tc.repoURL)

			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got provider=%q nil err", got)
				}
				if !errors.Is(err, ErrValidation) {
					t.Errorf("error must wrap ErrValidation, got: %v", err)
				}
				if tc.errContains != "" && !strings.Contains(err.Error(), tc.errContains) {
					t.Errorf("error message %q does not contain %q", err.Error(), tc.errContains)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.wantProvider {
				t.Errorf("provider = %q, want %q", got, tc.wantProvider)
			}
		})
	}
}

// TestGetAddonSecretProviderConfig exercises the V3-P1.1 separate addon-secret
// provider field accessor.
// TestErrValidation_MessageNoLongerCarriesValidationFailedText — error
// review package 2 / step 1b. fmt.Errorf's %w verb used to render
// ErrValidation's own text ("validation failed") into every validation
// message, leaving a meaningless ": validation failed" segment at the end
// (or, for the double-wrapped git-URL case, mid-chain). The fix
// (validationError) must keep errors.Is(err, ErrValidation) working while
// dropping that text from the rendered message.
func TestErrValidation_MessageNoLongerCarriesValidationFailedText(t *testing.T) {
	store := config.NewFileStore(t.TempDir() + "/test-config.yaml")
	svc := NewConnectionService(store)

	tests := []struct {
		name        string
		req         models.CreateConnectionRequest
		errContains string
	}{
		{
			name: "malformed git URL",
			req: models.CreateConnectionRequest{
				Git: models.GitRepoConfig{
					Provider: models.GitProviderAzureDevOps,
					RepoURL:  "https://dev.azure.com/org/project/repo", // missing /_git/
				},
			},
			errContains: "invalid git URL",
		},
		{
			name: "unsupported provider",
			req: models.CreateConnectionRequest{
				Git: models.GitRepoConfig{Provider: "gitlab"},
			},
			errContains: "git.provider",
		},
		{
			name:        "missing everything",
			req:         models.CreateConnectionRequest{},
			errContains: GitProviderMissingSentence,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := svc.Create(tt.req)
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if !errors.Is(err, ErrValidation) {
				t.Errorf("error must still errors.Is(ErrValidation), got: %v", err)
			}
			if strings.Contains(err.Error(), "validation failed") {
				t.Errorf("message must not carry the meaningless %q segment, got: %q", "validation failed", err.Error())
			}
			if !strings.Contains(err.Error(), tt.errContains) {
				t.Errorf("message %q does not contain expected %q", err.Error(), tt.errContains)
			}
		})
	}
}

// TestErrValidation_UnwrapReachesUnderlyingParseError locks that
// wrapValidationError's cause still surfaces through errors.Unwrap, so a
// caller that wants the concrete parser error underneath the clean message
// (e.g. future cause-extraction machinery) can still reach it.
func TestErrValidation_UnwrapReachesUnderlyingParseError(t *testing.T) {
	store := config.NewFileStore(t.TempDir() + "/test-config.yaml")
	svc := NewConnectionService(store)

	err := svc.Create(models.CreateConnectionRequest{
		Git: models.GitRepoConfig{
			Provider: models.GitProviderAzureDevOps,
			RepoURL:  "https://dev.azure.com/org/project/repo", // missing /_git/
		},
	})
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if errors.Unwrap(err) == nil {
		t.Error("expected Unwrap to reach the underlying ParseRepoURL error, got nil")
	}
}

func TestGetAddonSecretProviderConfig(t *testing.T) {
	store := config.NewFileStore(t.TempDir() + "/test-config.yaml")
	svc := NewConnectionService(store)

	// No active connection → nil
	got := svc.GetAddonSecretProviderConfig()
	if got != nil {
		t.Errorf("expected nil when no active connection, got %+v", got)
	}

	// Active connection with AddonSecretProvider set
	addonProv := &models.ProviderConfig{
		Type:   "aws-sm",
		Region: "us-east-1",
		Prefix: "addons/",
	}
	conn := models.Connection{
		Name: "test",
		Git: models.GitRepoConfig{
			Provider: models.GitProviderGitHub,
			Owner:    "owner",
			Repo:     "repo",
			Token:    "token",
		},
		Argocd: models.ArgocdConfig{
			ServerURL: "https://argocd.example.com",
			Token:     "token",
			Namespace: "argocd",
		},
		Provider: &models.ProviderConfig{
			Type: "argocd",
		},
		AddonSecretProvider: addonProv,
	}
	if err := store.SaveConnection(conn); err != nil {
		t.Fatalf("SaveConnection: %v", err)
	}
	if err := store.SetActiveConnection("test"); err != nil {
		t.Fatalf("SetActiveConnection: %v", err)
	}
	// This test writes to the store directly (bypassing svc.Create /
	// svc.SetActive) to set up fixtures, so it must also drop svc's perf S1
	// active-connection cache itself — a real caller always goes through
	// svc.Create/Delete/SetActive, which invalidate on every mutation.
	svc.InvalidateActiveCache()

	got = svc.GetAddonSecretProviderConfig()
	if got == nil {
		t.Fatal("expected non-nil AddonSecretProvider, got nil")
	}
	if got.Type != "aws-sm" || got.Region != "us-east-1" || got.Prefix != "addons/" {
		t.Errorf("GetAddonSecretProviderConfig() = %+v, want Type=aws-sm Region=us-east-1 Prefix=addons/", got)
	}

	// Active connection with AddonSecretProvider nil (backward compat)
	conn.AddonSecretProvider = nil
	if err := store.SaveConnection(conn); err != nil {
		t.Fatalf("SaveConnection: %v", err)
	}
	svc.InvalidateActiveCache() // same reason as above — direct store write
	got = svc.GetAddonSecretProviderConfig()
	if got != nil {
		t.Errorf("expected nil when AddonSecretProvider not set, got %+v", got)
	}
}

// VF-1 side finding: a Git repository address that cannot be read stops
// TestCredentials before ArgoCD is asked. The ArgoCD result must say so, not
// come back nil (which the handler showed as "ok").
func TestTestCredentials_UnreadableGitAddressMeansArgoCDNotTested(t *testing.T) {
	store := config.NewFileStore(t.TempDir() + "/test-config.yaml")
	svc := NewConnectionService(store)

	gitErr, argocdErr, _ := svc.TestCredentials(context.Background(), &models.Connection{
		Git: models.GitRepoConfig{
			Provider: models.GitProviderAzureDevOps,
			RepoURL:  "https://dev.azure.com/org/project/repo", // missing /_git/
		},
		Argocd: models.ArgocdConfig{ServerURL: "http://127.0.0.1:1", Token: "t"},
	})
	if gitErr == nil {
		t.Fatal("expected a Git error for an unreadable repository address")
	}
	if !errors.Is(argocdErr, ErrArgocdNotTested) {
		t.Fatalf("ArgoCD result = %v, want ErrArgocdNotTested", argocdErr)
	}
}

// Finding 30: the message for a host Sharko cannot place names the way out
// (give the provider) instead of only listing two supported hosts.
// LO-128: it names all three providers by the values the API takes, and no
// longer calls a Gitea host "unsupported".
func TestDeriveProviderFromURL_UnknownHostSentenceNamesTheWayOut(t *testing.T) {
	_, err := deriveProviderFromURL("https://gitea.example.test/acme/platform")
	if err == nil {
		t.Fatal("want an error for an unknown host")
	}
	const want = `Sharko cannot tell which Git provider runs at "gitea.example.test". Set the Git provider to one of the three Sharko works with: github, azuredevops or gitea. Then try again.`
	if err.Error() != want {
		t.Errorf("got %q\nwant %q", err.Error(), want)
	}
	for _, old := range []string{"unsupported git host", "Set the Git provider (github or gitea)", "Choose the Git provider (GitHub or Gitea)"} {
		if strings.Contains(err.Error(), old) {
			t.Errorf("the old words %q came back: %q", old, err.Error())
		}
	}
	if !errors.Is(err, ErrValidation) {
		t.Errorf("must stay a validation error (400), got %v", err)
	}
}

// LO-128: a save with no Git provider and no address names the three
// providers in a whole sentence, not a field path.
func TestCreate_NoProviderNoAddress_NamesTheThreeProviders(t *testing.T) {
	svc := NewConnectionService(config.NewFileStore(t.TempDir() + "/c.yaml"))
	err := svc.Create(models.CreateConnectionRequest{Git: models.GitRepoConfig{Owner: "acme", Repo: "platform"}})
	if err == nil {
		t.Fatal("want an error for a save with no Git provider")
	}
	const want = "The Git provider is missing. Set it to one of the three Sharko works with: github, azuredevops or gitea."
	if err.Error() != want {
		t.Errorf("got %q\nwant %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), "git.provider is required") {
		t.Errorf("the old field-path words came back: %q", err.Error())
	}
	if !errors.Is(err, ErrValidation) {
		t.Errorf("must stay a validation error (400), got %v", err)
	}
}

// Serious 2: a namespace declared in Git applies at save time, not 30 s later.
func TestCreate_AppliesGitDeclaredNamespaceAtSave(t *testing.T) {
	req := models.CreateConnectionRequest{
		Name: "default",
		Git:  models.GitRepoConfig{Provider: models.GitProviderGitHub, RepoURL: "https://github.com/acme/repo", Token: "t"},
		// The wizard now sends an empty namespace when the box is blank.
		Argocd: models.ArgocdConfig{ServerURL: "https://argocd.example", Token: "x", Namespace: ""},
	}

	t.Run("declared in Git", func(t *testing.T) {
		t.Setenv("SHARKO_CONN_ARGOCD_NAMESPACE", "argocd-gap")
		store := config.NewFileStore(t.TempDir() + "/c.yaml")
		if err := NewConnectionService(store).Create(req); err != nil {
			t.Fatal(err)
		}
		conns, _ := store.ListConnections()
		if len(conns) != 1 || conns[0].Argocd.Namespace != "argocd-gap" {
			t.Fatalf("stored namespace = %+v, want argocd-gap straight after Create", conns)
		}
	})
	t.Run("nothing declared stays empty", func(t *testing.T) {
		t.Setenv("SHARKO_CONN_ARGOCD_NAMESPACE", "")
		store := config.NewFileStore(t.TempDir() + "/c.yaml")
		if err := NewConnectionService(store).Create(req); err != nil {
			t.Fatal(err)
		}
		conns, _ := store.ListConnections()
		if len(conns) != 1 || conns[0].Argocd.Namespace != "" {
			t.Fatalf("stored namespace = %q, want empty so the server's setting applies", conns[0].Argocd.Namespace)
		}
	})
}
