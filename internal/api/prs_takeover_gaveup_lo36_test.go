package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MoranWeissman/sharko/internal/prtracker"
)

// LO-36 and LO-67 on the API. A take over keeps the adopt-cluster code, so
// the list must send `takeover` for the CLI and the UI to tell the two
// apart. A merged pull request whose finish gave up is not in the default
// list any more; the merged list must carry the `finish_gave_up` mark.

func takeoverFollowUp() *prtracker.ClusterFollowUp {
	return &prtracker.ClusterFollowUp{Finish: prtracker.FinishTakeover}
}

func TestListPRs_SendsTakeover_LO36(t *testing.T) {
	now := time.Now()
	srv := newPrsFilterTestServer(t, []prtracker.PRInfo{
		{PRID: 1, Operation: "adopt-cluster", Cluster: "prod-eu", LastStatus: "open", CreatedAt: now, FollowUp: takeoverFollowUp()},
		{PRID: 2, Operation: "adopt-cluster", Cluster: "prod-us", LastStatus: "open", CreatedAt: now.Add(-time.Minute)},
	})

	rr := httptest.NewRecorder()
	srv.handleListPRs(rr, httptest.NewRequest(http.MethodGet, "/api/v1/prs", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	var raw struct {
		PRs []map[string]any `json:"prs"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	got := map[float64]any{}
	for _, pr := range raw.PRs {
		got[pr["pr_id"].(float64)] = pr["takeover"]
	}
	if got[1] != true {
		t.Errorf("take over PR #1 must send \"takeover\": true, got %v (body %s)", got[1], rr.Body.String())
	}
	if v, ok := got[2]; ok && v != nil {
		t.Errorf("adopt PR #2 must not send takeover, got %v", v)
	}
}

func TestGetPR_SendsTakeover_LO36(t *testing.T) {
	srv := newPrsFilterTestServer(t, []prtracker.PRInfo{
		{PRID: 7, Operation: "adopt-cluster", Cluster: "prod-eu", LastStatus: "open", CreatedAt: time.Now(), FollowUp: takeoverFollowUp()},
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/prs/7", nil)
	req.SetPathValue("id", "7")
	rr := httptest.NewRecorder()
	srv.handleGetPR(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), `"takeover":true`) {
		t.Errorf("GET /prs/7 must send \"takeover\":true, got %s", rr.Body.String())
	}
}

// seedMergedPRsCache puts rows in the 60 second cache, so the merged list
// is answered without a Git host. Cleared again at the end of the test.
func seedMergedPRsCache(t *testing.T, items []MergedPRItem) {
	t.Helper()
	mergedPRsCacheMu.Lock()
	mergedPRsCacheVal["all"] = mergedPRsCacheEntry{fetchedAt: time.Now(), items: items}
	mergedPRsCacheMu.Unlock()
	t.Cleanup(func() {
		mergedPRsCacheMu.Lock()
		delete(mergedPRsCacheVal, "all")
		mergedPRsCacheMu.Unlock()
	})
}

func TestListMergedPRs_MarksGaveUpAndTakeover_LO67(t *testing.T) {
	now := time.Now()
	srv := newPrsFilterTestServer(t, []prtracker.PRInfo{
		{PRID: 31, Operation: "register-cluster", Cluster: "gave-up", LastStatus: "merged", CreatedAt: now, GaveUp: true, GaveUpAt: now},
		{PRID: 32, Operation: "adopt-cluster", Cluster: "taken", LastStatus: "merged", CreatedAt: now, FollowUp: takeoverFollowUp()},
	})
	seedMergedPRsCache(t, []MergedPRItem{
		{PRID: 31, PRTitle: "sharko: register cluster gave-up", PRBranch: "sharko/register-gave-up"},
		{PRID: 32, PRTitle: "sharko: take over cluster taken", PRBranch: "sharko/takeover-taken"},
		{PRID: 33, PRTitle: "sharko: register cluster fine", PRBranch: "sharko/register-fine"},
	})

	rr := httptest.NewRecorder()
	srv.handleListMergedPRs(rr, httptest.NewRequest(http.MethodGet, "/api/v1/prs/merged", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	var resp MergedPRsResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	byID := map[int]MergedPRItem{}
	for _, it := range resp.PRs {
		byID[it.PRID] = it
	}
	if !byID[31].FinishGaveUp {
		t.Errorf("PR #31 gave up; the merged list must say finish_gave_up, body %s", rr.Body.String())
	}
	if byID[31].Takeover {
		t.Errorf("PR #31 is not a take over")
	}
	if !byID[32].Takeover || byID[32].FinishGaveUp {
		t.Errorf("PR #32 is a take over that did not give up, got %+v", byID[32])
	}
	if byID[33].FinishGaveUp || byID[33].Takeover {
		t.Errorf("PR #33 is not tracked and must carry no mark, got %+v", byID[33])
	}

	// The marks are per request: the cached rows themselves stay unmarked,
	// so a mark can never stick after the tracker forgets the PR.
	mergedPRsCacheMu.RLock()
	cached := mergedPRsCacheVal["all"].items
	mergedPRsCacheMu.RUnlock()
	for _, it := range cached {
		if it.FinishGaveUp || it.Takeover {
			t.Errorf("cached row #%d was changed: %+v", it.PRID, it)
		}
	}
}
