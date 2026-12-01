package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/MoranWeissman/sharko/internal/argocd"
	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/gitops"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/metrics"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/providers"
	"github.com/MoranWeissman/sharko/internal/remoteclient"
)

// validClusterNameRe compiles the ONE shared name pattern
// (models.ResourceNamePattern) rather than re-declaring the literal, so the
// v3 register/batch edge, the v4 addon-ops edge, the orchestrator's path
// builders, and the generated JSON Schema can never drift apart.
var validClusterNameRe = regexp.MustCompile(models.ResourceNamePattern)

// handleRegisterCluster godoc
//
// @Summary Register cluster
// @Description Registers a new cluster in ArgoCD and creates its GitOps configuration.
// @Description Pass "dry_run": true to preview what would happen without making changes.
// @Description Provider may be "eks" (default; uses configured secrets provider) or
// @Description "kubeconfig" (caller supplies kubeconfig YAML inline via the
// @Description "kubeconfig" field — a bearer token or an inline client certificate).
// @Description Optionally set "creds_source" to state explicitly where credentials come
// @Description from: "inline-kubeconfig", "secret-kubeconfig", or "eks-token". When omitted
// @Description it is derived: provider "kubeconfig" → inline; a pasted "kubeconfig" with no
// @Description provider → inline (the paste is authoritative — it is never silently ignored
// @Description in favour of a backend lookup); anything else → backend. When set it wins
// @Description over "provider". The effective source is recorded on the cluster's
// @Description managed-clusters.yaml entry as "credsSource" and later credential fetches
// @Description (test/diagnose/secrets/addon operations) route by it, so inline-registered
// @Description clusters keep working when a secrets-backend connection is configured.
// @Description Optionally set "role_arn" (eks-token creds source only) to record the
// @Description per-cluster IAM role Sharko assumes when minting EKS tokens for this
// @Description cluster — the discovery flow passes the cross-account role that found
// @Description the cluster so token minting keeps using the same identity. Precedence
// @Description at token-mint time: the structured SM secret's own roleArn, then this
// @Description per-cluster role_arn, then the connection-level provider default.
// @Description Optionally set "connection_managed_by" to declare who owns the ArgoCD
// @Description cluster secret: "sharko" (default — Sharko writes and rotates it) or
// @Description "user" (self-managed — you create the secret by hand; Sharko never writes
// @Description it and only syncs addon labels onto it). Credentials are OPTIONAL at
// @Description registration for every connection mode (V2-cleanup-88.3 — lazy credentials):
// @Description when supplied, connectivity verification still runs; when absent (no
// @Description kubeconfig, no secret_path, no working secrets-provider lookup), it is
// @Description skipped and the cluster registers as connection-only. Sharko only asks
// @Description for credentials later, when a secret-bearing addon is enabled on the cluster.
// @Tags clusters
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body orchestrator.RegisterClusterRequest true "Cluster registration request (supports dry_run + kubeconfig fields)"
// @Success 200 {object} map[string]interface{} "Dry-run preview"
// @Success 201 {object} map[string]interface{} "Cluster registered"
// @Success 207 {object} map[string]interface{} "Did not fully finish: some steps ran and one failed. Read failed_step, error and message"
// @Failure 400 {object} map[string]interface{} "Bad request, including a cluster address with a user name, password, query or fragment in it, and a pasted or stored kubeconfig Sharko cannot use (it points at a file, runs a program, or has no token or inline client certificate)"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 409 {object} map[string]interface{} "Cluster already exists, or its ArgoCD connection is owned by another tool — stop that tool and use the takeover flow instead"
// @Failure 502 {object} map[string]interface{} "Gateway error"
// @Router /clusters [post]
// handleRegisterCluster handles POST /api/v1/clusters — register a new cluster.
func (s *Server) handleRegisterCluster(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "cluster.register") {
		return
	}

	// V2-3 SLO surface: cluster_registration. End-to-end timing only
	// for PR 1; per-phase wiring deferred to V2-3.x. Status code is
	// captured via the responseStatusRecorder below.
	start := time.Now()
	rec := &statusRecorder{ResponseWriter: w, statusCode: http.StatusOK}
	w = rec
	defer func() {
		code := strconv.Itoa(rec.statusCode)
		metrics.Observe(metrics.PathClusterRegistration, "total", time.Since(start).Seconds(), logging.RequestID(r.Context()))
		metrics.IncTotal(metrics.PathClusterRegistration, code)
		if rec.statusCode >= 400 {
			metrics.IncError(metrics.PathClusterRegistration, code)
		}
	}()

	// A v3 repo must migrate first (Story 5.1) — registering here would
	// write more of the old format for the migration to convert.
	if s.refuseV3WriteOnActiveRepo(r.Context(), w) {
		return
	}

	// Decode + validate request body BEFORE any upstream call so that
	// an empty body doesn't burn external API quota or return a
	// confusing upstream-error message.
	var req orchestrator.RegisterClusterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "cluster name is required")
		return
	}
	if !validClusterNameRe.MatchString(req.Name) {
		writeError(w, http.StatusBadRequest, "invalid cluster name: must be alphanumeric with hyphens, starting with alphanumeric")
		return
	}

	// Provider-scoped field validation.
	//
	// The two registration paths use disjoint sets of request fields and
	// must reject cross-provider field bleed (a kubeconfig request that
	// also fills in role_arn is almost certainly a UI bug; an EKS request
	// that pastes a kubeconfig wants the kubeconfig path). Catching this
	// at the handler edge keeps the orchestrator branch logic
	// straightforward and gives the caller a clear, field-specific 400.
	//
	// creds-reframe-1: the edge checks now key on the EFFECTIVE creds
	// source, not on Provider alone. When creds_source is set it wins over
	// Provider (it is the new honest axis); when it is absent the source is
	// derived from Provider so existing requests behave exactly as before.
	// An unknown creds_source value is a caller error → 400 (the orchestrator
	// validates it too, but rejecting here avoids a wasted upstream call).
	effectiveSource, srcErr := orchestrator.ResolveCredsSource(req)
	if srcErr != nil {
		writeError(w, http.StatusBadRequest, srcErr.Error())
		return
	}

	// Connection-ownership mode (V2-cleanup-57.2). An unknown value is a
	// caller error; a typo must NOT silently fall back to Sharko-managed
	// (that would take over a connection the caller explicitly tried to
	// keep).
	if req.ConnectionManagedBy != "" &&
		req.ConnectionManagedBy != models.ConnectionManagedBySharko &&
		req.ConnectionManagedBy != models.ConnectionManagedByUser {
		writeError(w, http.StatusBadRequest, fmt.Sprintf(
			"unknown connection_managed_by %q (want %q or %q)",
			req.ConnectionManagedBy, models.ConnectionManagedBySharko, models.ConnectionManagedByUser))
		return
	}

	// Credentials are OPTIONAL at registration, for EVERY connection mode
	// (V2-cleanup-88.3 — lazy credentials). Sharko's only ongoing need for
	// its own spoke-cluster credentials is pushing addon secrets, and that
	// need does not exist until an addon that declares a `secrets:` block
	// is actually enabled — see EnableAddon's pre-flight gate. Registering
	// a cluster is a Git + ArgoCD-connection concern, not a credentials
	// concern, so neither an absent inline kubeconfig nor a missing/failed
	// secrets-provider lookup blocks registration here; the orchestrator
	// degrades to a connection-only registration and records the skip.
	if effectiveSource == orchestrator.CredsSourceInlineKubeconfig {
		if req.SecretPath != "" {
			writeError(w, http.StatusBadRequest, "field \"secret_path\" is not valid for an inline-kubeconfig registration")
			return
		}
		if req.Region != "" {
			writeError(w, http.StatusBadRequest, "field \"region\" is not valid for an inline-kubeconfig registration")
			return
		}
		if req.RoleARN != "" {
			writeError(w, http.StatusBadRequest, "field \"role_arn\" is not valid for an inline-kubeconfig registration")
			return
		}
	} else {
		// Backend (secret) source: secret-kubeconfig / eks-token.
		if req.Kubeconfig != "" {
			writeError(w, http.StatusBadRequest, "field \"kubeconfig\" is only valid for an inline-kubeconfig registration")
			return
		}
	}

	ac, err := s.connSvc.GetActiveArgocdClient()
	if err != nil {
		writeNoActiveArgocdConnection(w, r)
		return
	}

	// Tier 1: operational action — service token + co-author trailer.
	// The steps belong together; closing the tab must not cut them in two
	// (LO-87, same as adopt and take over).
	opCtx, cancelOp := detachedWriteContext(r.Context())
	defer cancelOp()
	ctx, git, _, err := s.GitProviderForTier(opCtx, r, audit.Tier1)
	if err != nil {
		writeNoActiveGitConnection(w, r)
		return
	}

	orch := orchestrator.New(&s.gitMu, s.credProvider(), ac, git, s.gitopsConfig(), s.repoPaths, nil)
	s.attachPRTracker(orch)
	orch.SetSecretManagement(s.addonSecretDefs, s.secretFetcher, remoteclient.NewClientFromKubeconfig)
	orch.SetAllowInlineCredentialsFn(s.settingsStore.IsInlineCredentialsAllowed)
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
	result, err := orch.RegisterCluster(ctx, req)
	if err != nil {
		// Admin kill switch for inline credential paste (V2-cleanup-89.6):
		// allow_inline_credentials is false and this request actually
		// supplied inline kubeconfig bytes. Admin-policy rejection → 403.
		if orchestrator.IsInlineCredentialsDisabled(err) {
			writeError(w, http.StatusForbidden, err.Error())
			return
		}
		// Invalid creds_source (creds-reframe-1): unknown value, or an
		// inline source with no kubeconfig. Caller error → 400.
		if orchestrator.IsInvalidCredsSource(err) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		// Invalid connection_managed_by (V2-cleanup-57.2). The edge check
		// above already catches this; the orchestrator validates too so
		// non-HTTP callers get the same contract. Caller error → 400.
		if orchestrator.IsInvalidConnectionMode(err) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		// A cluster address with a user name, password, query or fragment
		// in it (LO-9 R11). Caller error → 400. The sentence never holds
		// those parts.
		if orchestrator.IsClusterServerAddressRefused(err) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		// A kubeconfig, pasted or stored, that points at a file or runs a
		// program, or that has no usable sign-in in it. Caller error → 400.
		// Every error that wraps ErrUnsupportedKubeconfigAuth carries
		// Sharko's own fixed sentence, never the kubeconfig's contents.
		if errors.Is(err, providers.ErrUnsupportedKubeconfigAuth) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		// Referential-integrity rejection (V2-cleanup-22): one or more
		// requested addons are not in the catalog. Caller error → 422 with
		// the orchestrator's message listing the bad name(s).
		if orchestrator.IsAddonNotInCatalog(err) {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		// Ownership guard (secret-ownership hardening): the cluster's ArgoCD
		// connection Secret already exists and belongs to another tool.
		// Conflict with existing state → 409; the message says who owns it
		// and points at the takeover flow.
		if orchestrator.IsConnectionOwnedByAnotherTool(err) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		// credsafe.Sentence, never err.Error(): a Git or ArgoCD error that
		// wraps an error from a credentials backend would carry the backend's
		// words out in this answer (PRE-SV-2).
		writeStepFailure(w, r, http.StatusBadGateway, "register_cluster", orchestratorFailureSentence(err), err)
		return
	}

	// Dry-run: return preview without side effects. A dry run that stopped
	// part-way (it could not read the cluster registry) answers 207, the
	// same as the real registration does for the same failure (LO-7 R5).
	if req.DryRun {
		dryStatus := http.StatusOK
		if result.Status == "partial" {
			dryStatus = http.StatusMultiStatus
		}
		enrichClusterDryRun(ctx, clusterRegisterCheckedEvent, req.Name, "checked registering this cluster without changing anything")
		writeJSON(w, dryStatus, result)
		return
	}

	if s.clusterRecon != nil {
		s.clusterRecon.Trigger()
	}

	// Record verification observation if Stage1 ran.
	if result.Verification != nil && s.obsStore != nil {
		if err := s.obsStore.RecordTestResult(ctx, req.Name, *result.Verification); err != nil {
			slog.Error("failed to record verification observation during registration",
				"request_id", logging.RequestID(ctx),
				"cluster", req.Name, "error", err)
		}
	}

	status := http.StatusCreated
	if result.Status == "partial" {
		status = http.StatusMultiStatus
	}

	// Distinct audit event for the inline-kubeconfig registration path so
	// audit history can tell backend (EKS-via-AWS-SM / secret-kubeconfig)
	// registrations from inline-kubeconfig ones without parsing the
	// resource string. Keys on the effective creds source so an explicit
	// creds_source is honored even when Provider is left blank.
	auditEvent := "cluster_registered"
	if effectiveSource == orchestrator.CredsSourceInlineKubeconfig {
		auditEvent = "cluster_registered_kubeconfig"
	}
	audit.Enrich(ctx, audit.Fields{
		Event:    auditEvent,
		Resource: fmt.Sprintf("cluster:%s", req.Name),
	})

	writeJSON(w, status, result)
}

// handleDeregisterCluster godoc
//
// @Summary Remove cluster
// @Description Removes a cluster with configurable cleanup scope.
// @Description Pass cleanup=all (default) to remove Git config and clean up ArgoCD + remote secrets.
// @Description Pass cleanup=git to remove Git config only. Pass cleanup=none for managed-clusters entry only.
// @Description Requires yes=true for confirmation. Pass dry_run=true to preview.
// @Description Sharko never deletes a cluster's login from the secrets backend. When the login is kept in AWS Secrets Manager, login_kept says so and gives the secret name and region; when it is kept in a Kubernetes Secret, the Secret's name and namespace.
// @Description On a v4 repo, the Git side removes the cluster from the root managed-clusters.yaml and deletes cluster-addons/{name}.yaml plus every Helm values file under values/clusters/{name}/ (cleanup=all/git); cleanup=none only removes the managed-clusters.yaml entry. ArgoCD-side behavior (remote secret cleanup, the ArgoCD cluster Secret delete/skip decision) is the same on every repo layout.
// @Tags clusters
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param name path string true "Cluster name"
// @Param body body orchestrator.RemoveClusterRequest true "Removal request"
// @Success 200 {object} orchestrator.RemoveClusterResult "Cluster removed (or dry-run preview)"
// @Success 207 {object} orchestrator.RemoveClusterResult "Did not fully finish: some steps ran and one failed. Read failed_step, error and message"
// @Failure 400 {object} map[string]interface{} "Bad request or missing confirmation"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Failure 502 {object} map[string]interface{} "Gateway error"
// @Failure 409 {object} map[string]interface{} "The repo is still v3-format and has not migrated to v4 yet, or a repo-layout probe could not get an answer"
// @Router /clusters/{name} [delete]
// handleDeregisterCluster handles DELETE /api/v1/clusters/{name} — remove a cluster.
func (s *Server) handleDeregisterCluster(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "cluster.remove") {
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

	ac, err := s.connSvc.GetActiveArgocdClient()
	if err != nil {
		writeNoActiveArgocdConnection(w, r)
		return
	}

	// Tier 1: operational action — service token + co-author trailer.
	// The steps belong together; closing the tab must not cut them in two
	// (SERVER-7, same as adopt, take over and register).
	opCtx, cancelOp := detachedWriteContext(r.Context())
	defer cancelOp()
	ctx, git, _, err := s.GitProviderForTier(opCtx, r, audit.Tier1)
	if err != nil {
		writeNoActiveGitConnection(w, r)
		return
	}

	// Parse request body for cleanup/confirmation options.
	var req orchestrator.RemoveClusterRequest
	if r.Body != nil && r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
			return
		}
	}
	req.Name = name

	// An unknown cleanup value is the caller's mistake: answer 400 before
	// anything else is read or run.
	if _, scopeErr := orchestrator.NormalizeCleanupScope(req.Cleanup); scopeErr != nil {
		writeError(w, http.StatusBadRequest, scopeErr.Error())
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

	// Read where the login is kept BEFORE the removal: the pull request
	// below takes the cluster's record out of Git (LO-103).
	loginPlace, loginInBackend := s.loginKept(ctx, name)

	result, orchErr := orch.RemoveCluster(ctx, req)
	if orchErr != nil {
		// Removal works on a v4 repo now (v4-coherence-closure lane K —
		// RemoveCluster grew its own v4 branch, remove.go). This mapping
		// stays as defensive plumbing: RemoveCluster no longer returns
		// ErrV4RepoUnsupported itself, but the coded shape is what the rest
		// of the repo-layout family (repo_layout) uses, so any v4-guard
		// refusal that does surface here still answers the same way a
		// caller can branch on `code` for instead of English text.
		if orchestrator.IsV4RepoUnsupported(orchErr) {
			writeCodedError(w, http.StatusConflict, CodeRepoLayout, orchErr.Error(), nil)
			return
		}
		if orchestrator.IsInvalidCleanupScope(orchErr) {
			writeError(w, http.StatusBadRequest, orchErr.Error())
			return
		}
		// Check for confirmation error.
		if orchErr.Error() == "confirmation required: set yes: true in request body" {
			writeError(w, http.StatusBadRequest, orchErr.Error())
			return
		}
		writeStepFailure(w, r, http.StatusBadGateway, "remove_cluster", orchestratorFailureSentence(orchErr), orchErr)
		return
	}

	// Sharko does not delete a login it did not put in AWS. Say so, and
	// where it stays, unless nothing happened at all.
	if loginInBackend && result != nil && result.Status != "failed" {
		result.LoginKept = loginPlace.result()
	}

	// Dry-run: return preview without side effects.
	if req.DryRun {
		enrichClusterDryRun(ctx, clusterRemoveCheckedEvent, name, "checked removing this cluster without changing anything")
		writeJSON(w, http.StatusOK, result)
		return
	}

	// Trigger reconciler after removal.
	if s.clusterRecon != nil {
		s.clusterRecon.Trigger()
	}

	audit.Enrich(ctx, audit.Fields{
		Event:    "cluster_deregistered",
		Resource: fmt.Sprintf("cluster:%s", name),
	})

	status := http.StatusOK
	if result.Status == "partial" {
		status = http.StatusMultiStatus
	}
	writeJSON(w, status, result)
}

// handleUpdateClusterAddons godoc
//
// @Summary Update cluster addons or settings
// @Description Updates the addon selections (enabled/disabled) and/or cluster settings (secret_path) for a specific cluster.
// @Description On a v4 repo, the addon selections are written to cluster-addons/{name}.yaml (every addon named in the request must already be in catalog.yaml) in one pull request — PR-only, Sharko applies the resulting labels to the ArgoCD cluster Secret from Git once it merges. secret_path is written to the v4 root managed-clusters.yaml instead of the v3 configuration/managed-clusters.yaml.
// @Tags clusters
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param name path string true "Cluster name"
// @Param body body map[string]interface{} true "Cluster update request with addons map and/or secret_path"
// @Success 200 {object} map[string]interface{} "Addons updated"
// @Success 207 {object} map[string]interface{} "Did not fully finish: some steps ran and one failed. Read failed_step, error and message"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 404 {object} map[string]interface{} "Cluster not found (code cluster_not_found on a v4 repo)"
// @Failure 422 {object} map[string]interface{} "Addon not in catalog"
// @Failure 502 {object} map[string]interface{} "Gateway error"
// @Failure 409 {object} map[string]interface{} "The repo carries both the old and the new layout (code repo_layout)"
// @Router /clusters/{name} [patch]
// handleUpdateClusterAddons handles PATCH /api/v1/clusters/{name} — update addon labels.
func (s *Server) handleUpdateClusterAddons(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "cluster.update-addons") {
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

	ac, err := s.connSvc.GetActiveArgocdClient()
	if err != nil {
		writeNoActiveArgocdConnection(w, r)
		return
	}

	// Tier 1: operational action — service token + co-author trailer.
	// The steps belong together; closing the tab must not cut them in two
	// (SERVER-7, same as adopt, take over and register).
	opCtx, cancelOp := detachedWriteContext(r.Context())
	defer cancelOp()
	ctx, git, _, err := s.GitProviderForTier(opCtx, r, audit.Tier1)
	if err != nil {
		writeNoActiveGitConnection(w, r)
		return
	}

	// Decode body into the named type so the per-request auto_merge
	// override flows through with stable field tags.
	var req orchestrator.UpdateClusterAddonsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}

	serverURL, err := resolveClusterServer(ctx, name, ac)
	if err != nil {
		writeError(w, http.StatusBadGateway, argoListFailureSentence(argoReadClusters, err))
		return
	}
	if serverURL == "" {
		writeError(w, http.StatusNotFound, "cluster not found in ArgoCD: "+name)
		return
	}

	orch := orchestrator.New(&s.gitMu, s.credProvider(), ac, git, s.gitopsConfig(), s.repoPaths, nil)
	s.attachPRTracker(orch)
	orch.SetSecretManagement(s.addonSecretDefs, s.secretFetcher, remoteclient.NewClientFromKubeconfig)

	// Handle secret_path update (metadata-only change via managed-clusters.yaml).
	//
	// V2-cleanup-23: this used to hand-roll branch+commit+PR+track+auto-merge
	// +branch-cleanup inline, which is exactly the kind of out-of-funnel
	// re-implementation that drifts from the shared auto-merge behavior. It
	// now routes through orch.CommitFilesAsPRWithMeta → commitChangesWithMeta
	// (the funnel), so the per-request override, connection default, PR
	// tracking, and post-merge branch cleanup all come from the one shared
	// code path via the prMeta builder.
	if req.SecretPath != nil {
		// Fail closed: this write PICKS A PATH between the v3 registry
		// (configuration/managed-clusters.yaml) and the v4 one
		// (managed-clusters.yaml at the repo root) — the same class of
		// decision refuseOnV4Repo / RegisterCluster's v4 probe guard, and
		// for the identical reason. Guessing "not v4" on a repo the probe
		// simply could not read would open a pull request creating a rival
		// v3 registry file on a v4 repo: a second file the cluster
		// reconciler prefers over managed-clusters.yaml whenever both
		// exist, orphaning every v4-registered cluster and deleting its
		// ArgoCD connection Secret. Costing a retry beats that.
		v4Repo, v4ProbeErr := orch.IsV4Repo(ctx)
		if v4ProbeErr != nil {
			orchestrator.LogAnswerFailure(ctx, "update_secret_path_layout", name, v4ProbeErr)
			writeCodedError(w, http.StatusBadGateway, CodeRepoLayout,
				"Sharko stopped before updating secret_path: "+orchestrator.GitErrorSentence(v4ProbeErr), nil)
			return
		}
		managedPath := orchestrator.V4ManagedClustersPath
		if !v4Repo {
			managedPath = s.repoPaths.ManagedClusters
			if managedPath == "" {
				managedPath = "configuration/managed-clusters.yaml"
			}
		}
		mcData, err := git.GetFileContent(ctx, managedPath, s.gitopsConfig().BaseBranch)
		if err != nil {
			writeStepFailure(w, r, http.StatusBadGateway, "update_secret_path_read", gitReadFailedSentence(managedPath, err), err)
			return
		}
		updated, err := gitops.UpdateClusterSecretPath(mcData, name, *req.SecretPath)
		if err != nil {
			// Still 400. A cluster that is not in the file keeps its own
			// sentence; a file that does not parse says so, and the
			// parser's words, which quote lines of the file, go to the log.
			writeStepFailure(w, r, http.StatusBadRequest, "update_secret_path_edit",
				orchestrator.ClusterListEditError(err, orchestrator.ClusterListNotValidForSecretPathError), err)
			return
		}

		user := r.Header.Get("X-Sharko-User")
		if user == "" {
			user = "system"
		}

		operation := secretNameOperation(name, *req.SecretPath)

		// Dry-run: return preview without side effects. The preview shows the
		// lines that change and the same title the pull request gets (LO-106).
		if req.DryRun {
			enrichClusterDryRun(ctx, clusterUpdateCheckedEvent, name, "checked changing this cluster's secret path without changing anything")
			filePreviews := []orchestrator.FilePreview{
				{Path: managedPath, Action: "update", Diff: orch.BuildFileDiff(managedPath, mcData, updated, "update")},
			}
			dryRunResult := &orchestrator.DryRunResult{
				EffectiveAddons: []string{},
				FilesToWrite:    filePreviews,
				PRTitle:         fmt.Sprintf("%s %s", s.gitopsConfig().CommitPrefix, operation),
				SecretsToCreate: []string{},
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"status":  "success",
				"dry_run": dryRunResult,
			})
			return
		}

		files := map[string][]byte{managedPath: updated}
		gitResult, prErr := orch.CommitFilesAsPRWithMeta(ctx, files, operation,
			orchestrator.PRMetadata{
				OperationCode:     "update-cluster",
				Cluster:           name,
				Title:             operation,
				User:              user,
				Source:            "api",
				AutoMergeOverride: req.AutoMerge,
			})
		if prErr != nil {
			writeStepFailure(w, r, http.StatusBadGateway, "update_secret_path_pr", orchestrator.GitErrorSentence(prErr), prErr)
			return
		}

		// If no addons to update, return early with the secret_path result.
		if len(req.Addons) == 0 {
			prURL := ""
			if gitResult != nil {
				prURL = gitResult.PRUrl
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"status":  "success",
				"message": fmt.Sprintf("Secret name changed for cluster %s.", name),
				"pr_url":  prURL,
			})
			return
		}
	}
	// Region is empty — PATCH only updates addon labels, not cluster metadata.
	// Region is set during RegisterCluster and not exposed via the update API.
	// Pass per-request auto_merge override (nil = fall back to
	// connection-level PRAutoMerge). The orchestrator forwards it to
	// commitChangesWithMeta via PRMetadata.AutoMergeOverride.
	result, err := orch.UpdateClusterAddons(ctx, name, serverURL, "", req.Addons, req.AutoMerge, req.DryRun)
	if err != nil {
		// v3's referential-integrity error type — writeV4OrchestratorError
		// below does not know about it, so it is checked first.
		if orchestrator.IsAddonNotInCatalog(err) {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		// Everything else — including the v4 branch's ErrV4ClusterNotFound
		// (404), ErrV4AddonNotInCatalog (422, code not_in_catalog),
		// ErrMixedRepoLayout / IsV4RepoUnsupported (409, code repo_layout)
		// — shares the same coded mapping addon_ops_v4.go's handlers use.
		writeV4OrchestratorError(w, r, err)
		return
	}

	// Dry-run: return preview without side effects.
	if req.DryRun {
		enrichClusterDryRun(ctx, clusterUpdateCheckedEvent, name, "checked changing this cluster's add-ons without changing anything")
		writeJSON(w, http.StatusOK, result)
		return
	}

	// Trigger the ArgoCD secrets reconciler to pick up the new addon state.
	// We do NOT call Manager.Ensure() directly here because this handler does not have
	// access to the cluster's Region (set at RegisterCluster time), and omitting Region
	// would produce a malformed execProviderConfig in the ArgoCD cluster secret.
	// The reconciler reads the full cluster spec from cluster-addons.yaml (including region)
	// and will update the secret within its next cycle (default: 3 minutes).
	if s.clusterRecon != nil {
		s.clusterRecon.Trigger()
	}

	audit.Enrich(ctx, audit.Fields{
		Event:    "cluster_updated",
		Resource: fmt.Sprintf("cluster:%s", name),
	})

	status := http.StatusOK
	if result.Status == "partial" {
		status = http.StatusMultiStatus
	}
	writeJSON(w, status, result)
}

// secretNameOperation is what a change to a cluster's secret name (the UI's
// "Secret name" field, secret_path in the API) is called in its commit and
// pull request title. The new name stays out of it: the same words make the
// branch name, and a secret name can hold characters a branch name cannot.
// The preview's change lines show the new name.
func secretNameOperation(cluster, secretPath string) string {
	if secretPath == "" {
		return fmt.Sprintf("set the secret name for cluster %s back to the cluster name", cluster)
	}
	return fmt.Sprintf("change the secret name for cluster %s", cluster)
}

// handleRefreshClusterCredentials godoc
//
// @Summary Refresh cluster credentials
// @Description Rotates and re-syncs the cluster credentials from the secrets provider to ArgoCD
// @Tags clusters
// @Produce json
// @Security BearerAuth
// @Param name path string true "Cluster name"
// @Success 200 {object} map[string]interface{} "Credentials refreshed"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 404 {object} map[string]interface{} "Cluster not found"
// @Failure 502 {object} map[string]interface{} "Gateway error"
// @Failure 503 {object} map[string]interface{} "Credentials provider not configured"
// @Router /clusters/{name}/refresh [post]
// handleRefreshClusterCredentials handles POST /api/v1/clusters/{name}/refresh.
func (s *Server) handleRefreshClusterCredentials(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "cluster.refresh-credentials") {
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "cluster name is required")
		return
	}

	if s.credProvider() == nil {
		writeMissingProviderError(w)
		return
	}

	ac, err := s.connSvc.GetActiveArgocdClient()
	if err != nil {
		writeNoActiveArgocdConnection(w, r)
		return
	}

	serverURL, err := resolveClusterServer(r.Context(), name, ac)
	if err != nil {
		writeError(w, http.StatusBadGateway, argoListFailureSentence(argoReadClusters, err))
		return
	}
	if serverURL == "" {
		writeError(w, http.StatusNotFound, "cluster not found in ArgoCD: "+name)
		return
	}

	orch := orchestrator.New(&s.gitMu, s.credProvider(), ac, nil, s.gitopsConfig(), s.repoPaths, nil)
	s.attachPRTracker(orch)
	if err := orch.RefreshClusterCredentials(r.Context(), name, serverURL); err != nil {
		// credsafe.Sentence, never err.Error(): a Git or ArgoCD error that
		// wraps an error from a credentials backend would carry the backend's
		// words out in this answer (PRE-SV-2).
		writeStepFailure(w, r, http.StatusBadGateway, "refresh_credentials", credsafeOr(err, credsafe.Message), err)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "cluster_credentials_refreshed",
		Resource: fmt.Sprintf("cluster:%s", name),
	})
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "success",
		"message": "credentials refreshed for cluster " + name,
	})
}

// resolveClusterServer looks up a cluster by name in ArgoCD and returns its server URL.
// Returns empty string if not found.
func resolveClusterServer(ctx context.Context, name string, ac *argocd.Client) (string, error) {
	clusters, err := ac.ListClusters(ctx)
	if err != nil {
		return "", err
	}
	for _, c := range clusters {
		if c.Name == name {
			return c.Server, nil
		}
	}
	return "", nil
}

// Audit events for a preview (dry run) of a cluster change. A preview changes
// nothing, so it must not be written as the real thing (LO-34): without an
// event of its own the audit middleware names the line after the route, which
// reads "clusters_created success" for a register preview. The names are not
// lifecycle events, so they stay out of the cluster activity feed.
const (
	clusterRegisterCheckedEvent = batchDryRunAuditEvent
	clusterRemoveCheckedEvent   = "cluster_remove_checked"
	clusterUpdateCheckedEvent   = "cluster_update_checked"
	clusterUnadoptCheckedEvent  = "cluster_unadopt_checked"
)

// enrichClusterDryRun stamps the audit line of a dry run: its own event name,
// the cluster, and "no change".
func enrichClusterDryRun(ctx context.Context, event, cluster, detail string) {
	audit.Enrich(ctx, audit.Fields{
		Event:    event,
		Resource: fmt.Sprintf("cluster:%s", cluster),
		Detail:   detail,
		Changes:  audit.ChangesNone,
	})
}
