// V125-1-6: handleListPRs filter + sort + limit tests.
//
// Verifies the new /api/v1/prs query semantics:
//   ?operation=<csv>   — filter to one or more canonical Operation codes
//   ?limit=N           — clamp result count (default 100, hard cap 500)
//   default sort       — created_at descending (newest first)
//
// We bypass the auth middleware by hitting the handler directly with a
// minimal Server. The prtracker is wired against an in-memory cmstore
// (k8s/client-go fake).

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes/fake"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/cmstore"
	"github.com/MoranWeissman/sharko/internal/prtracker"
)

// newPrsFilterTestServer builds a Server with a prtracker that holds the
// supplied PRs. Auth is left disabled (no users) so the request is
// allowed straight through.
func newPrsFilterTestServer(t *testing.T, prs []prtracker.PRInfo) *Server {
	t.Helper()
	client := fake.NewSimpleClientset()
	store := cmstore.NewStore(client, "default", "sharko-pending-prs")
	tracker := prtracker.NewTracker(store, func() prtracker.GitProvider { return nil }, func(audit.Entry) {})

	srv := &Server{}
	srv.SetPRTracker(tracker)

	for _, pr := range prs {
		if err := tracker.TrackPR(t.Context(), pr); err != nil {
			t.Fatalf("seed TrackPR(%d): %v", pr.PRID, err)
		}
	}
	return srv
}

func TestHandleListPRs_OperationCSVFilter(t *testing.T) {
	now := time.Now()
	srv := newPrsFilterTestServer(t, []prtracker.PRInfo{
		{PRID: 1, Operation: "register-cluster", Cluster: "prod-eu", LastStatus: "open", CreatedAt: now.Add(-3 * time.Minute)},
		{PRID: 2, Operation: "addon-add", Addon: "datadog", LastStatus: "open", CreatedAt: now.Add(-2 * time.Minute)},
		{PRID: 3, Operation: "addon-upgrade", Addon: "metrics-server", LastStatus: "open", CreatedAt: now.Add(-1 * time.Minute)},
		{PRID: 4, Operation: "init-repo", LastStatus: "open", CreatedAt: now},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/prs?operation=addon-add,addon-upgrade", nil)
	rr := httptest.NewRecorder()
	srv.handleListPRs(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status: got %d want 200, body=%s", rr.Code, rr.Body.String())
	}
	var resp PRListResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.PRs) != 2 {
		t.Fatalf("expected 2 PRs, got %d (%v)", len(resp.PRs), resp.PRs)
	}

	// Default sort is newest-first → addon-upgrade (PR 3) leads addon-add (PR 2).
	if resp.PRs[0].PRID != 3 {
		t.Errorf("expected PR 3 first (newest), got %d", resp.PRs[0].PRID)
	}
	if resp.PRs[1].PRID != 2 {
		t.Errorf("expected PR 2 second, got %d", resp.PRs[1].PRID)
	}
}

func TestHandleListPRs_LimitClampsResults(t *testing.T) {
	now := time.Now()
	var seed []prtracker.PRInfo
	for i := 0; i < 5; i++ {
		seed = append(seed, prtracker.PRInfo{
			PRID:       100 + i,
			Operation:  "addon-upgrade",
			LastStatus: "open",
			CreatedAt:  now.Add(time.Duration(i) * time.Minute),
		})
	}
	srv := newPrsFilterTestServer(t, seed)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/prs?limit=2", nil)
	rr := httptest.NewRecorder()
	srv.handleListPRs(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status: got %d want 200", rr.Code)
	}
	var resp PRListResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.PRs) != 2 {
		t.Fatalf("expected 2 PRs, got %d", len(resp.PRs))
	}
	// Limit field is surfaced so the FE can render a "View all on GitHub →"
	// escape hatch when row count == limit.
	if resp.Limit != 2 {
		t.Errorf("response Limit: got %d want 2", resp.Limit)
	}
	// Newest-first → highest IDs (104, 103).
	if resp.PRs[0].PRID != 104 || resp.PRs[1].PRID != 103 {
		t.Errorf("sort: got [%d, %d] want [104, 103]", resp.PRs[0].PRID, resp.PRs[1].PRID)
	}
}

func TestHandleListPRs_DefaultSortNewestFirst(t *testing.T) {
	now := time.Now()
	srv := newPrsFilterTestServer(t, []prtracker.PRInfo{
		{PRID: 11, Operation: "addon-add", LastStatus: "open", CreatedAt: now.Add(-2 * time.Hour)},
		{PRID: 22, Operation: "addon-add", LastStatus: "open", CreatedAt: now.Add(-1 * time.Hour)},
		{PRID: 33, Operation: "addon-add", LastStatus: "open", CreatedAt: now},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/prs", nil)
	rr := httptest.NewRecorder()
	srv.handleListPRs(rr, req)

	var resp PRListResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.PRs) != 3 {
		t.Fatalf("expected 3 PRs, got %d", len(resp.PRs))
	}
	want := []int{33, 22, 11}
	for i, w := range want {
		if resp.PRs[i].PRID != w {
			t.Errorf("position %d: got %d want %d", i, resp.PRs[i].PRID, w)
		}
	}
}

// EP3 dry run round S, S21: the default list shows a merged pull request
// whose finish has not run yet, with status "finishing". A given-up one is
// not shown by default. ?status=finishing shows only the finishing ones.
func TestHandleListPRs_ShowsFinishing_RoundS(t *testing.T) {
	now := time.Now()
	srv := newPrsFilterTestServer(t, []prtracker.PRInfo{
		{PRID: 1, Operation: "register-cluster", LastStatus: "open", CreatedAt: now.Add(-3 * time.Minute)},
		{PRID: 2, Operation: "remove-cluster", Cluster: "c", LastStatus: "merged", FinishAttempts: 1, CreatedAt: now.Add(-2 * time.Minute)},
		{PRID: 3, Operation: "adopt-cluster", Cluster: "d", LastStatus: "closed", GaveUp: true, CreatedAt: now.Add(-1 * time.Minute)},
	})
	list := func(q string) []PRItem {
		t.Helper()
		rr := httptest.NewRecorder()
		srv.handleListPRs(rr, httptest.NewRequest(http.MethodGet, "/api/v1/prs"+q, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: status %d body=%s", q, rr.Code, rr.Body.String())
		}
		var resp PRListResponse
		if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
			t.Fatal(err)
		}
		return resp.PRs
	}
	// SERVER-3 and I2-A: the default list also carries the given-up one
	// (newest first), so the page can show "Not finished" on it.
	got := list("")
	if len(got) != 3 || got[0].PRID != 3 || got[1].PRID != 2 || got[2].PRID != 1 {
		t.Fatalf("default list = %+v, want PR 3 (gave up), PR 2 (finishing) and PR 1 (open)", got)
	}
	if !got[0].FinishGaveUp || got[0].Status != "closed" {
		t.Fatalf("PR 3 finish_gave_up=%v status=%q, want true/closed", got[0].FinishGaveUp, got[0].Status)
	}
	if got[1].Status != "finishing" || got[1].LastStatus != "merged" || got[1].FinishGaveUp {
		t.Fatalf("PR 2 status=%q last_status=%q, want finishing/merged", got[1].Status, got[1].LastStatus)
	}
	if got[2].Status != "open" {
		t.Fatalf("PR 1 status=%q, want open", got[2].Status)
	}
	if f := list("?status=finishing"); len(f) != 1 || f[0].PRID != 2 {
		t.Fatalf("?status=finishing = %+v, want only PR 2", f)
	}
	if c := list("?status=closed"); len(c) != 1 || c[0].PRID != 3 || c[0].Status != "closed" {
		t.Fatalf("?status=closed = %+v, want the given-up PR 3 with status closed", c)
	}
}

// LO-67: a pull request whose follow-up work was given up says so in the
// list, instead of looking like any other merged one.
func TestHandleListPRs_SaysWhenTheFinishWasGivenUp_LO67(t *testing.T) {
	now := time.Now()
	srv := newPrsFilterTestServer(t, []prtracker.PRInfo{
		{PRID: 3, Operation: "adopt-cluster", Cluster: "d", LastStatus: "merged", GaveUp: true, CreatedAt: now},
		{PRID: 4, Operation: "adopt-cluster", Cluster: "e", LastStatus: "merged", CreatedAt: now.Add(-time.Minute), FinishAttempts: 1},
	})
	rr := httptest.NewRecorder()
	srv.handleListPRs(rr, httptest.NewRequest(http.MethodGet, "/api/v1/prs?status=merged", nil))
	var resp PRListResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	byID := map[int]PRItem{}
	for _, p := range resp.PRs {
		byID[p.PRID] = p
	}
	if !byID[3].FinishGaveUp {
		t.Errorf("PR 3 gave up its finish, but finish_gave_up is false: %+v", byID[3])
	}
	if byID[4].FinishGaveUp {
		t.Errorf("PR 4 is still finishing, but finish_gave_up is true")
	}
}

// LO-86: a status nobody knows is refused with the allowed values, and the
// finished ones only show when asked for.
func TestHandleListPRs_StatusValidationAndFinished(t *testing.T) {
	now := time.Now()
	srv := newPrsFilterTestServer(t, []prtracker.PRInfo{
		{PRID: 1, Operation: "addon-add", LastStatus: "open", CreatedAt: now},
		{PRID: 2, Operation: "addon-add", LastStatus: "closed", GaveUp: true, CreatedAt: now.Add(-time.Minute)},
		{PRID: 3, Operation: "addon-add", LastStatus: "merged", GaveUp: true, CreatedAt: now.Add(-2 * time.Minute)},
	})
	get := func(q string) (int, string, PRListResponse) {
		rr := httptest.NewRecorder()
		srv.handleListPRs(rr, httptest.NewRequest(http.MethodGet, "/api/v1/prs"+q, nil))
		var resp PRListResponse
		_ = json.Unmarshal(rr.Body.Bytes(), &resp)
		return rr.Code, rr.Body.String(), resp
	}

	code, body, _ := get("?status=bogus")
	if code != http.StatusBadRequest {
		t.Fatalf("bogus status: got %d want 400", code)
	}
	want := `status must be one of open, merged, closed or finishing, got \"bogus\"`
	if !strings.Contains(body, want) {
		t.Fatalf("body %q lacks %q", body, want)
	}

	for q, id := range map[string]int{"?status=closed": 2, "?status=merged": 3} {
		code, _, resp := get(q)
		if code != http.StatusOK || len(resp.PRs) != 1 || resp.PRs[0].PRID != id {
			t.Fatalf("%s: code %d prs %+v want only PR %d", q, code, resp.PRs, id)
		}
	}
	// SERVER-3: the default list holds the open one and both given-up ones.
	_, _, def := get("")
	if len(def.PRs) != 3 || def.PRs[0].PRID != 1 || !def.PRs[1].FinishGaveUp || !def.PRs[2].FinishGaveUp {
		t.Fatalf("default list should hold the open PR and the two given-up ones, got %+v", def.PRs)
	}
	// The internal "pending" status is not one a caller may ask for.
	if code, body, _ := get("?status=pending"); code != http.StatusBadRequest || !strings.Contains(body, "status must be one of open, merged, closed or finishing") {
		t.Fatalf("?status=pending: code %d body %s, want 400 with the allowed values", code, body)
	}
}
