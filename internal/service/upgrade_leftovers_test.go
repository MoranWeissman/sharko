package service

// Story A of epic NO-LEFTOVERS-2026-11-29, the service side of the upgrade
// leftovers.

import (
	"context"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// ─── LO-04: Analyze compares with the same old version as the upgrade ────

// podinfoDefaults is a small copy of the podinfo chart's values.yaml at a
// version. Only the image tag changes between versions.
func podinfoDefaults(version string) string {
	return "logLevel: info\nimage:\n  repository: ghcr.io/stefanprodan/podinfo\n  tag: " + version + "\n"
}

// The global values file was generated from 6.7.1 (its header says so, and
// it holds 6.7.1's image tag), but catalog.yaml says 6.8.0: someone moved it
// by hand in Git, or an earlier upgrade could not download the charts to
// compare. The real all-clusters upgrade to 6.9.0 compares the file with
// 6.7.1 and moves image.tag (orchestrator test
// TestUpgradeAddon_V4_AllClusters_FileFromAnOlderVersion_MovesFromTheHeaderVersion,
// same fixture). Analyze must say the same, not show a red conflict.
func TestCheckUpgrade_V4_FileFromAnOlderVersion_ListsWhatTheUpgradeMoves(t *testing.T) {
	const addon = "podinfo"
	helmSrv := newHelmServerWithTarballs(t, addon, map[string]string{
		"6.7.1": podinfoDefaults("6.7.1"),
		"6.8.0": podinfoDefaults("6.8.0"),
		"6.9.0": podinfoDefaults("6.9.0"),
	})
	file := orchestrator.GenerateGlobalValuesFileV4(addon, addon, "6.7.1", helmSrv.URL, []byte(podinfoDefaults("6.7.1")), false, false)
	if got := orchestrator.FollowDefaultsBaseVersion(file, "6.8.0"); got != "6.7.1" {
		t.Fatalf("fixture: the file must say it was generated from 6.7.1, got %q", got)
	}
	gp := &fakeGitProvider{files: map[string][]byte{
		orchestrator.EnginePinPath:   []byte("apiVersion: argoproj.io/v1alpha1\nkind: Application\n"),
		config.AddonCatalogPath:      v4DeltaYAML(t, addon, helmSrv.URL, addon, "6.8.0"),
		"values/global/podinfo.yaml": file,
	}}

	resp, err := newTestUpgradeSvc(nil).CheckUpgrade(context.Background(), addon, "6.9.0", gp)
	if err != nil {
		t.Fatalf("CheckUpgrade: %v", err)
	}
	// What the chart itself changes is still measured from the version the
	// clusters run (the catalog version).
	if resp.CurrentVersion != "6.8.0" {
		t.Errorf("current version = %q, want the catalog's 6.8.0", resp.CurrentVersion)
	}
	follows := map[string]string{}
	for _, f := range resp.FollowsDefault {
		follows[f.Path] = f.OldValue + ">" + f.NewValue
	}
	if follows["image.tag"] != "6.7.1>6.9.0" {
		t.Errorf("follows_default = %v, want image.tag 6.7.1>6.9.0 (what the pull request moves)", follows)
	}
	for _, c := range resp.Conflicts {
		if c.Path == "image.tag" {
			t.Errorf("image.tag moves with the pull request; it must not be a red conflict: %+v", c)
		}
	}
}

// When the version the file was generated from is gone from the chart
// repository, the real upgrade cannot compare and leaves the file alone, so
// Analyze lists nothing as moving.
func TestCheckUpgrade_V4_FileFromAVersionThatIsGone_ListsNothingAsMoving(t *testing.T) {
	const addon = "podinfo"
	helmSrv := newHelmServerWithTarballs(t, addon, map[string]string{
		"6.8.0": podinfoDefaults("6.8.0"),
		"6.9.0": podinfoDefaults("6.9.0"),
	})
	file := orchestrator.GenerateGlobalValuesFileV4(addon, addon, "6.7.1", helmSrv.URL, []byte(podinfoDefaults("6.7.1")), false, false)
	gp := &fakeGitProvider{files: map[string][]byte{
		orchestrator.EnginePinPath:   []byte("apiVersion: argoproj.io/v1alpha1\nkind: Application\n"),
		config.AddonCatalogPath:      v4DeltaYAML(t, addon, helmSrv.URL, addon, "6.8.0"),
		"values/global/podinfo.yaml": file,
	}}
	resp, err := newTestUpgradeSvc(nil).CheckUpgrade(context.Background(), addon, "6.9.0", gp)
	if err != nil {
		t.Fatalf("CheckUpgrade: %v", err)
	}
	if len(resp.FollowsDefault) != 0 {
		t.Errorf("the upgrade cannot compare with a version that is gone, so nothing moves: %+v", resp.FollowsDefault)
	}
}

// The catalog version itself is gone from the chart repository, and the file
// was generated from it. Analyze stands in the nearest version for the chart
// comparison, but the real upgrade downloads exactly the catalog version to
// compare the values file with, cannot, and moves nothing. So nothing is
// listed as moving.
func TestCheckUpgrade_V4_CatalogVersionGone_ListsNothingAsMoving(t *testing.T) {
	const addon = "podinfo"
	helmSrv := newHelmServerWithTarballs(t, addon, map[string]string{
		"6.8.0": podinfoDefaults("6.8.0"),
		"6.9.0": podinfoDefaults("6.9.0"),
	})
	file := orchestrator.GenerateGlobalValuesFileV4(addon, addon, "6.7.1", helmSrv.URL, []byte(podinfoDefaults("6.7.1")), false, false)
	gp := &fakeGitProvider{files: map[string][]byte{
		orchestrator.EnginePinPath:   []byte("apiVersion: argoproj.io/v1alpha1\nkind: Application\n"),
		config.AddonCatalogPath:      v4DeltaYAML(t, addon, helmSrv.URL, addon, "6.7.1"),
		"values/global/podinfo.yaml": file,
	}}
	resp, err := newTestUpgradeSvc(nil).CheckUpgrade(context.Background(), addon, "6.9.0", gp)
	if err != nil {
		t.Fatalf("CheckUpgrade: %v", err)
	}
	if len(resp.FollowsDefault) != 0 {
		t.Errorf("the upgrade cannot download 6.7.1 to compare with, so nothing moves: %+v", resp.FollowsDefault)
	}
}
