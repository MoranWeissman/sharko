package api

// Story A of epic NO-LEFTOVERS-2026-11-29, the API side of LO-02 and LO-05:
//
//   - a chart repository that asks for a sign-in (401/403) or whose list of
//     versions is too big is still a 502 chart_repo_unreadable, but the
//     sentence says trying again will not help;
//   - a some-clusters upgrade with a catalog.yaml Sharko cannot read is a 502
//     catalog_unreadable, not an unchecked pull request;
//   - LO-08: the read-only upgrade routes answer 404 not_in_catalog for an
//     add-on that is not in the catalog, and the AI summary answers 409
//     ai_not_configured while AI is off. Both were 500.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/ai"
	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/helm"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/service"
)

// The real lookup turns a 401/403 index answer into the orchestrator's
// "asks for a sign-in" cause, and a 500 into a plain could-not-read.
func TestChartVersionExists_SignInAnswer_IsToldApart(t *testing.T) {
	usePlainCatalogFetchersForTest(t)
	for _, tc := range []struct {
		status         int
		wantNeedsLogin bool
	}{
		{http.StatusUnauthorized, true},
		{http.StatusForbidden, true},
		{http.StatusInternalServerError, false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
		}))
		_, found, checkable, err := chartVersionExists(context.Background(), srv.URL, "podinfo", "6.8.0")
		srv.Close()
		if err == nil || found || !checkable {
			t.Fatalf("status %d: want a could-not-read error, got found=%v checkable=%v err=%v", tc.status, found, checkable, err)
		}
		if got := errors.Is(err, orchestrator.ErrChartRepoNeedsLogin); got != tc.wantNeedsLogin {
			t.Errorf("status %d: errors.Is(err, ErrChartRepoNeedsLogin) = %v, want %v (err=%v)", tc.status, got, tc.wantNeedsLogin, err)
		}
		if errors.Is(err, orchestrator.ErrChartIndexTooLarge) {
			t.Errorf("status %d: a status answer is not \"too big\"", tc.status)
		}
	}
}

func TestChartVersionExists_TooBigIndex_IsToldApart(t *testing.T) {
	usePlainCatalogFetchersForTest(t)
	// A little over 10 MB of comment: enough to pass the limit.
	big := "apiVersion: v1\nentries: {}\n#" + strings.Repeat("x", 10<<20) + "\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(big))
	}))
	defer srv.Close()
	_, found, checkable, err := chartVersionExists(context.Background(), srv.URL, "podinfo", "6.8.0")
	if found || !checkable || !errors.Is(err, orchestrator.ErrChartIndexTooLarge) {
		t.Fatalf("want the too-big cause, got found=%v checkable=%v err=%v", found, checkable, err)
	}
	if !errors.Is(err, helm.ErrIndexTooLarge) {
		t.Errorf("the helm cause must stay in the chain for the log: %v", err)
	}
}

func TestUpgradeAddonRoute_V4_ChartRepositoryAsksForASignIn_SaysTryingAgainWillNotHelp(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		want  string
	}{
		{"sign-in", orchestrator.ErrChartRepoNeedsLogin,
			"The chart repository of podinfo (" + walkPodinfoRepo + ") asks for a sign-in, and Sharko cannot sign in to a chart repository yet. So Sharko could not check that version 6.8.0 exists. Nothing was changed. Trying again will not help. To change the version anyway, change it in Git yourself."},
		{"too big", orchestrator.ErrChartIndexTooLarge,
			"The list of versions in the chart repository of podinfo (" + walkPodinfoRepo + ") is bigger than 10 MB, the most Sharko reads. So Sharko could not check that version 6.8.0 exists. Nothing was changed. Trying again will not help. To change the version anyway, change it in Git yourself."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, git := newUpgradeWalkServer(t)
			srv.chartVersionCheckFn = func(context.Context, string, string, string) (string, bool, bool, error) {
				return "", false, true, fmt.Errorf("%w: fetching index returned status 401", tc.cause)
			}
			w := postUpgrade(t, srv, "/api/v1/addons/podinfo/upgrade", "operator", map[string]interface{}{"version": "6.8.0"})
			if w.Code != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502 (body=%s)", w.Code, w.Body.String())
			}
			msg, code, _ := decodeErrorBody(t, w)
			if code != CodeChartRepoUnreadable {
				t.Errorf("code = %q, want %q", code, CodeChartRepoUnreadable)
			}
			if msg != tc.want {
				t.Errorf("message =\n  %q\nwant\n  %q", msg, tc.want)
			}
			if strings.Contains(msg, "Try again in a moment") || strings.Contains(msg, "could not reach") {
				t.Errorf("the old \"could not reach ... try again\" wording is back: %q", msg)
			}
			if strings.Contains(msg, "status 401") {
				t.Errorf("the raw cause must stay in the log, not the sentence: %q", msg)
			}
			if len(git.prs) != 0 {
				t.Error("no pull request may be opened")
			}
		})
	}
}

func TestUpgradeAddonRoute_V4_OneCluster_CatalogUnreadable_Is502(t *testing.T) {
	srv, git := newUpgradeWalkServer(t)
	git.files[config.AddonCatalogPath] = []byte("addons: [\n")
	w := postUpgrade(t, srv, "/api/v1/addons/podinfo/upgrade", "operator", map[string]interface{}{"version": "99.0.0", "cluster": "spoke-1"})
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body=%s)", w.Code, w.Body.String())
	}
	msg, code, _ := decodeErrorBody(t, w)
	if code != CodeCatalogUnreadable {
		t.Errorf("code = %q, want %q", code, CodeCatalogUnreadable)
	}
	want := "Sharko could not read catalog.yaml, so it could not check that version 99.0.0 of podinfo exists. Nothing was changed. Check that catalog.yaml is in Git and is valid, and that Sharko can reach your Git host, then try again."
	if msg != want {
		t.Errorf("message =\n  %q\nwant\n  %q", msg, want)
	}
	if len(git.prs) != 0 {
		t.Errorf("no pull request may be opened, got %v", git.prs)
	}
}

// ─── LO-08: a wrong add-on name is 404, AI off is 409 ────────────────────

func getUpgrade(t *testing.T, srv *Server, path, role string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	withRole(req, role)
	w := httptest.NewRecorder()
	NewRouter(srv, nil).ServeHTTP(w, req)
	return w
}

const wantNotInCatalogSentence = "nope is not in your catalog. Check the name, or add it to the catalog first."

func TestUpgradeReadRoutes_UnknownAddon_Is404(t *testing.T) {
	srv, _ := newUpgradeWalkServer(t)
	// AI on, so the summary route gets as far as the add-on lookup.
	srv.upgradeSvc = service.NewUpgradeService(ai.NewClient(ai.Config{Provider: ai.ProviderOllama}), nil, "")
	for _, tc := range []struct {
		name string
		do   func() *httptest.ResponseRecorder
	}{
		{"versions", func() *httptest.ResponseRecorder {
			return getUpgrade(t, srv, "/api/v1/upgrade/nope/versions", "viewer")
		}},
		{"recommendations", func() *httptest.ResponseRecorder {
			return getUpgrade(t, srv, "/api/v1/upgrade/nope/recommendations", "viewer")
		}},
		{"check", func() *httptest.ResponseRecorder {
			return postUpgrade(t, srv, "/api/v1/upgrade/check", "viewer", map[string]interface{}{"addon_name": "nope", "target_version": "1.0.0"})
		}},
		{"ai-summary", func() *httptest.ResponseRecorder {
			return postUpgrade(t, srv, "/api/v1/upgrade/ai-summary", "viewer", map[string]interface{}{"addon_name": "nope", "target_version": "1.0.0"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := tc.do()
			if w.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404 (body=%s)", w.Code, w.Body.String())
			}
			msg, code, _ := decodeErrorBody(t, w)
			if code != CodeNotInCatalog {
				t.Errorf("code = %q, want %q", code, CodeNotInCatalog)
			}
			if msg != wantNotInCatalogSentence {
				t.Errorf("message =\n  %q\nwant\n  %q", msg, wantNotInCatalogSentence)
			}
			// The old answers: a 500 with the chart repository sentence.
			if strings.Contains(msg, "chart repository") || strings.Contains(msg, "could not") {
				t.Errorf("a wrong name is not a chart repository failure: %q", msg)
			}
		})
	}
}

func TestUpgradeAISummary_AIOff_Is409(t *testing.T) {
	srv, git := newUpgradeWalkServer(t)
	srv.upgradeSvc = service.NewUpgradeService(ai.NewClient(ai.Config{}), nil, "")
	chartDownloads := 0
	chartSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chartDownloads++
		w.WriteHeader(http.StatusInternalServerError)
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

	w := postUpgrade(t, srv, "/api/v1/upgrade/ai-summary", "viewer", map[string]interface{}{"addon_name": "podinfo", "target_version": "6.8.0"})
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body=%s)", w.Code, w.Body.String())
	}
	msg, code, _ := decodeErrorBody(t, w)
	if code != CodeAINotConfigured || CodeAINotConfigured != "ai_not_configured" {
		t.Errorf("code = %q, want ai_not_configured", code)
	}
	want := "AI is off, so Sharko cannot write a summary of this upgrade. An admin can set it up in Settings, AI Provider."
	if msg != want {
		t.Errorf("message =\n  %q\nwant\n  %q", msg, want)
	}
	if strings.Contains(msg, "configured AI provider") {
		t.Errorf("the old \"could not get a written summary from the configured AI provider\" sentence is back: %q", msg)
	}
	if chartDownloads != 0 {
		t.Errorf("AI off is known before any chart is downloaded, got %d downloads", chartDownloads)
	}
}

// The service says the same when AI is turned off between the check above
// and the summary.
func TestUpgradeService_GetAISummary_AIOff_IsTheSentinel(t *testing.T) {
	svc := service.NewUpgradeService(ai.NewClient(ai.Config{}), nil, "")
	_, err := svc.GetAISummary(context.Background(), nil)
	if !errors.Is(err, service.ErrAINotConfigured) {
		t.Fatalf("want ErrAINotConfigured, got %v", err)
	}
}

// AI is on when the request comes in and is turned off while the charts are
// downloaded. The summary step then says AI is off: the same 409, not a 500.
func TestUpgradeAISummary_AITurnedOffDuringTheAnalysis_Is409(t *testing.T) {
	srv, git := newUpgradeWalkServer(t)
	aiClient := ai.NewClient(ai.Config{Provider: ai.ProviderOllama})
	srv.upgradeSvc = service.NewUpgradeService(aiClient, nil, "").WithChartFetcher(plainChartFetcherForTest())
	index := "apiVersion: v1\nentries:\n  podinfo:\n" +
		"  - version: \"6.7.1\"\n    urls:\n    - \"podinfo-6.7.1.tgz\"\n" +
		"  - version: \"6.8.0\"\n    urls:\n    - \"podinfo-6.8.0.tgz\"\n"
	tarballs := map[string][]byte{
		"/podinfo-6.7.1.tgz": chartTGZ(t, "podinfo", "image:\n  tag: 6.7.1\n"),
		"/podinfo-6.8.0.tgz": chartTGZ(t, "podinfo", "image:\n  tag: 6.8.0\n"),
	}
	tarballDownloads := 0
	chartSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.yaml" {
			_, _ = w.Write([]byte(index))
			return
		}
		if body, ok := tarballs[r.URL.Path]; ok {
			tarballDownloads++
			aiClient.SetProvider(ai.ProviderNone)
			_, _ = w.Write(body)
			return
		}
		http.NotFound(w, r)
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

	w := postUpgrade(t, srv, "/api/v1/upgrade/ai-summary", "viewer", map[string]interface{}{"addon_name": "podinfo", "target_version": "6.8.0"})
	if tarballDownloads == 0 {
		t.Fatalf("fixture: the analysis must download the charts (status %d, body=%s)", w.Code, w.Body.String())
	}
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body=%s)", w.Code, w.Body.String())
	}
	msg, code, _ := decodeErrorBody(t, w)
	if code != CodeAINotConfigured {
		t.Errorf("code = %q, want %q", code, CodeAINotConfigured)
	}
	if msg != service.AINotConfiguredSummaryMessage {
		t.Errorf("message =\n  %q\nwant\n  %q", msg, service.AINotConfiguredSummaryMessage)
	}
}
