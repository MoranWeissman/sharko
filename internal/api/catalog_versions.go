package api

// catalog_versions.go — read-only endpoint that surfaces chart versions
// for a curated catalog entry. Powers the version picker in the
// Marketplace Configure modal.
//
// Why a separate endpoint vs. the existing /api/v1/upgrade/{addonName}/versions:
//   • upgrade/versions is keyed by an addon already present in the user's GitOps
//     repo. The Marketplace Configure step runs BEFORE the addon exists in the
//     repo, so we look the chart up via the curated catalog entry instead.
//   • Caching is local to this handler (15 min, in-memory) so an empty Helm
//     repo round-trip per modal open isn't required.

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/helm"
	"github.com/MoranWeissman/sharko/internal/security"
)

// catalogVersionEntry is the trimmed version shape the UI consumes. Mirroring
// helm.ChartVersion 1:1 would expose URLs the browser doesn't need.
type catalogVersionEntry struct {
	Version    string `json:"version"`
	AppVersion string `json:"app_version,omitempty"`
	Created    string `json:"created,omitempty"`
	Prerelease bool   `json:"prerelease"`
}

// catalogVersionsResponse is the envelope. `latest_stable` is the first
// non-prerelease version in the descending list; empty when none exists.
//
// VersionCheckUnknown is true when Sharko could not determine any versions
// for the chart — today that's specifically an oci:// repo, which needs
// registry credentials this handler doesn't have (v4 wave 1 Story 3.3:
// "version checking degrades gracefully without registry credentials —
// shows unknown, never errors"). Versions/LatestStable are empty in that
// case; the response is still a 200, never a 502, so the UI can render an
// "unknown" pill instead of an error banner.
type catalogVersionsResponse struct {
	Addon               string                `json:"addon"`
	Chart               string                `json:"chart"`
	Repo                string                `json:"repo"`
	Versions            []catalogVersionEntry `json:"versions"`
	LatestStable        string                `json:"latest_stable,omitempty"`
	CachedAt            string                `json:"cached_at"`
	VersionCheckUnknown bool                  `json:"version_check_unknown,omitempty"`
	// NoDataReason is a complete, plain-English sentence for why there is
	// no version list, empty when there is one. The UI renders it verbatim
	// so a chart repo with no readable index says so, instead of leaving a
	// blank that reads like "nothing newer out there".
	NoDataReason string `json:"no_data_reason,omitempty"`
}

// catalogVersionsCacheEntry holds a previously-fetched version list plus the
// timestamp used for TTL eviction.
type catalogVersionsCacheEntry struct {
	resp     catalogVersionsResponse
	cachedAt time.Time
}

// catalogVersionsCache is process-global. The fetcher itself caches the parsed
// index per repo URL — we layer a second cache here so we can:
//   - answer with a single map lookup (no parsing) on warm hits, and
//   - TTL-evict the parsed index without rebuilding the helm.Fetcher.
//
// Capped at 200 entries to bound memory; oldest-first eviction.
var (
	catalogVersionsMu       sync.Mutex
	catalogVersionsCacheMap = make(map[string]*catalogVersionsCacheEntry)
	catalogVersionsTTL      = 15 * time.Minute
	catalogVersionsCap      = 200

	// One shared fetcher across all callers, and this is a package-level
	// value serving concurrent HTTP requests, so sharing it has to be
	// genuinely safe rather than assumed safe.
	//
	// It is. http.Client is safe for concurrent use by design, and
	// helm.Fetcher guards its three cache maps — the repo index, the chart
	// values and the Chart.yaml metadata — with an internal RWMutex held
	// only across the map read or map write itself, never across the HTTP
	// fetch. Two requests arriving together for the same cold entry will
	// each fetch it and the second store wins, which costs one extra
	// download and avoids serialising every caller behind one slow
	// repository.
	//
	// Until v4.0.1 those maps had no lock at all and this comment claimed
	// they were safe anyway. Two overlapping requests through this very
	// variable produced "fatal error: concurrent map read and map write",
	// an unrecoverable abort that kills the process rather than the request
	// — and Sharko keeps sessions in memory on a single instance, so that
	// signs every user out. internal/helm's concurrency tests now hold that
	// line under `go test -race`.
	//
	// helm.NewFetcher uses the guarded client (must-fix round AUTH-6): a
	// catalog address comes out of Git rather than from the caller, but that
	// does not make it safe. Every redirect and the real address at connect
	// time are checked, and private networks are let through only when the
	// install sets chartRepos.allowPrivateNetworks.
	catalogVersionsFetcher = helm.NewFetcher()

	// typedRepoFetcher is the fetcher for the two routes where ANY logged-in
	// caller, a viewer included, types the repository address:
	// GET /catalog/validate and GET /catalog/repo-charts.
	//
	// It is not catalogVersionsFetcher. Those two routes check the typed
	// address with security.ValidateExternalURL and then used the plain
	// fetcher, which follows a redirect to any address and looks the name up
	// a second time. A viewer could point repo= at a public server that
	// redirects to an inside address and read back what answered there. This
	// fetcher's client checks every redirect and the real address at connect
	// time, and it keeps its own index cache, so nothing it fetched is ever
	// served from, or into, the catalog fetcher's cache.
	typedRepoFetcher = helm.NewFetcherWithClient(security.GuardedClient())

	// typedRepoFetcherPrivateOK is typedRepoFetcher with private networks let
	// through. Only an operator or an admin on an install that allows chart
	// repositories inside the network reaches it (chartRepoPrivateAllowedFor,
	// leftover LO-20); a viewer never does. It keeps its own index cache.
	typedRepoFetcherPrivateOK = helm.NewFetcherWithClient(security.GuardedClientAllowingPrivateNetworks())
)

// handleListCatalogVersions godoc
//
// @Summary List chart versions for a curated catalog addon
// @Description Returns the chart versions reported by the upstream Helm repo `index.yaml` for the curated catalog entry identified by `name`. Versions are sorted newest-first and tagged with `prerelease=true` when the SemVer build/prerelease segment is present. The first non-prerelease version is returned in `latest_stable`. Responses are cached server-side for 15 minutes per repo+chart pair. Read-only; requires authentication.
// @Tags catalog
// @Produce json
// @Security BearerAuth
// @Param name path string true "Curated catalog addon name"
// @Param include_prereleases query boolean false "Include prerelease versions in the response (default true; the UI filters by the per-entry prerelease flag)"
// @Success 200 {object} catalogVersionsResponse "Sorted chart versions for the addon. `repo` and `no_data_reason` carry the chart repository address with any embedded credential removed."
// @Failure 403 {object} map[string]interface{} "Forbidden — requires catalog.freshness.read"
// @Failure 404 {object} map[string]interface{} "Addon not found in curated catalog"
// @Failure 502 {object} map[string]interface{} "Upstream Helm repo unreachable"
// @Failure 503 {object} map[string]interface{} "Catalog not loaded"
// @Router /marketplace/addons/{name}/versions [get]
func (s *Server) handleListCatalogVersions(w http.ResponseWriter, r *http.Request) {
	// B14: this route was registered with no role gate at all. It serves the
	// freshness scheduler's version snapshot — the same data
	// GET /catalog/freshness serves — so it takes that endpoint's action,
	// catalog.freshness.read. Same viewer-and-above requirement, so no
	// caller loses access; the route stops being invisible to the role table.
	if !authz.RequireWithResponse(w, r, "catalog.freshness.read") {
		return
	}

	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "catalog not loaded")
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeError(w, http.StatusBadRequest, "addon name is required")
		return
	}
	// V123-PR-B (H1): merged-catalog lookup so third-party snapshot entries
	// resolve here too. Same wording on the 404 — clients comparing the
	// error string keep working.
	entry, ok := s.mergedCatalogGet(name)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	includePrereleases := true
	if raw := strings.TrimSpace(r.URL.Query().Get("include_prereleases")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "include_prereleases must be true or false")
			return
		}
		includePrereleases = v
	}

	// v4 wave 1 Story 3.4: prefer the freshness scheduler's daily snapshot
	// over the ad hoc 15-minute request cache. The snapshot's CheckedAt is
	// a real, durable "Sharko last checked this" timestamp — not merely
	// "the last time somebody happened to open this modal" — so every
	// caller (catalog list, addon detail, version picker) sees the same
	// honest cadence. Only curated catalog entries are covered (the
	// scheduler walks s.catalog, not the merged third-party view); a miss
	// here (scheduler unset, entry not yet processed, or a third-party
	// entry) falls through to the on-demand path unchanged.
	if s.freshness != nil {
		if snap, ok := s.freshness.VersionSnapshot(entry.Name); ok {
			if snap.Unknown {
				resp := catalogVersionsResponse{
					Addon: entry.Name,
					Chart: entry.Chart,
					// B14 — see the note on buildVersionsResponse.
					Repo:                credsafe.SafeRepoURL(entry.Repo),
					CachedAt:            snap.CheckedAt.UTC().Format(time.RFC3339),
					VersionCheckUnknown: true,
					NoDataReason:        snap.NoDataReason,
				}
				writeJSON(w, http.StatusOK, resp)
				return
			}
			resp := buildVersionsResponse(entry.Name, entry.Chart, entry.Repo, snap.Versions)
			resp.CachedAt = snap.CheckedAt.UTC().Format(time.RFC3339)
			writeJSON(w, http.StatusOK, filterVersions(resp, includePrereleases))
			return
		}
	}

	cacheKey := entry.Repo + "|" + entry.Chart
	if cached, ok := lookupCachedVersions(cacheKey); ok {
		writeJSON(w, http.StatusOK, filterVersions(cached, includePrereleases))
		return
	}

	// Cache miss — call upstream. 8s budget per request keeps the modal
	// responsive even if the repo is slow.
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	versions, err := catalogVersionsFetcher.ListVersions(ctx, entry.Repo, entry.Chart)
	if err != nil {
		// Graceful degrade for oci:// repos without registry credentials
		// (v4 wave 1 Story 3.3) — "unknown", not an error. Every other
		// fetch failure (classic repo unreachable, malformed index, chart
		// not found) is still a genuine 502.
		if errors.Is(err, helm.ErrOCIVersionCheckUnsupported) {
			// B14: both the field and the sentence named the repository
			// address as the operator wrote it, and catalog.yaml is
			// routinely written with the access token inside it. The
			// sentence is rendered verbatim in the browser, so it needs
			// the phrase form that is never empty.
			resp := catalogVersionsResponse{
				Addon:               entry.Name,
				Chart:               entry.Chart,
				Repo:                credsafe.SafeRepoURL(entry.Repo),
				CachedAt:            time.Now().UTC().Format(time.RFC3339),
				VersionCheckUnknown: true,
				NoDataReason:        "no freshness data for this source — " + credsafe.SafeRepoURLPhrase(entry.Repo) + " has no version index Sharko can read",
			}
			// Deliberately NOT cached — a registry that gains credentials
			// later (Story 3.4) should be re-checked on the next call
			// rather than serving a stale "unknown" for 15 minutes.
			writeJSON(w, http.StatusOK, resp)
			return
		}
		// B13 — same outbound *url.Error, same token, same fix.
		writeChartRepoError(w, r, chartRepoListVersions, err)
		return
	}

	resp := buildVersionsResponse(entry.Name, entry.Chart, entry.Repo, versions)
	storeCachedVersions(cacheKey, resp)
	writeJSON(w, http.StatusOK, filterVersions(resp, includePrereleases))
}

// resolveLatestChartVersion answers "what is the newest version Sharko
// knows for this chart?" — the lookup a Marketplace add uses when it
// arrives without a version (review finding B-1).
//
// It reads the same three places the version picker reads, in the same
// order: the freshness scheduler's durable daily snapshot, then the
// 15-minute request cache, then the chart repo's index. The newest
// NON-prerelease version wins; a chart that only ever publishes
// prereleases falls back to the newest of those, because refusing to
// approve such a chart at all would be worse than pinning what it has.
//
// false means Sharko genuinely has no version data — an oci:// registry it
// cannot read an index from, or a repo that was unreachable. The caller
// turns that into plain words asking the person to pick one; it never
// guesses and never errors.
func (s *Server) resolveLatestChartVersion(ctx context.Context, addonName, repoURL, chart string) (string, bool) {
	if repoURL == "" || chart == "" {
		return "", false
	}

	pick := func(resp catalogVersionsResponse) (string, bool) {
		if resp.LatestStable != "" {
			return resp.LatestStable, true
		}
		if len(resp.Versions) > 0 && resp.Versions[0].Version != "" {
			return resp.Versions[0].Version, true
		}
		return "", false
	}

	if s.freshness != nil && addonName != "" {
		if snap, ok := s.freshness.VersionSnapshot(addonName); ok && !snap.Unknown {
			if v, ok := pick(buildVersionsResponse(addonName, chart, repoURL, snap.Versions)); ok {
				return v, true
			}
		}
	}

	cacheKey := repoURL + "|" + chart
	if cached, ok := lookupCachedVersions(cacheKey); ok {
		return pick(cached)
	}

	fetchCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	versions, err := catalogVersionsFetcher.ListVersions(fetchCtx, repoURL, chart)
	if err != nil || len(versions) == 0 {
		return "", false
	}
	resp := buildVersionsResponse(addonName, chart, repoURL, versions)
	storeCachedVersions(cacheKey, resp)
	return pick(resp)
}

// buildVersionsResponse converts helm.ChartVersion entries into the API shape
// and computes `latest_stable`. Sort is descending by SemVer (best-effort —
// invalid versions sink to the end).
func buildVersionsResponse(addon, chart, repo string, in []helm.ChartVersion) catalogVersionsResponse {
	out := make([]catalogVersionEntry, 0, len(in))
	for _, v := range in {
		out = append(out, catalogVersionEntry{
			Version:    v.Version,
			AppVersion: v.AppVersion,
			Created:    v.Created,
			Prerelease: isPrerelease(v.Version),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return compareSemverDesc(out[i].Version, out[j].Version)
	})

	resp := catalogVersionsResponse{
		Addon: addon,
		Chart: chart,
		// B14: `repo` is the chart repository address out of the org's
		// catalog.yaml, and it goes onto an ordinary 200 body. That address
		// is routinely written with the token inside it, so the raw value is
		// somebody's saved secret. SafeRepoURL keeps host and path — enough
		// to recognise the repository, with the userinfo section gone.
		Repo:     credsafe.SafeRepoURL(repo),
		Versions: out,
		CachedAt: time.Now().UTC().Format(time.RFC3339),
	}
	for _, v := range out {
		if !v.Prerelease {
			resp.LatestStable = v.Version
			break
		}
	}
	return resp
}

// isPrerelease reports whether a SemVer-ish string carries a prerelease label
// (anything after `-` per SemVer 2.0). Build metadata (after `+`) is ignored
// because it is informational, not a release-status signal.
func isPrerelease(version string) bool {
	v := strings.TrimPrefix(strings.TrimSpace(version), "v")
	// strip build metadata first
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	return strings.IndexByte(v, '-') >= 0
}

// compareSemverDesc returns true when a should sort before b in a descending
// list. Versions that don't parse as numeric major.minor.patch sink to the end.
func compareSemverDesc(a, b string) bool {
	pa := parseSemverParts(a)
	pb := parseSemverParts(b)
	if pa == nil && pb == nil {
		return a > b // lexical fallback
	}
	if pa == nil {
		return false
	}
	if pb == nil {
		return true
	}
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	// Equal numeric parts — non-prerelease beats prerelease (so 1.2.3 > 1.2.3-rc.1).
	preA := isPrerelease(a)
	preB := isPrerelease(b)
	if preA != preB {
		return !preA
	}
	return a > b
}

// parseSemverParts returns [major, minor, patch] (numeric, prerelease stripped),
// or nil when the version is unparseable. Mirrors helm.parseVersion's behaviour
// but without exporting an extra symbol.
func parseSemverParts(version string) []int {
	v := strings.TrimPrefix(strings.TrimSpace(version), "v")
	// strip build metadata then prerelease
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	if i := strings.IndexByte(v, '-'); i >= 0 {
		v = v[:i]
	}
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 3 {
		return nil
	}
	out := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		out[i] = n
	}
	return out
}

// filterVersions returns a shallow copy with prereleases stripped when the
// caller asked to exclude them. The cached entry stays untouched.
func filterVersions(resp catalogVersionsResponse, includePrereleases bool) catalogVersionsResponse {
	if includePrereleases {
		return resp
	}
	filtered := make([]catalogVersionEntry, 0, len(resp.Versions))
	for _, v := range resp.Versions {
		if !v.Prerelease {
			filtered = append(filtered, v)
		}
	}
	clone := resp
	clone.Versions = filtered
	return clone
}

// lookupCachedVersions returns the cached response when present and not yet
// expired. TTL evictions happen lazily here to avoid a background goroutine.
func lookupCachedVersions(key string) (catalogVersionsResponse, bool) {
	catalogVersionsMu.Lock()
	defer catalogVersionsMu.Unlock()
	c, ok := catalogVersionsCacheMap[key]
	if !ok {
		return catalogVersionsResponse{}, false
	}
	if time.Since(c.cachedAt) > catalogVersionsTTL {
		delete(catalogVersionsCacheMap, key)
		return catalogVersionsResponse{}, false
	}
	return c.resp, true
}

// storeCachedVersions writes a fresh entry, evicting the oldest if the cache
// has reached its cap. This keeps the bound at exactly catalogVersionsCap.
func storeCachedVersions(key string, resp catalogVersionsResponse) {
	catalogVersionsMu.Lock()
	defer catalogVersionsMu.Unlock()
	if len(catalogVersionsCacheMap) >= catalogVersionsCap {
		evictOldestVersionsLocked()
	}
	catalogVersionsCacheMap[key] = &catalogVersionsCacheEntry{
		resp:     resp,
		cachedAt: time.Now(),
	}
}

// evictOldestVersionsLocked removes the single oldest entry. Caller must hold
// catalogVersionsMu. Linear scan is fine at a 200-entry cap.
func evictOldestVersionsLocked() {
	var oldestKey string
	var oldest time.Time
	first := true
	for k, v := range catalogVersionsCacheMap {
		if first || v.cachedAt.Before(oldest) {
			oldestKey = k
			oldest = v.cachedAt
			first = false
		}
	}
	if oldestKey != "" {
		delete(catalogVersionsCacheMap, oldestKey)
	}
}

// resetCatalogVersionsCacheForTest is exported for tests in the same package.
// We deliberately do not surface a public Reset method on the cache — the cache
// is implementation detail and production code should never need to flush it.
func resetCatalogVersionsCacheForTest() {
	catalogVersionsMu.Lock()
	defer catalogVersionsMu.Unlock()
	catalogVersionsCacheMap = make(map[string]*catalogVersionsCacheEntry)
}
