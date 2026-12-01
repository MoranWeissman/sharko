package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/MoranWeissman/sharko/internal/helm"
)

// mf_login_catalog_fetch_test.go — must-fix round (NO-LEFTOVERS-2026-11-29),
// AUTH-6 and PRE-AUTH-4.
//
// A chart repository address that comes out of the catalog in Git (an
// upgrade, the changelog, the values editor, the version list) goes through
// the same address check as one a caller types. Before this round those
// fetches used a plain client that followed any redirect and connected to
// any address, this machine included.

// usePlainCatalogFetchersForTest lets a test serve a catalog chart repository
// from an httptest server on this machine, and puts everything back when the
// test ends. Never use it in a test that runs with t.Parallel.
func usePlainCatalogFetchersForTest(t *testing.T) {
	t.Helper()
	allowThisMachineChartReposForTest(t)
	old := catalogVersionsFetcher
	catalogVersionsFetcher = thisMachineChartFetcherForTest()
	t.Cleanup(func() { catalogVersionsFetcher = old })
}

// plainChartFetcherForTest is a fetcher that may reach this machine, for
// tests that build a service or a scheduler themselves.
func plainChartFetcherForTest() *helm.Fetcher {
	return thisMachineChartFetcherForTest()
}

// countingChartRepo is a chart repository on this machine that counts every
// request it gets.
func countingChartRepo(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("apiVersion: v1\nentries:\n  podinfo:\n  - version: \"6.8.0\"\n    urls:\n    - \"podinfo-6.8.0.tgz\"\n"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &hits
}

// TestCatalogChartFetches_NeverReachThisMachine: with the test switch off,
// every catalog fetch path refuses a chart repository on this machine and
// never sends it a request. The positive control shows the same repository
// answers when the switch is on, so a refusal is the check and not a broken
// server.
func TestCatalogChartFetches_NeverReachThisMachine(t *testing.T) {
	repoURL, hits := countingChartRepo(t)
	ctx := context.Background()

	paths := map[string]func() error{
		"the upgrade version check": func() error {
			_, _, _, err := chartVersionExists(ctx, repoURL, "podinfo", "6.8.0")
			return err
		},
		"the catalog fetcher used by the changelog, the values editor and the AI notes": func() error {
			_, err := catalogChartFetcher().ListVersions(ctx, repoURL, "podinfo")
			return err
		},
		"the version list": func() error {
			_, err := catalogVersionsFetcher.ListVersions(ctx, repoURL, "podinfo")
			return err
		},
	}
	for name, fetch := range paths {
		if err := fetch(); err == nil {
			t.Errorf("%s: a chart repository on this machine was let through", name)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the chart repository on this machine got %d requests; want 0", n)
	}

	// Positive control.
	usePlainCatalogFetchersForTest(t)
	if _, err := catalogChartFetcher().ListVersions(ctx, repoURL, "podinfo"); err != nil {
		t.Fatalf("positive control: with the test switch on the same repository should answer: %v", err)
	}
	if hits.Load() == 0 {
		t.Fatal("positive control: the repository got no request, so the check above proves nothing")
	}
}
