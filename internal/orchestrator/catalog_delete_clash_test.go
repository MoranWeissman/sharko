package orchestrator

// Story A of epic NO-LEFTOVERS-2026-11-29, item LO-09: two catalog removals
// opened at the same time both edit catalog.yaml. Once the first one was
// merged, Git could not merge the second, and nothing had said so.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
)

func seedTwoAddonCatalog(t *testing.T, git *catalogDeleteFakeGit) {
	t.Helper()
	seedCatalogForEdit(t, git.mockGitProvider, config.AddonCatalogSpec{
		Addons: map[string]config.AddonCatalogEntry{
			"podinfo":  {RepoURL: "https://stefanprodan.github.io/podinfo", Chart: "podinfo", Version: "6.8.0"},
			"reloader": {RepoURL: "https://stakater.github.io/stakater-charts", Chart: "reloader", Version: "2.1.0"},
			// A third, so neither removal empties the catalog (the fake
			// writes straight to the base branch).
			"vault": {RepoURL: "https://helm.releases.hashicorp.com", Chart: "vault", Version: "0.27.0"},
		},
	})
}

const wantOneOpenCatalogPR = `Pull request #1 ("sharko: remove reloader from the catalog") also changes catalog.yaml and is still open. ` +
	"Once one of the two is merged, Git may not be able to merge the other. " +
	"Merge or close it before you merge this removal."

func TestDeleteFromCatalog_AnotherRemovalIsOpen_SaysSoFirst(t *testing.T) {
	git := newCatalogDeleteFakeGit()
	o := newV4TestOrchestratorForDelete(t, git)
	seedTwoAddonCatalog(t, git)

	// The first removal: nothing else is open, so nothing to say.
	first, err := o.DeleteFromCatalog(context.Background(), DeleteFromCatalogRequest{Name: "reloader", Yes: true})
	if err != nil {
		t.Fatalf("first removal: %v", err)
	}
	if first.PRID != 1 {
		t.Fatalf("fixture: the first removal must be pull request #1, got %+v", first)
	}
	if len(first.Warnings) != 0 {
		t.Errorf("no other pull request is open, so no warning: %q", first.Warnings)
	}

	// The second one, while #1 is still open: the preview says so.
	preview, err := o.DeleteFromCatalog(context.Background(), DeleteFromCatalogRequest{Name: "podinfo", DryRun: true})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(preview.Warnings) != 1 || preview.Warnings[0] != wantOneOpenCatalogPR {
		t.Errorf("preview warnings =\n  %q\nwant\n  %q", preview.Warnings, wantOneOpenCatalogPR)
	}

	// The impact report (no yes, no dry run) says it too.
	_, err = o.DeleteFromCatalog(context.Background(), DeleteFromCatalogRequest{Name: "podinfo"})
	var confirm *CatalogDeleteConfirmationError
	if !errors.As(err, &confirm) {
		t.Fatalf("want the impact report, got %T: %v", err, err)
	}
	if len(confirm.Warnings) != 1 || confirm.Warnings[0] != wantOneOpenCatalogPR {
		t.Errorf("impact report warnings =\n  %q\nwant\n  %q", confirm.Warnings, wantOneOpenCatalogPR)
	}

	// And the real removal: its pull request is opened, and the answer
	// names #1, not itself.
	second, err := o.DeleteFromCatalog(context.Background(), DeleteFromCatalogRequest{Name: "podinfo", Yes: true})
	if err != nil {
		t.Fatalf("second removal: %v", err)
	}
	if second.PRID != 2 {
		t.Fatalf("the second removal still opens its pull request, got %+v", second)
	}
	if len(second.Warnings) != 1 || second.Warnings[0] != wantOneOpenCatalogPR {
		t.Errorf("answer warnings =\n  %q\nwant\n  %q", second.Warnings, wantOneOpenCatalogPR)
	}
	for _, w := range second.Warnings {
		if strings.Contains(w, "#2") {
			t.Errorf("the removal must not warn about its own pull request: %q", w)
		}
	}
}

func TestDeleteFromCatalog_OpenPRsThatDoNotChangeTheCatalog_SayNothing(t *testing.T) {
	git := newCatalogDeleteFakeGit()
	o := newV4TestOrchestratorForDelete(t, git)
	seedTwoAddonCatalog(t, git)
	git.prs = append(git.prs,
		// Sharko's, but it changes a cluster file only.
		&gitprovider.PullRequest{ID: 7, Title: "sharko: enable addon podinfo on cluster spoke-1", TargetBranch: "main",
			Description: buildPRBody("enable addon podinfo on cluster spoke-1", map[string][]byte{"cluster-addons/spoke-1.yaml": nil}, nil)},
		// Changes catalog.yaml, but somebody else opened it.
		&gitprovider.PullRequest{ID: 8, Title: "tidy catalog.yaml", TargetBranch: "main",
			Description: "Files changed:\n- catalog.yaml\n"},
		// Sharko's and changes catalog.yaml, but on another branch.
		&gitprovider.PullRequest{ID: 9, Title: "sharko: remove reloader from the catalog", TargetBranch: "release",
			Description: buildPRBody("remove reloader from the catalog", map[string][]byte{config.AddonCatalogPath: nil}, nil)},
		// Names catalog.yaml inside another path only.
		&gitprovider.PullRequest{ID: 10, Title: "sharko: add a values file", TargetBranch: "main",
			Description: buildPRBody("add a values file", map[string][]byte{"values/global/catalog.yaml": nil}, nil)},
	)

	preview, err := o.DeleteFromCatalog(context.Background(), DeleteFromCatalogRequest{Name: "podinfo", DryRun: true})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	for _, w := range preview.Warnings {
		if strings.Contains(w, "also change") {
			t.Errorf("none of these pull requests changes catalog.yaml on main, got %q", w)
		}
	}
}

// A Sharko pull request that writes catalog.yaml and one that removes it are
// both found, and two read as a list.
func TestDeleteFromCatalog_TwoOpenCatalogPRs_AreBothNamed(t *testing.T) {
	git := newCatalogDeleteFakeGit()
	o := newV4TestOrchestratorForDelete(t, git)
	seedTwoAddonCatalog(t, git)
	git.prs = append(git.prs,
		&gitprovider.PullRequest{ID: 4, Title: "sharko: upgrade addon reloader to 2.2.0", TargetBranch: "main",
			Description: buildPRBody("upgrade addon reloader to 2.2.0", map[string][]byte{config.AddonCatalogPath: nil}, nil)},
		&gitprovider.PullRequest{ID: 0, URL: "https://git.example.com/o/r/pulls/5", Title: "sharko: drop the catalog",
			Description: buildPRBody("drop the catalog", nil, []string{config.AddonCatalogPath})},
	)

	preview, err := o.DeleteFromCatalog(context.Background(), DeleteFromCatalogRequest{Name: "podinfo", DryRun: true})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	want := `Pull requests #4 ("sharko: upgrade addon reloader to 2.2.0") and #5 ("sharko: drop the catalog") also change catalog.yaml and are still open. ` +
		"Once one of them is merged, Git may not be able to merge the others. " +
		"Merge or close them before you merge this removal."
	if len(preview.Warnings) != 1 || preview.Warnings[0] != want {
		t.Errorf("warnings =\n  %q\nwant\n  %q", preview.Warnings, want)
	}
}

func TestOpenCatalogPRsMessage_ThreeAndNoNumber(t *testing.T) {
	got := OpenCatalogPRsMessage([]gitprovider.PullRequest{
		{ID: 1, Title: "a"}, {ID: 2, Title: "b"}, {Title: "c"},
	})
	want := `Pull requests #1 ("a"), #2 ("b") and "c" also change catalog.yaml and are still open. ` +
		"Once one of them is merged, Git may not be able to merge the others. " +
		"Merge or close them before you merge this removal."
	if got != want {
		t.Errorf("got\n  %q\nwant\n  %q", got, want)
	}
	if strings.Contains(got, "#0") {
		t.Errorf("a pull request with no number is named by its title: %q", got)
	}
}

// listFailDeleteGit is a repo whose open pull requests cannot be read.
type listFailDeleteGit struct{ *catalogDeleteFakeGit }

func (listFailDeleteGit) ListPullRequests(context.Context, string) ([]gitprovider.PullRequest, error) {
	return nil, errors.New("rate limited")
}

// Not being able to read the open pull requests loses only the warning; the
// removal goes ahead as before.
func TestDeleteFromCatalog_OpenPRsUnreadable_StillRemoves(t *testing.T) {
	inner := newCatalogDeleteFakeGit()
	newV4TestOrchestratorForDelete(t, inner) // seeds the engine pin
	seedTwoAddonCatalog(t, inner)
	git := listFailDeleteGit{inner}
	o := New(nil, nil, newMockArgocd(), git,
		GitOpsConfig{BranchPrefix: "sharko/", CommitPrefix: "sharko:", BaseBranch: "main"},
		RepoPathsConfig{}, nil)

	result, err := o.DeleteFromCatalog(context.Background(), DeleteFromCatalogRequest{Name: "podinfo", Yes: true})
	if err != nil {
		t.Fatalf("DeleteFromCatalog: %v", err)
	}
	if result.PRUrl == "" {
		t.Fatalf("the removal must still open its pull request, got %+v", result)
	}
	if len(result.Warnings) != 0 {
		t.Errorf("no warning when the list cannot be read, got %q", result.Warnings)
	}
}

// UPGRADES-2: with auto-merge the removal is merged at once, so "merge or
// close it before you merge this removal" cannot be followed. The answer says
// what is true now: the OTHER pull request may not merge.
const wantOneOpenCatalogPRMerged = `Pull request #1 ("sharko: remove reloader from the catalog") also changes catalog.yaml and is still open. ` +
	"This removal is already merged, so Git may not be able to merge that pull request now. " +
	"Check it, and update it or close it."

func TestDeleteFromCatalog_AutoMerged_SaysTheOtherMayNotMerge(t *testing.T) {
	git := newCatalogDeleteFakeGit()
	o := newV4TestOrchestratorForDelete(t, git)
	seedTwoAddonCatalog(t, git)

	if _, err := o.DeleteFromCatalog(context.Background(), DeleteFromCatalogRequest{Name: "reloader", Yes: true}); err != nil {
		t.Fatalf("first removal: %v", err)
	}
	autoMerge := true
	second, err := o.DeleteFromCatalog(context.Background(), DeleteFromCatalogRequest{Name: "podinfo", Yes: true, AutoMerge: &autoMerge})
	if err != nil {
		t.Fatalf("second removal: %v", err)
	}
	if !second.Merged {
		t.Fatalf("fixture: auto-merge must merge the removal, got %+v", second)
	}
	if len(second.Warnings) != 1 || second.Warnings[0] != wantOneOpenCatalogPRMerged {
		t.Errorf("merged answer warnings =\n  %q\nwant\n  %q", second.Warnings, wantOneOpenCatalogPRMerged)
	}
	for _, w := range second.Warnings {
		if strings.Contains(w, "before you merge this removal") {
			t.Errorf("the removal is already merged; the answer must not ask to merge something first: %q", w)
		}
	}
}

func TestOpenCatalogPRsMergedMessage_Plural(t *testing.T) {
	got := OpenCatalogPRsMergedMessage([]gitprovider.PullRequest{
		{ID: 1, Title: "a"}, {ID: 2, Title: "b"}, {Title: "c"},
	})
	want := `Pull requests #1 ("a"), #2 ("b") and "c" also change catalog.yaml and are still open. ` +
		"This removal is already merged, so Git may not be able to merge them now. " +
		"Check them, and update them or close them."
	if got != want {
		t.Errorf("got\n  %q\nwant\n  %q", got, want)
	}
	if strings.Contains(got, "before you merge this removal") {
		t.Errorf("the merged sentence must not ask to merge first: %q", got)
	}
}
