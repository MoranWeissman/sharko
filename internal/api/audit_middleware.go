package api

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/logging"
)

// auditMiddleware emits an audit.Entry for every mutating API request.
// GETs, HEADs, and OPTIONS are skipped (read-only). The middleware ALWAYS
// emits — handlers enrich the entry via audit.Enrich(ctx, ...) before
// returning. Handlers that previously called s.auditLog.Add directly should
// migrate to audit.Enrich so only one entry is emitted per request.
//
// perf M1: this is also the invalidation choke point for the shared read
// cache (internal/readcache — dashboard stats, clusters list, fleet
// status, catalog list, version matrix, observability overview). Every
// mutating request that reaches this middleware and completes without a
// 4xx/5xx invalidates the cache, regardless of which branch below handles
// its audit entry — a broad net that covers addon enable/disable/add/
// remove, cluster register/unregister/update, connection save/set-active,
// and migration/takeover operations without requiring every individual
// handler to remember to call it. The one write path this can't see is
// the PR tracker's merge callback (a background poll loop, not an HTTP
// request) — that path invalidates explicitly in cmd/sharko/serve.go.
func (s *Server) auditMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only audit (and cache-invalidate) mutating methods on API paths.
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}

		rec := &statusRecorder{ResponseWriter: w, statusCode: http.StatusOK}
		defer func() {
			if rec.statusCode < 400 {
				s.InvalidateReadCache()
			}
		}()

		// Skip paths that emit their own fine-grained audit entries inside the handler.
		// login/logout emit login, login_failed, logout with exact semantics the middleware
		// cannot reproduce (e.g. login_failed on 401 before handler responds).
		// webhooks emit webhook_received with signature context.
		path := r.URL.Path
		if path == "/api/v1/auth/login" || path == "/api/v1/auth/logout" ||
			path == "/api/v1/webhooks/git" || path == "/api/v1/auth/hash" ||
			path == "/api/v1/login" /* dead-route stub, no audit needed */ {
			next.ServeHTTP(rec, r)
			return
		}

		// Attach an enrichment slot to the context so handlers can fill in
		// semantic fields (Event, Resource, Detail) before returning.
		ctx, fields := audit.WithEnrichment(r.Context())
		r = r.WithContext(ctx)

		start := time.Now()
		next.ServeHTTP(rec, r)
		duration := time.Since(start)

		// A 404 for an unknown path or a 405 for a wrong method did nothing,
		// so it leaves no row (PRE-SV-9).
		if fields.Skip {
			return
		}

		user := r.Header.Get("X-Sharko-User")
		if user == "" {
			user = "anonymous"
		}

		source := detectSource(r)
		result := resultFromStatus(rec.statusCode)
		level := levelFromStatus(rec.statusCode)
		// Ruling (f): a handler that knows its own outcome overrides the
		// status-derived one. The status code is the wrong source for a
		// batch endpoint — an adoption where every cluster failed still
		// returns 200, because 207 is only set when at least one succeeded.
		// Empty keeps today's behaviour for every handler that does not opt
		// in.
		if fields.Result != "" {
			result = fields.Result
			level = levelFromResult(fields.Result)
		}

		event := fields.Event
		if event == "" {
			event = deriveEventName(r.Method, r.URL.Path)
		}

		// Resolve attribution tier and mode. Handlers that use the tier-aware
		// Git resolver (GitProviderForTier) stamp both fields before returning.
		// Handlers that use the legacy GetActiveGitProvider path — or that
		// never touch Git at all — leave them empty. To keep the audit log
		// readable (so the Attribution column doesn't render as a sea of
		// dashes on legitimate mutations), we fall back here:
		//   • Tier is looked up from HandlerTier via the matched route pattern.
		//   • AttributionMode falls back to service. A handler that did not
		//     go through GitProviderForTier put no person's name in Git: its
		//     commit, if it made one, carries only the Sharko Bot author.
		//     Before F8 this said co_author for any signed-in user, while
		//     enable and disable wrote no trailer at all (walk C3, finding
		//     1). per_user and co_author are only ever stamped by the
		//     resolver, which is the code that really writes them.
		tier := fields.Tier
		if tier == "" {
			tier = tierFromPattern(r.Pattern)
		}
		mode := fields.AttributionMode
		if mode == "" {
			mode = inferAttributionMode(tier, user)
		}

		// A handler that said nothing about WHY it failed still gets a true
		// answer where the status code itself says it: a refusal by role, a
		// request limit, a service that did not answer. Anything the status
		// cannot say honestly stays empty rather than guessed.
		reason := fields.Reason
		if reason == "" {
			reason = reasonFromStatus(rec.statusCode)
		}

		s.auditLog.Add(audit.Entry{
			Level:           level,
			Event:           event,
			User:            user,
			AuthType:        auditAuthType(r),
			Action:          methodToAction(r.Method),
			Resource:        fields.Resource,
			Detail:          fields.Detail,
			Source:          source,
			Result:          result,
			Changes:         fields.Changes,
			Reason:          reason,
			DurationMs:      duration.Milliseconds(),
			Tier:            tier,
			AttributionMode: mode,
			RequestID:       logging.RequestID(ctx),
		})
	})
}

// reasonFromStatus names why a request failed when the status code alone says
// it truthfully. It never reads the response body, so nothing a backend wrote
// can reach the audit log. 400, 404, 409, 422 and 503 are left empty on
// purpose: each has several different causes, and a wrong sentence there would
// be worse than none.
func reasonFromStatus(code int) audit.Reason {
	switch code {
	case http.StatusForbidden:
		return audit.ReasonNotAllowed
	case http.StatusTooManyRequests:
		return audit.ReasonRateLimited
	case http.StatusBadGateway:
		return audit.ReasonUpstream
	case http.StatusGatewayTimeout:
		return audit.ReasonTimeout
	case http.StatusInternalServerError:
		return audit.ReasonUnspecified
	}
	return ""
}

// detectSource infers the origin of a request from the User-Agent and auth headers.
func detectSource(r *http.Request) string {
	ua := r.Header.Get("User-Agent")
	uaLower := strings.ToLower(ua)

	if strings.Contains(uaLower, "sharko-cli") || strings.Contains(ua, "Sharko-CLI") {
		return "cli"
	}
	if strings.Contains(uaLower, "mozilla") || strings.Contains(uaLower, "webkit") ||
		strings.Contains(uaLower, "chrome") || strings.Contains(uaLower, "safari") {
		return "ui"
	}

	// Bearer token that starts with sharko_ prefix → API key (programmatic access).
	if authHdr := r.Header.Get("Authorization"); strings.HasPrefix(authHdr, "Bearer ") {
		token := strings.TrimPrefix(authHdr, "Bearer ")
		if strings.HasPrefix(token, "sharko_") {
			return "api"
		}
	}

	return "api"
}

// resultFromStatus maps HTTP status codes to audit result strings.
//
// 207 MUST be tested before the 2xx catch-all — 207 falls inside
// [200,300) so a naive range check swallows it as "success" and mislabels
// every partial-success response (PR created but not merged, ArgoCD
// registered but Git failed) as a full success (V2-cleanup-85.2).
// levelFromResult maps a handler-declared outcome onto the log level, so an
// overridden result does not leave a contradicting level behind (ruling f:
// title, outcome and change result must never contradict each other — and
// the level is part of how a reader sees the outcome).
func levelFromResult(result string) string {
	switch result {
	case "success":
		return "info"
	case "partial", "rejected":
		return "warn"
	case "failure":
		return "error"
	default:
		return "info"
	}
}

func resultFromStatus(code int) string {
	switch {
	case code == 207:
		return "partial"
	case code >= 200 && code < 300:
		return "success"
	case code >= 400 && code < 500:
		return "rejected"
	default:
		return "failure"
	}
}

// levelFromStatus maps HTTP status codes to audit level strings.
func levelFromStatus(code int) string {
	if code >= 500 {
		return "error"
	}
	if code >= 400 {
		return "warn"
	}
	return "info"
}

// methodToAction converts an HTTP method to a short action word.
func methodToAction(method string) string {
	switch method {
	case http.MethodPost:
		return "create"
	case http.MethodPut:
		return "update"
	case http.MethodPatch:
		return "patch"
	case http.MethodDelete:
		return "delete"
	default:
		return strings.ToLower(method)
	}
}

// patternToTier is populated lazily by handleWithTier — every route
// registration goes through that wrapper so we can resolve the tier for a
// request whose handler never called audit.Enrich with Tier/AttributionMode
// (the legacy-path handlers). The wrapper uses runtime reflection to look
// up the handler's short name and cross-references HandlerTier.
var patternToTier = map[string]audit.Tier{}
var patternToTierMu sync.RWMutex

// rememberTierForPattern stamps a (pattern, tier) pair so auditMiddleware can
// fall back to it when a handler doesn't set the Tier field on the audit
// entry. Idempotent and safe to call concurrently.
func rememberTierForPattern(pattern string, tier audit.Tier) {
	if pattern == "" || tier == "" {
		return
	}
	patternToTierMu.Lock()
	patternToTier[pattern] = tier
	patternToTierMu.Unlock()
}

// tierFromPattern returns the HandlerTier for the given ServeMux pattern
// (e.g. "POST /api/v1/clusters"). Returns "" if unknown.
func tierFromPattern(pattern string) audit.Tier {
	if pattern == "" {
		return ""
	}
	patternToTierMu.RLock()
	t := patternToTier[pattern]
	patternToTierMu.RUnlock()
	return t
}

// inferAttributionMode derives an attribution mode for an audit entry when the
// handler didn't stamp one. See auditMiddleware for the rules.
func inferAttributionMode(tier audit.Tier, user string) audit.AttributionMode {
	switch tier {
	case audit.TierAuth, audit.TierWebhook, audit.TierPersonal:
		// These tiers never write Git as the caller; the entry is informational.
		// Render as service so the column is non-empty and the tooltip still
		// carries the right message ("no human author on the commit").
		return audit.AttributionService
	case audit.Tier1, audit.Tier2:
		// The handler did not go through GitProviderForTier, so nothing in
		// Git names the user: no personal-token author, no Co-authored-by
		// trailer. Saying co_author here would claim a trailer that was
		// never written (walk C3, finding 1).
		return audit.AttributionService
	}
	return ""
}

// deriveEventName builds a best-effort event name from the method and path.
// This is a fallback — handlers should always call audit.Enrich with an explicit Event.
func deriveEventName(method, path string) string {
	// Trim /api/v1/ prefix.
	p := strings.TrimPrefix(path, "/api/v1/")
	// Replace path parameters like {name} segments with their values — we just take
	// the first path component as the resource type.
	parts := strings.SplitN(p, "/", 2)
	resource := parts[0]
	// Replace hyphens for cleaner event names.
	resource = strings.ReplaceAll(resource, "-", "_")

	switch method {
	case http.MethodPost:
		return resource + "_created"
	case http.MethodPut:
		return resource + "_updated"
	case http.MethodPatch:
		return resource + "_patched"
	case http.MethodDelete:
		return resource + "_deleted"
	default:
		return resource + "_" + strings.ToLower(method)
	}
}

// auditAuthType is the audit mark for how the caller came in: "api_key" for
// an API key, empty for a logged-in user.
func auditAuthType(r *http.Request) audit.AuthType {
	if isAPIKeyRequest(r) {
		return audit.AuthAPIKey
	}
	return ""
}
