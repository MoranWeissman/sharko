package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/settings"
)

// probeModeResponse is the response/request body shape for the probe-mode
// setting endpoints.
type probeModeResponse struct {
	// ProbeMode is one of "check-app" (default — Sharko auto-deploys a
	// transient connectivity-check application to new zero-addon clusters)
	// or "api-test" (no app is ever auto-deployed; reachability comes
	// purely from ArgoCD's own connection state).
	ProbeMode string `json:"probe_mode"`

	// ManagedByGit (V3 C1) is true when the setting is Helm/git-declared
	// (authoritative, git wins). When true, a runtime PUT edit will be
	// reclaimed on the next reconcile. Omitted (false) when the key is NOT
	// declared → runtime ConfigMap value persists (API authoritative).
	ManagedByGit bool `json:"managed_by_git,omitempty"`
}

// handleGetProbeMode godoc
//
// @Summary Get probe mode
// @Description Returns the server-wide connectivity probe mode (check-app | api-test, V2-cleanup-85.4)
// @Tags system
// @Produce json
// @Security BearerAuth
// @Success 200 {object} probeModeResponse "Current probe mode"
// @Failure 503 {object} map[string]interface{} "Settings store not available"
// @Router /settings/probe-mode [get]
func (s *Server) handleGetProbeMode(w http.ResponseWriter, r *http.Request) {
	if s.settingsStore == nil {
		// No in-cluster settings store wired (e.g. local/dev mode) — the
		// feature still behaves correctly at its default.
		writeJSON(w, http.StatusOK, probeModeResponse{ProbeMode: settings.ProbeModeCheckApp})
		return
	}
	mode, err := s.settingsStore.GetProbeMode(r.Context())
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "get_probe_mode", err)
		return
	}
	writeJSON(w, http.StatusOK, probeModeResponse{
		ProbeMode:    mode,
		ManagedByGit: settings.IsManagedByGit("probe_mode"),
	})
}

// handleSetProbeMode godoc
//
// @Summary Set probe mode
// @Description Sets the server-wide connectivity probe mode (check-app | api-test, V2-cleanup-85.4). Admin only.
// @Tags system
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body probeModeResponse true "Desired probe mode"
// @Success 200 {object} probeModeResponse "Probe mode saved"
// @Failure 400 {object} map[string]interface{} "Invalid probe_mode value"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 503 {object} map[string]interface{} "Settings store not available"
// @Router /settings/probe-mode [put]
func (s *Server) handleSetProbeMode(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "settings.probe-mode") {
		return
	}
	if s.settingsStore == nil {
		writeError(w, http.StatusServiceUnavailable, "settings store is not available (no in-cluster ConfigMap access)")
		return
	}

	var req probeModeResponse
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	if err := s.settingsStore.SetProbeMode(r.Context(), req.ProbeMode); err != nil {
		if _, ok := err.(*settings.InvalidProbeModeError); ok {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeServerError(w, http.StatusInternalServerError, "set_probe_mode", err)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "probe_mode_updated",
		Resource: "settings:probe_mode",
		Detail:   req.ProbeMode,
	})

	writeJSON(w, http.StatusOK, probeModeResponse{ProbeMode: req.ProbeMode})
}

// allowInlineCredentialsResponse is the response/request body shape for the
// allow-inline-credentials setting endpoints (V2-cleanup-89.6; renamed to
// the legacy escape hatch "Allow legacy inline credentials" and flipped to
// default-off by the connection-reconciliation epic, product correction 5).
type allowInlineCredentialsResponse struct {
	// AllowInlineCredentials is false by default: legacy inline credentials
	// (a kubeconfig pasted at registration) exist only in the live ArgoCD
	// Secret and cannot be restored from Git, so new registrations should
	// point at a supported credentials provider instead. An admin may set
	// this to true to allow legacy inline registrations install-wide.
	// Registration requests that actually supply inline kubeconfig bytes
	// while it is off are rejected with a 403; connection-only registrations
	// and EXISTING inline clusters are unaffected. Sharko has no user RBAC
	// today (single admin login); when V2.x scoped RBAC lands this is
	// expected to become a per-role permission.
	AllowInlineCredentials bool `json:"allow_inline_credentials"`

	// ManagedByGit (V3 C1) is true when the setting is Helm/git-declared
	// (authoritative, git wins). When true, a runtime PUT edit will be
	// reclaimed on the next reconcile. Omitted (false) when the key is NOT
	// declared → runtime ConfigMap value persists (API authoritative).
	ManagedByGit bool `json:"managed_by_git,omitempty"`
}

// handleGetAllowInlineCredentials godoc
//
// @Summary Get the allow-legacy-inline-credentials setting
// @Description Returns whether legacy inline credentials (a kubeconfig pasted at registration) are allowed server-wide. Default false: an inline credential exists only in the live ArgoCD Secret and cannot be restored from Git, so new registrations should point at a supported credentials provider (a Kubernetes Secret or AWS Secrets Manager). Existing inline clusters keep working regardless of this setting.
// @Tags system
// @Produce json
// @Security BearerAuth
// @Success 200 {object} allowInlineCredentialsResponse "Current setting"
// @Failure 503 {object} map[string]interface{} "Settings store not available"
// @Router /settings/allow-inline-credentials [get]
func (s *Server) handleGetAllowInlineCredentials(w http.ResponseWriter, r *http.Request) {
	if s.settingsStore == nil {
		// No in-cluster settings store wired (e.g. local/dev mode) — the
		// feature behaves at its default (refused): with nowhere to persist
		// an explicit opt-in, the legacy path stays off.
		writeJSON(w, http.StatusOK, allowInlineCredentialsResponse{AllowInlineCredentials: false})
		return
	}
	allow, err := s.settingsStore.GetAllowInlineCredentials(r.Context())
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "get_allow_inline_credentials", err)
		return
	}
	writeJSON(w, http.StatusOK, allowInlineCredentialsResponse{
		AllowInlineCredentials: allow,
		ManagedByGit:           settings.IsManagedByGit("allow_inline_credentials"),
	})
}

// handleSetAllowInlineCredentials godoc
//
// @Summary Set the allow-legacy-inline-credentials setting
// @Description Sets whether legacy inline credentials (a kubeconfig pasted at registration) are allowed server-wide. Off by default; enabling it is the explicit legacy escape hatch. Admin only.
// @Tags system
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body allowInlineCredentialsResponse true "Desired setting"
// @Success 200 {object} allowInlineCredentialsResponse "Setting saved"
// @Failure 400 {object} map[string]interface{} "Invalid request body"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Forbidden — admin role required"
// @Failure 503 {object} map[string]interface{} "Settings store not available"
// @Router /settings/allow-inline-credentials [put]
func (s *Server) handleSetAllowInlineCredentials(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "settings.allow-inline-credentials") {
		return
	}
	if s.settingsStore == nil {
		writeError(w, http.StatusServiceUnavailable, "settings store is not available (no in-cluster ConfigMap access)")
		return
	}

	var req allowInlineCredentialsResponse
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	if err := s.settingsStore.SetAllowInlineCredentials(r.Context(), req.AllowInlineCredentials); err != nil {
		writeServerError(w, http.StatusInternalServerError, "set_allow_inline_credentials", err)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "allow_inline_credentials_updated",
		Resource: "settings:allow_inline_credentials",
		Detail:   fmt.Sprintf("%t", req.AllowInlineCredentials),
	})

	writeJSON(w, http.StatusOK, allowInlineCredentialsResponse{AllowInlineCredentials: req.AllowInlineCredentials})
}

// managedClusterSelfHealResponse is the response/request body shape for the
// managed-cluster-self-heal setting endpoints (V3 G3).
type managedClusterSelfHealResponse struct {
	// ManagedClusterSelfHeal says whether Sharko puts back, on its own,
	// labels that someone changed by hand on a repo that is not in the v4
	// layout. It does NOT switch off the add-on labels of a repo in the v4
	// layout: those are always put back on its own, whatever
	// this says, because Git is the record of what runs where and the
	// label is what installs an add-on. Taking an add-on label off by hand
	// therefore uninstalls the add-on until Sharko puts the label back
	// (walk 2, finding 3: the setting and the docs said "off", Sharko put the
	// label back anyway).
	//
	// LO-127: each row of GET /system/managed-secrets says, in
	// puts_back_on_its_own, whether Sharko puts that secret back on its
	// own. That answer already counts this setting. The row field used to
	// be called self_heals, so a v4 row said "self_heals: true" next to
	// this setting's "false" and read like a contradiction.
	ManagedClusterSelfHeal bool `json:"managed_cluster_self_heal"`
}

// handleGetManagedClusterSelfHeal godoc
//
// @Summary Get managed-cluster self-heal setting
// @Description Returns the managed-cluster self-heal setting (default false). On a repo in the v4 layout this setting does not matter for add-on labels: Sharko always puts them back on its own, because Git is the record of what runs where. Taking an add-on label off by hand uninstalls the add-on until Sharko puts the label back. On an older layout, false means drift is only reported and true means Sharko puts the labels back. Each row of GET /system/managed-secrets says in puts_back_on_its_own whether Sharko puts that secret back on its own. That answer already counts this setting, so a row on a v4 repo can say true while this says false.
// @Tags system
// @Produce json
// @Security BearerAuth
// @Success 200 {object} managedClusterSelfHealResponse "Current setting"
// @Failure 503 {object} map[string]interface{} "Settings store not available"
// @Router /settings/managed-cluster-self-heal [get]
func (s *Server) handleGetManagedClusterSelfHeal(w http.ResponseWriter, r *http.Request) {
	if s.settingsStore == nil {
		writeJSON(w, http.StatusOK, managedClusterSelfHealResponse{ManagedClusterSelfHeal: false})
		return
	}
	selfHeal, err := s.settingsStore.GetManagedClusterSelfHeal(r.Context())
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "get_managed_cluster_self_heal", err)
		return
	}
	writeJSON(w, http.StatusOK, managedClusterSelfHealResponse{ManagedClusterSelfHeal: selfHeal})
}

// handleSetManagedClusterSelfHeal godoc
//
// @Summary Set managed-cluster self-heal setting
// @Description Sets the managed-cluster self-heal setting. It never turns off the always-on put-back of add-on labels on a repo in the v4 layout; it only decides whether Sharko also puts labels back on an older layout. The puts_back_on_its_own field on each managed-secrets row already counts this setting. Admin only.
// @Tags system
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body managedClusterSelfHealResponse true "Desired setting"
// @Success 200 {object} managedClusterSelfHealResponse "Setting saved"
// @Failure 400 {object} map[string]interface{} "Invalid request body"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Forbidden — admin role required"
// @Failure 503 {object} map[string]interface{} "Settings store not available"
// @Router /settings/managed-cluster-self-heal [put]
func (s *Server) handleSetManagedClusterSelfHeal(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "settings.managed-cluster-self-heal") {
		return
	}
	if s.settingsStore == nil {
		writeError(w, http.StatusServiceUnavailable, "settings store is not available (no in-cluster ConfigMap access)")
		return
	}

	var req managedClusterSelfHealResponse
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	if err := s.settingsStore.SetManagedClusterSelfHeal(r.Context(), req.ManagedClusterSelfHeal); err != nil {
		writeServerError(w, http.StatusInternalServerError, "set_managed_cluster_self_heal", err)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "managed_cluster_self_heal_updated",
		Resource: "settings:managed_cluster_self_heal",
		Detail:   fmt.Sprintf("%t", req.ManagedClusterSelfHeal),
	})

	writeJSON(w, http.StatusOK, managedClusterSelfHealResponse{ManagedClusterSelfHeal: req.ManagedClusterSelfHeal})
}

// addonValuesEngineEnabledResponse is the response/request body shape for
// the addon-values-engine-enabled setting endpoints (gitops-proud P4-I, D2).
type addonValuesEngineEnabledResponse struct {
	// AddonValuesEngineEnabled is true (the default) when the addon-values
	// secrets engine runs its normal periodic/webhook/manual check and
	// write passes. An admin sets this to false to turn the engine off —
	// both the check pass and the write pass stop; rows keep showing their
	// last-known facts. The cluster-connection engine has no matching
	// switch — it is Sharko's own job, not something another tool might
	// already be doing.
	AddonValuesEngineEnabled bool `json:"addon_values_engine_enabled"`
}

// handleGetAddonValuesEngineEnabled godoc
//
// @Summary Get addon-values engine enabled setting
// @Description Returns whether the addon-values secrets engine is switched on (gitops-proud P4-I D2, default true)
// @Tags system
// @Produce json
// @Security BearerAuth
// @Success 200 {object} addonValuesEngineEnabledResponse "Current setting"
// @Failure 503 {object} map[string]interface{} "Settings store not available"
// @Router /settings/addon-values-engine-enabled [get]
func (s *Server) handleGetAddonValuesEngineEnabled(w http.ResponseWriter, r *http.Request) {
	if s.settingsStore == nil {
		writeJSON(w, http.StatusOK, addonValuesEngineEnabledResponse{AddonValuesEngineEnabled: true})
		return
	}
	enabled, err := s.settingsStore.GetAddonValuesEngineEnabled(r.Context())
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "get_addon_values_engine_enabled", err)
		return
	}
	writeJSON(w, http.StatusOK, addonValuesEngineEnabledResponse{AddonValuesEngineEnabled: enabled})
}

// handleSetAddonValuesEngineEnabled godoc
//
// @Summary Set addon-values engine enabled setting
// @Description Sets whether the addon-values secrets engine is switched on (gitops-proud P4-I D2). When turned off, the engine runs no check or write passes. Admin only.
// @Tags system
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body addonValuesEngineEnabledResponse true "Desired setting"
// @Success 200 {object} addonValuesEngineEnabledResponse "Setting saved"
// @Failure 400 {object} map[string]interface{} "Invalid request body"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Forbidden — admin role required"
// @Failure 503 {object} map[string]interface{} "Settings store not available"
// @Router /settings/addon-values-engine-enabled [put]
func (s *Server) handleSetAddonValuesEngineEnabled(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "settings.addon-values-engine-enabled") {
		return
	}
	if s.settingsStore == nil {
		writeError(w, http.StatusServiceUnavailable, "settings store is not available (no in-cluster ConfigMap access)")
		return
	}

	var req addonValuesEngineEnabledResponse
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	if err := s.settingsStore.SetAddonValuesEngineEnabled(r.Context(), req.AddonValuesEngineEnabled); err != nil {
		writeServerError(w, http.StatusInternalServerError, "set_addon_values_engine_enabled", err)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "addon_values_engine_enabled_updated",
		Resource: "settings:addon_values_engine_enabled",
		Detail:   fmt.Sprintf("%t", req.AddonValuesEngineEnabled),
	})

	writeJSON(w, http.StatusOK, addonValuesEngineEnabledResponse{AddonValuesEngineEnabled: req.AddonValuesEngineEnabled})
}
