package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/clusterreconciler"
	"github.com/MoranWeissman/sharko/internal/models"
)

// reconcileFailNotRunning is the 503 a person reads when no cluster-connection
// machinery is wired on this server. Same rule and same voice as
// resyncFailNotRunning in clusters_resync.go — see the note there.
//
// The second sentence is kept because it is the one fact in the old text that
// was about the reader's install rather than about Sharko's internals: on this
// deployment nothing is keeping the ArgoCD addon labels in step with Git.
const reconcileFailNotRunning = "The part of Sharko that manages cluster connections is not running on this server, so it cannot check this cluster's connection. On this deployment nothing is keeping the ArgoCD addon labels in step with Git."

// clusters_reconcile.go — per-cluster reconcile visibility + manual "sync
// now" (V2-cleanup-89.4). Before this, a failed cluster-secret reconcile
// (a vault fetch error, a rejected K8s API call) was visible only in the
// server log — ArgoCD shows a failed apply, Sharko showed nothing. This
// file wires:
//
//  1. applyLastReconcile — projects clusterreconciler.Reconciler's
//     in-memory per-cluster record (reconcile_status.go) onto the cluster
//     read model. Called from the same three read surfaces that already
//     compute TargetPlatform / AddonSecretsReady (handleListClusters,
//     handleGetCluster, handleGetClusterComparison in clusters.go).
//  2. handleReconcileCluster — POST /clusters/{name}/reconcile, a manual
//     "sync now" the UI can call instead of waiting for the reconciler's
//     30s safety-net tick.

// lastReconcileMessage is applyLastReconcile's outcome gate (R2-2). Copies
// the shape connectionSecretCheckError (system_managed_secrets.go) and
// Reconciler.LastError (reconcile_status.go) already use: only a Failed
// record's message is safe to run through clusterreconciler.FailureSentence,
// because only a Failed record's message can carry wrapped error text.
// Succeeded and skipped records are recorded from a fixed, closed set of
// product sentences (verified call site by call site for R2-2 — see the
// story report) — including the empty string a bare "created" success
// leaves — so their message is returned exactly as recorded.
func lastReconcileMessage(rec clusterreconciler.ClusterReconcileRecord) string {
	if rec.Outcome == clusterreconciler.OutcomeFailed {
		return clusterreconciler.FailureSentence(rec.Message)
	}
	return rec.Message
}

// applyLastReconcile sets c.LastReconcile from the reconciler's in-memory
// per-cluster record, if one exists. A no-op when recon is nil (reconciler
// not wired in this deployment mode) or when the reconciler has never
// processed this cluster (fresh startup, or a registration PR that hasn't
// merged yet) — the field is left nil/omitted either way.
//
// V3 G1: also copies the LabelDrift field when present.
func applyLastReconcile(c *models.Cluster, recon *clusterreconciler.Reconciler) {
	if recon == nil {
		return
	}
	rec, ok := recon.LastReconcile(c.Name)
	if !ok {
		return
	}
	lastRec := &models.ClusterLastReconcile{
		Time:    rec.Time.Format(time.RFC3339),
		Outcome: string(rec.Outcome),
		// R2-2: outcome-gated, matching the two callers that already got
		// this right — connectionSecretCheckError
		// (system_managed_secrets.go) and Reconciler.LastError
		// (reconcile_status.go). Only a Failed record's message can carry a
		// wrapped git/K8s error verbatim (several call sites in
		// clusterreconciler build it by appending err.Error() onto a fixed
		// English prefix — see clusterreconciler.FailureSentence's own doc
		// comment), so only Failed is mapped through FailureSentence.
		// Succeeded and skipped records already carry a fixed, safe product
		// sentence (or an empty string) — see the R2-2 call-site audit — so
		// their Message passes through untouched. Before this gate, EVERY
		// outcome was mapped, which replaced a succeeded/skipped record's
		// genuine sentence with FailureSentence's generic default (the
		// product owner's finding, 2026-08-14): a healthy cluster could show
		// "The last check didn't finish. Click Refresh to try again." The
		// raw text is not lost either way: it stays in rec.Message
		// server-side (clusterreconciler still logs it in full), and
		// RawMessage below carries it forward internally too — never
		// returned here as Message.
		Message:          lastReconcileMessage(rec),
		RawMessage:       rec.Message,
		ComparedRevision: rec.ComparedRevision,
		ComparedPath:     rec.ComparedPath,
		AppliedRevision:  rec.AppliedRevision,
		// P2-D D3: the connection engine's fight counter, read straight off
		// the reconciler by cluster name — 0 for every cluster that has
		// never had a fight-detection tick run against it (Sharko-managed
		// clusters included; FightCount is nil-safe and only ever nonzero
		// for a self-managed connection mid-fight).
		FightCount: recon.FightCount(c.Name),
	}
	// V3 G1 — copy drift info if present
	if rec.LabelDrift != nil {
		lastRec.LabelDrift = &models.ClusterLastReconcileLabelDrift{
			Added:   rec.LabelDrift.Added,
			Removed: rec.LabelDrift.Removed,
			Changed: rec.LabelDrift.Changed,
		}
	}
	// ep4 serious 1: a failing EKS token renewal is a connection problem,
	// whatever the last pass said about labels.
	if sentence, failing := recon.TokenRenewalTrouble(c.Name); failing {
		lastRec.Outcome = string(clusterreconciler.OutcomeFailed)
		lastRec.Message = sentence
	}
	c.LastReconcile = lastRec
}

// applyTokenRenewalTrouble stops a cluster whose EKS token renewal is failing
// from showing as "Connected" (ep4 serious 1). ArgoCD keeps reporting the
// connection as fine until the old token actually runs out, so its word is
// not enough here. Called before the connectivity verdict is computed.
//
// It returns true when it changed "Successful" to "Failed", so the cluster
// list can move that cluster from the Connected count to the Failed count
// (ep4 round R, R4: the counts were made before this ran).
func applyTokenRenewalTrouble(c *models.Cluster, recon *clusterreconciler.Reconciler) bool {
	if recon == nil || !recon.TokenRenewalFailing(c.Name) {
		return false
	}
	if c.ConnectionStatus == "Successful" {
		c.ConnectionStatus = "Failed"
		return true
	}
	return false
}

// applyTokenRenewalVerdict is the second half of applyTokenRenewalTrouble.
// It runs AFTER the connectivity verdict and the derived health, because both
// can still come out green from things the status change does not touch: the
// connectivity-check app is Synced and Healthy, or an addon on the cluster is
// healthy. While the renewal is failing, the cluster is a problem everywhere
// on the page (ep4 round R, R4): the check reads failed, with the renewal
// sentence as its detail, and the health pill reads unknown.
func applyTokenRenewalVerdict(c *models.Cluster, recon *clusterreconciler.Reconciler) {
	sentence, failing := recon.TokenRenewalTrouble(c.Name)
	if !failing {
		return
	}
	c.ConnectivityStatus = "check_failed"
	c.ConnectivityDetail = sentence
	c.DerivedHealthStatus = derivedHealthUnknown
}

// applyTokenRenewalProblem tells the cluster page about a failing EKS token
// renewal WITHOUT saying ArgoCD's connection failed (ep4 round S, S2). While
// ArgoCD still reports "Successful", the old token still works: ArgoCD's own
// status and message stay as ArgoCD gave them, so the page never shows
// "Cluster Unreachable — ArgoCD Connection Failed" or "may be stale" for it.
// The renewal sentence goes in its own field instead. When ArgoCD itself
// reports a failure, nothing is added: ArgoCD's report is what counts.
func applyTokenRenewalProblem(resp *models.ClusterComparisonResponse, recon *clusterreconciler.Reconciler) {
	if resp == nil {
		return
	}
	sentence, failing := recon.TokenRenewalTrouble(resp.Cluster.Name)
	if !failing || resp.ArgocdConnectionStatus != "Successful" {
		return
	}
	resp.TokenRenewalProblem = sentence
}

// moveRenewalTroubleInStats moves one cluster from Connected to Failed in the
// list's counts, for a cluster applyTokenRenewalTrouble just changed. The
// counts are made in the service layer, before the change.
func moveRenewalTroubleInStats(stats *models.ClusterHealthStats) {
	if stats == nil || stats.Connected == 0 {
		return
	}
	stats.Connected--
	stats.Failed++
}

// applyManagedSecretFields sets the two fields the "Managed cluster secret"
// panel needs (walk day 4 locks, S1 + S2):
//
//   - ManagedSecretName: the real "namespace/name" of the ArgoCD cluster
//     Secret this cluster's page is about — the same Secret argosecrets and
//     the reconciler manage. A Secret Sharko creates is named c.Name (see
//     argosecrets.Manager.Ensure) and its Namespace is whatever the
//     reconciler is configured to write to. When the live Secret is found, its
//     own name is used, because a Secret ArgoCD named itself does not share
//     the cluster's name. Until it is found, the cluster's name is the guess.
//   - AlreadyManagedBySharko: true when that Secret already carries the
//     app.kubernetes.io/managed-by=sharko label. This mirrors the exact
//     check clusters_takeover.go's preflight uses for its "secret-owner"
//     finding (in.ManagedBy == argosecrets.ManagedByValue) — a cluster
//     already owned by Sharko has nothing left for "Take ownership" to do,
//     so the UI hides that button instead of showing a no-op action.
//
// Both are a no-op when s.clusterRecon is not wired (out-of-cluster, or no
// credentials provider) or the Secret cannot be read — the fields simply
// stay at their zero values (omitted from JSON), which is the safe
// direction: the title falls back to its generic form and the takeover
// button stays visible rather than being hidden on a guess.
func (s *Server) applyManagedSecretFields(ctx context.Context, c *models.Cluster) {
	_, ns, ok := s.k8sClientAndNamespace()
	if ok && ns != "" {
		c.ManagedSecretName = ns + "/" + c.Name
	}
	secret, err := s.getSecretIfPresent(ctx, c.Name)
	if err == nil && secret != nil {
		c.AlreadyManagedBySharko = clusterreconciler.IsManagedBySharko(secret)
		// The Secret found may carry ArgoCD's own Kubernetes name (for
		// example one made with `argocd cluster add`), not the cluster's
		// name. Name the one that was really found.
		if ns != "" && secret.Name != "" {
			c.ManagedSecretName = ns + "/" + secret.Name
		}
	}
}

// handleReconcileCluster godoc
//
// @Summary Check cluster connection secrets against Git
// @Description Runs the cluster-connection check right now instead of waiting for the next automatic one: it reads Git, reads the live ArgoCD cluster secrets, compares them, and records what it found. Nothing is created, changed or deleted.
// @Description This check covers every cluster, not only the one named in the path — see the 202 response message.
// @Description To actually apply what a check found, use POST /clusters/{name}/resync.
// @Description Returns 202 as soon as the check is accepted — the check itself runs asynchronously.
// @Description Poll GET /clusters/{name} and read the updated last_reconcile field once the check completes.
// @Tags clusters
// @Produce json
// @Security BearerAuth
// @Param name path string true "Cluster name"
// @Success 202 {object} map[string]interface{} "Reconcile triggered"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Forbidden — requires operator role or higher"
// @Failure 404 {object} map[string]interface{} "Cluster not found"
// @Failure 503 {object} map[string]interface{} "The part of Sharko that manages cluster connections is not running on this server"
// @Router /clusters/{name}/reconcile [post]
// handleReconcileCluster handles POST /api/v1/clusters/{name}/reconcile.
//
// IMPLEMENTATION NOTE — this is a CHECK, and it covers every cluster.
//
// It fires the reconciler's TriggerCheck() channel (P1-A A2), which runs the
// read-only pass: read git, list the live ArgoCD cluster secrets, compare,
// record. No secret is created, changed or deleted by anything this handler
// starts. That matters because every button in the UI that reaches this
// endpoint is labelled "Refresh" and its help text says it checks — before
// this, it fired the full write pass instead, which created secrets, deleted
// orphans and stamped labels.
//
// Applying what a check found is a different endpoint on purpose:
// POST /clusters/{name}/resync (handleResyncCluster). The 30-second
// safety-net loop and the post-merge trigger still run the WRITE pass —
// that loop is the agent doing continuous reconciliation, and nothing here
// changes it.
//
// The check is not scoped to one cluster: the reconciler always diffs the
// full desired-vs-live set in one pass, and carving out a single-cluster
// code path would duplicate that logic for no real win. The cluster name in
// the path still matters — it is what the 404 check below verifies, and it
// is what the response message names — but the pass covers the rest too,
// and the message says so. The UI polls GET /clusters/{name} afterward and
// reads the updated last_reconcile field once the check completes.
//
// Handler order (V2-cleanup-90.3 / review finding L2): the cheap
// "is a reconciler even wired on this server" 503 check runs FIRST, before
// the Git/ArgoCD round-trips needed for the 404 existence check — no reason
// to pay for two upstream calls just to then discover there is nowhere to
// route the trigger. The 404 check still runs after that gate, so a request
// for an unknown cluster on a server WITH a reconciler wired still gets 404
// rather than a false 202.
//
// name is never empty here: the only route to this handler is
// "POST /clusters/{name}/reconcile" (see router.go), and Go 1.22
// ServeMux path-cleaning redirects "/clusters//reconcile" away from this
// pattern before the handler ever runs — so there is no reachable path that
// reaches this handler with an empty PathValue("name").
func (s *Server) handleReconcileCluster(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "cluster.reconcile") {
		return
	}

	name := r.PathValue("name")

	if s.reconcilerCheckTrigger == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": reconcileFailNotRunning,
		})
		return
	}

	gp, err := s.connSvc.GetActiveGitProvider()
	if err != nil {
		writeServerError(w, http.StatusServiceUnavailable, "get_active_git_provider", err)
		return
	}
	ac, err := s.connSvc.GetActiveArgocdClient()
	if err != nil {
		writeServerError(w, http.StatusServiceUnavailable, "get_active_argocd_client", err)
		return
	}

	detail, err := s.clusterSvc.GetClusterDetail(r.Context(), name, gp, ac)
	if err != nil {
		writeUpstreamError(w, "reconcile_cluster", err)
		return
	}
	if detail == nil {
		writeError(w, http.StatusNotFound, "cluster not found")
		return
	}

	s.reconcilerCheckTrigger()

	// P3-F1: the entry states the REAL blast radius. This endpoint takes one
	// cluster name in its path but the check it starts covers every cluster
	// (see the note above), and the old detail line — "read-only check of
	// every cluster's connection secret" — left a reader with no idea
	// whether "every" meant 3 clusters or 300. clusterCheckBlastRadius
	// counts what the reconciler actually holds records for, and says
	// nothing numeric when it cannot count.
	audit.Enrich(r.Context(), audit.Fields{
		Event:    "cluster_connection_secret_check_triggered",
		Resource: fmt.Sprintf("cluster:%s", name),
		Detail:   clusterCheckBlastRadius(s.clusterRecon.KnownClusterCount()),
	})

	writeJSON(w, http.StatusAccepted, map[string]string{
		"status":  "accepted",
		"message": fmt.Sprintf("checking every cluster's connection secret now, %q included — nothing is written", name),
	})
}
