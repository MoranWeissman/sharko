package orchestrator

// MF review 2, finding 10: a catalog.yaml that Git gives back but that is
// not valid (a YAML error, or a break of the catalog schema) made enabling
// an add-on and changing a cluster's add-ons say Sharko "could not read"
// the file from the main branch. The file was read. It is the file that is
// wrong, and the answer now says so, the way adding to, editing and
// removing from the catalog already did.

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-github/v68/github"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/models"
)

// mfr2BrokenCatalogs are catalog.yaml bodies Git gives back that Sharko
// cannot use: one is not YAML, one is YAML that breaks the schema.
var mfr2BrokenCatalogs = map[string]string{
	"not YAML": "apiVersion: sharko.dev/v1\nkind: AddonCatalog\naddons: [unclosed\n",
	"breaks the schema": "apiVersion: sharko.dev/v1\nkind: AddonCatalog\naddons:\n" +
		"  podinfo:\n    repoURL: https://stefanprodan.github.io/podinfo\n    chart: podinfo\n    version: 6.7.1\n    namespace: podinfo\n    zz-not-a-field: 1\n",
}

func mfr2AssertCatalogNotValid(t *testing.T, door string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: a catalog.yaml that is not valid must stop it", door)
	}
	got := GitErrorSentence(err)
	want := CatalogNotValidError(config.AddonCatalogPath)
	if got != want {
		t.Errorf("%s: answer =\n  %q\nwant\n  %q", door, got, want)
	}
	if strings.Contains(got, "could not read the add-on catalog") {
		t.Errorf("%s: the answer still says Sharko could not read the file: %q", door, got)
	}
}

func TestCatalogNotValid_EnableAndClusterAddons_SayTheFileIsNotValid(t *testing.T) {
	for name, body := range mfr2BrokenCatalogs {
		t.Run(name, func(t *testing.T) {
			git := newMockGitProvider()
			orch := seedPodinfoV4Repo(t, git, "6.7.1")
			seedClusterAddonsEntry(t, git, "spoke-1", "reloader", models.ClusterAddonsAddon{Enabled: true})
			git.files[config.AddonCatalogPath] = []byte(body)
			if _, err := config.LoadAddonCatalog([]byte(body)); err == nil {
				t.Fatal("test setup: this catalog.yaml must not load")
			}

			_, err := orch.EnableAddonV4(context.Background(), EnableAddonV4Request{Cluster: "spoke-1", Addon: "podinfo", Yes: true})
			mfr2AssertCatalogNotValid(t, "enable add-on", err)

			_, err = orch.UpdateClusterAddons(context.Background(), "spoke-1", "", "", map[string]bool{"podinfo": true}, nil, false)
			mfr2AssertCatalogNotValid(t, "change a cluster's add-ons", err)

			if len(git.prs) != 0 {
				t.Errorf("no pull request may be opened, got %d", len(git.prs))
			}
		})
	}
}

// catalogRefusedGit is a Git host that refuses to give back catalog.yaml.
type catalogRefusedGit struct {
	*mockGitProvider
	err error
}

func (g *catalogRefusedGit) GetFileContent(ctx context.Context, path, ref string) ([]byte, error) {
	if path == config.AddonCatalogPath {
		return nil, g.err
	}
	return g.mockGitProvider.GetFileContent(ctx, path, ref)
}

// The control: when Git itself refuses the file, the answer still says
// Sharko could not read it, and why, in Sharko's words.
func TestCatalogNotValid_GitRefusesTheFile_StillCouldNotRead(t *testing.T) {
	git := newMockGitProvider()
	seedPodinfoV4Repo(t, git, "6.7.1")
	seedClusterAddonsEntry(t, git, "spoke-1", "reloader", models.ClusterAddonsAddon{Enabled: true})
	u, _ := url.Parse("https://git.example.invalid/repos/acme/gitops/contents/catalog.yaml")
	refused := &catalogRefusedGit{mockGitProvider: git, err: &github.ErrorResponse{
		Response: &http.Response{StatusCode: http.StatusForbidden, Request: &http.Request{Method: http.MethodGet, URL: u}},
		Message:  "zz-host-words",
	}}
	orch := New(nil, nil, newMockArgocd(), refused, defaultGitOps(), defaultPaths(), nil)

	_, err := orch.EnableAddonV4(context.Background(), EnableAddonV4Request{Cluster: "spoke-1", Addon: "podinfo", Yes: true})
	if err == nil {
		t.Fatal("a refused catalog.yaml must stop the enable")
	}
	want := CatalogReadFailedError(config.AddonCatalogPath, "main", GitHostNotAllowedReason)
	if got := GitErrorSentence(err); got != want {
		t.Errorf("answer =\n  %q\nwant\n  %q", got, want)
	}
	for _, raw := range []string{"zz-host-words", "git.example.invalid", "is not valid"} {
		if strings.Contains(GitErrorSentence(err), raw) {
			t.Errorf("the answer carries %q", raw)
		}
	}
}
