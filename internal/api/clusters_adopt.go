package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/lifecycleevents"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/remoteclient"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// handleAdoptClusters godoc
//
// @Summary Adopt existing ArgoCD clusters
// @Description Adopts one or more existing ArgoCD clusters under Sharko management.
// @Description Phase 1 verifies connectivity per cluster, Phase 2 creates GitOps config via PR.
// @Description On a v4 repo, phase 1 is replaced per cluster by the same takeover preflight the brownfield-takeover door runs: a cluster the preflight blocks fails with the preflight's summary as its error (the batch continues with the rest); a cluster it only warns about proceeds, and the warnings are listed on that cluster's result. The write is the same two v4 files a takeover writes (managed-clusters.yaml plus an empty cluster-addons/{name}.yaml), followed by the ArgoCD connection ownership swap and the adopted annotation once the pull request merges — no separate confirmation step beyond dry_run.
// @Description Every cluster result lists `blockers` (each reason it cannot be adopted yet, as {id, message}) and `warnings` (each thing to read first, as {id, message, title, what_it_means, what_to_do, application_sets, applications}). A real adopt (not dry_run) goes ahead only when the id of every warning on every cluster in the request is in `acknowledged_findings`; otherwise it answers 409 with code `unacknowledged_findings`, the missing ids, and the warnings per cluster, and writes nothing. One id covers that warning on every cluster in the request.
// @Description CLIENTS MUST INSPECT THE RESPONSE BODY. HTTP 200 does NOT mean every cluster was adopted: an adoption in which every single cluster failed also answers 200, and so does one in which every cluster stopped part-way. Read `outcome` — `completed`, `partly_completed` and `failed` — and treat anything other than `completed == total` as work that did not finish. A `partly_completed` cluster was NOT rolled back, so real changes may already be in Git and on the cluster.
// @Tags clusters
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body orchestrator.AdoptClustersRequest true "Adoption request"
// @Success 200 {object} orchestrator.AdoptClustersResult "Adoption processed. Read outcome/results — 200 does NOT mean every cluster was adopted."
// @Success 207 {object} orchestrator.AdoptClustersResult "Some clusters were adopted and some failed outright. Read outcome/results."
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Failure 502 {object} map[string]interface{} "Gateway error"
// @Failure 409 {object} adoptNeedsAcknowledgementResponse "A warning was not acknowledged (code unacknowledged_findings, nothing was written), or the repo carries both the old and the new layout (code repo_layout)"
// @Router /clusters/adopt [post]
func (s *Server) handleAdoptClusters(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "cluster.adopt") {
		return
	}
	// A v3 repo must migrate first (Story 5.1).
	if s.refuseV3WriteOnActiveRepo(r.Context(), w) {
		return
	}

	// Validate body BEFORE any upstream call.
	var req orchestrator.AdoptClustersRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}
	if len(req.Clusters) == 0 {
		writeError(w, http.StatusBadRequest, "at least one cluster name is required")
		return
	}

	// The orchestrator form of the client: the same client in production,
	// and the one tests can swap for a fake.
	ac, err := s.connSvc.GetActiveOrchestratorArgocdClient()
	if err != nil {
		writeNoActiveArgocdConnection(w, r)
		return
	}

	// The steps of an adopt belong together; closing the tab must not cut them
	// in two (walk 9, finding 1).
	opCtx, cancelOp := detachedWriteContext(r.Context())
	defer cancelOp()
	// Credited to the person like every other Git change (F8): their own
	// token when they saved one, else the service token plus a
	// Co-authored-by trailer.
	opCtx, git, _, err := s.GitProviderForTier(opCtx, r, audit.Tier1)
	if err != nil {
		writeNoActiveGitConnection(w, r)
		return
	}

	orch := orchestrator.New(&s.gitMu, s.credProvider(), ac, git, s.gitopsConfig(), s.repoPaths, nil)
	s.attachPRTracker(orch)
	orch.SetSecretManagement(s.addonSecretDefs, s.secretFetcher, remoteclient.NewClientFromKubeconfig)
	if len(s.defaultAddons) > 0 {
		orch.SetDefaultAddons(s.defaultAddons)
	}
	if s.argoSecretManager != nil {
		roleARN := ""
		if s.addonSecretCfg() != nil {
			roleARN = s.addonSecretCfg().RoleARN
		}
		orch.SetArgoSecretManager(&argoManagerAdapter{mgr: s.argoSecretManager}, roleARN)
	}
	// On a v4 repo, AdoptClusters runs the takeover preflight per cluster,
	// which reads the ApplicationSets — same wiring migration.go uses for
	// the runtime handoff. nil is a valid, commonly-hit state (out-of-cluster
	// / no ApplicationSet access); the preflight then reports "could not
	// check" instead of claiming they are fine.
	orch.SetApplicationSetManager(s.appSetManager)

	result, err := orch.AdoptClusters(opCtx, req)
	var needsAck *orchestrator.AdoptNeedsAcknowledgementError
	if errors.As(err, &needsAck) {
		// Nothing was written. Same answer take over gives for a warning
		// that was not acknowledged: 409, with the warnings to read.
		audit.Enrich(r.Context(), audit.Fields{
			Event:    lifecycleevents.ClusterAdopted,
			Resource: adoptAuditResource(&orchestrator.AdoptClustersResult{Results: needsAck.Results}),
			Result:   "failure",
			Changes:  audit.ChangesNone,
		})
		writeJSON(w, http.StatusConflict, adoptNeedsAcknowledgementBody(needsAck))
		return
	}
	if err != nil {
		// A v4 repo is now a supported adopt door (v4-coherence-closure lane
		// D) — this stays only as a defensive mapping, matching the coded
		// shape the rest of the repo-layout family uses (CodeRepoLayout,
		// catalog_org.go).
		if orchestrator.IsV4RepoUnsupported(err) {
			writeCodedError(w, http.StatusConflict, CodeRepoLayout, err.Error(), nil)
			return
		}
		writeStepFailure(w, r, http.StatusBadGateway, "adopt_clusters", orchestratorFailureSentence(err), err)
		return
	}

	// An open take over pull request stopped every cluster: answer 409
	// other_pr_open, the same answer take over gives for an open adopt
	// pull request (EP3 dry run round S, S5).
	if other := adoptOtherPROpen(result); other != nil {
		audit.Enrich(r.Context(), audit.Fields{
			Event:    lifecycleevents.ClusterAdopted,
			Resource: "cluster:" + other.Cluster,
			Result:   "failure",
			Changes:  audit.ChangesNone,
		})
		writeOtherPROpen(w, other)
		return
	}

	// Trigger canonical reconciler after adoption.
	if !req.DryRun && s.clusterRecon != nil {
		s.clusterRecon.Trigger()
	}

	// The accurate counts go out in the body. AdoptClusters fills them in
	// already; recounting here means the wire is right even if a future
	// path builds a result some other way.
	result.Summarize()

	auditResult, changes := adoptAuditOutcome(result, req.DryRun)
	audit.Enrich(r.Context(), audit.Fields{
		Event:    lifecycleevents.ClusterAdopted,
		Resource: adoptAuditResource(result),
		Result:   auditResult,
		Changes:  changes,
	})

	writeJSON(w, adoptHTTPStatus(result), result)
}

// adoptOtherPROpen returns the open pull request of the other kind when it
// is what stopped every cluster in the request, else nil.
func adoptOtherPROpen(result *orchestrator.AdoptClustersResult) *orchestrator.OtherJoinPRError {
	if result == nil || len(result.Results) == 0 {
		return nil
	}
	for _, cr := range result.Results {
		if cr.OtherPR == nil {
			return nil
		}
	}
	return result.Results[0].OtherPR
}

// adoptAuditOutcome says what the adoption really did, for the audit trail.
//
// RULING (f), C8 fixed one half of this: the audit result stopped being
// derived from the HTTP status, so an adoption where EVERY cluster failed no
// longer reads as "Cluster adopted · success".
//
// R2-8 fixes the other half, which is worse, because it claims success rather
// than failure. A cluster that comes back "partial" had its pull request
// opened or merged and its ArgoCD connection half swapped, and nothing was
// rolled back — but the fold that decided the audit line only ever asked "did
// this one fail?", so every partial landed on the success side. An adoption
// where EVERY cluster stopped halfway was written into the audit trail as
// "Cluster adopted · success · changes applied": full completion claimed for
// work that did not complete. False success is the direction that hides a
// problem, and the audit trail is the thing an operator opens to find out
// what happened.
//
// The rule is shared with batch registration — see fanoutAuditOutcome.
//
// A dry run is the one override. It plans and writes nothing, so whatever the
// per-cluster answers are, no change was applied and none was going to be:
// the change answer is not_applicable. Before this, a dry run was recorded as
// "Cluster adopted · success · changes applied" — a preview claiming a write.
//
// The HTTP status is NOT decided here and is deliberately unchanged — see
// adoptHTTPStatus.
func adoptAuditOutcome(result *orchestrator.AdoptClustersResult, dryRun bool) (string, audit.ChangeResult) {
	// Summarize recounts from the per-cluster answers, so the audit trail
	// and the counts that go out in the response body are the same count —
	// made once, by fanout.Count, and read by both.
	outcome, changes := fanoutAuditOutcome(fanoutCountsFrom(result.Summarize()))
	if dryRun {
		return outcome, audit.ChangesNotApplicable
	}
	return outcome, changes
}

// adoptAuditResource names what the audit entry is about: the clusters the
// adoption actually touched. A partial counts as touched — its pull request
// exists — which is why it is named here and why the outcome above must say
// "partial" rather than "success".
func adoptAuditResource(result *orchestrator.AdoptClustersResult) string {
	touched := []string{}
	for _, cr := range result.Results {
		if cr.Status == "success" || cr.Status == "partial" {
			touched = append(touched, cr.Name)
		}
	}
	switch len(touched) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("cluster:%s", touched[0])
	default:
		return fmt.Sprintf("clusters:%d", len(touched))
	}
}

// adoptHTTPStatus is the response code for an adoption.
//
// POST /api/v1/clusters/adopt is a stable endpoint, so this is EXACTLY what
// it has always been: 207 only when at least one cluster failed AND at least
// one did not. Everything else — including an adoption where every cluster
// failed, and one where every cluster came back partial — answers 200.
//
// That is inconsistent with batch registration, which answers 207 for any
// cluster that did not fully succeed. The inconsistency is real and is an
// open product-owner question; changing it is a major version bump and was
// NOT this story's to make. R2-8 corrected the audit trail and nothing else.
func adoptHTTPStatus(result *orchestrator.AdoptClustersResult) int {
	hasFailure := false
	hasSuccess := false
	for _, cr := range result.Results {
		if cr.Status == "failed" {
			hasFailure = true
		} else {
			hasSuccess = true
		}
	}
	if hasFailure && hasSuccess {
		return http.StatusMultiStatus
	}
	return http.StatusOK
}

// handleUnadoptCluster godoc
//
// @Summary Un-adopt a cluster
// @Description Reverses adoption of a cluster — removes Sharko management but keeps the ArgoCD secret.
// @Description The cluster must have been adopted (has sharko.dev/adopted annotation).
// @Description On a v4 repo, the pull request removes the cluster from managed-clusters.yaml and deletes cluster-addons/{name}.yaml plus every Helm values file under values/clusters/{name}/ — everything this cluster owns in the repo.
// @Tags clusters
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param name path string true "Cluster name"
// @Param body body orchestrator.UnadoptClusterRequest true "Unadopt request (requires yes: true)"
// @Success 200 {object} orchestrator.UnadoptClusterResult "Cluster unadopted"
// @Success 207 {object} orchestrator.UnadoptClusterResult "Did not fully finish: some steps ran and one failed. Read error and message"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Failure 404 {object} map[string]interface{} "Sharko cannot find a cluster with this name in ArgoCD"
// @Failure 409 {object} unadoptFailedResponse "Cluster was not adopted, the repo carries both the old and the new layout (code repo_layout), or another removal of this cluster still waits in its pull request (code other_removal_waiting, nothing was changed)"
// @Failure 502 {object} unadoptFailedResponse "The un-adopt did not happen: Git or the mark on the ArgoCD connection failed. Nothing was changed. Read error and detail"
// @Router /clusters/{name}/unadopt [post]
func (s *Server) handleUnadoptCluster(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "cluster.unadopt") {
		return
	}
	// A v3 repo must migrate first (Story 5.1).
	if s.refuseV3WriteOnActiveRepo(r.Context(), w) {
		return
	}

	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "cluster name is required")
		return
	}

	// Decode + validate body BEFORE upstream call.
	var req orchestrator.UnadoptClusterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}

	// Require confirmation unless dry-run.
	if !req.DryRun && !req.Yes {
		writeError(w, http.StatusBadRequest, "confirmation required: set yes: true in request body")
		return
	}

	opCtx, cancelOp := detachedWriteContext(r.Context())
	defer cancelOp()
	// Credited to the person like every other Git change (F8).
	opCtx, git, _, err := s.GitProviderForTier(opCtx, r, audit.Tier1)
	if err != nil {
		writeNoActiveGitConnection(w, r)
		return
	}

	ac, err := s.connSvc.GetActiveArgocdClient()
	if err != nil {
		writeNoActiveArgocdConnection(w, r)
		return
	}

	orch := orchestrator.New(&s.gitMu, s.credProvider(), ac, git, s.gitopsConfig(), s.repoPaths, nil)
	s.attachPRTracker(orch)
	orch.SetSecretManagement(s.addonSecretDefs, s.secretFetcher, remoteclient.NewClientFromKubeconfig)
	if s.argoSecretManager != nil {
		roleARN := ""
		if s.addonSecretCfg() != nil {
			roleARN = s.addonSecretCfg().RoleARN
		}
		orch.SetArgoSecretManager(&argoManagerAdapter{mgr: s.argoSecretManager}, roleARN)
	}

	result, err := orch.UnadoptCluster(opCtx, name, req)
	if err != nil {
		// A v4 repo is now a supported unadopt door (v4-coherence-closure
		// lane D) — kept as a defensive mapping, coded shape like the rest
		// of the repo-layout family.
		if orchestrator.IsV4RepoUnsupported(err) {
			writeCodedError(w, http.StatusConflict, CodeRepoLayout, err.Error(), nil)
			return
		}
		// A name that matches no ArgoCD connection is the person's typo, not a
		// failing upstream, and the answer must not show the namespace and
		// Secret lookup behind it (walk 9, finding 5; walk 8, L05).
		if apierrors.IsNotFound(err) {
			writeError(w, http.StatusNotFound, UnadoptUnknownClusterMessage(name))
			return
		}
		// A cluster Sharko did not adopt: picked by the error's type, not
		// its words. The text is Sharko's own sentence.
		if errors.Is(err, orchestrator.ErrClusterNotAdopted) {
			msg, _ := orchestrator.OwnWords(err)
			writeError(w, http.StatusConflict, msg)
			return
		}
		// Sharko stopped before it changed anything: a Git read, or the read
		// of the adopted mark on the connection, failed. The answer is
		// Sharko's own sentence plus only the cause shapeError knows is safe;
		// the error itself goes to the server log with the request id. Before,
		// the answer was err.Error(), which carried the Git host's or
		// Kubernetes' own words (MF-LAST 3).
		logging.LoggerFromContext(r.Context()).Error("un-adopt: Sharko stopped before changing anything",
			"cluster", name, "error", err)
		writeErrorWithCause(w, http.StatusBadGateway, UnadoptStoppedMessage(name, err), err)
		return
	}

	// The audit line is written once the outcome is known (PRE-CL-3). A
	// preview changes nothing and has its own event, like the other
	// cluster previews (LO-34). Before, every run was written as
	// "cluster_unadopted" first, so a preview read as a real un-adopt.
	if req.DryRun {
		enrichClusterDryRun(r.Context(), clusterUnadoptCheckedEvent, name, "checked un-adopting this cluster without changing anything")
		writeJSON(w, http.StatusOK, result)
		return
	}

	// Trigger canonical reconciler.
	if s.clusterRecon != nil {
		s.clusterRecon.Trigger()
	}

	// An un-adopt that did not happen is not a 200 (LO-91): a script that
	// reads only the status code took it as done. Its audit line says that
	// nothing changed; the failure itself comes from the status code.
	if result.Status == "failed" {
		audit.Enrich(r.Context(), audit.Fields{
			Event:    "cluster_unadopted",
			Resource: fmt.Sprintf("cluster:%s", name),
			Changes:  audit.ChangesNone,
		})
		writeUnadoptFailed(w, result)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "cluster_unadopted",
		Resource: fmt.Sprintf("cluster:%s", name),
	})

	status := http.StatusOK
	if result.Status == "partial" {
		status = http.StatusMultiStatus
	}
	writeJSON(w, status, result)
}

// unadoptFailedResponse is the body of an un-adopt that did not happen. It
// keeps every result field; "error" is the plain sentence the CLI and the
// UI show, and "detail" says which step failed and what kind of failure it
// was, in Sharko's own words (LO L3: never the Git host's or Kubernetes'
// own words; those are in the server log).
type unadoptFailedResponse struct {
	Error   string `json:"error"`
	Code    string `json:"code,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
	// RequestID is the id the server log carries for this call, handed over
	// on the 502 so "look in the server log" can be followed (SERVER-1).
	RequestID string `json:"request_id,omitempty"`
}

// unadoptFailedHTTPStatus is 409 when another removal or un-adopt of the
// same cluster still waits in its pull request, and 502 when Git or the
// mark on the ArgoCD connection failed.
func unadoptFailedHTTPStatus(result *orchestrator.UnadoptClusterResult) int {
	if result.Code == orchestrator.UnadoptCodeOtherRemovalWaiting {
		return http.StatusConflict
	}
	return http.StatusBadGateway
}

func writeUnadoptFailed(w http.ResponseWriter, result *orchestrator.UnadoptClusterResult) {
	msg := result.Message
	if msg == "" {
		msg = result.Error
	}
	writeJSON(w, unadoptFailedHTTPStatus(result), unadoptFailedResponse{
		Error:     msg,
		Code:      result.Code,
		Detail:    result.Error,
		Name:      result.Name,
		Status:    result.Status,
		Message:   result.Message,
		RequestID: requestIDFor(w, unadoptFailedHTTPStatus(result)),
	})
}

// UnadoptUnknownClusterMessage is the answer for an un-adopt of a cluster
// Sharko cannot find. Exported so tests pin it by exact text.
func UnadoptUnknownClusterMessage(name string) string {
	return fmt.Sprintf("Sharko cannot find a cluster called %q in ArgoCD, so there is nothing to un-adopt. Nothing was changed. Check the name with: sharko list-clusters", name)
}

// Answers for an un-adopt that stopped before it changed anything (MF-LAST
// 3). The sentence is picked by the step that failed, never by the error's
// words. Tests pin them by exact text.
const (
	unadoptStoppedConnectionFmt = "Sharko did not un-adopt cluster %s, because it could not read the cluster's ArgoCD connection to check that Sharko adopted it. Nothing was changed. The server log for this request id has more detail."
	unadoptStoppedGitFmt        = "Sharko did not un-adopt cluster %s, because it could not read the cluster's files in Git or work out what to remove from them. Nothing was changed. The server log for this request id has more detail."
	unadoptStoppedAmbiguousFmt  = "Sharko did not un-adopt cluster %s. Nothing was changed. %s"
)

// UnadoptStoppedMessage picks the answer for an un-adopt that stopped before
// it changed anything. Such a stop is a failed read of the cluster's ArgoCD
// connection (the orchestrator marks that step, whatever kind of error it
// was: a Kubernetes status, a refused connection, a client timeout, or two
// connections with the same name), or a failed read of Git.
func UnadoptStoppedMessage(name string, err error) string {
	if sentence, ok := orchestrator.ConnectionAmbiguousSentence(err); ok {
		return fmt.Sprintf(unadoptStoppedAmbiguousFmt, name, sentence)
	}
	if orchestrator.IsConnectionReadFailed(err) {
		return fmt.Sprintf(unadoptStoppedConnectionFmt, name)
	}
	return fmt.Sprintf(unadoptStoppedGitFmt, name)
}

// adoptNeedsAcknowledgementResponse is the 409 body when a real adopt found
// a warning that was not acknowledged. Nothing was written.
type adoptNeedsAcknowledgementResponse struct {
	Error string `json:"error"`
	Code  string `json:"code"`
	// UnacknowledgedFindings is every warning id that still needs to be
	// acknowledged, sorted.
	UnacknowledgedFindings []string `json:"unacknowledged_findings"`
	// Warnings is every warning across the clusters, each id once.
	Warnings []orchestrator.AdoptWarning `json:"warnings"`
	// Results lists, for each cluster with a warning, its warnings.
	Results []orchestrator.AdoptClusterResult `json:"results"`
}

func adoptNeedsAcknowledgementBody(e *orchestrator.AdoptNeedsAcknowledgementError) adoptNeedsAcknowledgementResponse {
	seen := map[string]struct{}{}
	warnings := []orchestrator.AdoptWarning{}
	for _, r := range e.Results {
		for _, w := range r.Warnings {
			if _, ok := seen[w.ID]; ok {
				continue
			}
			seen[w.ID] = struct{}{}
			warnings = append(warnings, w)
		}
	}
	return adoptNeedsAcknowledgementResponse{
		Error:                  e.Error(),
		Code:                   orchestrator.CodeUnacknowledgedFindings,
		UnacknowledgedFindings: e.Missing,
		Warnings:               warnings,
		Results:                e.Results,
	}
}

// joinWriteTimeout is how long an adopt, un-adopt or take over may run after
// the person who asked has gone. It is far longer than any of them takes (a
// Git write, a pull request, a mark), and short enough that a stuck Git host
// cannot hold the work for ever.
const joinWriteTimeout = 2 * time.Minute

// detachedWriteContext returns a context that keeps everything the request
// carries (who asked, the audit slot, the logger) but is NOT cancelled when
// the person closes the tab or reloads the page.
//
// Adopt, un-adopt and take over are made of several steps that only make
// sense together: open the pull request, put the waiting mark on the
// connection, record the pull request so the merge finishes the job. When the
// request context was used for all of them, closing the browser during the
// few seconds the page says "Adopting..." cut the steps in two. The pull
// request was opened, but the mark and the record were refused with
// "context canceled", so nothing ever finished it (walk 9, finding 1). With
// this context the steps run to the end whether or not anyone is still
// watching. The audit entry is written from the same request, so the log
// stays honest.
func detachedWriteContext(parent context.Context) (context.Context, context.CancelFunc) {
	return detachedWriteContextWithin(parent, joinWriteTimeout)
}

// migrationWriteTimeout is how long the v3 to v4 repo migration may run after
// the person who asked has gone. It reads and rewrites every configuration
// file in the repo, so on a large repo it can take longer than the two
// minutes the other writes get. Before SERVER-7 it had no limit at all.
const migrationWriteTimeout = 10 * time.Minute

// detachedWriteContextWithin is detachedWriteContext with its own time limit,
// for the one write that can take longer than joinWriteTimeout.
func detachedWriteContextWithin(parent context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(parent), limit)
}
