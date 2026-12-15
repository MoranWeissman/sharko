package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/providers"
)

// handleGetProviders godoc
//
// @Summary Get providers
// @Description Returns the store Sharko reads cluster logins from (configured_provider: type, region, prefix and its connection status, all about that one store),
// @Description and, separately, the store addon secret values come from (addon_secret_provider: type, region, prefix; null when none is chosen).
// @Tags system
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{} "Provider info"
// @Router /providers [get]
// handleGetProviders handles GET /api/v1/providers — return provider configuration.
func (s *Server) handleGetProviders(w http.ResponseWriter, r *http.Request) {
	availableTypes := []string{"aws-sm", "k8s-secrets"}

	// v4.2.1 (RC-420, finding 3): configured_provider describes ONE store —
	// the cluster-login store — so its name and its "connected" status agree.
	// It used to take its name from the add-on secret store (providerDisplay)
	// and its status from a check on the cluster-login store: with logins on
	// Kubernetes Secrets and add-on secrets on AWS, the page said "AWS
	// Secrets Manager, Connected" when AWS had never been checked. The
	// add-on secret store is reported on its own, in addon_secret_provider.
	displayType, displayRegion, displayPrefix := s.clusterLoginDisplay()
	addonStore := s.addonSecretStoreDisplay()
	if displayType == "" && displayRegion == "" && displayPrefix == "" && s.credProvider() == nil && addonStore == nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"configured_provider": nil,
			"available_types":     availableTypes,
		})
		return
	}

	// Test connectivity to report status using a lightweight health check.
	// A 3-second timeout ensures this never stalls the page load.
	status := "configured"
	var statusError string
	if s.credProvider() != nil {
		hctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := s.credProvider().HealthCheck(hctx); err == nil {
			status = "connected"
		} else {
			// PUBLIC BOUNDARY. statusError lands in the GET /providers response
			// body and the log line was writing the same text into the pod log.
			status = "error"
			orchestrator.LogAnswerFailure(r.Context(), "provider_health_check", "", err)
			statusError = credsafeOr(err, ProviderHealthCheckFailedSentence)
			logging.LoggerFromContext(r.Context()).Warn("[provider] HealthCheck failed", "type", displayType, "region", displayRegion, "prefix", displayPrefix, "error", statusError)
		}
	}

	providerInfo := map[string]interface{}{
		"type":   displayType,
		"region": displayRegion,
		// prefix was previously computed (providerDisplay) but only ever
		// warn-logged — the response silently dropped it. Report it so
		// API consumers see the same provider identity the server uses
		// (V2-cleanup-55.5).
		"prefix": displayPrefix,
		"status": status,
	}
	if statusError != "" {
		providerInfo["error"] = statusError
	}

	// V3-P1.1: surface addon-secret backend status so the UI can detect the
	// "argocd selected for cluster-creds but no addon-secret backend" trap.
	addonSecretStatus, addonSecretMessage := s.addonSecretBackendStatus()
	if addonSecretStatus != "ok" {
		providerInfo["addon_secret_status"] = addonSecretStatus
		if addonSecretMessage != "" {
			providerInfo["addon_secret_message"] = addonSecretMessage
		}
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"configured_provider":   providerInfo,
		"addon_secret_provider": addonStore,
		"available_types":       availableTypes,
	})
}

// clusterLoginDisplay returns the (type, region, prefix) of the store Sharko
// reads cluster logins from — the same store whose HealthCheck gives
// GET /providers its status. With no type set, an install that fell back to
// reading ArgoCD's own cluster Secrets (the in-cluster auto-default) reports
// "argocd", which is what it is really using.
func (s *Server) clusterLoginDisplay() (typ, region, prefix string) {
	if cfg := s.clusterTestCfg(); cfg != nil {
		typ, region, prefix = cfg.Type, cfg.Region, cfg.Prefix
	}
	if typ == "" {
		if _, isArgoCD := s.credProvider().(*providers.ArgoCDProvider); isArgoCD {
			typ = "argocd"
		}
	}
	return typ, region, prefix
}

// addonSecretStoreDisplay returns the store addon secret values come from,
// as shown in GET /providers, or nil when none is chosen. It is not
// health-checked here: building that store's client on every page load is
// what the Test button and the secret delivery job are for.
func (s *Server) addonSecretStoreDisplay() map[string]interface{} {
	cfg := s.addonSecretCfg()
	if cfg == nil || cfg.Type == "" {
		return nil
	}
	return map[string]interface{}{
		"type":   cfg.Type,
		"region": cfg.Region,
		"prefix": cfg.Prefix,
	}
}

// handleTestProvider godoc
//
// @Summary Test provider connectivity
// @Description Tests the configured or provided credentials provider connectivity
// @Tags system
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body map[string]interface{} false "Optional provider type and region to test"
// @Success 200 {object} map[string]interface{} "Test result"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Failure 501 {object} map[string]interface{} "No provider configured"
// @Router /providers/test [post]
// handleTestProvider handles POST /api/v1/providers/test — test provider connectivity.
// Reads optional type/region from request body. If empty, tests the configured provider.
//
// This endpoint tests cluster-test (ClusterCredentialsProvider) backends
// only — the cluster-test factory accepts argocd, aws-sm, k8s-secrets, and
// "" (auto-default) since the V2-cleanup-53.1 arm restore. For any other
// req.Type the factory's error message lists the valid options.
func (s *Server) handleTestProvider(w http.ResponseWriter, r *http.Request) {
	// SECURITY (v4-wave2 review B1): this reaches a secret store with the
	// server's configured credentials and reports back how many cluster
	// secrets it found. It persists nothing, but it is not a read either —
	// same operator tier as the other connectivity tests.
	if !authz.RequireWithResponse(w, r, "provider.test") {
		return
	}
	var req struct {
		Type   string `json:"type"`
		Region string `json:"region"`
	}
	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
			return
		}
	}

	var provider providers.ClusterCredentialsProvider
	var provType string

	if req.Type != "" {
		prov, err := providers.NewClusterTestProvider(providers.ClusterTestProviderConfig{
			Type:   req.Type,
			Region: req.Region,
		})
		if err != nil {
			writeJSON(w, http.StatusOK, connectionErrorFieldsFor(w, connectionKindVault, err))
			return
		}
		provider = prov
		provType = req.Type
	} else if s.credProvider() != nil {
		provider = s.credProvider()
		if s.clusterTestCfg() != nil {
			provType = s.clusterTestCfg().Type
		}
		if provType == "" && s.addonSecretCfg() != nil {
			provType = s.addonSecretCfg().Type
		}
	} else {
		writeError(w, http.StatusNotImplemented, "no provider configured and no type specified in request")
		return
	}

	clusters, err := provider.ListClusters()
	if err != nil {
		writeJSON(w, http.StatusOK, connectionErrorFieldsFor(w, connectionKindVault, err))
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event: "provider_tested",
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":         "connected",
		"clusters_found": len(clusters),
		"message":        providerTestMessage(provType, len(clusters)),
	})
}

// handleTestProviderConfig godoc
//
// @Summary Test ad-hoc provider config
// @Description Tests an arbitrary provider configuration without saving it
// @Tags system
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body map[string]interface{} true "Provider config to test"
// @Success 200 {object} map[string]interface{} "Test result"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Router /providers/test-config [post]
// handleTestProviderConfig tests an ad-hoc cluster-test provider configuration.
//
// The cluster-test factory accepts argocd, aws-sm, k8s-secrets, and ""
// (auto-default) since the V2-cleanup-53.1 arm restore. req.Namespace is
// passed to BOTH namespace slots because this is an ad-hoc, explicitly-typed
// test (each factory arm reads only its own field, so there is no
// cross-contamination risk here — unlike the connection fan-through, where
// the stored namespace's provenance is ambiguous).
func (s *Server) handleTestProviderConfig(w http.ResponseWriter, r *http.Request) {
	// Same gate and same reasoning as handleTestProvider above.
	if !authz.RequireWithResponse(w, r, "provider.test") {
		return
	}
	var req struct {
		Type      string `json:"type"`
		Region    string `json:"region"`
		Prefix    string `json:"prefix"`
		Namespace string `json:"namespace"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}

	prov, err := providers.NewClusterTestProvider(providers.ClusterTestProviderConfig{
		Type:            req.Type,
		ArgoCDNamespace: req.Namespace,
		Region:          req.Region,
		Prefix:          req.Prefix,
		Namespace:       req.Namespace,
	})
	if err != nil {
		writeJSON(w, http.StatusOK, connectionErrorFieldsFor(w, connectionKindVault, err))
		return
	}

	clusters, err := prov.ListClusters()
	if err != nil {
		writeJSON(w, http.StatusOK, connectionErrorFieldsFor(w, connectionKindVault, err))
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event: "provider_tested",
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":         "connected",
		"clusters_found": len(clusters),
	})
}

// handleGetConfig godoc
//
// @Summary Get server config
// @Description Returns non-sensitive server configuration including repo paths, GitOps settings, and ArgoCD status
// @Tags system
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{} "Server configuration"
// @Router /config [get]
// handleGetConfig handles GET /api/v1/config — return non-sensitive server configuration.
func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg := map[string]interface{}{
		"repo_paths": map[string]string{
			"cluster_values": s.repoPaths.ClusterValues,
			"global_values":  s.repoPaths.GlobalValues,
			"charts":         s.repoPaths.Charts,
			"bootstrap":      s.repoPaths.Bootstrap,
		},
		"gitops": map[string]interface{}{
			"pr_auto_merge": s.gitopsConfig().PRAutoMerge,
			"branch_prefix": s.gitopsConfig().BranchPrefix,
			"commit_prefix": s.gitopsConfig().CommitPrefix,
			"base_branch":   s.gitopsConfig().BaseBranch,
		},
	}

	// Provider info (type + region, no secrets).
	if displayType, displayRegion, _ := s.providerDisplay(); displayType != "" || displayRegion != "" {
		cfg["provider"] = map[string]string{
			"type":   displayType,
			"region": displayRegion,
		}
	}

	// ArgoCD connection status.
	argocdInfo := map[string]interface{}{
		"connected": false,
	}
	if ac, err := s.connSvc.GetActiveArgocdClient(); err == nil {
		if ver, err := ac.GetVersion(r.Context()); err == nil {
			argocdInfo["connected"] = true
			argocdInfo["version"] = ver
		}
	}
	cfg["argocd"] = argocdInfo

	writeJSON(w, http.StatusOK, cfg)
}

// providerDisplay returns the (type, region, prefix) triple to show in
// /providers and /config response payloads. The display unifies the two
// typed configs: addon-secret carries the richer fields
// (Type/Region/Prefix/RoleARN) while cluster-test carries the
// authoritative cluster-creds Type. When both are set, addon-secret
// wins for Type/Region/Prefix; if addon-secret is unset
// (cluster-test-only install), we fall back to cluster-test's Type and
// empty Region/Prefix.
func (s *Server) providerDisplay() (typ, region, prefix string) {
	if s.addonSecretCfg() != nil {
		typ = s.addonSecretCfg().Type
		region = s.addonSecretCfg().Region
		prefix = s.addonSecretCfg().Prefix
	}
	if typ == "" && s.clusterTestCfg() != nil {
		typ = s.clusterTestCfg().Type
	}
	return typ, region, prefix
}

// addonSecretBackendStatus returns (status, message) indicating whether the
// addon-secret backend is properly configured (V3-P1.1). Valid statuses:
//
//	"ok"              — addon-secret backend Type is valid (not empty, not "argocd")
//	"missing"         — no addon-secret backend configured (Type is empty)
//	"invalid_argocd"  — Type is "argocd" (rejected by NewAddonSecretProvider)
//
// The UI (story 1.2) uses this to require an explicit addon-secret provider
// choice when the user picks "argocd" for cluster-credentials.
func (s *Server) addonSecretBackendStatus() (status, message string) {
	cfg := s.addonSecretCfg()
	if cfg == nil {
		return "missing", "No addon-secret backend configured"
	}

	switch cfg.Type {
	case "":
		return "missing", "No addon-secret backend configured"
	case "argocd":
		return "invalid_argocd", "ArgoCD provider is cluster-credentials-only; configure a separate backend (aws-sm or k8s-secrets) for addon secrets"
	default:
		return "ok", ""
	}
}

// providerTestMessage is the sentence the Test button shows. A store that
// holds no cluster secrets yet is normal on a fresh install, so "found 0"
// would read as a failure; say what it means instead.
func providerTestMessage(provType string, n int) string {
	if n == 0 {
		return fmt.Sprintf("Connected to %s. It holds no cluster credentials yet. They are saved here when you register a cluster.", provType)
	}
	return fmt.Sprintf("Connected to %s. It holds credentials for %s.", provType, plural(n, "cluster", "clusters"))
}
