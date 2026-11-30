package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/prtracker"
)

// PRListResponse is the response for GET /api/v1/prs.
//
// Limit reflects the effective limit (clamped to prsMaxLimit) so the FE
// can render a "View all on GitHub →" escape hatch when the server
// response is at the cap.
type PRListResponse struct {
	PRs   []PRItem `json:"prs"`
	Limit int      `json:"limit,omitempty"`
}

// PRItem is a single PR in list/detail responses.
type PRItem struct {
	PRID       int    `json:"pr_id"`
	PRUrl      string `json:"pr_url"`
	PRBranch   string `json:"pr_branch"`
	PRTitle    string `json:"pr_title"`
	PRBase     string `json:"pr_base"`
	Cluster    string `json:"cluster,omitempty"`
	Addon      string `json:"addon,omitempty"`
	Operation  string `json:"operation"`
	User       string `json:"user"`
	Source     string `json:"source"`
	CreatedAt  string `json:"created_at"`
	LastStatus string `json:"last_status"`
	// Status is what the list shows: "finishing" for a pull request that
	// merged or closed while Sharko still has to finish its work on the
	// cluster (EP3 dry run round S, S21); otherwise the same as
	// last_status.
	Status string `json:"status" enums:"open,merged,closed,finishing"`
	// FinishGaveUp is true when the pull request merged or closed but every
	// try to do the work after it failed and Sharko stopped trying. The
	// status above still says what Git said; this says the work after it
	// was not done (LO-67).
	FinishGaveUp bool `json:"finish_gave_up,omitempty"`
	// Takeover is true when this pull request is a take over of a cluster
	// another tool managed. A take over keeps the adopt-cluster operation
	// code (it ends the same way), so this is what tells the two apart for
	// the people who read the list (LO-36).
	Takeover   bool   `json:"takeover,omitempty"`
	LastPolled string `json:"last_polled_at"`
}

// isTakeoverPR says whether a tracked pull request is a take over.
func isTakeoverPR(pr prtracker.PRInfo) bool {
	return pr.FollowUp != nil && pr.FollowUp.Finish == prtracker.FinishTakeover
}

// Default and hard cap for the ?limit= query parameter on /api/v1/prs.
// Defaults align with the FE PullRequestsPanel: small enough that an org
// with many PRs doesn't render hundreds of rows by default, large enough
// that the typical case never hits the cap. Hard cap protects the
// response from runaway clients.
const (
	prsDefaultLimit = 100
	prsMaxLimit     = 500
)

// handleListPRs handles GET /api/v1/prs
//
// @Summary List tracked pull requests
// @Description Returns all tracked pull requests with optional filters. Sorted by created_at descending.
// @Tags prs
// @Produce json
// @Security BearerAuth
// @Param status query string false "Filter by status (open, merged, closed, finishing). Empty = open ones, merged or closed ones Sharko is still finishing, and merged or closed ones where Sharko gave up (finish_gave_up is true; kept for 30 days)."
// @Param cluster query string false "Filter by cluster name"
// @Param addon query string false "Filter by addon name"
// @Param user query string false "Filter by user"
// @Param operation query string false "Comma-separated list of operation codes to include (e.g. addon-add,values-edit). Empty = all."
// @Param limit query int false "Maximum entries to return (default 100, hard cap 500)"
// @Success 200 {object} PRListResponse "List of tracked PRs (sorted newest-first)"
// @Failure 400 {object} map[string]interface{} "status is not one of open, merged, closed or finishing"
// @Failure 500 {object} map[string]interface{} "Internal error"
// @Router /prs [get]
func (s *Server) handleListPRs(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "pr.list") {
		return
	}

	if s.prTracker == nil {
		writeJSON(w, http.StatusOK, PRListResponse{PRs: []PRItem{}})
		return
	}

	status := r.URL.Query().Get("status")
	switch status {
	case "", "open", "merged", "closed", "finishing":
	default:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("status must be one of open, merged, closed or finishing, got %q", status))
		return
	}
	cluster := r.URL.Query().Get("cluster")
	addon := r.URL.Query().Get("addon")
	user := r.URL.Query().Get("user")

	// ?operation=<csv> filter. Empty = all. Whitespace segments are dropped silently.
	var operations []string
	if raw := r.URL.Query().Get("operation"); raw != "" {
		for _, op := range strings.Split(raw, ",") {
			op = strings.TrimSpace(op)
			if op != "" {
				operations = append(operations, op)
			}
		}
	}

	limit := parseLimit(r, prsDefaultLimit, prsMaxLimit)

	// No status asked: the default list. It also carries a merged or
	// closed pull request whose finish was given up, so the page can show
	// the "Not finished" mark (SERVER-3, I2-A).
	listStatus := status
	if listStatus == "" {
		listStatus = prtracker.StatusPending
	}
	prs, err := s.prTracker.ListPRsFiltered(r.Context(), listStatus, cluster, addon, user, operations)
	if err != nil {
		// PRE-SV-1: the reply never quotes the error's own words.
		writeServerError(w, http.StatusInternalServerError, "list_prs", err)
		return
	}

	// Sort newest-first by CreatedAt — the dashboard renders top-down,
	// so the freshest PRs always lead. Stable order matters for the
	// FE's escape-hatch "view all on GitHub" link (it shows when the
	// server response equals the limit cap).
	sort.SliceStable(prs, func(i, j int) bool {
		return prs[i].CreatedAt.After(prs[j].CreatedAt)
	})

	if len(prs) > limit {
		prs = prs[:limit]
	}

	items := make([]PRItem, 0, len(prs))
	for _, pr := range prs {
		items = append(items, PRItem{
			PRID:         pr.PRID,
			PRUrl:        pr.PRUrl,
			PRBranch:     pr.PRBranch,
			PRTitle:      pr.PRTitle,
			PRBase:       pr.PRBase,
			Cluster:      pr.Cluster,
			Addon:        pr.Addon,
			Operation:    pr.Operation,
			User:         pr.User,
			Source:       pr.Source,
			CreatedAt:    pr.CreatedAt.Format("2006-01-02T15:04:05Z"),
			LastStatus:   pr.LastStatus,
			Status:       prtracker.ListStatus(pr),
			FinishGaveUp: pr.GaveUp,
			Takeover:     isTakeoverPR(pr),
			LastPolled:   pr.LastPolled.Format("2006-01-02T15:04:05Z"),
		})
	}

	writeJSON(w, http.StatusOK, PRListResponse{PRs: items, Limit: limit})
}

// handleGetPR handles GET /api/v1/prs/{id}
//
// @Summary Get a tracked pull request
// @Description Returns details for a single tracked PR
// @Tags prs
// @Produce json
// @Security BearerAuth
// @Param id path int true "PR ID"
// @Success 200 {object} PRItem "PR details"
// @Failure 400 {object} map[string]interface{} "Invalid PR ID"
// @Failure 404 {object} map[string]interface{} "PR not found"
// @Failure 500 {object} map[string]interface{} "Internal error"
// @Router /prs/{id} [get]
func (s *Server) handleGetPR(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "pr.detail") {
		return
	}

	if s.prTracker == nil {
		writeError(w, http.StatusNotFound, "PR tracking not enabled")
		return
	}

	idStr := r.PathValue("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid PR ID")
		return
	}

	pr, err := s.prTracker.GetPR(r.Context(), id)
	if err != nil {
		// PRE-SV-1: the reply never quotes the error's own words.
		writeServerError(w, http.StatusInternalServerError, "get_pr", err)
		return
	}
	if pr == nil {
		writeError(w, http.StatusNotFound, "PR not tracked")
		return
	}

	writeJSON(w, http.StatusOK, PRItem{
		PRID:         pr.PRID,
		PRUrl:        pr.PRUrl,
		PRBranch:     pr.PRBranch,
		PRTitle:      pr.PRTitle,
		PRBase:       pr.PRBase,
		Cluster:      pr.Cluster,
		Operation:    pr.Operation,
		User:         pr.User,
		Source:       pr.Source,
		CreatedAt:    pr.CreatedAt.Format("2006-01-02T15:04:05Z"),
		LastStatus:   pr.LastStatus,
		Status:       prtracker.ListStatus(*pr),
		FinishGaveUp: pr.GaveUp,
		Takeover:     isTakeoverPR(*pr),
		LastPolled:   pr.LastPolled.Format("2006-01-02T15:04:05Z"),
	})
}

// handleRefreshPR handles POST /api/v1/prs/{id}/refresh
//
// @Summary Force refresh a tracked PR
// @Description Immediately polls the Git provider for this PR's current status. A pull request Sharko no longer tracks (for example one that merged at once) comes back with its status when the Git host says it is merged or closed; otherwise it is 404.
// @Tags prs
// @Produce json
// @Security BearerAuth
// @Param id path int true "PR ID"
// @Success 200 {object} PRItem "Updated PR details"
// @Failure 400 {object} map[string]interface{} "Invalid PR ID"
// @Failure 404 {object} map[string]interface{} "PR not found"
// @Failure 502 {object} map[string]interface{} "Git provider unreachable"
// @Failure 500 {object} map[string]interface{} "Internal error"
// @Router /prs/{id}/refresh [post]
func (s *Server) handleRefreshPR(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "pr.refresh") {
		return
	}

	if s.prTracker == nil {
		writeError(w, http.StatusNotFound, "PR tracking not enabled")
		return
	}

	idStr := r.PathValue("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid PR ID")
		return
	}

	// Split honestly (v4-walkfix W1 item 3): the UI polls this endpoint
	// every 7s after a submit, so a blanket 500 on every PollSinglePR
	// error used to paint the browser console red on one transient Gitea
	// hiccup. errors.Is on prtracker's sentinels (not string matching)
	// tells apart "this PR isn't tracked" (404, the caller's mistake or a
	// PR that already got dropped), "the Git provider itself failed"
	// (502, try again), and a genuine internal fault (500).
	pr, err := s.prTracker.PollSinglePR(r.Context(), id)
	if errors.Is(err, prtracker.ErrPRNotTracked) {
		// A pull request that merged at once (auto-merge), or whose finish
		// already ran, is no longer tracked. Ask Git how it ended, so
		// `sharko pr wait` still answers "merged" after a fast merge (EP3
		// dry run round S, S25).
		if done := s.finishedUntrackedPR(r.Context(), id); done != nil {
			pr, err = done, nil
		}
	}
	switch {
	case errors.Is(err, prtracker.ErrPRNotTracked):
		writeCodedError(w, http.StatusNotFound, "pr_not_tracked",
			fmt.Sprintf("PR #%d is not tracked", id), nil)
		return
	case errors.Is(err, prtracker.ErrPRPollUpstream):
		writeCodedError(w, http.StatusBadGateway, "pr_provider_unreachable",
			"Sharko could not reach the Git provider to refresh this PR. Try again in a moment.", nil)
		return
	case err != nil:
		// Genuine internal fault — no Git provider configured, or the
		// tracker's own state store failed to read/write. writeServerError
		// keeps the raw error out of the response body, and out of the log
		// line too (B9) — the log gets the operation, the status and a
		// type-derived classification, never the error's own words.
		writeServerError(w, http.StatusInternalServerError, "refresh_pr", err)
		return
	case pr == nil:
		// PollSinglePR found the PR is gone from the provider (a genuine
		// 404 upstream) and already dropped it from tracking — a clean
		// terminal state, not a failure, but still needs a coded 404
		// response rather than a nil-pointer panic on PRItem below.
		writeCodedError(w, http.StatusNotFound, "pr_not_tracked",
			fmt.Sprintf("PR #%d is no longer tracked — it was removed on the Git provider", id), nil)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "pr_refreshed",
		Resource: fmt.Sprintf("pr:%d", id),
	})
	writeJSON(w, http.StatusOK, PRItem{
		PRID:         pr.PRID,
		PRUrl:        pr.PRUrl,
		PRBranch:     pr.PRBranch,
		PRTitle:      pr.PRTitle,
		PRBase:       pr.PRBase,
		Cluster:      pr.Cluster,
		Operation:    pr.Operation,
		User:         pr.User,
		Source:       pr.Source,
		CreatedAt:    pr.CreatedAt.Format("2006-01-02T15:04:05Z"),
		LastStatus:   pr.LastStatus,
		Status:       s.refreshedStatus(r.Context(), *pr),
		FinishGaveUp: pr.GaveUp,
		Takeover:     isTakeoverPR(*pr),
		LastPolled:   pr.LastPolled.Format("2006-01-02T15:04:05Z"),
	})
}

// refreshedStatus is the status a refresh answers, read from what the
// tracker holds now and not from the copy the poll handed back. That copy
// is from before the finish step ran, and a pull request Sharko no longer
// tracks comes back as a bare record, so both used to say "finishing"
// after a finish that worked and the banners never turned to done (EP3
// banner fix). Still tracked: "open", or "finishing" while the finish is
// owed. No longer tracked: what Git said, "merged" or "closed". If the
// tracker cannot be read, it keeps the answer from the polled copy.
func (s *Server) refreshedStatus(ctx context.Context, pr prtracker.PRInfo) string {
	cur, err := s.prTracker.GetPR(ctx, pr.PRID)
	switch {
	case err != nil:
		return prtracker.ListStatus(pr)
	case cur == nil:
		return pr.LastStatus
	default:
		return prtracker.ListStatus(*cur)
	}
}

// handleDeletePR handles DELETE /api/v1/prs/{id}
//
// @Summary Stop tracking a pull request
// @Description Removes a PR from tracking (admin only)
// @Tags prs
// @Produce json
// @Security BearerAuth
// @Param id path int true "PR ID"
// @Success 200 {object} map[string]string "PR removed from tracking"
// @Failure 400 {object} map[string]interface{} "Invalid PR ID"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Failure 500 {object} map[string]interface{} "Internal error"
// @Router /prs/{id} [delete]
func (s *Server) handleDeletePR(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "pr.delete") {
		return
	}

	if s.prTracker == nil {
		writeError(w, http.StatusNotFound, "PR tracking not enabled")
		return
	}

	idStr := r.PathValue("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid PR ID")
		return
	}

	if err := s.prTracker.StopTracking(r.Context(), id); err != nil {
		// PRE-SV-1: the reply never quotes the error's own words.
		writeServerError(w, http.StatusInternalServerError, "delete_pr", err)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "pr_deleted",
		Resource: fmt.Sprintf("pr:%d", id),
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}

// ─── Merged PRs (v1.21 QA Bundle 3) ──────────────────────────────────────────
//
// Maintainer feedback: "in dashboard we have 'Pending PRs' but i want also to
// be able to switch from there to see merged PRs with the PR description/user
// and etc and a link to github."
//
// The prtracker DELETES merged PRs from its store as soon as it sees them
// (see tracker.go::PollOnce), so /api/v1/prs returns only OPEN PRs. This
// endpoint goes back to the Git provider and lists CLOSED PRs (GitHub uses
// state=closed for both merged and closed-without-merge), filters to those
// with Status=="merged", and returns the recent N. Tier 1 read; results are
// cached for 60s to keep ListPullRequests calls bounded under the 5000/hr
// GitHub PAT rate limit.

// MergedPRItem is one row in the merged-PRs response. Mirrors PRItem but uses
// the gitprovider PR shape — the Sharko prtracker doesn't retain merged PRs
// once observed, so cluster/addon/operation are best-effort: we infer them
// from the title or the source branch when the PR follows Sharko's deterministic
// naming scheme. Unknown fields are returned as empty strings so the UI can
// fall back to "—" without special-casing.
type MergedPRItem struct {
	PRID        int    `json:"pr_id"`
	PRURL       string `json:"pr_url"`
	PRTitle     string `json:"pr_title"`
	PRBranch    string `json:"pr_branch"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	Cluster     string `json:"cluster,omitempty"`
	Addon       string `json:"addon,omitempty"`
	Operation   string `json:"operation,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	MergedAt    string `json:"merged_at,omitempty"`
	// FinishGaveUp is true when Sharko still tracks this merged pull
	// request and every try to do the work after it failed, so Sharko
	// stopped trying. The work after the merge was not done (LO-67).
	FinishGaveUp bool `json:"finish_gave_up,omitempty"`
	// Takeover is true when Sharko still tracks this pull request and it is
	// a take over (LO-36).
	Takeover bool `json:"takeover,omitempty"`
}

// MergedPRsResponse wraps the list with a cap-aware count so the UI can show
// "showing the last N" without needing a separate metadata call.
type MergedPRsResponse struct {
	PRs   []MergedPRItem `json:"prs"`
	Limit int            `json:"limit"`
}

// mergedPRsCacheTTL is the in-memory cache TTL for the merged-PRs list. GitHub's
// list-PRs endpoint is rate-limited (5000/hr per PAT) and the Dashboard polls
// frequently; 60s keeps the call cost bounded while still feeling fresh.
const mergedPRsCacheTTL = 60 * time.Second

type mergedPRsCacheEntry struct {
	fetchedAt time.Time
	items     []MergedPRItem
}

var (
	mergedPRsCacheMu  sync.RWMutex
	mergedPRsCacheVal = map[string]mergedPRsCacheEntry{}
)

// MergedPRsUnreadableMessage is what GET /prs/merged answers when the Git
// provider would not give Sharko the merged pull requests (PRE-SV-1).
const MergedPRsUnreadableMessage = "Sharko could not read the merged pull requests from your Git provider. Try again in a moment. If it keeps failing, check the Git connection in Settings."

// handleListMergedPRs handles GET /api/v1/prs/merged
//
// @Summary List recently-merged pull requests
// @Description Returns merged Sharko-authored PRs from the Git provider. The prtracker drops PRs once merged, so this endpoint queries the provider directly. Cached for 60s. Optional filters narrow by cluster or addon (best-effort: inferred from PR title/branch).
// @Tags prs
// @Produce json
// @Security BearerAuth
// @Param cluster query string false "Filter by cluster name (best-effort title/branch match)"
// @Param addon query string false "Filter by addon name (best-effort title/branch match)"
// @Param limit query int false "Maximum entries (default 20, max 100)"
// @Success 200 {object} MergedPRsResponse "List of merged PRs"
// @Failure 429 {object} map[string]interface{} "The Git provider turned Sharko down for asking too often"
// @Failure 502 {object} map[string]interface{} "Sharko could not read the merged pull requests from the Git provider. The message is one fixed Sharko sentence, never the Git provider's own error text, which can carry the repository token."
// @Failure 503 {object} map[string]interface{} "No usable Git connection. The message is one fixed Sharko sentence pointing at Settings — never the underlying error's own text, which can carry the repository token (B1)."
// @Router /prs/merged [get]
func (s *Server) handleListMergedPRs(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "pr.list") {
		return
	}

	cluster := strings.ToLower(r.URL.Query().Get("cluster"))
	addon := strings.ToLower(r.URL.Query().Get("addon"))
	limit := parseLimit(r, 20, 100)

	// Cache key independent of filters/limit — we always fetch the full set
	// and filter client-side. This keeps the upstream call shared across
	// callers (e.g. Dashboard + per-cluster page).
	const cacheKey = "all"
	mergedPRsCacheMu.RLock()
	entry, ok := mergedPRsCacheVal[cacheKey]
	mergedPRsCacheMu.RUnlock()

	var items []MergedPRItem
	if ok && time.Since(entry.fetchedAt) < mergedPRsCacheTTL {
		items = entry.items
	} else {
		gp, err := s.connSvc.GetActiveGitProvider()
		if err != nil {
			writeNoActiveGitConnectionUnavailable(w, r)
			return
		}

		// "closed" includes merged PRs on GitHub (state=closed + merged=true).
		// The provider implementations set pr.Status = "merged" for those.
		prs, err := gp.ListPullRequests(r.Context(), "closed")
		if err != nil {
			// PRE-SV-1: an error from the Git host can carry the repository
			// address with its token in it, so the reply never quotes it.
			// A Git host that turned Sharko down for asking too often gets
			// the usual sentence for that; anything else gets one fixed
			// sentence, and the log gets the error through the redacting
			// handler.
			if classifyUpstreamError(err) == http.StatusTooManyRequests {
				writeServerError(w, http.StatusTooManyRequests, "list_merged_prs", err)
				return
			}
			logging.LoggerFromContext(r.Context()).Warn("[prs] could not read the merged pull requests from the Git host", "error", err)
			writeCodedError(w, http.StatusBadGateway, "pr_provider_unreachable", MergedPRsUnreadableMessage, nil)
			return
		}

		items = make([]MergedPRItem, 0, len(prs))
		for _, pr := range prs {
			if pr.Status != "merged" {
				continue
			}
			items = append(items, MergedPRItem{
				PRID:        pr.ID,
				PRURL:       pr.URL,
				PRTitle:     pr.Title,
				PRBranch:    pr.SourceBranch,
				Description: pr.Description,
				Author:      pr.Author,
				Cluster:     inferCluster(pr.Title, pr.SourceBranch),
				Addon:       inferAddon(pr.Title, pr.SourceBranch),
				Operation:   inferOperation(pr.Title, pr.SourceBranch),
				CreatedAt:   pr.CreatedAt,
				MergedAt:    pr.ClosedAt,
			})
		}

		mergedPRsCacheMu.Lock()
		mergedPRsCacheVal[cacheKey] = mergedPRsCacheEntry{fetchedAt: time.Now(), items: items}
		mergedPRsCacheMu.Unlock()
	}

	// Apply optional filters (best-effort substring match on title+branch).
	filtered := make([]MergedPRItem, 0, len(items))
	for _, it := range items {
		if cluster != "" {
			hay := strings.ToLower(it.PRTitle + " " + it.PRBranch + " " + it.Cluster)
			if !strings.Contains(hay, cluster) {
				continue
			}
		}
		if addon != "" {
			hay := strings.ToLower(it.PRTitle + " " + it.PRBranch + " " + it.Addon)
			if !strings.Contains(hay, addon) {
				continue
			}
		}
		filtered = append(filtered, it)
		if len(filtered) >= limit {
			break
		}
	}

	// What Sharko itself still knows about these pull requests: a finish
	// that gave up, and a take over. Read on every call, not cached with the
	// list, so a mark never lags behind the tracker.
	s.markTrackedMergedPRs(r.Context(), filtered)

	writeJSON(w, http.StatusOK, MergedPRsResponse{PRs: filtered, Limit: limit})
}

// markTrackedMergedPRs sets FinishGaveUp and Takeover on the merged rows
// Sharko still tracks. items is the per-request copy, never the cached
// slice. A tracker that cannot be read leaves the rows unmarked: the list
// itself is still true.
func (s *Server) markTrackedMergedPRs(ctx context.Context, items []MergedPRItem) {
	if s.prTracker == nil || len(items) == 0 {
		return
	}
	tracked, err := s.prTracker.ListPRsFiltered(ctx, "merged", "", "", "", nil)
	if err != nil {
		logging.LoggerFromContext(ctx).Warn("[prs] could not read the tracked pull requests, the merged list goes out without their marks", "error", err)
		return
	}
	byID := make(map[int]prtracker.PRInfo, len(tracked))
	for _, pr := range tracked {
		byID[pr.PRID] = pr
	}
	for i := range items {
		if pr, ok := byID[items[i].PRID]; ok {
			items[i].FinishGaveUp = pr.GaveUp
			items[i].Takeover = isTakeoverPR(pr)
		}
	}
}

// inferCluster pulls the cluster name out of a Sharko-generated PR title or
// branch. Sharko branch convention: "sharko/<op>-<cluster>[-...]" and titles
// like "Register cluster <name>" or "Update <addon> overrides on cluster <name>".
// Returns "" when nothing matches — the UI shows "—" then.
func inferCluster(title, branch string) string {
	// Only a pull request Sharko opened carries a cluster Sharko can name. A
	// person's own pull request that happens to say "cluster" in its title
	// used to get the next word as its cluster ("cluster configs" -> "configs").
	if !strings.HasPrefix(branch, "sharko/") {
		return ""
	}
	// Try title patterns first ("on cluster <name>").
	low := strings.ToLower(title)
	if i := strings.Index(low, "cluster "); i >= 0 {
		rest := title[i+len("cluster "):]
		// Take the first whitespace-delimited token.
		if j := strings.IndexAny(rest, " \t"); j > 0 {
			return strings.Trim(rest[:j], " ,.;:\"'")
		}
		return strings.Trim(rest, " ,.;:\"'")
	}
	// Fallback: a cluster-lifecycle branch like "sharko/register-prod" or
	// "sharko/register-prod-3fa9c1d2" — the last segment, once the random
	// suffix Sharko adds to every branch is taken off. Any other kind of
	// branch (a catalog change, for one) has no cluster in it, so it gets
	// none: the last segment of those used to be the random suffix, and the
	// Merged tab showed "30fbe9d6" as the cluster of an add-to-catalog PR.
	if strings.HasPrefix(branch, "sharko/") {
		parts := strings.Split(strings.TrimPrefix(branch, "sharko/"), "-")
		if len(parts) > 0 && branchHashSuffixRe.MatchString(parts[len(parts)-1]) {
			parts = parts[:len(parts)-1]
		}
		if len(parts) >= 2 && clusterLifecycleVerbs[strings.ToLower(parts[0])] {
			return parts[len(parts)-1]
		}
	}
	return ""
}

// branchHashSuffixRe matches the random hex suffix Sharko puts on the end of
// every branch it creates.
var branchHashSuffixRe = regexp.MustCompile(`^[0-9a-f]{6,}$`)

// clusterLifecycleVerbs are the first words of branches that are about one
// cluster, where the branch name ends with the cluster's name.
var clusterLifecycleVerbs = map[string]bool{
	"register": true, "deregister": true, "adopt": true, "unadopt": true,
}

// inferAddon pulls an addon name out of a Sharko PR title. Sharko op titles
// include "<op> <addon>" or "Update <addon> overrides", so the second word of
// the title is a reasonable best guess. Falls back to "" when ambiguous.
func inferAddon(title, _ string) string {
	words := strings.Fields(title)
	if len(words) < 2 {
		return ""
	}
	// Skip leading verbs that don't carry an addon name.
	skip := map[string]bool{"register": true, "deregister": true, "adopt": true, "unadopt": true, "init": true}
	if skip[strings.ToLower(words[0])] {
		return ""
	}
	return strings.Trim(words[1], " ,.;:\"'")
}

// inferOperation returns a coarse op label ("upgrade", "values", "register", …)
// derived from the title's first word. Used purely for UI display.
func inferOperation(title, _ string) string {
	words := strings.Fields(title)
	if len(words) == 0 {
		return ""
	}
	return strings.ToLower(words[0])
}

// finishedUntrackedPR asks the Git host about a pull request the tracker
// does not hold. It returns the pull request only when it is merged or
// closed; anything else (still open, unknown, or Git cannot answer) is nil,
// and the caller keeps its "not tracked" answer.
func (s *Server) finishedUntrackedPR(ctx context.Context, id int) *prtracker.PRInfo {
	if s.connSvc == nil {
		return nil
	}
	gp, err := s.connSvc.GetActiveGitProvider()
	if err != nil || gp == nil {
		return nil
	}
	status, err := gp.GetPullRequestStatus(ctx, id)
	if err != nil {
		return nil
	}
	switch status = strings.ToLower(strings.TrimSpace(status)); status {
	case "merged", "closed":
		return &prtracker.PRInfo{PRID: id, LastStatus: status, LastPolled: time.Now().UTC()}
	}
	return nil
}
