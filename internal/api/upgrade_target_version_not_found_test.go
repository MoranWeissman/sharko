package api

// PRE-UP-4: POST /upgrade/check and /upgrade/ai-summary answered 500 for a
// target_version that the chart repository does not list. That is the
// caller's mistake: 400 version_not_found, with one plain sentence.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/ai"
	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/service"
)

func TestUpgradeCheckAndAISummary_TargetVersionNotListed_Is400(t *testing.T) {
	for _, path := range []string{"/api/v1/upgrade/check", "/api/v1/upgrade/ai-summary"} {
		t.Run(path, func(t *testing.T) {
			srv, git := newUpgradeWalkServer(t)
			srv.upgradeSvc = service.NewUpgradeService(ai.NewClient(ai.Config{Provider: ai.ProviderOllama}), nil, "").WithChartFetcher(plainChartFetcherForTest())
			index := "apiVersion: v1\nentries:\n  podinfo:\n" +
				"  - version: \"6.7.1\"\n    urls:\n    - \"podinfo-6.7.1.tgz\"\n" +
				"  - version: \"6.8.0\"\n    urls:\n    - \"podinfo-6.8.0.tgz\"\n"
			tgz := chartTGZ(t, "podinfo", "image:\n  tag: 6.7.1\n")
			chartSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/index.yaml":
					_, _ = w.Write([]byte(index))
				case "/podinfo-6.7.1.tgz":
					_, _ = w.Write(tgz)
				default:
					http.NotFound(w, r)
				}
			}))
			defer chartSrv.Close()
			catalogBody, err := config.SaveAddonCatalog(config.AddonCatalogSpec{
				Addons: map[string]config.AddonCatalogEntry{
					"podinfo": {RepoURL: chartSrv.URL, Chart: "podinfo", Version: "6.7.1", Namespace: "podinfo"},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			git.files[config.AddonCatalogPath] = catalogBody

			w := postUpgrade(t, srv, path, "viewer", map[string]interface{}{"addon_name": "podinfo", "target_version": "9.9.9"})
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body=%s)", w.Code, w.Body.String())
			}
			msg, code, _ := decodeErrorBody(t, w)
			if code != CodeVersionNotFound || CodeVersionNotFound != "version_not_found" {
				t.Errorf("code = %q, want version_not_found", code)
			}
			want := "Version 9.9.9 of podinfo was not found in its chart repository (" + chartSrv.URL + "). Pick a version that the repository lists."
			if msg != want {
				t.Errorf("message =\n  %q\nwant\n  %q", msg, want)
			}
			for _, old := range []string{"Internal Server Error", "could not", "fetching target version values"} {
				if strings.Contains(w.Body.String(), old) {
					t.Errorf("the answer still carries the old %q: %s", old, w.Body.String())
				}
			}
		})
	}
}
