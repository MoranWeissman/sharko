package orchestrator

// upgrade_leftovers_test.go — the upgrade and version leftovers found after
// the pre-release test walks (epic NO-LEFTOVERS-2026-11-29, story A):
//
//   - LO-01 a version typed with a leading "v" passed the check and was
//     written as typed, so the next upgrade to the plain spelling opened a
//     second pull request instead of "nothing to change";
//   - LO-02 a chart repository that asks for a sign-in, or whose list of
//     versions is too big, was told "try again in a moment";
//   - LO-03 one empty cluster-addons file stopped the upgrade for every
//     cluster;
//   - LO-05 the one-cluster upgrade skipped the version check when the
//     catalog could not be read;
//   - LO-06 "already on version X on every cluster" was said while a cluster
//     ran a newer version.
//
// Every sentence is typed out here. Comparing against the production
// function would compare a string with itself.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/models"
)

// ─── LO-01: the version as the chart repository spells it ────────────────

func TestUpgrade_V4_VersionTypedWithV_WritesTheRepositorySpelling(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.7.1")
	seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})

	if _, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "v6.8.0"}); err != nil {
		t.Fatalf("UpgradeAddon(v6.8.0): %v", err)
	}
	if got := catalogVersionOf(t, git, "podinfo"); got != "6.8.0" {
		t.Errorf("catalog version = %q, want the repository's spelling 6.8.0", got)
	}
	gPath, _ := v4GlobalValuesPath("podinfo")
	if strings.Contains(string(git.files[gPath]), "v6.8.0") {
		t.Errorf("the typed spelling reached %s:\n%s", gPath, git.files[gPath])
	}
	if got, want := git.prs[0].Title, "sharko: upgrade addon podinfo to 6.8.0 on all clusters"; got != want {
		t.Errorf("pull request title = %q, want %q", got, want)
	}

	// The same version again, in either spelling, changes nothing, and the
	// sentence names the version the way catalog.yaml spells it.
	for _, again := range []string{"6.8.0", "v6.8.0"} {
		_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: again})
		if !errors.Is(err, ErrUpgradeNothingToDo) {
			t.Fatalf("second upgrade to %q: expected ErrUpgradeNothingToDo, got %v", again, err)
		}
		if want := "podinfo is already on version 6.8.0 on every cluster. Nothing to change."; err.Error() != want {
			t.Errorf("second upgrade to %q: sentence = %q, want %q", again, err.Error(), want)
		}
	}
	if len(git.prs) != 1 {
		t.Errorf("only one pull request may be opened, got %d", len(git.prs))
	}
}

func TestUpgrade_V4_OneCluster_VersionTypedWithV_PinsTheRepositorySpelling(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.7.1")
	seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})

	if _, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "v6.9.0", Cluster: "spoke-1"}); err != nil {
		t.Fatalf("UpgradeAddon(v6.9.0, spoke-1): %v", err)
	}
	if pin := clusterAddonOf(t, git, "spoke-1", "podinfo"); pin.Version != "6.9.0" {
		t.Errorf("spoke-1 pin = %q, want the repository's spelling 6.9.0", pin.Version)
	}
	// The same version again, in either spelling, changes nothing, and the
	// sentence names the version the way the cluster file spells it.
	for _, again := range []string{"6.9.0", "v6.9.0"} {
		_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: again, Cluster: "spoke-1"})
		if !errors.Is(err, ErrUpgradeNothingToDo) {
			t.Fatalf("second upgrade to %q: expected ErrUpgradeNothingToDo, got %v", again, err)
		}
		if want := "podinfo is already on version 6.9.0 on spoke-1. Nothing to change."; err.Error() != want {
			t.Errorf("second upgrade to %q: sentence = %q, want %q", again, err.Error(), want)
		}
	}
	if len(git.prs) != 1 {
		t.Errorf("only one pull request may be opened, got %d", len(git.prs))
	}
}

// A chart that publishes WITH the "v" (cert-manager does) keeps it: the
// spelling comes from the repository, not from a rule that strips a "v".
func TestCatalog_V4_RepositoryThatSpellsWithV_KeepsTheV(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.7.1")
	orch.SetChartVersionCheck(func(_ context.Context, _, chart, version string) (string, bool, bool, error) {
		if chart == "cert-manager" && strings.TrimPrefix(version, "v") == "1.16.3" {
			return "v1.16.3", true, true, nil
		}
		return "", false, true, nil
	})
	_, err := orch.AddToCatalog(context.Background(), AddToCatalogRequest{
		Addons: []CatalogAddonInput{{
			Name: "cert-manager", RepoURL: "https://charts.jetstack.io",
			Chart: "cert-manager", Version: "1.16.3", Namespace: "cert-manager",
		}},
	})
	if err != nil {
		t.Fatalf("AddToCatalog: %v", err)
	}
	if got := catalogVersionOf(t, git, "cert-manager"); got != "v1.16.3" {
		t.Errorf("catalog version = %q, want the repository's spelling v1.16.3", got)
	}
}

func TestEditCatalogEntry_VersionTypedWithV_WritesTheRepositorySpelling(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.7.1")
	v := "v6.8.0"
	if _, err := orch.EditCatalogEntry(context.Background(), EditCatalogEntryRequest{Name: "podinfo", Version: &v}); err != nil {
		t.Fatalf("EditCatalogEntry: %v", err)
	}
	if got := catalogVersionOf(t, git, "podinfo"); got != "6.8.0" {
		t.Errorf("catalog version = %q, want 6.8.0", got)
	}
}

// Adding an addon that is already in the catalog, with the other spelling of
// the version it already has, is "already in your catalog".
func TestAddToCatalog_SameVersionOtherSpelling_IsAlreadyThere(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.7.1")
	res, err := orch.AddToCatalog(context.Background(), AddToCatalogRequest{
		Addons: []CatalogAddonInput{{Name: "podinfo", RepoURL: podinfoRepo, Chart: "podinfo", Version: "v6.7.1", Namespace: "podinfo"}},
	})
	if err != nil {
		t.Fatalf("AddToCatalog: %v", err)
	}
	if len(git.prs) != 0 {
		t.Errorf("no pull request may be opened, got %d", len(git.prs))
	}
	if len(res.AlreadyInCatalog) != 1 || res.AlreadyInCatalog[0] != "podinfo" {
		t.Errorf("AlreadyInCatalog = %v, want [podinfo]", res.AlreadyInCatalog)
	}
	if got := catalogVersionOf(t, git, "podinfo"); got != "6.7.1" {
		t.Errorf("catalog version = %q, want 6.7.1", got)
	}
}

// ─── LO-02: a repository that asks for a sign-in, or is too big ──────────

const (
	wantNeedsLoginSentence = "The chart repository of podinfo (https://stefanprodan.github.io/podinfo) asks for a sign-in, and Sharko cannot sign in to a chart repository yet. So Sharko could not check that version 6.8.0 exists. Nothing was changed. Trying again will not help. To change the version anyway, change it in Git yourself."
	wantTooLargeSentence   = "The list of versions in the chart repository of podinfo (https://stefanprodan.github.io/podinfo) is bigger than 10 MB, the most Sharko reads. So Sharko could not check that version 6.8.0 exists. Nothing was changed. Trying again will not help. To change the version anyway, change it in Git yourself."
	oldTryAgainEnding      = "Try again in a moment."
)

func TestUpgrade_V4_RepositoryThatAsksForASignIn_SaysTryingAgainWillNotHelp(t *testing.T) {
	cases := []struct {
		name  string
		cause error
		kind  error
		want  string
	}{
		{"sign-in", ErrChartRepoNeedsLogin, ErrChartRepoNeedsLogin, wantNeedsLoginSentence},
		{"too big", ErrChartIndexTooLarge, ErrChartIndexTooLarge, wantTooLargeSentence},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, cluster := range []string{"", "spoke-1"} {
				git := newMockGitProvider()
				orch := seedPodinfoV4Repo(t, git, "6.7.1")
				seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
				orch.SetChartVersionCheck(func(context.Context, string, string, string) (string, bool, bool, error) {
					return "", false, true, fmt.Errorf("%w: fetching index returned status 401", tc.cause)
				})
				_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0", Cluster: cluster})
				if err == nil {
					t.Fatalf("cluster=%q: expected the upgrade to stop", cluster)
				}
				// Still a "could not read" answer (502), so every caller that
				// treats it that way keeps doing so.
				if !errors.Is(err, ErrChartVersionLookupFailed) || !errors.Is(err, tc.kind) {
					t.Errorf("cluster=%q: errors.Is lookup-failed=%v cause=%v, want both true", cluster,
						errors.Is(err, ErrChartVersionLookupFailed), errors.Is(err, tc.kind))
				}
				if err.Error() != tc.want {
					t.Errorf("cluster=%q: sentence =\n  %q\nwant\n  %q", cluster, err.Error(), tc.want)
				}
				if strings.Contains(err.Error(), oldTryAgainEnding) {
					t.Errorf("cluster=%q: the sentence must not tell the person to try again: %q", cluster, err.Error())
				}
				if len(git.prs) != 0 {
					t.Errorf("cluster=%q: no pull request may be opened", cluster)
				}
			}
		})
	}
}

// A repository that simply did not answer keeps its "try again" sentence.
func TestUpgrade_V4_RepositoryThatDidNotAnswer_StillSaysTryAgain(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.7.1")
	seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
	orch.SetChartVersionCheck(func(context.Context, string, string, string) (string, bool, bool, error) {
		return "", false, true, errors.New("dial tcp: i/o timeout")
	})
	_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0"})
	want := "Sharko could not reach the chart repository of podinfo (https://stefanprodan.github.io/podinfo), so it could not check that version 6.8.0 exists. Nothing was changed. Try again in a moment."
	if err == nil || err.Error() != want {
		t.Fatalf("sentence = %v, want %q", err, want)
	}
	if errors.Is(err, ErrChartRepoNeedsLogin) || errors.Is(err, ErrChartIndexTooLarge) {
		t.Error("a repository that did not answer is neither 'asks for a sign-in' nor 'too big'")
	}
}

func TestAddToCatalog_RepositoryThatAsksForASignIn_AddsAndSaysWhy(t *testing.T) {
	cases := []struct {
		name  string
		cause error
		want  string
		ban   string
	}{
		{"sign-in", ErrChartRepoNeedsLogin,
			"The chart repository of metrics-server asks for a sign-in, and Sharko cannot sign in to a chart repository yet, so it did not check that version 3.12.1 exists. If the version is wrong, ArgoCD will not be able to install it.",
			"Sharko could not reach the chart repository of metrics-server"},
		{"too big", ErrChartIndexTooLarge,
			"The list of versions in the chart repository of metrics-server is bigger than 10 MB, the most Sharko reads, so it did not check that version 3.12.1 exists. If the version is wrong, ArgoCD will not be able to install it.",
			"Sharko could not reach the chart repository of metrics-server"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			git := newMockGitProvider()
			orch := seedPodinfoV4Repo(t, git, "6.7.1")
			orch.SetChartVersionCheck(func(context.Context, string, string, string) (string, bool, bool, error) {
				return "", false, true, fmt.Errorf("%w: raw cause", tc.cause)
			})
			result, err := orch.AddToCatalog(context.Background(), AddToCatalogRequest{
				Addons: []CatalogAddonInput{{
					Name: "metrics-server", RepoURL: "https://kubernetes-sigs.github.io/metrics-server",
					Chart: "metrics-server", Version: "3.12.1", Namespace: "kube-system",
				}},
			})
			if err != nil {
				t.Fatalf("the add must still go through: %v", err)
			}
			found := false
			for _, w := range result.Warnings {
				if w == tc.want {
					found = true
				}
				if strings.Contains(w, tc.ban) {
					t.Errorf("warning still uses the old 'could not reach' wording: %q", w)
				}
			}
			if !found {
				t.Errorf("warnings = %q, want one to be exactly %q", result.Warnings, tc.want)
			}
		})
	}
}

// The "10 MB" said to people must match the limit internal/helm reads. That
// limit is pinned at 10 MB in internal/helm's own test.
func TestChartIndexMaxSizeText_Is10MB(t *testing.T) {
	if ChartIndexMaxSizeText != "10 MB" {
		t.Errorf("ChartIndexMaxSizeText = %q, want %q", ChartIndexMaxSizeText, "10 MB")
	}
}

// ─── LO-03: an empty cluster file does not stop everyone's upgrade ───────

func TestUpgradeAddon_V4_AllClusters_EmptyClusterFileIsSkipped(t *testing.T) {
	for _, body := range []string{"", "\n", "# nothing here\n", "---\n"} {
		t.Run(fmt.Sprintf("%q", body), func(t *testing.T) {
			git := newMockGitProvider()
			orch := seedPodinfoV4Repo(t, git, "6.7.1")
			seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true, Version: "6.7.1"})
			git.files[assignPath(t, "spoke-2")] = []byte(body)

			res, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0", DryRun: true})
			if err != nil {
				t.Fatalf("dry run: %v", err)
			}
			for _, f := range res.DryRun.FilesToWrite {
				if f.Path == assignPath(t, "spoke-2") {
					t.Errorf("the empty cluster file must not be in the pull request")
				}
			}
			if _, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0"}); err != nil {
				t.Fatalf("real upgrade: %v", err)
			}
			if got := catalogVersionOf(t, git, "podinfo"); got != "6.8.0" {
				t.Errorf("catalog version = %q, want 6.8.0", got)
			}
			if pin := clusterAddonOf(t, git, "spoke-1", "podinfo"); pin.Version != "" {
				t.Errorf("spoke-1's own pin must be gone, got %q", pin.Version)
			}
			if got := string(git.files[assignPath(t, "spoke-2")]); got != body {
				t.Errorf("the empty cluster file changed: %q", got)
			}
		})
	}
}

// A cluster file that is broken is still a hard stop: Sharko does not guess
// what it says.
func TestUpgradeAddon_V4_AllClusters_BrokenClusterFileStillStops(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.7.1")
	seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
	git.files[assignPath(t, "spoke-2")] = []byte("addons: [\n")
	if _, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0", DryRun: true}); err == nil {
		t.Fatal("a broken cluster file must stop the upgrade")
	}
}

// ─── LO-05: a catalog that cannot be read stops the one-cluster upgrade ───

// catalogReadFails answers every read of catalog.yaml with a Git failure.
type catalogReadFails struct{ *mockGitProvider }

func (c catalogReadFails) GetFileContent(ctx context.Context, path, ref string) ([]byte, error) {
	if path == config.AddonCatalogPath {
		return nil, errors.New("connection reset by peer")
	}
	return c.mockGitProvider.GetFileContent(ctx, path, ref)
}

func TestUpgrade_V4_OneCluster_CatalogUnreadable_StopsInsteadOfSkippingTheCheck(t *testing.T) {
	git := newMockGitProvider()
	_ = seedPodinfoV4Repo(t, git, "6.7.1") // fills the repo; a second orchestrator reads it
	seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})

	orch := New(nil, nil, newMockArgocd(), catalogReadFails{git}, defaultGitOps(), defaultPaths(), nil)
	// The repository has no 99.0.0. With the catalog unread, the old code
	// never got here, so the pin went in unchecked.
	orch.SetChartVersionCheck(func(context.Context, string, string, string) (string, bool, bool, error) {
		return "", false, true, nil
	})

	for _, dryRun := range []bool{true, false} {
		_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "99.0.0", Cluster: "spoke-1", DryRun: dryRun})
		if !errors.Is(err, ErrUpgradeCatalogUnreadable) {
			t.Fatalf("dryRun=%v: expected ErrUpgradeCatalogUnreadable, got %v", dryRun, err)
		}
		want := "Sharko could not read catalog.yaml, so it could not check that version 99.0.0 of podinfo exists. Nothing was changed. Check that catalog.yaml is in Git and is valid, and that Sharko can reach your Git host, then try again."
		if err.Error() != want {
			t.Errorf("sentence =\n  %q\nwant\n  %q", err.Error(), want)
		}
		if strings.Contains(err.Error(), "connection reset by peer") {
			t.Errorf("the raw Git error must not be in the sentence: %q", err.Error())
		}
	}
	if len(git.prs) != 0 {
		t.Errorf("no pull request may be opened, got %d", len(git.prs))
	}
	if pin := clusterAddonOf(t, git, "spoke-1", "podinfo"); pin.Version != "" {
		t.Errorf("spoke-1 must be untouched, got pin %q", pin.Version)
	}
}

// An addon that Sharko read the catalog for, and that is NOT in it (a hand
// edit), still upgrades the way it always did.
func TestUpgrade_V4_OneCluster_AddonNotInCatalog_StillUpgrades(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.7.1")
	seedClusterAddonsEntry(t, git, "spoke-1", "handmade", models.ClusterAddonsAddon{Enabled: true, Version: "1.0.0"})
	if _, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "handmade", Version: "1.1.0", Cluster: "spoke-1"}); err != nil {
		t.Fatalf("UpgradeAddon: %v", err)
	}
	if pin := clusterAddonOf(t, git, "spoke-1", "handmade"); pin.Version != "1.1.0" {
		t.Errorf("pin = %q, want 1.1.0", pin.Version)
	}
}

// ─── LO-06: "every cluster" is not said while a cluster is ahead ─────────

func TestUpgrade_V4_SameVersion_ClusterAhead_NamesTheCluster(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.8.0")
	seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
	seedClusterAddonsEntry(t, git, "spoke-2", "podinfo", models.ClusterAddonsAddon{Enabled: true, Version: "6.9.0"})

	_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "6.8.0"})
	if !errors.Is(err, ErrUpgradeNothingToDo) {
		t.Fatalf("expected ErrUpgradeNothingToDo, got %v", err)
	}
	want := "podinfo is already on version 6.8.0 on every cluster except spoke-2 (6.9.0), which runs a newer version. An upgrade for all clusters never moves a cluster down, so there is nothing to change."
	if err.Error() != want {
		t.Errorf("sentence =\n  %q\nwant\n  %q", err.Error(), want)
	}
	if err.Error() == "podinfo is already on version 6.8.0 on every cluster. Nothing to change." {
		t.Error("the old sentence says 'every cluster' while spoke-2 is ahead")
	}
	if len(git.prs) != 0 {
		t.Error("no pull request may be opened")
	}
}

func TestUpgradeNothingToDoClustersAheadMessage_Plural(t *testing.T) {
	got := UpgradeNothingToDoClustersAheadMessage("podinfo", "6.8.0", []string{"spoke-2 (6.9.0)", "spoke-3 (7.0.0)", "spoke-4 (6.9.0)"})
	want := "podinfo is already on version 6.8.0 on every cluster except spoke-2 (6.9.0), spoke-3 (7.0.0) and spoke-4 (6.9.0), which run a newer version. An upgrade for all clusters never moves a cluster down, so there is nothing to change."
	if got != want {
		t.Errorf("sentence =\n  %q\nwant\n  %q", got, want)
	}
}

// ─── LO-04: one base version for Analyze and the real upgrade ────────────

func TestFollowDefaultsBaseVersion(t *testing.T) {
	managed := GenerateGlobalValuesFileV4("podinfo", "podinfo", "6.7.1", podinfoRepo, podinfoChartValues("6.7.1"), false, false)
	if got := FollowDefaultsBaseVersion(managed, "6.8.0"); got != "6.7.1" {
		t.Errorf("a Sharko-generated file is compared with the version it was made from: got %q, want 6.7.1", got)
	}
	if got := FollowDefaultsBaseVersion([]byte("image:\n  tag: 6.7.1\n"), "6.8.0"); got != "6.8.0" {
		t.Errorf("a hand-written file is compared with the catalog version: got %q, want 6.8.0", got)
	}
}

// The service test TestCheckUpgrade_V4_FileFromAnOlderVersion_ListsWhatTheUpgradeMoves
// uses the same fixture and asserts Analyze lists image.tag 6.7.1 > 6.9.0.
// This is the other half of the pair: the pull request really moves it.
func TestUpgradeAddon_V4_AllClusters_FileFromAnOlderVersion_MovesFromTheHeaderVersion(t *testing.T) {
	git := newMockGitProvider()
	orch := seedPodinfoV4Repo(t, git, "6.7.1")
	seedClusterAddonsEntry(t, git, "spoke-1", "podinfo", models.ClusterAddonsAddon{Enabled: true})
	// catalog.yaml moved to 6.8.0 without the values file following.
	git.files[config.AddonCatalogPath] = mustSaveCatalog(t, config.AddonCatalogSpec{
		Addons: map[string]config.AddonCatalogEntry{
			"podinfo": {RepoURL: podinfoRepo, Chart: "podinfo", Version: "6.8.0", Namespace: "podinfo"},
		},
	})
	if _, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "podinfo", Version: "6.9.0"}); err != nil {
		t.Fatalf("UpgradeAddon: %v", err)
	}
	gPath, _ := v4GlobalValuesPath("podinfo")
	body := string(git.files[gPath])
	if !strings.Contains(body, "tag: 6.9.0") || strings.Contains(body, "tag: 6.7.1") {
		t.Errorf("image.tag must move from 6.7.1 to 6.9.0:\n%s", body)
	}
}
