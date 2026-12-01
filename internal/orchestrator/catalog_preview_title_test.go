package orchestrator

import (
	"context"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
)

// LO-13: the Preview of an add-to-catalog (and of an edit and a remove) must
// show the exact title the pull request gets. The preview used to say "Add"
// with a capital A while the pull request said "add".
func TestCatalogPreviewTitleIsThePullRequestTitle(t *testing.T) {
	t.Run("add", func(t *testing.T) {
		git := newMockGitProvider()
		o := newTestOrchestratorForCatalog(t, git)
		req := AddToCatalogRequest{
			Addons: []CatalogAddonInput{{
				Name: "cert-manager", RepoURL: "https://charts.jetstack.io",
				Chart: "cert-manager", Version: "1.14.5",
			}},
			Yes: true,
		}
		dry := req
		dry.DryRun = true
		preview, err := o.AddToCatalog(context.Background(), dry)
		if err != nil || preview.DryRun == nil {
			t.Fatalf("dry run: %v %+v", err, preview)
		}
		if _, err := o.AddToCatalog(context.Background(), req); err != nil {
			t.Fatalf("real run: %v", err)
		}
		if len(git.prs) != 1 {
			t.Fatalf("want 1 pull request, got %d", len(git.prs))
		}
		const want = "sharko: add cert-manager to the catalog"
		if preview.DryRun.PRTitle != want {
			t.Errorf("preview title = %q, want %q", preview.DryRun.PRTitle, want)
		}
		if git.prs[0].Title != want {
			t.Errorf("pull request title = %q, want %q", git.prs[0].Title, want)
		}
		if strings.Contains(preview.DryRun.PRTitle, "Add ") {
			t.Errorf("the old capital-A wording must be gone: %q", preview.DryRun.PRTitle)
		}
	})
	t.Run("edit", func(t *testing.T) {
		git := newMockGitProvider()
		o := newV4TestOrchestratorForCatalog(t, git)
		seedCatalogForEdit(t, git, config.AddonCatalogSpec{Addons: map[string]config.AddonCatalogEntry{
			"cert-manager": {RepoURL: "https://charts.jetstack.io", Chart: "cert-manager", Version: "1.14.5"},
		}})
		preview, err := o.EditCatalogEntry(context.Background(), EditCatalogEntryRequest{Name: "cert-manager", Version: strPtr("1.15.0"), DryRun: true})
		if err != nil || preview.DryRun == nil {
			t.Fatalf("dry run: %v", err)
		}
		if _, err := o.EditCatalogEntry(context.Background(), EditCatalogEntryRequest{Name: "cert-manager", Version: strPtr("1.15.0")}); err != nil {
			t.Fatalf("real run: %v", err)
		}
		const want = "sharko: edit cert-manager in the catalog"
		if preview.DryRun.PRTitle != want || len(git.prs) != 1 || git.prs[0].Title != want {
			t.Errorf("preview %q, prs %v, want both %q", preview.DryRun.PRTitle, git.prs, want)
		}
	})
	t.Run("remove", func(t *testing.T) {
		git := newCatalogDeleteFakeGit()
		o := newV4TestOrchestratorForDelete(t, git)
		seedCatalogForEdit(t, git.mockGitProvider, config.AddonCatalogSpec{Addons: map[string]config.AddonCatalogEntry{
			"cert-manager": {RepoURL: "https://charts.jetstack.io", Chart: "cert-manager", Version: "1.14.5"},
			"vault":        {RepoURL: "https://helm.releases.hashicorp.com", Chart: "vault", Version: "0.27.0"},
		}})
		preview, err := o.DeleteFromCatalog(context.Background(), DeleteFromCatalogRequest{Name: "cert-manager", DryRun: true})
		if err != nil || preview.DryRun == nil {
			t.Fatalf("dry run: %v", err)
		}
		if _, err := o.DeleteFromCatalog(context.Background(), DeleteFromCatalogRequest{Name: "cert-manager", Yes: true}); err != nil {
			t.Fatalf("real run: %v", err)
		}
		const want = "sharko: remove cert-manager from the catalog"
		if preview.DryRun.PRTitle != want || len(git.prs) != 1 || git.prs[0].Title != want {
			t.Errorf("preview %q, prs %d, want both %q", preview.DryRun.PRTitle, len(git.prs), want)
		}
	})
}
