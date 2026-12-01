package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/gitops"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// handleAddAddon godoc
//
// @Summary Add addon (v3 layout only)
// @Description Adds a new addon to the v3 catalog file by creating its ApplicationSet in the GitOps repo. This is the OLD door and it only works on a v3-layout repo. On a repo in the v4 layout it returns 409 with code `repo_layout`, because the file it writes (configuration/addons-catalog.yaml) is not a file that repo has — writing it there would leave a second catalog nothing reads. The door that works there is POST /api/v1/catalog/addons ("Add to catalog"), which opens the approval pull request against catalog.yaml.
// @Tags addons
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body orchestrator.AddAddonRequest true "Add addon request"
// @Success 201 {object} map[string]interface{} "Addon created"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 409 {object} map[string]interface{} "Addon already exists in catalog (code addon_already_exists), or the repo uses the v4 layout (code repo_layout)"
// @Failure 422 {object} map[string]interface{} "The chart repository address is not allowed (code chart_repo_address_blocked)"
// @Failure 502 {object} map[string]interface{} "Gateway error"
// @Router /addons [post]
// handleAddAddon handles POST /api/v1/addons — add a new addon to the catalog.
func (s *Server) handleAddAddon(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "addon.add-to-catalog") {
		return
	}
	// A v3 repo must migrate first (Story 5.1) — this writes the old
	// full-copy catalog, which the migration turns into a delta.
	if s.refuseV3WriteOnActiveRepo(r.Context(), w) {
		return
	}

	// Validate request body BEFORE any upstream call so an empty `{}`
	// POST doesn't burn external API quota and doesn't surface a
	// confusing upstream-connection error.
	var req orchestrator.AddAddonRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "addon name is required")
		return
	}
	if req.Chart == "" {
		writeError(w, http.StatusBadRequest, "addon chart is required")
		return
	}
	if req.RepoURL == "" {
		writeError(w, http.StatusBadRequest, "addon repo_url is required")
		return
	}
	if req.Version == "" {
		writeError(w, http.StatusBadRequest, "addon version is required")
		return
	}
	// The technical preview supports credential-free chart repository
	// addresses only. Checked here so the caller gets a 400 with the rule in
	// it before Sharko goes anywhere near the chart repository or Git. The
	// orchestrator and the catalog writer ask the same function; this is the
	// early word, not a second rule.
	if err := credsafe.ValidateSupportedRepoURL(req.RepoURL); err != nil {
		writeCodedError(w, http.StatusBadRequest, CodeUnsupportedRepoURL, err.Error(), nil)
		return
	}
	// The same address check as everywhere else a chart repository address is
	// typed, before anything is fetched from it (leftover LO-20).
	if refuseBlockedChartRepos(w, r, req.RepoURL) {
		return
	}

	// Now that the request is well-formed, resolve the upstream connections.
	ac, err := s.connSvc.GetActiveArgocdClient()
	if err != nil {
		writeNoActiveArgocdConnection(w, r)
		return
	}

	// Tier 2: configuration change — prefer per-user PAT, fall back to service token.
	// The steps belong together; closing the tab must not cut them in two
	// (SERVER-7, same as adopt, take over and register).
	opCtx, cancelOp := detachedWriteContext(r.Context())
	defer cancelOp()
	ctx, git, tokRes, err := s.GitProviderForTier(opCtx, r, audit.Tier2)
	if err != nil {
		writeNoActiveGitConnection(w, r)
		return
	}

	// Smart-values seeding: best-effort pre-fetch of the chart's upstream
	// values.yaml so AddAddon can write an annotated global values file
	// with a per-cluster template. On any fetch failure we silently fall
	// back to the minimal stub — the user can Refresh from upstream
	// later. This keeps Add Addon non-blocking on flaky registries.
	//
	// Skip on dry-run: the preview returns only file paths + create/update
	// actions, not file content, so the upstream fetch (and the AI annotate
	// pass below) can't change what the preview shows. Skipping them keeps
	// the preview fast and avoids burning registry/LLM quota on a request
	// that writes nothing.
	if !req.DryRun && req.RepoURL != "" && req.Chart != "" && req.Version != "" {
		if upstream, ferr := typedChartRepoFetcher(chartRepoPrivateAllowedFor(r)).FetchValues(ctx, req.RepoURL, req.Chart, req.Version); ferr == nil {
			req.UpstreamValues = []byte(upstream)
		} else {
			slog.Info("smart-values pre-fetch failed; falling back to minimal stub",
				"request_id", logging.RequestID(ctx),
				"addon", req.Name, "chart", req.Chart, "version", req.Version, "error", ferr)
		}
	}

	// AI annotate: when AI is configured AND the global Settings toggle
	// is on AND the per-addon opt-out is NOT set, run the LLM pass to
	// (a) inject inline `# description` comments and (b) augment the
	// heuristic's cluster-specific path set. The hard secret-leak guard
	// runs first; on a match the call is blocked and the seed continues
	// with heuristic-only output.
	//
	// Failure modes are graceful — see ai_annotate.go. AI is best-effort
	// and never fails the addon-add. The only error we surface to the
	// caller is the SecretLeakError (rendered as a banner, not a toast).
	var secretBlock *orchestrator.SecretLeakError
	if !req.DryRun && len(req.UpstreamValues) > 0 && !req.AIOptOut && s.aiClient != nil && s.aiClient.AnnotateOnSeedEnabled() {
		annRes, annErr := orchestrator.AnnotateValues(ctx, req.UpstreamValues, req.Chart, req.Version, s.aiClient)
		if annErr != nil {
			// Only one error class is non-fatal-yet-surfaced: secret leak.
			// Everything else is logged inside AnnotateValues and a nil
			// error is returned.
			if errors.As(annErr, &secretBlock) {
				slog.Warn("addon-add: ai annotate hard-blocked by secret guard; proceeding with heuristic-only",
					"request_id", logging.RequestID(ctx),
					"addon", req.Name, "chart", req.Chart, "version", req.Version,
					"matches", len(secretBlock.Matches),
				)
				// Emit a dedicated `secret_leak_blocked` audit entry
				// alongside the eventual `addon_added` entry so
				// security review can grep one stable token.
				s.emitSecretLeakAuditBlock(ctx, "addon_add", req.Name, req.Chart, req.Version, secretBlock.Matches)
			}
		}
		if annRes.SkipReason == "" {
			req.UpstreamValues = annRes.AnnotatedYAML
			req.ExtraClusterSpecificPaths = annRes.AdditionalClusterPaths
			req.AIAnnotated = true
		}
	}

	orch := orchestrator.New(&s.gitMu, nil, ac, git, s.gitopsConfig(), s.repoPaths, nil)
	s.attachPRTracker(orch)
	result, err := orch.AddAddon(ctx, req)
	if err != nil {
		// Surface "already in catalog" as 409 with a structured body so
		// the Marketplace Configure modal can render a friendly inline
		// error and link to the existing addon (duplicate-handling stays
		// inside this handler; no separate pre-flight endpoint).
		// A v4 repo does not have the file this writes; the door that
		// works is POST /api/v1/catalog/addons (review finding B-3).
		if orchestrator.IsV4RepoUnsupported(err) {
			writeCodedError(w, http.StatusConflict, CodeRepoLayout, err.Error(), nil)
			return
		}
		if errors.Is(err, gitops.ErrAddonAlreadyInCatalog) {
			source := req.Source
			if source == "" {
				source = "manual"
			}
			audit.Enrich(ctx, audit.Fields{
				Event:    "addon_added",
				Resource: fmt.Sprintf("addon:%s", req.Name),
				Detail:   fmt.Sprintf("chart=%s version=%s source=%s result=duplicate", req.Chart, req.Version, source),
			})
			writeJSON(w, http.StatusConflict, map[string]interface{}{
				"error":        fmt.Sprintf("%s is already in your catalog", req.Name),
				"code":         "addon_already_exists",
				"addon":        req.Name,
				"existing_url": fmt.Sprintf("/addons/%s", req.Name),
			})
			return
		}
		writeStepFailure(w, r, http.StatusBadGateway, "add_addon", orchestratorFailureSentence(err), err)
		return
	}

	// Dry-run: return the preview (file set + actions) without side effects.
	// No PR was created and no catalog change was committed, so we return 200
	// and skip the `addon_added` audit event — mirrors register-cluster's
	// dry-run handling.
	if req.DryRun {
		enrichDryRun(ctx, addonAddCheckedEvent, fmt.Sprintf("addon:%s", req.Name), "checked adding this add-on to the catalog without changing anything")
		writeJSON(w, http.StatusOK, result)
		return
	}

	// Audit detail uses key=value to stay grep-friendly. `source` defaults
	// to "manual" when the request body doesn't include it (raw Add Addon
	// form or older clients) and is "marketplace" when submitted via the
	// Configure modal. The source field on `addon_added` is the
	// discriminator — there is no separate event name.
	source := req.Source
	if source == "" {
		source = "manual"
	}
	// Audit detail captures the AI annotation outcome so operators can
	// trace why a given file was/wasn't annotated. `ai=on` when the LLM
	// successfully annotated, `ai=secret_blocked` when the guard fired,
	// `ai=off` when AI was not configured / opted out / otherwise skipped.
	aiState := "off"
	if req.AIAnnotated {
		aiState = "on"
	} else if secretBlock != nil {
		aiState = "secret_blocked"
	}
	audit.Enrich(ctx, audit.Fields{
		Event:    "addon_added",
		Resource: fmt.Sprintf("addon:%s", req.Name),
		Detail:   fmt.Sprintf("chart=%s version=%s source=%s ai=%s", req.Chart, req.Version, source, aiState),
	})

	// Surface the UX nudge: when Tier 2 had no per-user PAT we fell back to
	// the service token + co-author trailer. The UI watches for
	// attribution_warning="no_per_user_pat" to render the banner.
	//
	// Secret-leak guard: when the AI annotate pass was hard-blocked by
	// a secret-like pattern in the chart values, surface the redacted
	// match list on the response so the UI can render the dedicated
	// banner. Locked decision (Moran): no override — the addon is still
	// added with heuristic-only annotation, but the operator sees the
	// reason explicitly.
	body := withAttributionWarning(result, tokRes)
	if secretBlock != nil {
		// Promote `body` to a map shape if it isn't already so the
		// secret-leak detail can ride alongside the result + any
		// attribution warning.
		bodyMap, ok := body.(map[string]interface{})
		if !ok {
			bodyMap = map[string]interface{}{"result": body}
		}
		bodyMap["ai_annotate_blocked"] = map[string]interface{}{
			"code":    secretBlock.Code(),
			"matches": secretBlock.Matches,
		}
		body = bodyMap
	}
	writeJSON(w, http.StatusCreated, body)
}

// handleRemoveAddon godoc
//
// @Summary Remove addon (v3 layout only)
// @Description Removes an addon from the v3 catalog file. Without ?confirm=true returns a dry-run impact report. On a repo in the v4 layout this returns 409 with code `repo_layout` — the approved list lives in catalog.yaml there, and it is edited through a pull request (POST /api/v1/catalog/addons, or by hand in Git).
// @Tags addons
// @Produce json
// @Security BearerAuth
// @Param name path string true "Addon name"
// @Param confirm query string false "Set to 'true' to confirm destructive removal"
// @Success 200 {object} map[string]interface{} "Addon removed"
// @Failure 400 {object} map[string]interface{} "Confirmation required or bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 404 {object} map[string]interface{} "Addon not found"
// @Failure 409 {object} map[string]interface{} "The repo uses the v4 layout (code repo_layout)"
// @Failure 502 {object} map[string]interface{} "Gateway error"
// @Router /addons/{name} [delete]
// handleRemoveAddon handles DELETE /api/v1/addons/{name} — remove an addon.
// Requires ?confirm=true query parameter. Without it, returns a dry-run impact report.
func (s *Server) handleRemoveAddon(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "addon.remove-from-catalog") {
		return
	}
	// A v3 repo must migrate first (Story 5.1).
	if s.refuseV3WriteOnActiveRepo(r.Context(), w) {
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "addon name is required")
		return
	}

	ac, err := s.connSvc.GetActiveArgocdClient()
	if err != nil {
		writeNoActiveArgocdConnection(w, r)
		return
	}

	// Tier 2: configuration change.
	// The steps belong together; closing the tab must not cut them in two
	// (SERVER-7, same as adopt, take over and register).
	opCtx, cancelOp := detachedWriteContext(r.Context())
	defer cancelOp()
	ctx, git, tokRes, err := s.GitProviderForTier(opCtx, r, audit.Tier2)
	if err != nil {
		writeNoActiveGitConnection(w, r)
		return
	}

	// Parse optional request body for auto_merge and dry_run.
	var reqBody struct {
		AutoMerge *bool `json:"auto_merge,omitempty"`
		DryRun    bool  `json:"dry_run,omitempty"`
	}
	if r.Body != nil && r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			// A body Sharko cannot read is a bad request, not a removal with
			// default options (PRE-SV-4).
			writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
			return
		}
	}

	// Support dry_run via query param as well (common for DELETE).
	if r.URL.Query().Get("dry_run") == "true" {
		reqBody.DryRun = true
	}

	// Without ?confirm=true AND not a dry-run, return a dry-run impact report.
	if r.URL.Query().Get("confirm") != "true" && !reqBody.DryRun {
		catalog, err := s.addonSvc.GetCatalog(ctx, git, ac)
		if err != nil {
			writeStepFailure(w, r, http.StatusBadGateway, "remove_addon_impact", gitReadFailedSentence("the add-on catalog", err), err)
			return
		}

		affectedClusters := []string{}
		found := false
		for _, addon := range catalog.Addons {
			if addon.AddonName != name {
				continue
			}
			found = true
			for _, app := range addon.Applications {
				affectedClusters = append(affectedClusters, app.ClusterName)
			}
		}
		if !found {
			writeError(w, http.StatusNotFound, "addon not found in catalog: "+name)
			return
		}

		writeJSON(w, http.StatusBadRequest, map[string]interface{}{
			"error": "destructive operation requires ?confirm=true",
			"impact": map[string]interface{}{
				"addon":                       name,
				"affected_clusters":           affectedClusters,
				"total_deployments_to_remove": len(affectedClusters),
				"warning":                     "ArgoCD will cascade-delete " + name + " from all affected clusters when the ApplicationSet entry is removed.",
			},
		})
		return
	}

	orch := orchestrator.New(&s.gitMu, nil, ac, git, s.gitopsConfig(), s.repoPaths, nil)
	s.attachPRTracker(orch)
	result, err := orch.RemoveAddon(ctx, orchestrator.RemoveAddonRequest{
		Name:      name,
		AutoMerge: reqBody.AutoMerge,
		DryRun:    reqBody.DryRun,
	})
	if err != nil {
		if orchestrator.IsV4RepoUnsupported(err) {
			writeCodedError(w, http.StatusConflict, CodeRepoLayout, err.Error(), nil)
			return
		}
		writeStepFailure(w, r, http.StatusBadGateway, "remove_addon", orchestratorFailureSentence(err), err)
		return
	}

	// Dry-run: return preview without side effects.
	if reqBody.DryRun {
		enrichDryRun(ctx, addonRemoveCheckedEvent, fmt.Sprintf("addon:%s", name), "checked removing this add-on from the catalog without changing anything")
		writeJSON(w, http.StatusOK, result)
		return
	}

	audit.Enrich(ctx, audit.Fields{
		Event:    "addon_removed",
		Resource: fmt.Sprintf("addon:%s", name),
	})
	writeJSON(w, http.StatusOK, withAttributionWarning(result, tokRes))
}

// handleConfigureAddon godoc
//
// @Summary Configure addon (v3 layout only)
// @Description Updates an addon's entry in the v3 catalog file. Only provided fields are modified (merge semantics). On a repo in the v4 layout this returns 409 with code `repo_layout` — a catalog entry there is changed the same way it was added, through a reviewed pull request against catalog.yaml.
// @Tags addons
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param name path string true "Addon name"
// @Param body body orchestrator.ConfigureAddonRequest true "Configuration update"
// @Success 200 {object} map[string]interface{} "Addon configured"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 404 {object} map[string]interface{} "Addon not found"
// @Failure 409 {object} map[string]interface{} "The repo uses the v4 layout (code repo_layout)"
// @Failure 502 {object} map[string]interface{} "Gateway error"
// @Router /addons/{name} [patch]
func (s *Server) handleConfigureAddon(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "addon.update-catalog") {
		return
	}
	// A v3 repo must migrate first (Story 5.1).
	if s.refuseV3WriteOnActiveRepo(r.Context(), w) {
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "addon name is required")
		return
	}

	ac, err := s.connSvc.GetActiveArgocdClient()
	if err != nil {
		writeNoActiveArgocdConnection(w, r)
		return
	}

	// Tier 2: configuration change.
	// The steps belong together; closing the tab must not cut them in two
	// (SERVER-7, same as adopt, take over and register).
	opCtx, cancelOp := detachedWriteContext(r.Context())
	defer cancelOp()
	ctx, git, tokRes, err := s.GitProviderForTier(opCtx, r, audit.Tier2)
	if err != nil {
		writeNoActiveGitConnection(w, r)
		return
	}

	var req orchestrator.ConfigureAddonRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}
	req.Name = name

	orch := orchestrator.New(&s.gitMu, nil, ac, git, s.gitopsConfig(), s.repoPaths, nil)
	s.attachPRTracker(orch)
	result, err := orch.ConfigureAddon(ctx, req)
	if err != nil {
		if orchestrator.IsV4RepoUnsupported(err) {
			writeCodedError(w, http.StatusConflict, CodeRepoLayout, err.Error(), nil)
			return
		}
		// 404 only for an addon the catalog does not have, picked by the
		// error's type. A catalog read that failed is a Git failure: 502, in
		// Sharko's words (CatalogReadFailedError), never the Git host's.
		if errors.Is(err, gitops.ErrAddonNotInCatalog) {
			writeStepFailure(w, r, http.StatusNotFound, "configure_addon", orchestratorFailureSentence(err), err)
			return
		}
		writeStepFailure(w, r, http.StatusBadGateway, "configure_addon", orchestratorFailureSentence(err), err)
		return
	}

	// Dry-run: return preview without side effects.
	if req.DryRun {
		enrichDryRun(ctx, addonConfigureCheckedEvent, fmt.Sprintf("addon:%s", req.Name), "checked changing this add-on's settings without changing anything")
		writeJSON(w, http.StatusOK, result)
		return
	}

	audit.Enrich(ctx, audit.Fields{
		Event:    "addon_configured",
		Resource: fmt.Sprintf("addon:%s", name),
	})
	writeJSON(w, http.StatusOK, withAttributionWarning(result, tokRes))
}
