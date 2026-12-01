package orchestrator

// PRE-UP-5: the all-clusters upgrade with a catalog.yaml that Git did not
// hand over, or that does not parse, used to answer with the raw
// "reading catalog.yaml: <parser error>". It now stops with one plain
// sentence and ErrUpgradeCatalogUnreadable, like the one-cluster upgrade.
//
// A cluster file that does not parse used to answer "reading
// cluster-addons/<name>.yaml: <parser error>" through the same raw path. Now
// that the raw path is cleaned (PRE-UP-6), it gets its own sentence that
// names the file, so the person still knows what to fix.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/models"
)

const wantAllClustersCatalogUnreadable = "Sharko could not read catalog.yaml, so it did not upgrade podinfo to 6.8.0. Nothing was changed. Check that catalog.yaml is in Git and is valid, and that Sharko can reach your Git host, then try again."

func assertNoParserWords(t *testing.T, label, msg string) {
	t.Helper()
	for _, raw := range []string{"reading catalog.yaml:", "reading cluster-addons/", "yaml:", "connection reset by peer", "validating"} {
		if strings.Contains(msg, raw) {
			t.Errorf("%s: the raw reason %q must stay in the log, not the sentence: %q", label, raw, msg)
		}
	}
}

func TestUpgrade_V4_AllClusters_BrokenCatalog_OneSentence(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.7.1")
	seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
	before := string(git.files[assignPath(t, "spoke-1")])
	git.files[config.AddonCatalogPath] = []byte("addons: [\n")

	for _, dryRun := range []bool{true, false} {
		_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0", DryRun: dryRun})
		if !errors.Is(err, ErrUpgradeCatalogUnreadable) {
			t.Fatalf("dryRun=%v: expected ErrUpgradeCatalogUnreadable, got %v", dryRun, err)
		}
		if err.Error() != wantAllClustersCatalogUnreadable {
			t.Errorf("dryRun=%v: sentence =\n  %q\nwant\n  %q", dryRun, err.Error(), wantAllClustersCatalogUnreadable)
		}
		assertNoParserWords(t, "broken catalog", err.Error())
	}
	if len(git.prs) != 0 {
		t.Errorf("no pull request may be opened, got %d", len(git.prs))
	}
	if got := string(git.files[assignPath(t, "spoke-1")]); got != before {
		t.Errorf("spoke-1 must be untouched, got %q", got)
	}
}

func TestUpgrade_V4_AllClusters_CatalogGitFails_OneSentence(t *testing.T) {
	git := newMockGitProvider()
	_ = seedPodinfoV4Repo(t, git, "6.7.1")
	seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
	orch := New(nil, nil, newMockArgocd(), catalogReadFails{git}, defaultGitOps(), defaultPaths(), nil)

	_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0"})
	if !errors.Is(err, ErrUpgradeCatalogUnreadable) {
		t.Fatalf("expected ErrUpgradeCatalogUnreadable, got %v", err)
	}
	if err.Error() != wantAllClustersCatalogUnreadable {
		t.Errorf("sentence =\n  %q\nwant\n  %q", err.Error(), wantAllClustersCatalogUnreadable)
	}
	assertNoParserWords(t, "git fails", err.Error())
	if len(git.prs) != 0 {
		t.Errorf("no pull request may be opened, got %d", len(git.prs))
	}
}

func TestUpgradeAllCatalogUnreadableMessage_NamesEveryAddon(t *testing.T) {
	got := UpgradeAllCatalogUnreadableMessage([]UpgradeAddonV4Request{
		{Addon: "podinfo", Version: "6.8.0"},
		{Addon: "reloader", Version: " 2.2.22 "},
	})
	want := "Sharko could not read catalog.yaml, so it did not upgrade podinfo to 6.8.0 and reloader to 2.2.22. Nothing was changed. Check that catalog.yaml is in Git and is valid, and that Sharko can reach your Git host, then try again."
	if got != want {
		t.Errorf("sentence =\n  %q\nwant\n  %q", got, want)
	}
}

func TestUpgrade_V4_BrokenClusterFile_NamesTheFile(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cluster string
	}{
		{"all clusters", ""},
		{"one cluster", "spoke-2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			git := newMockGitProvider()
			orch := seedPodinfoV4Repo(t, git, "6.7.1")
			seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
			git.files[assignPath(t, "spoke-2")] = []byte("addons: [\n")

			_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0", Cluster: tc.cluster})
			if !errors.Is(err, ErrUpgradeClusterFileInvalid) {
				t.Fatalf("expected ErrUpgradeClusterFileInvalid, got %v", err)
			}
			want := "cluster-addons/spoke-2.yaml is not a valid cluster file, so Sharko did not upgrade podinfo. Nothing was changed. Fix that file in Git, then try again."
			if err.Error() != want {
				t.Errorf("sentence =\n  %q\nwant\n  %q", err.Error(), want)
			}
			assertNoParserWords(t, tc.name, err.Error())
			if len(git.prs) != 0 {
				t.Errorf("no pull request may be opened, got %d", len(git.prs))
			}
		})
	}
}
