package orchestrator

// A catalog.yaml that is in the repo but blank gets ONE sentence, the same at
// every door (UPGRADES-3, PRE-UP-8). It used to be built as "%w: %s", which
// read "catalog.yaml is empty: catalog.yaml is in your repo but has nothing in
// it ...", and the one-cluster upgrade put "reading catalog.yaml: " in front
// of that too, so the file was named three times.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/models"
)

// wantBlankCatalogSentence is the whole sentence, typed out, so a change to
// CatalogFileEmptyMessage is seen here as a change to what people read.
const wantBlankCatalogSentence = "catalog.yaml is in your repo but has nothing in it — it needs the two header lines first: apiVersion: sharko.dev/v1 and kind: AddonCatalog. Delete the file if you meant to start from scratch; Sharko treats a missing catalog.yaml as an empty catalog."

// assertBlankCatalogAnswer checks the answer a blank catalog.yaml gets.
func assertBlankCatalogAnswer(t *testing.T, door string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: a blank catalog.yaml must stop it", door)
	}
	if !errors.Is(err, ErrCatalogFileEmpty) {
		t.Fatalf("%s: expected ErrCatalogFileEmpty, got %v", door, err)
	}
	if err.Error() != wantBlankCatalogSentence {
		t.Errorf("%s: sentence =\n  %q\nwant\n  %q", door, err.Error(), wantBlankCatalogSentence)
	}
	for _, old := range []string{"reading catalog.yaml:", "catalog.yaml is empty:"} {
		if strings.Contains(err.Error(), old) {
			t.Errorf("%s: the answer still carries the old text %q: %q", door, old, err.Error())
		}
	}
}

func TestCatalogFileEmptyError_IsTheSentenceAlone(t *testing.T) {
	if CatalogFileEmptyMessage != wantBlankCatalogSentence {
		t.Fatalf("CatalogFileEmptyMessage changed:\n  %q", CatalogFileEmptyMessage)
	}
	assertBlankCatalogAnswer(t, "CatalogFileEmptyError", CatalogFileEmptyError())
}

func TestBlankCatalog_OneSentence_AddEditDelete(t *testing.T) {
	t.Run("add", func(t *testing.T) {
		git := newMockGitProvider()
		git.files[config.AddonCatalogPath] = []byte("\n   \n")
		o := newTestOrchestratorForCatalog(t, git)
		_, err := o.AddToCatalog(context.Background(), AddToCatalogRequest{
			Addons: []CatalogAddonInput{{
				Name: "cert-manager", RepoURL: "https://charts.jetstack.io",
				Chart: "cert-manager", Version: "1.14.5",
			}},
		})
		assertBlankCatalogAnswer(t, "add to catalog", err)
	})
	t.Run("edit", func(t *testing.T) {
		git := newMockGitProvider()
		o := newV4TestOrchestratorForCatalog(t, git)
		git.files[config.AddonCatalogPath] = []byte("")
		_, err := o.EditCatalogEntry(context.Background(), EditCatalogEntryRequest{
			Name: "cert-manager", Version: strPtr("1.0.0"),
		})
		assertBlankCatalogAnswer(t, "edit catalog entry", err)
	})
	t.Run("delete", func(t *testing.T) {
		git := newCatalogDeleteFakeGit()
		o := newV4TestOrchestratorForDelete(t, git)
		git.files[config.AddonCatalogPath] = []byte("")
		_, err := o.DeleteFromCatalog(context.Background(), DeleteFromCatalogRequest{Name: "cert-manager", Yes: true})
		assertBlankCatalogAnswer(t, "remove from catalog", err)
	})
}

func TestBlankCatalog_OneSentence_EnableAndClusterAddons(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.7.1")
	seedClusterAddonsEntry(t, git, "spoke-1", "reloader", models.ClusterAddonsAddon{Enabled: true})
	git.files[config.AddonCatalogPath] = []byte("\n")

	_, err := orch.EnableAddonV4(context.Background(), EnableAddonV4Request{Cluster: "spoke-1", Addon: "podinfo", Yes: true})
	assertBlankCatalogAnswer(t, "enable add-on", err)

	_, err = orch.UpdateClusterAddons(context.Background(), "spoke-1", "", "", map[string]bool{"podinfo": true}, nil, false)
	assertBlankCatalogAnswer(t, "change a cluster's add-ons", err)

	if len(git.prs) != 0 {
		t.Errorf("no pull request may be opened, got %d", len(git.prs))
	}
}

// UPGRADES-3: the one-cluster upgrade stops on a blank catalog.yaml with the
// one sentence, in a dry run and for real, and opens nothing.
func TestBlankCatalog_OneSentence_UpgradeOneCluster(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.7.1")
	seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
	git.files[config.AddonCatalogPath] = []byte("\n")

	for _, dryRun := range []bool{true, false} {
		_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0", Cluster: "spoke-1", DryRun: dryRun})
		assertBlankCatalogAnswer(t, map[bool]string{true: "one-cluster upgrade dry run", false: "one-cluster upgrade"}[dryRun], err)
	}
	if len(git.prs) != 0 {
		t.Errorf("no pull request may be opened, got %d", len(git.prs))
	}
	if pin := clusterAddonOf(t, git, "spoke-1", "podinfo"); pin.Version != "" {
		t.Errorf("spoke-1 must be untouched, got pin %q", pin.Version)
	}
}

func TestBlankCatalog_OneSentence_UpgradeAllClusters(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.7.1")
	seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
	git.files[config.AddonCatalogPath] = []byte("\n")

	for _, dryRun := range []bool{true, false} {
		_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0", DryRun: dryRun})
		assertBlankCatalogAnswer(t, map[bool]string{true: "all-clusters upgrade dry run", false: "all-clusters upgrade"}[dryRun], err)
	}
	if len(git.prs) != 0 {
		t.Errorf("no pull request may be opened, got %d", len(git.prs))
	}
}
