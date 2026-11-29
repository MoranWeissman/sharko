package api

// Story A of epic NO-LEFTOVERS-2026-11-29, the API side of LO-02 and LO-05:
//
//   - a chart repository that asks for a sign-in (401/403) or whose list of
//     versions is too big is still a 502 chart_repo_unreadable, but the
//     sentence says trying again will not help;
//   - a some-clusters upgrade with a catalog.yaml Sharko cannot read is a 502
//     catalog_unreadable, not an unchecked pull request.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/helm"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// The real lookup turns a 401/403 index answer into the orchestrator's
// "asks for a sign-in" cause, and a 500 into a plain could-not-read.
func TestChartVersionExists_SignInAnswer_IsToldApart(t *testing.T) {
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
