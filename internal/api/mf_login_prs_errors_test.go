package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/cmstore"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/prtracker"
)

// mf_login_prs_errors_test.go — must-fix round (NO-LEFTOVERS-2026-11-29),
// PRE-SV-1: the pull request endpoints answered a failure with the error's own
// words. For the merged list that is an error from the Git host, and it can
// carry the repository address with the token in it.

// wantMergedPRsUnreadable is typed out here, never read from the constant, so
// a change to the sentence in the code fails this test.
const wantMergedPRsUnreadable = "Sharko could not read the merged pull requests from your Git provider. Try again in a moment. If it keeps failing, check the Git connection in Settings."

// mergedListFailingGit is a Git host whose pull request list fails. Only
// ListPullRequests is called on this path; anything else would panic on the
// nil interface, which is what a test wants.
type mergedListFailingGit struct {
	gitprovider.GitProvider
	err error
}

func (g *mergedListFailingGit) ListPullRequests(context.Context, string) ([]gitprovider.PullRequest, error) {
	return nil, g.err
}

// tokenInURLError is what a Git client gives back when the call to an address
// with the token in it fails.
func tokenInURLError(words string) error {
	return &url.Error{
		Op:  "Get",
		URL: "https://x-access-token:" + chartRepoLeakSentinel + "@git.example/api/v3/repos/team/gitops/pulls?state=closed",
		Err: errors.New(words),
	}
}

func clearMergedPRsCache(t *testing.T) {
	t.Helper()
	drop := func() {
		mergedPRsCacheMu.Lock()
		delete(mergedPRsCacheVal, "all")
		mergedPRsCacheMu.Unlock()
	}
	drop()
	t.Cleanup(drop)
}

func decodePRErrorBody(t *testing.T, rr *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("the reply is not JSON: %v\n%s", err, rr.Body.String())
	}
	return body
}

// TestListMergedPRs_GitErrorNeverReachesTheReply: a Git host error with the
// token in its address gets one fixed sentence, and neither the reply nor the
// log carries the token or the error's own words.
func TestListMergedPRs_GitErrorNeverReachesTheReply(t *testing.T) {
	const words = "read tcp 10.0.0.7:51544: connection reset by peer"
	gitErr := tokenInURLError(words)
	// Positive control: the error really carries the token, so an echo of it
	// would be found.
	if !strings.Contains(gitErr.Error(), chartRepoLeakSentinel) {
		t.Fatalf("the planted error does not carry the token: %v", gitErr)
	}

	clearMergedPRsCache(t)
	srv := newIsolatedTestServer(t)
	srv.connSvc.SetGitProviderOverride(&mergedListFailingGit{err: gitErr})

	logs, restore := captureLogs(t)
	rr := httptest.NewRecorder()
	srv.handleListMergedPRs(rr, httptest.NewRequest(http.MethodGet, "/api/v1/prs/merged", nil))
	restore()

	if rr.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d\n%s", rr.Code, http.StatusBadGateway, rr.Body.String())
	}
	body := decodePRErrorBody(t, rr)
	if body["error"] != wantMergedPRsUnreadable {
		t.Errorf("error = %q\nwant  %q", body["error"], wantMergedPRsUnreadable)
	}
	if body["code"] != "pr_provider_unreachable" {
		t.Errorf("code = %v, want pr_provider_unreachable", body["code"])
	}
	assertNoChartRepoLeak(t, "the merged list reply", rr.Body.String())
	assertNoChartRepoLeak(t, "the log", logs.String())
	for _, old := range []string{words, "connection reset by peer", "git.example", "x-access-token"} {
		if strings.Contains(rr.Body.String(), old) {
			t.Errorf("the reply still quotes the Git host's error (%q):\n%s", old, rr.Body.String())
		}
	}
	if !strings.Contains(logs.String(), "could not read the merged pull requests from the Git host") {
		t.Errorf("the failure was not logged:\n%s", logs.String())
	}
}

// TestListMergedPRs_RateLimitKeepsItsSentence: a Git host that turned Sharko
// down for asking too often still gets the usual 429 sentence, without the
// token.
func TestListMergedPRs_RateLimitKeepsItsSentence(t *testing.T) {
	clearMergedPRsCache(t)
	srv := newIsolatedTestServer(t)
	srv.connSvc.SetGitProviderOverride(&mergedListFailingGit{err: tokenInURLError("API rate limit exceeded")})

	rr := httptest.NewRecorder()
	srv.handleListMergedPRs(rr, httptest.NewRequest(http.MethodGet, "/api/v1/prs/merged", nil))

	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429\n%s", rr.Code, rr.Body.String())
	}
	body := decodePRErrorBody(t, rr)
	if body["error"] != UpstreamRateLimitMessage {
		t.Errorf("error = %q, want the rate limit sentence %q", body["error"], UpstreamRateLimitMessage)
	}
	assertNoChartRepoLeak(t, "the merged list reply", rr.Body.String())
	if strings.Contains(rr.Body.String(), "API rate limit exceeded") {
		t.Errorf("the reply still quotes the Git host's error:\n%s", rr.Body.String())
	}
}

// TestPRTrackerErrors_NeverReachTheReply: when the store of tracked pull
// requests fails, the list, the single read and the delete answer the plain
// server error without the error's own words.
func TestPRTrackerErrors_NeverReachTheReply(t *testing.T) {
	const words = "configmaps \"sharko-pending-prs\" is forbidden: User \"" + chartRepoLeakSentinel + "\" cannot get resource"
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New(words)
	})
	store := cmstore.NewStore(client, "default", "sharko-pending-prs")
	tracker := prtracker.NewTracker(store, func() prtracker.GitProvider { return nil }, func(audit.Entry) {})
	srv := &Server{}
	srv.SetPRTracker(tracker)

	// Positive control: the store error really reaches the handler with the
	// planted text in it.
	if _, err := tracker.ListPRs(context.Background(), "", "", "", ""); err == nil || !strings.Contains(err.Error(), chartRepoLeakSentinel) {
		t.Fatalf("the store error does not carry the planted text: %v", err)
	}

	cases := []struct {
		name, method, path, op string
		handler                func(http.ResponseWriter, *http.Request)
	}{
		{"GET /prs", http.MethodGet, "/api/v1/prs", "list_prs", srv.handleListPRs},
		{"GET /prs/{id}", http.MethodGet, "/api/v1/prs/7", "get_pr", srv.handleGetPR},
		{"DELETE /prs/{id}", http.MethodDelete, "/api/v1/prs/7", "delete_pr", srv.handleDeletePR},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(c.method, c.path, nil)
			req.SetPathValue("id", "7")
			rr := httptest.NewRecorder()
			c.handler(rr, req)

			if rr.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500\n%s", rr.Code, rr.Body.String())
			}
			body := decodePRErrorBody(t, rr)
			if body["op"] != c.op {
				t.Errorf("op = %v, want %q (did the reply come from this line?)\n%s", body["op"], c.op, rr.Body.String())
			}
			if body["error"] != "Internal Server Error" {
				t.Errorf("error = %q, want %q", body["error"], "Internal Server Error")
			}
			assertNoChartRepoLeak(t, c.name+" reply", rr.Body.String())
			for _, old := range []string{"is forbidden", "sharko-pending-prs", "cannot get resource"} {
				if strings.Contains(rr.Body.String(), old) {
					t.Errorf("the reply still quotes the store error (%q):\n%s", old, rr.Body.String())
				}
			}
		})
	}
}
