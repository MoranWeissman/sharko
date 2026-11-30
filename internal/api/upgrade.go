package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/service"
)

// handleListUpgradeVersions godoc
//
// @Summary List upgrade versions
// @Description Returns available versions for an addon from the Helm repository
// @Tags upgrade
// @Produce json
// @Security BearerAuth
// @Param addonName path string true "Addon name"
// @Success 200 {object} models.AvailableVersionsResponse "Available versions. repo_url carries the chart repository address with any embedded credential removed."
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 403 {object} map[string]interface{} "Forbidden — requires addon.list"
// @Failure 404 {object} map[string]interface{} "Add-on is not in the catalog (code not_in_catalog)"
// @Failure 500 {object} map[string]interface{} "Internal error"
// @Failure 503 {object} map[string]interface{} "Service unavailable"
// @Router /upgrade/{addonName}/versions [get]
func (s *Server) handleListUpgradeVersions(w http.ResponseWriter, r *http.Request) {
	// B14: this route was registered with no role gate at all. It reads the
	// org's addon catalog, so it takes the same permission every other read
	// of that catalog takes — addon.list. No new role is invented: addon.list
	// is already viewer-and-above, so nobody who could reach this endpoint
	// yesterday loses it. What changes is that the route now has a named,
	// auditable action instead of being invisible to the role table.
	if !authz.RequireWithResponse(w, r, "addon.list") {
		return
	}

	addonName := r.PathValue("addonName")
	if addonName == "" {
		writeError(w, http.StatusBadRequest, "addon name is required")
		return
	}

	gp, err := s.connSvc.GetActiveGitProvider()
	if err != nil {
		writeNoActiveGitConnectionUnavailable(w, r)
		return
	}

	resp, err := s.upgradeSvc.ListVersions(r.Context(), addonName, gp)
	if err != nil {
		if writeUpgradeAddonNotInCatalog(w, addonName, err) {
			return
		}
		// B13: this wraps internal/helm's *url.Error, whose text keeps a
		// token written in the username position of the chart repo address.
		writeChartRepoError(w, r, chartRepoListVersions, err)
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

// handleCheckUpgrade godoc
//
// @Summary Check upgrade impact
// @Description Analyzes the impact of upgrading an addon to a target version (changelog diff, values changes)
// @Tags upgrade
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body models.UpgradeCheckRequest true "Upgrade check request"
// @Success 200 {object} map[string]interface{} "Upgrade impact analysis"
// @Failure 400 {object} map[string]interface{} "Bad request, or the chart repository does not list target_version (code version_not_found)"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Failure 404 {object} map[string]interface{} "Add-on is not in the catalog (code not_in_catalog)"
// @Failure 500 {object} map[string]interface{} "Internal error"
// @Failure 503 {object} map[string]interface{} "Service unavailable"
// @Router /upgrade/check [post]
func (s *Server) handleCheckUpgrade(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "upgrade.check") {
		return
	}
	var req models.UpgradeCheckRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}

	if req.AddonName == "" || req.TargetVersion == "" {
		writeError(w, http.StatusBadRequest, "addon_name and target_version are required")
		return
	}

	gp, err := s.connSvc.GetActiveGitProvider()
	if err != nil {
		writeNoActiveGitConnectionUnavailable(w, r)
		return
	}

	resp, err := s.upgradeSvc.CheckUpgrade(r.Context(), req.AddonName, req.TargetVersion, gp)
	if err != nil {
		if writeUpgradeAddonNotInCatalog(w, req.AddonName, err) {
			return
		}
		if writeUpgradeTargetVersionNotFound(w, err) {
			return
		}
		// B13 — CheckUpgrade downloads both charts; same *url.Error, same token.
		writeChartRepoError(w, r, chartRepoUpgradeCheck, err)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "upgrade_analyzed",
		Resource: fmt.Sprintf("addon:%s", req.AddonName),
		Detail:   fmt.Sprintf("target=%s", req.TargetVersion),
	})
	writeJSON(w, http.StatusOK, resp)
}

// handleGetAISummary godoc
//
// @Summary Get AI upgrade summary
// @Description Generates an AI-written plain-language summary of the upgrade impact analysis
// @Tags upgrade
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body models.UpgradeCheckRequest true "Upgrade check request"
// @Success 200 {object} map[string]interface{} "AI summary"
// @Failure 400 {object} map[string]interface{} "Bad request, or the chart repository does not list target_version (code version_not_found)"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Failure 404 {object} map[string]interface{} "Add-on is not in the catalog (code not_in_catalog)"
// @Failure 409 {object} map[string]interface{} "AI is off (code ai_not_configured)"
// @Failure 500 {object} map[string]interface{} "Internal error"
// @Router /upgrade/ai-summary [post]
func (s *Server) handleGetAISummary(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "upgrade.ai-summary") {
		return
	}
	var req models.UpgradeCheckRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}
	if req.AddonName == "" || req.TargetVersion == "" {
		writeError(w, http.StatusBadRequest, "addon_name and target_version are required")
		return
	}

	// AI off is known before any chart is downloaded (LO-08: it used to
	// run the whole analysis and then answer 500).
	if !s.upgradeSvc.IsAIEnabled() {
		writeCodedError(w, http.StatusConflict, CodeAINotConfigured, service.AINotConfiguredSummaryMessage, nil)
		return
	}

	// First get the upgrade check result
	gp, err := s.connSvc.GetActiveGitProvider()
	if err != nil {
		writeNoActiveGitConnectionUnavailable(w, r)
		return
	}

	result, err := s.upgradeSvc.CheckUpgrade(r.Context(), req.AddonName, req.TargetVersion, gp)
	if err != nil {
		if writeUpgradeAddonNotInCatalog(w, req.AddonName, err) {
			return
		}
		if writeUpgradeTargetVersionNotFound(w, err) {
			return
		}
		// B13 — same chart download behind the AI summary.
		writeChartRepoError(w, r, chartRepoUpgradeCheck, err)
		return
	}

	summary, err := s.upgradeSvc.GetAISummary(r.Context(), result)
	if err != nil {
		// AI turned off while the analysis ran.
		if errors.Is(err, service.ErrAINotConfigured) {
			writeCodedError(w, http.StatusConflict, CodeAINotConfigured, service.AINotConfiguredSummaryMessage, nil)
			return
		}
		// B13 — the AI provider's base URL is operator-supplied too, so its
		// *url.Error carries the same risk as a chart repository's.
		writeChartRepoError(w, r, chartRepoAISummary, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"summary": summary})
}

// handleGetAIStatus godoc
//
// @Summary Get AI status
// @Description Returns whether the AI integration is currently enabled and configured
// @Tags upgrade
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{} "AI status"
// @Router /upgrade/ai-status [get]
func (s *Server) handleGetAIStatus(w http.ResponseWriter, r *http.Request) {
	enabled := s.upgradeSvc.IsAIEnabled()
	writeJSON(w, http.StatusOK, map[string]interface{}{"enabled": enabled})
}

// handleGetRecommendations godoc
//
// @Summary Get upgrade recommendations
// @Description Returns smart upgrade recommendations for an addon: next patch, next minor, and latest stable version
// @Tags upgrade
// @Produce json
// @Security BearerAuth
// @Param addonName path string true "Addon name"
// @Success 200 {object} models.UpgradeRecommendations "Upgrade recommendations"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 404 {object} map[string]interface{} "Add-on is not in the catalog (code not_in_catalog)"
// @Failure 500 {object} map[string]interface{} "Internal error"
// @Failure 503 {object} map[string]interface{} "Service unavailable"
// @Router /upgrade/{addonName}/recommendations [get]
func (s *Server) handleGetRecommendations(w http.ResponseWriter, r *http.Request) {
	addonName := r.PathValue("addonName")
	if addonName == "" {
		writeError(w, http.StatusBadRequest, "addon name is required")
		return
	}

	gp, err := s.connSvc.GetActiveGitProvider()
	if err != nil {
		writeNoActiveGitConnectionUnavailable(w, r)
		return
	}

	rec, err := s.upgradeSvc.GetRecommendations(r.Context(), addonName, gp)
	if err != nil {
		if writeUpgradeAddonNotInCatalog(w, addonName, err) {
			return
		}
		// B13 — recommendations read the repository's version list.
		writeChartRepoError(w, r, chartRepoRecommendations, err)
		return
	}

	writeJSON(w, http.StatusOK, rec)
}

// CodeAINotConfigured — an AI summary was asked for while AI is off (409).
const CodeAINotConfigured = "ai_not_configured"

// writeUpgradeAddonNotInCatalog answers 404 not_in_catalog when err says the
// add-on asked about is not in the catalog, and reports whether it did. That
// is a wrong name, not a chart repository failure, so it must not reach
// writeChartRepoError (which answered 500 for it before LO-08). The body is
// Sharko's own sentence, never the error's text.
func writeUpgradeAddonNotInCatalog(w http.ResponseWriter, addonName string, err error) bool {
	if !errors.Is(err, service.ErrAddonNotInCatalog) {
		return false
	}
	writeCodedError(w, http.StatusNotFound, CodeNotInCatalog, service.AddonNotInCatalogMessage(addonName), nil)
	return true
}

// writeUpgradeTargetVersionNotFound answers 400 version_not_found when err
// says the chart repository does not list the target version, and reports
// whether it did. Like a wrong name, that is the caller's mistake, not a
// chart repository failure (PRE-UP-4: it answered 500). The body is Sharko's
// own sentence, built from the add-on, the version and the repository
// address without any sign-in details.
func writeUpgradeTargetVersionNotFound(w http.ResponseWriter, err error) bool {
	var notFound *service.UpgradeTargetVersionNotFoundError
	if !errors.As(err, &notFound) {
		return false
	}
	writeCodedError(w, http.StatusBadRequest, CodeVersionNotFound, notFound.Error(), nil)
	return true
}
