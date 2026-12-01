package orchestrator

// PRE-UP-9: a catalog edit that asks for what the entry already has used to
// open a pull request anyway, with no change in it. It now opens nothing and
// says so in one sentence, the way an upgrade to the version already in use
// does.

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
)

func seedCertManagerForNothingTests(t *testing.T, git *mockGitProvider) {
	t.Helper()
	seedCatalogForEdit(t, git, config.AddonCatalogSpec{
		Addons: map[string]config.AddonCatalogEntry{
			"cert-manager": {
				RepoURL: "https://charts.jetstack.io", Chart: "cert-manager",
				Version: "1.14.5", Namespace: "cert-manager",
				Settings: &config.AddonSettings{SelfHeal: boolPtr(true)},
			},
			// vault has no settings block at all.
			"vault": {
				RepoURL: "https://helm.releases.hashicorp.com", Chart: "vault",
				Version: "0.27.0", Namespace: "vault",
			},
		},
	})
}

func TestEditCatalogEntry_NothingChanges_OpensNoPullRequest(t *testing.T) {
	const (
		wantCertManager = "Your catalog already has cert-manager set this way. Nothing to change, and no pull request was opened."
		wantVault       = "Your catalog already has vault set this way. Nothing to change, and no pull request was opened."
	)
	for _, tc := range []struct {
		name  string
		addon string
		want  string
		req   EditCatalogEntryRequest
	}{
		{"same version", "cert-manager", wantCertManager, EditCatalogEntryRequest{Version: strPtr("1.14.5")}},
		{"same chart, address, version and namespace", "cert-manager", wantCertManager, EditCatalogEntryRequest{
			RepoURL: strPtr("https://charts.jetstack.io"), Chart: strPtr("cert-manager"),
			Version: strPtr("1.14.5"), Namespace: strPtr("cert-manager"),
		}},
		{"same setting", "cert-manager", wantCertManager, EditCatalogEntryRequest{Settings: &config.AddonSettings{SelfHeal: boolPtr(true)}}},
		{"empty settings on an entry with settings", "cert-manager", wantCertManager, EditCatalogEntryRequest{Settings: &config.AddonSettings{}}},
		{"empty settings on an entry with none", "vault", wantVault, EditCatalogEntryRequest{Settings: &config.AddonSettings{}}},
		{"empty lists", "vault", wantVault, EditCatalogEntryRequest{Secrets: []config.AddonSecretRequirement{}, ExtraHelmValues: map[string]string{}}},
	} {
		for _, dryRun := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, dryRun=%v", tc.name, dryRun), func(t *testing.T) {
				git := newMockGitProvider()
				o := newV4TestOrchestratorForCatalog(t, git)
				seedCertManagerForNothingTests(t, git)
				before := string(git.files[config.AddonCatalogPath])

				req := tc.req
				req.Name = tc.addon
				req.DryRun = dryRun
				result, err := o.EditCatalogEntry(context.Background(), req)
				if !errors.Is(err, ErrCatalogEditNothingToChange) {
					t.Fatalf("dryRun=%v: expected ErrCatalogEditNothingToChange, got result=%+v err=%v", dryRun, result, err)
				}
				if err.Error() != tc.want {
					t.Errorf("dryRun=%v: sentence =\n  %q\nwant\n  %q", dryRun, err.Error(), tc.want)
				}
				if len(git.prs) != 0 || len(git.branches) != 0 {
					t.Errorf("dryRun=%v: no branch and no pull request may be opened, got %d branches, %d PRs", dryRun, len(git.branches), len(git.prs))
				}
				if got := string(git.files[config.AddonCatalogPath]); got != before {
					t.Errorf("dryRun=%v: catalog.yaml must be untouched, got:\n%s", dryRun, got)
				}
			})
		}
	}
}

// A setting that really changes still opens a pull request. The entry's
// settings are merged in place, so a check that compared the entry with a
// shallow copy taken before the merge would see no change here.
func TestEditCatalogEntry_ChangedSetting_StillOpensPullRequest(t *testing.T) {
	git := newMockGitProvider()
	o := newV4TestOrchestratorForCatalog(t, git)
	seedCertManagerForNothingTests(t, git)

	result, err := o.EditCatalogEntry(context.Background(), EditCatalogEntryRequest{
		Name:     "cert-manager",
		Settings: &config.AddonSettings{SelfHeal: boolPtr(false)},
	})
	if err != nil {
		t.Fatalf("EditCatalogEntry: %v", err)
	}
	if result == nil || result.PRUrl == "" || len(git.prs) != 1 {
		t.Fatalf("expected one pull request, got result=%+v prs=%d", result, len(git.prs))
	}
	spec := readWrittenCatalog(t, git)
	if s := spec.Addons["cert-manager"].Settings; s == nil || s.SelfHeal == nil || *s.SelfHeal {
		t.Errorf("selfHeal must be false after the edit, got %+v", s)
	}
}

func TestCatalogEditNothingToChangeMessage(t *testing.T) {
	got := CatalogEditNothingToChangeMessage("podinfo")
	want := "Your catalog already has podinfo set this way. Nothing to change, and no pull request was opened."
	if got != want {
		t.Errorf("sentence =\n  %q\nwant\n  %q", got, want)
	}
}
