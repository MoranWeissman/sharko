package api

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/internal/argocd"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/observations"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// checkPendingEscalation is the age after which a still-pending check app is
// escalated to check_failed. Without an ArgoCD webhook a new app can take ~3
// minutes to sync; 10 minutes is a clear signal something is wrong.
const checkPendingEscalation = 10 * time.Minute

// connectivityVerdict is the result of the priority connectivity computation
// for one cluster.
type connectivityVerdict struct {
	// Status values: "verified_argocd" | "verified_check" | "check_pending" | "check_failed" | ""
	Status string
	// Detail is populated when Status is "check_pending" or "check_failed".
	Detail string
}

// computeConnectivityVerdict applies the priority logic for connectivity.
// It is a thin wrapper around computeConnectivityVerdictAt using time.Now().
//
// apps is the pre-fetched ArgoCD application list for the cluster (the same
// slice the handler already holds — no extra API call). The check Application
// is identified by name "connectivity-check-<clusterName>".
func computeConnectivityVerdict(clusterName, connectionStatus string, apps []models.ArgocdApplication) connectivityVerdict {
	return computeConnectivityVerdictAt(clusterName, connectionStatus, apps, time.Now())
}

// computeConnectivityVerdictAt is the testable inner implementation; callers
// inject "now" to control time.
//
// Priority order:
//  1. ArgoCD ConnectionStatus == "Successful" → "verified_argocd"
//  2. Connectivity-check Application Synced+Healthy → "verified_check"
//  3. Connectivity-check Application has honest failure signals → "check_failed"
//  4. Connectivity-check Application exists but not yet healthy → "check_pending"
//     (escalated to "check_failed" when age > checkPendingEscalation)
//  5. No check app → "" (ArgoCD "Unknown" stands)
//
// Honest failure signals (Priority 3):
//   - HealthStatus == "Degraded"
//   - OperationPhase in {"Failed", "Error"} (ArgoCD client literal values)
//   - Any Condition whose Type contains "Error" (SyncError, ComparisonError,
//     InvalidSpecError, etc.) — plain warnings are NOT failures.
func computeConnectivityVerdictAt(clusterName, connectionStatus string, apps []models.ArgocdApplication, now time.Time) connectivityVerdict {
	// Priority 1: ArgoCD itself says the connection is fine.
	if connectionStatus == "Successful" {
		return connectivityVerdict{Status: "verified_argocd"}
	}

	// Find the connectivity-check Application in the pre-fetched app list.
	checkAppName := orchestrator.ConnectivityCheckAppPrefix + clusterName
	var checkApp *models.ArgocdApplication
	for i := range apps {
		if apps[i].Name == checkAppName {
			checkApp = &apps[i]
			break
		}
	}

	if checkApp == nil {
		// No check app → nothing known beyond what ArgoCD says.
		return connectivityVerdict{}
	}

	// Priority 2: check app Synced + Healthy.
	if checkApp.SyncStatus == "Synced" && checkApp.HealthStatus == "Healthy" {
		return connectivityVerdict{Status: "verified_check"}
	}

	// Priority 3: honest failure signals.
	if isHonestFailure(checkApp) {
		return connectivityVerdict{Status: "check_failed", Detail: buildCheckFailDetail(checkApp)}
	}

	// Priority 4: check app exists but is not yet healthy → pending.
	// Escalate to failed if the app has been around longer than the threshold.
	if checkApp.CreatedAt != "" {
		created, err := time.Parse(time.RFC3339, checkApp.CreatedAt)
		if err == nil && now.Sub(created) > checkPendingEscalation {
			return connectivityVerdict{
				Status: "check_failed",
				Detail: "connectivity check has not completed after 10 minutes — inspect the connectivity-check application in ArgoCD",
			}
		}
	}

	return connectivityVerdict{
		Status: "check_pending",
		Detail: "connectivity check is deploying — usually under a minute; without an ArgoCD webhook it can take ~3 minutes",
	}
}

// isHonestFailure returns true only on genuine failure signals from ArgoCD,
// not transient "app just created" states like OutOfSync or Missing health.
func isHonestFailure(app *models.ArgocdApplication) bool {
	// Degraded health is a concrete failure.
	if app.HealthStatus == "Degraded" {
		return true
	}
	// OperationPhase "Failed" or "Error" means ArgoCD tried and failed.
	// These are the literal phase strings the ArgoCD client maps from
	// operationState.phase in the API response.
	if app.OperationPhase == "Failed" || app.OperationPhase == "Error" {
		return true
	}
	// Conditions whose Type contains "Error" are real errors
	// (SyncError, ComparisonError, InvalidSpecError, etc.).
	// Conditions whose Type does NOT contain "Error" (e.g. SharedResourceWarning)
	// are mere warnings and do NOT constitute failure.
	for _, c := range app.Conditions {
		if strings.Contains(c.Type, "Error") {
			return true
		}
	}
	return false
}

// buildCheckFailDetail assembles the reason the connectivity check is failing,
// out of facts internal/credsafe will vouch for.
//
// It used to return ArgoCD's operationState.message, and failing that an
// application condition's message, both quoted whole. Both are free-form text
// written by ArgoCD, Helm, the Kubernetes API server or a Git transport, and
// both routinely quote the repository ArgoCD was syncing from — with the access
// token inside it. This lands on models.Cluster.ConnectivityDetail, which is a
// plain JSON field on the cluster list, the cluster detail AND the cluster
// comparison responses, so it travelled on ordinary 200s with nothing having
// gone wrong (B8).
func buildCheckFailDetail(app *models.ArgocdApplication) string {
	return credsafe.SafeOperationDetail(credsafe.ArgocdCheckFailureMessage, credsafe.OperationFacts{
		Phase:        app.OperationPhase,
		SyncStatus:   app.SyncStatus,
		HealthStatus: app.HealthStatus,
		RepoURL:      app.SourceRepoURL,
	})
}

// Derived health status values (V2-cleanup-85.4). See models.Cluster.DerivedHealthStatus.
const (
	derivedHealthHealthy   = "healthy"
	derivedHealthReachable = "reachable"
	derivedHealthUnknown   = "unknown"
	// derivedHealthFailed: the last connection check failed — ArgoCD reports
	// its connection to the cluster as Failed, or Sharko's own last test of
	// the cluster failed. It beats "healthy": an addon that synced earlier
	// does not make a cluster that cannot be reached now healthy.
	derivedHealthFailed = "failed"
)

// computeDerivedHealth applies the V2-cleanup-85.4 auto-derivation order for
// cluster health — independent of any manual "Test connection" click
// (models.Cluster.SharkoStatus). First match wins:
//
//  0. connectionStatus == "Failed" (ArgoCD's connection to the cluster is
//     down) -> "failed". Checked first, so it beats a healthy addon.
//  1. hasHealthyAddon (any addon on the cluster is Synced+Healthy in ArgoCD)
//     -> "healthy"
//  2. verdict.Status == "verified_check" (the connectivity-check application
//     is itself Synced+Healthy) -> "reachable"
//  3. verdict.Status == "verified_argocd" OR connectionStatus == "Successful"
//     (ArgoCD's own connection to the cluster is fine) -> "reachable"
//  4. none of the above -> "unknown"
//
// probe_mode (check-app vs api-test, V2-cleanup-85.4) is not threaded
// through explicitly: in api-test mode no connectivity-check application is
// ever deployed to the cluster (see the register/reconcile path), so
// verdict.Status can never be "verified_check" and step 2 falls through to
// step 3 on its own — exactly the "step 2 is simply skipped" behavior the
// design calls for.
func computeDerivedHealth(hasHealthyAddon bool, verdict connectivityVerdict, connectionStatus string) string {
	if connectionStatus == "Failed" {
		return derivedHealthFailed
	}
	if hasHealthyAddon {
		return derivedHealthHealthy
	}
	if verdict.Status == "verified_check" {
		return derivedHealthReachable
	}
	if verdict.Status == "verified_argocd" || connectionStatus == "Successful" {
		return derivedHealthReachable
	}
	return derivedHealthUnknown
}

// clusterHasHealthyAddon reports whether any non-system ArgoCD Application
// destined for this cluster is currently Synced+Healthy. This is step 1 of
// the V2-cleanup-85.4 derivation order — the signal that was previously
// invisible to the cluster LIST response (it lives only in the per-cluster
// comparison endpoint's TotalHealthy field).
//
// Matching mirrors internal/argocd.Service.GetClusterApplications' three
// strategies (destination server URL, destination name, "-<clusterName>"
// name suffix) so the same app is recognized as belonging to the same
// cluster everywhere in Sharko — but without GetClusterApplications' extra
// ArgoCD ListClusters call: serverURL is the cluster's already-registered
// ArgoCD server URL (models.Cluster.ServerURL), populated at read time by
// the caller.
//
// System apps (the bootstrap root app, any connectivity-check app) are
// excluded — they are not catalog addons and must never make a cluster
// look "healthy" via this path (that is step 2's job).
func clusterHasHealthyAddon(clusterName, serverURL string, apps []models.ArgocdApplication) bool {
	for i := range apps {
		app := &apps[i]
		if orchestrator.IsSharkoSystemApp(app.Name) {
			continue
		}
		matches := (serverURL != "" && app.DestinationServer == serverURL) ||
			(app.DestinationName != "" && app.DestinationName == clusterName) ||
			strings.HasSuffix(app.Name, "-"+clusterName)
		if !matches {
			continue
		}
		if app.SyncStatus == "Synced" && app.HealthStatus == "Healthy" {
			return true
		}
	}
	return false
}

// legacyConnectivityAppSetName is the v3 bootstrap template's
// ApplicationSet name (templates/bootstrap/templates/
// connectivity-check-appset.yaml: metadata.name: connectivity-check) — the
// only ApplicationSet shape that can ever carry the pre-rename
// sharko.io/connectivity-check selector (V2-cleanup-59). The v4 engine
// chart's own connectivity-check ApplicationSet (chart 0.3.0,
// charts/sharko-engine/templates/connectivity-check.yaml, named
// "sharko-connectivity-check") has never used any selector but the current
// sharko.dev/connectivity-check key, so it can never be "stale" in this
// sense — only a v3 repo's ApplicationSet can be.
const legacyConnectivityAppSetName = "connectivity-check"

// connectivityAppSetGetter is the narrow slice of *argocd.Client
// detectConnectivityCheckDrift needs — just enough to ask ArgoCD "does an
// ApplicationSet by this name exist right now." Narrowed to an interface so
// tests can fake it without a real ArgoCD connection.
type connectivityAppSetGetter interface {
	GetApplicationSet(ctx context.Context, name string) (*argocd.ApplicationSetStatus, error)
}

// detectConnectivityCheckDrift checks whether a cluster stuck at "check_pending"
// is actually stranded due to connectivity-check ApplicationSet label-selector
// drift (W4a — V3 RW1.8). Returns a plain-English reason + next step if drift
// is detected, empty string otherwise.
//
// Logic (reuses the doctor check #6 signal):
//   - If the cluster's Secret has the connectivity-check label (either key)
//   - AND the expected connectivity-check-<cluster> Application does NOT exist
//   - AND the cluster has NO real addon apps deployed (which would correctly
//     suppress the check app)
//   - THEN something is wrong, but "stale selector" is only ONE of two real
//     causes that look identical from the Application list alone: (a) an
//     old v3 bootstrap's connectivity-check ApplicationSet is still
//     selecting on the pre-rename sharko.io key and never converged, or (b)
//     this repo's engine chart genuinely does not ship a connectivity check
//     at all yet (engine pin older than chart 0.3.0, including every v4
//     repo before this fix). Guessing wrong here used to tell v4 operators
//     to "re-apply bootstrap templates" that do not exist anywhere in their
//     data-only repo (v4-walkfix W1 item 2). ac (may be nil in tests) is
//     asked which one it actually is: if the legacy-named ApplicationSet
//     exists, it IS stale; if ArgoCD says it does not exist, the engine
//     chart is simply missing the feature; on any other error, the
//     ambiguity is left unresolved and the caller's baseline detail stands.
//
// This is a lighter version of doctorCheckConnectivityApp, focused on the
// passive status enrichment case (no full doctor-check machinery).
func detectConnectivityCheckDrift(ctx context.Context, ac connectivityAppSetGetter, clusterName string, secretLabels map[string]string, apps []models.ArgocdApplication) string {
	// Only check if the cluster Secret has the connectivity-check label.
	if !models.HasConnectivityCheckLabel(secretLabels) {
		return ""
	}

	// Check if the expected connectivity-check app exists.
	checkAppName := orchestrator.ConnectivityCheckAppPrefix + clusterName
	checkAppFound := false
	for i := range apps {
		if apps[i].Name == checkAppName {
			checkAppFound = true
			break
		}
	}

	if checkAppFound {
		// App exists → no drift.
		return ""
	}

	// The cluster is labeled but the app is missing. Check if any real addon
	// app is deployed (which would correctly suppress the check app).
	for i := range apps {
		app := &apps[i]
		// Skip system apps (bootstrap root, connectivity-check apps).
		if orchestrator.IsSharkoSystemApp(app.Name) {
			continue
		}
		// Check if this app targets our cluster via name-suffix matching.
		if strings.HasSuffix(app.Name, "-"+clusterName) {
			// Real addon found → check app correctly yielded, no drift.
			return ""
		}
	}

	// Something is wrong: the cluster is labeled, no check app exists, and
	// no real addon has taken over. Ask ArgoCD which of the two causes it
	// actually is instead of guessing.
	if ac == nil {
		// No client to ask (e.g. a unit test exercising the pure logic
		// above) — cannot tell the two causes apart, so say nothing rather
		// than assert one confidently.
		return ""
	}
	_, err := ac.GetApplicationSet(ctx, legacyConnectivityAppSetName)
	switch {
	case err == nil:
		// The legacy-named ApplicationSet genuinely exists — THIS is the
		// stale-selector case.
		return "Connectivity-check ApplicationSet selector is stale (sharko.io → sharko.dev label rename). Re-apply the current bootstrap templates to refresh the selector."
	case argoCDResourceNotFound(err):
		// ArgoCD confirms no such ApplicationSet exists at all — the
		// engine chart running this repo simply does not include the
		// connectivity check yet.
		return "Sharko expected a connectivity-check application for this cluster, but this repo's engine chart does not include the connectivity check yet. Pin sharko-engine.yaml to the current sharko-engine chart version to add it."
	default:
		// Could not confirm either way (network blip, auth issue) — leave
		// the caller's baseline detail alone rather than guess.
		return ""
	}
}

// argoCDResourceNotFound reports whether err is ArgoCD's 404 answer, picked
// by the error's type (argocd.ErrEndpointNotFound), never by its words. Any
// other failure (auth, network, 5xx) falls through to the "could not
// confirm" branch above.
func argoCDResourceNotFound(err error) bool {
	return errors.Is(err, argocd.ErrEndpointNotFound)
}

// applyObsFields fills the Sharko observability fields on cluster from obs.
// obs may be nil (obsStore unavailable); in that case the fields are left
// at their zero values (all omitempty, so they are absent from JSON).
//
// hasHealthyAddon must be the SAME verdict the caller already computed via
// clusterHasHealthyAddon for this cluster (V2-cleanup-85.4's derived-health
// pass) — every call site in clusters.go computes it right above this call
// for DerivedHealthStatus. Before this fix the call below hardcoded `false`,
// which made observations.StatusOperational unreachable from this path: a
// cluster with a genuinely healthy addon could never see its Sharko status
// badge report "Operational", no matter how healthy ArgoCD said it was
// (walk day 4 lock, S4 known quirk).
func applyObsFields(cluster *models.Cluster, obs *observations.Observation, hasHealthyAddon bool) {
	if obs == nil {
		return
	}
	result := observations.ComputeStatus(obs, hasHealthyAddon)
	cluster.SharkoStatus = string(result.Status)
	// Sharko's own last test failed: the cluster is not healthy, whatever an
	// addon that synced earlier says. The reason is in TestErrorCode.
	if result.TestFailing || result.Status == observations.StatusUnreachable {
		cluster.DerivedHealthStatus = derivedHealthFailed
	}
	if !result.LastTestAt.IsZero() {
		cluster.LastTestAt = result.LastTestAt.UTC().Format(time.RFC3339)
	}
	// A failed test with no healthy addon comes back as Status Unreachable
	// with TestFailing false; it must still count as failing, or the page
	// says "Reachable" next to a red badge.
	cluster.TestFailing = result.TestFailing || result.Status == observations.StatusUnreachable
	cluster.TestErrorCode = result.ErrorCode
}
