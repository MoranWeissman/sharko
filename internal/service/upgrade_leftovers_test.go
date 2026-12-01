package service

// Story A of epic NO-LEFTOVERS-2026-11-29, the service side of the upgrade
// leftovers.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/helm"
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

// ─── LO-07: release notes for every version the upgrade moves over ──────

// podinfoChartWithSources is a chart archive whose Chart.yaml names the
// GitHub repository example/podinfo, where the release notes are read from.
func podinfoChartWithSources(t *testing.T, version string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct{ name, body string }{
		{"podinfo/Chart.yaml", "name: podinfo\nversion: " + version + "\nsources:\n- https://github.com/example/podinfo\n"},
		{"podinfo/values.yaml", podinfoDefaults(version)},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A jump from 6.7.1 over 6.8.0 to 6.9.0: Analyze shows the notes of both
// versions it moves over. It used to show only 6.9.0's.
func TestCheckUpgrade_V4_JumpOverTwoVersions_ShowsBothReleaseNotes(t *testing.T) {
	versions := []string{"6.7.1", "6.8.0", "6.9.0"}
	tarballs := map[string][]byte{}
	var index strings.Builder
	index.WriteString("apiVersion: v1\nentries:\n  podinfo:\n")
	for _, v := range versions {
		fmt.Fprintf(&index, "  - version: %q\n    urls:\n    - \"podinfo-%s.tgz\"\n", v, v)
		tarballs["/podinfo-"+v+".tgz"] = podinfoChartWithSources(t, v)
	}
	charts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.yaml" {
			_, _ = w.Write([]byte(index.String()))
			return
		}
		if body, ok := tarballs[r.URL.Path]; ok {
			_, _ = w.Write(body)
			return
		}
		http.NotFound(w, r)
	}))
	defer charts.Close()

	var githubCalls []string
	var mu sync.Mutex
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		githubCalls = append(githubCalls, r.URL.RequestURI())
		mu.Unlock()
		if r.URL.Path != "/repos/example/podinfo/releases" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"tag_name": "6.9.0", "name": "6.9.0", "body": "What changed in 6.9.0."},
			{"tag_name": "6.8.0", "name": "6.8.0", "body": "What changed in 6.8.0."},
			{"tag_name": "6.7.1", "name": "6.7.1", "body": "What changed in 6.7.1."},
		})
	}))
	defer gh.Close()
	ghURL, _ := url.Parse(gh.URL)
	client := &http.Client{Transport: rewriteGitHubTransport{to: ghURL}}

	svc := newTestUpgradeSvc(nil)
	svc.fetcher = helm.NewFetcherWithClient(client)
	gp := &fakeGitProvider{files: map[string][]byte{
		orchestrator.EnginePinPath: []byte("apiVersion: argoproj.io/v1alpha1\nkind: Application\n"),
		config.AddonCatalogPath:    v4DeltaYAML(t, "podinfo", charts.URL, "podinfo", "6.7.1"),
	}}

	resp, err := svc.CheckUpgrade(context.Background(), "podinfo", "6.9.0", gp)
	if err != nil {
		t.Fatalf("CheckUpgrade: %v", err)
	}
	want := "Release notes for both versions after 6.7.1, up to 6.9.0, newest first.\n\n" +
		"## Release: 6.9.0 (6.9.0)\n\nWhat changed in 6.9.0.\n\n" +
		"## Release: 6.8.0 (6.8.0)\n\nWhat changed in 6.8.0."
	if resp.ReleaseNotes != want {
		t.Errorf("release notes =\n%s\nwant\n%s", resp.ReleaseNotes, want)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(githubCalls) != 1 {
		t.Errorf("GitHub calls = %v, want one", githubCalls)
	}
}

// rewriteGitHubTransport sends api.github.com requests to a local server.
type rewriteGitHubTransport struct{ to *url.URL }

func (rt rewriteGitHubTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == "api.github.com" {
		req = req.Clone(req.Context())
		req.URL.Scheme = rt.to.Scheme
		req.URL.Host = rt.to.Host
		req.Host = rt.to.Host
	}
	return http.DefaultTransport.RoundTrip(req)
}
