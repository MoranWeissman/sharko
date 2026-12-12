// Package api — the v4-format addon enable/disable endpoints (v4 Wave 1
// Story 4.3, "the sharpened pipeline"). Distinct routes from
// handleEnableAddon / handleDisableAddon (addon_ops.go) rather than
// branching those handlers by repo format: v3 clusters keep working
// through the exact code path they use today, byte for byte, and a v4
// caller opts in explicitly by using the /v4/ route — no format-sniffing
// footgun where the wrong handler runs against the wrong repo shape.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/providers"
	"github.com/MoranWeissman/sharko/internal/remoteclient"
)

// validateV4PathNames rejects a cluster or addon name that is empty or does
// not match the one shared name pattern (models.ResourceNamePattern), and
// writes the 400 itself. Returns a non-nil error when it wrote one, so the
// caller's line stays `if err := validateV4PathNames(...); err != nil { return }`.
//
// This is the request-edge half of the path-traversal fix. Both names land
// verbatim in a git commit path (cluster-addons/<cluster>.yaml,
// values/clusters/<cluster>/<addon>.yaml) and the addon name also becomes a
// Kubernetes label key, so an unchecked "../.." would let a caller rewrite
// any file in the repo — including the engine pin. Go 1.22's ServeMux
// URL-decodes path segments before PathValue sees them, so "..%2F" arrives
// as a plain "../" and this check is what stops it.
func validateV4PathNames(w http.ResponseWriter, clusterName, addonName string) error {
	for _, pair := range []struct{ kind, value string }{
		{"cluster", clusterName},
		{"addon", addonName},
	} {
		if pair.value == "" {
			err := fmt.Errorf("%s name is required", pair.kind)
			writeError(w, http.StatusBadRequest, err.Error())
			return err
		}
		if !models.IsValidResourceName(pair.value) {
			err := fmt.Errorf("invalid %s name %q: %s", pair.kind, pair.value, models.InvalidResourceNameMessage)
			writeError(w, http.StatusBadRequest, err.Error())
			return err
		}
	}
	return nil
}

// friendlyBodyDecodeError turns a JSON request-body decode error into a
// plain-English message safe to hand back to a caller. encoding/json's own
// error text is a Go implementation detail — "json: cannot unmarshal
// string into Go struct field EnableAddonV4Request.values of type
// map[string]interface {}" — that a Helm user has no way to act on; Moran
// hit exactly this raw message live via the enable-addon dialog's values
// box (Wave 2 ride-along w2-q6 item 2). A *json.UnmarshalTypeError naming
// the "values" field gets the specific, actionable example; every other
// decode failure (bad syntax, wrong type elsewhere) gets a generic
// "not valid JSON" message — never the raw encoding/json string.
func friendlyBodyDecodeError(err error) string {
	var terr *json.UnmarshalTypeError
	if errors.As(err, &terr) {
		if terr.Field == "values" {
			return `values must be a set of key: value pairs, e.g. {"installCRDs": true}`
		}
		if terr.Field != "" {
			// terr.Type is the type Go was filling when it gave up. For a
			// list or a map that is the type of ONE item, not of the field,
			// so the sentence names what was needed and what was found and
			// does not claim what the whole field is (SERVER-2).
			return fmt.Sprintf("the %q field in the request body has the wrong kind of value: Sharko needs %s there and found %s", terr.Field, jsonKindInWords(terr.Type), jsonValueInWords(terr.Value))
		}
		// A body that is valid JSON but the wrong shape ([], "x", 5) has no
		// field to name. It is not "not valid JSON" (SERVER-2).
		return fmt.Sprintf("request body has the wrong shape: Sharko needs %s and found %s", jsonKindInWords(terr.Type), jsonValueInWords(terr.Value))
	}
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return "request body is too large"
	}
	if errors.Is(err, io.EOF) {
		return "request body is empty: send a JSON body"
	}
	if msg := err.Error(); strings.HasPrefix(msg, "json: unknown field ") {
		return "request body has a field Sharko does not know: " + strings.TrimPrefix(msg, "json: unknown field ")
	}
	return "request body is not valid JSON"
}

// jsonValueInWords names the kind of JSON value encoding/json reports in
// UnmarshalTypeError.Value ("string", "number", "number 1.5", "bool",
// "array", "object") the way a person who writes JSON would.
func jsonValueInWords(v string) string {
	switch {
	case v == "string":
		return "text"
	case v == "number" || strings.HasPrefix(v, "number "):
		return "a number"
	case v == "bool":
		return "true or false"
	case v == "array":
		return "a list"
	case v == "object":
		return "a set of key: value pairs"
	case v == "null":
		return "nothing (null)"
	}
	return "a different kind of value"
}

// jsonKindInWords names a Go type the way a person who writes JSON would.
func jsonKindInWords(t reflect.Type) string {
	if t == nil {
		return "a different kind of value"
	}
	switch t.Kind() {
	case reflect.String:
		return "text"
	case reflect.Bool:
		return "true or false"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.Slice, reflect.Array:
		return "a list"
	case reflect.Map, reflect.Struct:
		return "a set of key: value pairs"
	}
	return "a different kind of value"
}

// writeV4OrchestratorError maps an error returned by EnableAddonV4 /
// DisableAddonV4 to the right HTTP status — honest codes instead of a
// blanket 502 (Wave 2 ride-along w2-q6 item 2):
//
//   - confirmation-required            -> 400 (already-well-formed request, missing yes:true)
//   - *orchestrator.V4SemanticValidationError -> 422, structured (handled by the caller BEFORE this helper)
//   - orchestrator.ErrV4AddonNotInCatalog     -> 422, code not_in_catalog
//   - orchestrator.ErrCatalogFileEmpty        -> 422, code empty_catalog_file
//   - orchestrator.ErrMixedRepoLayout         -> 409, code repo_layout
//   - orchestrator.ErrV4ClusterNotFound       -> 404
//   - anything else                           -> 502 (a real upstream/git failure),
//     in Sharko's own words: the step that failed and the kind of failure.
//     The error itself goes to the server log with the request id.
//
// The 422s carry a `code` as well as the message. The add-to-catalog-then-
// enable flow has to tell "this addon is not approved yet" apart from
// "this entry is half-written" apart from "this cluster is missing a
// value", and it was doing that by matching English in the message — which
// fired on the wrong ones and missed the right one (review finding B-2).
func writeV4OrchestratorError(w http.ResponseWriter, r *http.Request, err error) {
	if err.Error() == "confirmation required: set yes: true in request body" {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, orchestrator.ErrV4ClusterNotFound) {
		writeCodedError(w, http.StatusNotFound, CodeClusterNotFound, err.Error(), nil)
		return
	}
	if orchestrator.IsV4RepoUnsupported(err) || errors.Is(err, orchestrator.ErrMixedRepoLayout) {
		writeCodedError(w, http.StatusConflict, CodeRepoLayout, err.Error(), nil)
		return
	}
	if errors.Is(err, orchestrator.ErrV4AddonNotInCatalog) {
		writeCodedError(w, http.StatusUnprocessableEntity, CodeNotInCatalog, err.Error(), nil)
		return
	}
	if errors.Is(err, orchestrator.ErrCatalogFileEmpty) {
		writeCodedError(w, http.StatusUnprocessableEntity, CodeEmptyCatalogFile, err.Error(), nil)
		return
	}
	writeStepFailure(w, r, http.StatusBadGateway, "v4_addon_change", orchestratorFailureSentence(err), err)
}

// handleEnableAddonV4 godoc
//
// @Summary Enable addon on cluster (v4 format)
// @Description Enables an addon on a cluster by writing cluster-addons/{name}.yaml (kind ClusterAddons) and, when values are supplied, values/clusters/{name}/{addon}.yaml — the v4 data-file format (design doc 2026-07-30-v4-data-file-format.md). Runs semantic validation BEFORE any branch or pull request exists: every required value the catalog entry declares must be present (in the supplied values or already on disk), and every secret the addon declares as needed to INSTALL must have a Sharko secret definition wired up. A validation failure returns 422 naming exactly what is missing, in plain English — nothing is written, not even a branch. Secrets the addon only needs at RUNTIME (required_for: runtime on the catalog entry) never block the install; a missing one is instead listed in the response's warnings field, both on a dry-run preview and on the real enable. Requires yes=true for confirmation (or dry_run=true to preview, which also runs validation first).
// @Tags addons
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param name path string true "Cluster name"
// @Param addon path string true "Addon name"
// @Param body body orchestrator.EnableAddonV4Request true "Enable addon request"
// @Success 200 {object} orchestrator.GitResult "Addon enabled (or dry-run preview)"
// @Failure 400 {object} map[string]interface{} "Bad request, invalid JSON body, or missing confirmation"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 404 {object} map[string]interface{} "Cluster is not registered (code cluster_not_found)"
// @Failure 409 {object} map[string]interface{} "The repo carries both the old and the new layout (code repo_layout)"
// @Failure 422 {object} map[string]interface{} "Semantic validation failed (missing required values or undeclared secrets, listed by name) or the addon is not in the catalog. The body carries a machine-readable `code` next to `error`: `not_in_catalog` when the org has not approved this addon (add it first — POST /catalog/addons); `incomplete_entry` when its catalog entry is half-written, with `problems` naming each missing piece; `validation_failed` when the entry is fine but this cluster is missing a required value or a secret definition, also with `problems`; `empty_catalog_file` when catalog.yaml exists but is blank. Branch on the code, never on the message text."
// @Failure 502 {object} map[string]interface{} "Gateway error"
// @Router /v4/clusters/{name}/addons/{addon} [post]
func (s *Server) handleEnableAddonV4(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "addon.enable") {
		return
	}

	clusterName := r.PathValue("name")
	addonName := r.PathValue("addon")
	if err := validateV4PathNames(w, clusterName, addonName); err != nil {
		return
	}

	ac, err := s.connSvc.GetActiveArgocdClient()
	if err != nil {
		writeNoActiveArgocdConnection(w, r)
		return
	}

	// The steps belong together; closing the tab must not cut them in two
	// (LO-87, same as adopt and take over).
	opCtx, cancelOp := detachedWriteContext(r.Context())
	defer cancelOp()
	// Tier 1 attribution through the shared resolver (F8): the service
	// token with a Co-authored-by trailer for the person, and the audit
	// entry records co_author. Before, enable wrote no trailer at all.
	ctx, git, tokRes, err := s.GitProviderForTier(opCtx, r, audit.Tier1)
	if err != nil {
		writeNoActiveGitConnection(w, r)
		return
	}

	var req orchestrator.EnableAddonV4Request
	if r.Body != nil && r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
			return
		}
	}
	req.Cluster = clusterName
	req.Addon = addonName

	orch := orchestrator.New(&s.gitMu, s.credProvider(), ac, git, s.gitopsConfig(), s.repoPaths, nil)
	s.attachPRTracker(orch)
	orch.SetSecretManagement(s.addonSecretDefs, s.secretFetcher, remoteclient.NewClientFromKubeconfig)
	// A `required_for: install` secret whose value is not in the secrets
	// store refuses the enable (gap walk C2, finding 1).
	orch.SetPushSecretSource(s.pushSecretSource())

	result, orchErr := orch.EnableAddonV4(ctx, req)
	if orchErr != nil {
		var verr *orchestrator.V4SemanticValidationError
		if errors.As(orchErr, &verr) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]interface{}{
				"error":    verr.Error(),
				"code":     semanticErrorCode(verr),
				"cluster":  verr.Cluster,
				"addon":    verr.Addon,
				"problems": verr.Problems,
			})
			return
		}
		writeV4OrchestratorError(w, r, orchErr)
		return
	}

	if req.DryRun {
		enrichDryRun(r.Context(), addonEnableCheckedEvent, addonOnClusterResource(clusterName, addonName), "checked turning this add-on on for this cluster without changing anything")
		writeJSON(w, http.StatusOK, withAttributionWarning(result, tokRes))
		return
	}

	if s.clusterRecon != nil {
		s.clusterRecon.Trigger()
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "addon_enabled_on_cluster_v4",
		Resource: fmt.Sprintf("cluster:%s addon:%s", clusterName, addonName),
	})
	writeJSON(w, http.StatusOK, withAttributionWarning(result, tokRes))
}

// handleDisableAddonV4 godoc
//
// @Summary Disable addon on cluster (v4 format)
// @Description Disables an addon on a cluster by setting enabled=false in cluster-addons/{name}.yaml (kind ClusterAddons) — the entry (and its version pin and settings) is KEPT by default so re-enabling is a one-word change; pass remove=true to delete the entry entirely instead. No semantic validation runs (disabling never needs required values or secrets). Requires yes=true for confirmation (or dry_run=true to preview).
// @Tags addons
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param name path string true "Cluster name"
// @Param addon path string true "Addon name"
// @Param body body orchestrator.DisableAddonV4Request true "Disable addon request"
// @Success 200 {object} orchestrator.GitResult "Addon disabled (or dry-run preview)"
// @Failure 400 {object} map[string]interface{} "Bad request, invalid JSON body, or missing confirmation"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 404 {object} map[string]interface{} "Cluster is not registered, or has nothing to disable (code cluster_not_found)"
// @Failure 409 {object} map[string]interface{} "The repo carries both the old and the new layout (code repo_layout)"
// @Failure 502 {object} map[string]interface{} "Gateway error"
// @Router /v4/clusters/{name}/addons/{addon} [delete]
func (s *Server) handleDisableAddonV4(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "addon.disable") {
		return
	}

	clusterName := r.PathValue("name")
	addonName := r.PathValue("addon")
	if err := validateV4PathNames(w, clusterName, addonName); err != nil {
		return
	}

	ac, err := s.connSvc.GetActiveArgocdClient()
	if err != nil {
		writeNoActiveArgocdConnection(w, r)
		return
	}

	// The steps belong together; closing the tab must not cut them in two
	// (SERVER-7, same as adopt, take over and register).
	opCtx, cancelOp := detachedWriteContext(r.Context())
	defer cancelOp()
	// Tier 1 attribution through the shared resolver (F8) — see handleEnableAddonV4.
	ctx, git, tokRes, err := s.GitProviderForTier(opCtx, r, audit.Tier1)
	if err != nil {
		writeNoActiveGitConnection(w, r)
		return
	}

	var req orchestrator.DisableAddonV4Request
	if r.Body != nil && r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
			return
		}
	}
	req.Cluster = clusterName
	req.Addon = addonName

	orch := orchestrator.New(&s.gitMu, s.credProvider(), ac, git, s.gitopsConfig(), s.repoPaths, nil)
	s.attachPRTracker(orch)

	result, orchErr := orch.DisableAddonV4(ctx, req)
	if orchErr != nil {
		writeV4OrchestratorError(w, r, orchErr)
		return
	}

	if req.DryRun {
		enrichDryRun(r.Context(), addonDisableCheckedEvent, addonOnClusterResource(clusterName, addonName), "checked turning this add-on off for this cluster without changing anything")
		writeJSON(w, http.StatusOK, withAttributionWarning(result, tokRes))
		return
	}

	if s.clusterRecon != nil {
		s.clusterRecon.Trigger()
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "addon_disabled_on_cluster_v4",
		Resource: fmt.Sprintf("cluster:%s addon:%s", clusterName, addonName),
	})
	writeJSON(w, http.StatusOK, withAttributionWarning(result, tokRes))
}

// newAddonSecretProvider is the factory pushSecretSource opens the store
// with. A seam for tests; production is providers.NewAddonSecretProvider,
// the same factory cmd/sharko/serve.go builds the secrets reconciler's
// reader with, so the enable gate reads exactly where the delivery reads.
var newAddonSecretProvider = providers.NewAddonSecretProvider

// pushSecretSource returns the reader the addon-enable gate uses to check
// that a `required_for: install` secret's value is really in the secrets
// store (orchestrator/push_source_gate.go). The store is opened only when
// the gate calls it — an addon with no such secret never touches it.
//
// (nil, nil) means no secrets store is set up; an error means one is set
// up but could not be opened. The error goes to the log as a value (the
// log sink replaces its words with their kind) and never into the answer.
func (s *Server) pushSecretSource() orchestrator.PushSecretSourceFn {
	return func() (orchestrator.SecretValueFetcher, error) {
		cfg := s.addonSecretCfg()
		if cfg == nil || cfg.Type == "" {
			return nil, nil
		}
		p, err := newAddonSecretProvider(*cfg)
		if err != nil {
			slog.Warn("[secrets] could not open the secrets store to check an addon's secret",
				"type", cfg.Type, "error", err)
			return nil, err
		}
		return p, nil
	}
}
