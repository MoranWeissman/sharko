package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/MoranWeissman/sharko/internal/providers"
	"net/http"
	"os"
	"strings"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/service"
)

// handleListConnections godoc
//
// @Summary List connections
// @Description Returns all configured Git and ArgoCD connections
// @Tags connections
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{} "Connection list"
// @Failure 500 {object} map[string]interface{} "Internal error"
// @Router /connections/ [get]
func (s *Server) handleListConnections(w http.ResponseWriter, r *http.Request) {
	resp, err := s.connSvc.List()
	if err != nil {
		writeServerError(w, http.StatusInternalServerError, "list_connections", err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleCreateConnection godoc
//
// @Summary Create connection
// @Description Creates a new Git and ArgoCD connection configuration
// @Tags connections
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body models.CreateConnectionRequest true "Connection request"
// @Success 201 {object} map[string]interface{} "Connection created"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 500 {object} map[string]interface{} "Internal error"
// @Router /connections/ [post]
func (s *Server) handleCreateConnection(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "connection.create") {
		return
	}
	var req models.CreateConnectionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}

	if err := s.connSvc.Create(req); err != nil {
		// Validation errors (e.g. invalid git URL) are user-actionable
		// — surface as 400 with the underlying message. Genuine
		// internal failures still 500 with a sanitized body.
		if errors.Is(err, service.ErrValidation) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeServerError(w, http.StatusInternalServerError, "create_connection", err)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "connection_created",
		Resource: fmt.Sprintf("connection:%s", req.Name),
	})
	s.ReinitializeFromConnection()
	writeJSON(w, http.StatusCreated, map[string]string{"status": "created", "name": req.Name})
}

// handleUpdateConnection godoc
//
// @Summary Update connection
// @Description Updates an existing connection configuration; empty token fields retain their saved values. A request whose `git` or `argocd` block carries none of that block's identifying fields (e.g. a GitOps-settings-only or secrets-provider-only save) is treated as not touching that section — the stored `git`/`argocd` config is kept as-is instead of being overwritten with empty values. Secrets backend rules, for both `provider` (cluster credentials) and `addon_secret_provider` (addon secret values): a block that is left out keeps the saved one; a block whose `type` is empty clears the saved one (for the addon backend that means addon secret values come from the cluster backend again); a block with a `type` replaces the saved one, except that when it names the same backend as the saved one (aliases count as the same), an empty `namespace` keeps the saved `namespace`, and a block that leaves the `role_arn` key out keeps the saved `role_arn`. A `role_arn` that is sent wins, even an empty one, which clears the saved default AWS role. A `role_arn` that is not an IAM role ARN (`arn:aws:iam::<account>:role/<name>`) is refused with 400. A different backend starts clean.
// @Tags connections
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param name path string true "Connection name"
// @Param body body models.CreateConnectionRequest true "Updated connection request"
// @Success 200 {object} map[string]interface{} "Connection updated"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 500 {object} map[string]interface{} "Internal error"
// @Router /connections/{name} [put]
func (s *Server) handleUpdateConnection(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "connection.update") {
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "connection name is required")
		return
	}

	// The body is read once and decoded twice: into the request, and to see
	// which provider keys were really sent. A role_arn that is sent, even
	// empty, is the new value (Settings clears the default AWS role that
	// way); one that is left out keeps the saved role (LO-101).
	var raw json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}
	var req models.CreateConnectionRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}
	sent := providerKeysSent(raw)
	req.Name = name // ensure name matches URL

	// For edits: if token/provider fields are empty, keep existing values
	if saved, err := s.connSvc.GetConnection(name); err == nil && saved != nil {
		// Settings pages other than the connection editor itself (GitOps
		// settings, secrets provider) call this same endpoint to save their
		// own section, and must not be forced to reconstruct the git/argocd
		// blocks from parts. GET /connections never exposes enough to
		// round-trip them faithfully — e.g. a self-hosted Gitea repo's host
		// isn't in the masked ConnectionResponse at all, and ArgoCD's
		// `insecure` flag isn't either. A request that carries none of a
		// block's identifying fields is read as "not touching this section"
		// and falls back to the stored value wholesale, the same way
		// req.Provider/req.AddonSecretProvider/req.GitOps already do below.
		// Without this, the client's only options were: invent a repo_url
		// (breaks Gitea, whose host it cannot know) or send real-looking
		// zero values that silently overwrite the stored config (e.g. an
		// ArgoCD connection verified over TLS quietly flipped to insecure).
		if req.Git.RepoURL == "" && req.Git.Owner == "" && req.Git.Repo == "" &&
			req.Git.Organization == "" && req.Git.Project == "" && req.Git.Repository == "" {
			tok, pat := req.Git.Token, req.Git.PAT
			req.Git = saved.Git
			if tok != "" {
				req.Git.Token = tok
			}
			if pat != "" {
				req.Git.PAT = pat
			}
		}
		if req.Git.Token == "" {
			req.Git.Token = saved.Git.Token
		}
		if req.Git.PAT == "" {
			req.Git.PAT = saved.Git.PAT
		}
		if req.Argocd.ServerURL == "" && req.Argocd.Token == "" {
			req.Argocd = saved.Argocd
		}
		if req.Argocd.Token == "" {
			req.Argocd.Token = saved.Argocd.Token
		}
		// A provider block that is missing means "not touching this
		// section", so the saved one stays. A provider block with an EMPTY
		// type is the explicit way to say "none": it clears the saved
		// backend. Without this, choosing "None" in Settings could never
		// remove a backend that was already saved.
		req.Provider = mergeProviderConfig(req.Provider, saved.Provider, sent.providerRole)
		req.AddonSecretProvider = mergeProviderConfig(req.AddonSecretProvider, saved.AddonSecretProvider, sent.addonSecretRole)
		// Preserve existing GitOps settings when not provided
		if req.GitOps == nil {
			req.GitOps = saved.GitOps
		} else if saved.GitOps != nil {
			// Merge: keep existing fields that aren't in the request
			if req.GitOps.BaseBranch == "" {
				req.GitOps.BaseBranch = saved.GitOps.BaseBranch
			}
			if req.GitOps.BranchPrefix == "" {
				req.GitOps.BranchPrefix = saved.GitOps.BranchPrefix
			}
			if req.GitOps.CommitPrefix == "" {
				req.GitOps.CommitPrefix = saved.GitOps.CommitPrefix
			}
			if req.GitOps.PRAutoMerge == nil {
				req.GitOps.PRAutoMerge = saved.GitOps.PRAutoMerge
			}
			if req.GitOps.HostClusterName == "" {
				req.GitOps.HostClusterName = saved.GitOps.HostClusterName
			}
			if req.GitOps.DefaultAddons == "" {
				req.GitOps.DefaultAddons = saved.GitOps.DefaultAddons
			}
		}
	}

	if err := s.connSvc.Create(req); err != nil {
		// Validation errors → 400 (see handleCreateConnection).
		if errors.Is(err, service.ErrValidation) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeServerError(w, http.StatusInternalServerError, "update_connection", err)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "connection_updated",
		Resource: fmt.Sprintf("connection:%s", name),
	})
	s.ReinitializeFromConnection()
	writeJSON(w, http.StatusOK, map[string]string{"status": "updated", "name": name})
}

// handleDeleteConnection godoc
//
// @Summary Delete connection
// @Description Permanently removes a connection configuration
// @Tags connections
// @Produce json
// @Security BearerAuth
// @Param name path string true "Connection name"
// @Success 200 {object} map[string]interface{} "Connection deleted"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 404 {object} map[string]interface{} "No connection with that name"
// @Failure 500 {object} map[string]interface{} "Internal error"
// @Router /connections/{name} [delete]
func (s *Server) handleDeleteConnection(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "connection.delete") {
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "connection name is required")
		return
	}

	if err := s.connSvc.Delete(name); err != nil {
		if errors.Is(err, config.ErrConnectionNotFound) {
			writeError(w, http.StatusNotFound, fmt.Sprintf("connection %q does not exist", name))
			return
		}
		writeServerError(w, http.StatusInternalServerError, "delete_connection", err)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "connection_deleted",
		Resource: fmt.Sprintf("connection:%s", name),
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted", "name": name})
}

// handleSetActiveConnection godoc
//
// @Summary Set active connection
// @Description Sets the specified connection as the active one used by all API operations
// @Tags connections
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body models.SetActiveConnectionRequest true "Set active connection request"
// @Success 200 {object} map[string]interface{} "Active connection set"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 500 {object} map[string]interface{} "Internal error"
// @Router /connections/active [post]
func (s *Server) handleSetActiveConnection(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "connection.set-active") {
		return
	}
	var req models.SetActiveConnectionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}
	// An empty body would set ConnectionName="" and surface as a
	// confusing 500 "connection \"\" not found" via writeServerError;
	// treat empty as a 400 with a clear field-specific message.
	if req.ConnectionName == "" {
		writeError(w, http.StatusBadRequest, "connection_name is required")
		return
	}

	if err := s.connSvc.SetActive(req.ConnectionName); err != nil {
		writeServerError(w, http.StatusInternalServerError, "set_active_connection", err)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "active_connection_changed",
		Resource: fmt.Sprintf("connection:%s", req.ConnectionName),
	})
	s.ReinitializeFromConnection()
	writeJSON(w, http.StatusOK, map[string]string{"status": "active", "connection": req.ConnectionName})
}

// handleTestCredentials godoc
//
// @Summary Test connection credentials
// @Description Tests Git and ArgoCD credentials. With use_saved=true, fetches the named saved connection's stored credentials and tests with those instead of the request body
// @Tags connections
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body models.CreateConnectionRequest true "Connection credentials to test (set use_saved=true with name to test the saved credentials of an existing connection)"
// @Success 200 {object} map[string]interface{} "Credential test result"
// @Failure 400 {object} map[string]interface{} "Bad request (e.g. use_saved=true but no matching saved connection)"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Failure 422 {object} map[string]interface{} "A saved credential was needed for an address that is not the saved connection's own"
// @Router /connections/test-credentials [post]
func (s *Server) handleTestCredentials(w http.ResponseWriter, r *http.Request) {
	// Name the row first, before any early answer. A test that is refused,
	// or stopped on a bad body or a bad saved-credential request, is still a
	// test. With no name set the audit row took its name from the route and
	// read "connections_created", as if the caller had tried to create a
	// connection (LO-35, SERVER-11). The end of the handler may rename it to
	// credentials_tested_saved.
	audit.Enrich(r.Context(), audit.Fields{Event: "credentials_tested"})
	if !authz.RequireWithResponse(w, r, "connection.test") {
		return
	}
	var req models.CreateConnectionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}

	// The contract splits into two paths:
	//
	//   - request body credentials present → test as submitted, optionally
	//     back-filling empty token fields from the saved record by name
	//     (preserves "I changed only the URL but kept the saved token").
	//   - use_saved=true → load the named saved connection's full config
	//     server-side and test that. The user never re-types the saved
	//     credential, and a missing saved connection surfaces as 400.
	//
	// Both Git and ArgoCD share the same saved record, so use_saved is a
	// single boolean — the wizard's blank-keep contract applies
	// symmetrically across both steps.
	conn := &models.Connection{
		Name:   req.Name,
		Git:    req.Git,
		Argocd: req.Argocd,
	}

	usedSaved := false
	if req.UseSaved {
		if req.Name == "" {
			writeError(w, http.StatusBadRequest, "use_saved=true requires connection name in request body")
			return
		}
		saved, err := s.connSvc.GetConnection(req.Name)
		if err != nil || saved == nil {
			writeError(w, http.StatusBadRequest,
				fmt.Sprintf("use_saved=true but no saved connection named %q found", req.Name))
			return
		}
		// Replace credential-bearing fields with the saved record's values.
		// We keep the request's Git/Argocd shape (provider, repo IDs, server
		// URL) so the test exercises any user-edited URL alongside the saved
		// token — but for the typical "blank keep" flow the wizard sends the
		// same URL it loaded, so there's no divergence.
		conn.Git = saved.Git
		conn.Argocd = saved.Argocd
		usedSaved = true
	} else if conn.Name != "" {
		// For edits: if token fields are empty, fill from saved connection.
		// Back-compat for partial-body submits.
		//
		// SECURITY (v4-wave2 review B1): the caller controls the ADDRESS in
		// this same body — git.repo_url, git.provider, argocd.server_url.
		// Back-filling a stored secret into a body that names a different
		// address would hand that secret to an address the caller picked
		// (a self-hosted Git host, or an ArgoCD server, of their choosing).
		// So the stored secret is pinned to the connection's own address:
		// it is filled in only when the submitted address IS the saved one.
		// Ask about a different address and the answer is a refusal, not a
		// silent credential loan.
		if saved, err := s.connSvc.GetConnection(conn.Name); err == nil && saved != nil {
			if !backfillSavedCredentials(w, conn, saved) {
				return
			}
		}
	}

	gitErr, argocdErr, authInfo := s.connSvc.TestCredentials(r.Context(), conn)

	result := map[string]interface{}{
		"git":    map[string]interface{}{"status": "ok"},
		"argocd": map[string]interface{}{"status": "ok"},
	}
	var unrecognised *service.UnrecognisedGitHostError
	if errors.As(gitErr, &unrecognised) {
		// Not a connection failure: the test never went out. Say the real
		// reason in the service's own finished sentence.
		result["git"] = map[string]interface{}{
			"status":     "error",
			"message":    unrecognised.Error(),
			"message_id": "gitHostNotRecognised",
		}
	} else if errors.Is(gitErr, service.ErrGitProviderMissing) {
		// Not a connection failure either: nothing was sent to a Git host.
		result["git"] = map[string]interface{}{
			"status":     "error",
			"message":    service.GitProviderMissingSentence,
			"message_id": "gitProviderMissing",
		}
	} else if gitErr != nil {
		result["git"] = connectionErrorFieldsFor(w, connectionKindGit, gitErr)
	} else if authInfo.GitSource != "" {
		result["git"] = map[string]interface{}{"status": "ok", "auth": authInfo.GitSource}
	}
	if errors.Is(argocdErr, service.ErrArgocdNotTested) {
		// Same shape as every other ArgoCD result (status + message), with a
		// status of its own, so nothing that reads "status" == "ok" can take
		// it for a pass.
		result["argocd"] = map[string]interface{}{
			"status":  connectionTestStatusNotTested,
			"message": argocdNotTestedBadGitAddress,
		}
	} else if argocdErr != nil {
		result["argocd"] = connectionErrorFieldsFor(w, connectionKindArgoCD, argocdErr)
	} else if authInfo.ArgocdSource != "" {
		result["argocd"] = map[string]interface{}{"status": "ok", "auth": authInfo.ArgocdSource}
	}

	// Mark the audit entry when the saved-credential path ran so the
	// test event is traceable distinctly from a fresh-body test.
	auditEvent := "credentials_tested"
	if usedSaved {
		auditEvent = "credentials_tested_saved"
	}
	auditFields := audit.Fields{Event: auditEvent}
	if usedSaved {
		auditFields.Resource = fmt.Sprintf("connection:%s", req.Name)
	}
	audit.Enrich(r.Context(), auditFields)
	writeJSON(w, http.StatusOK, result)
}

// backfillSavedCredentials fills the blank credential fields of a
// test-credentials request from the saved connection of the same name — but
// only for an address that belongs to that saved connection.
//
// It returns true when the request may go on to be tested, and false when it
// has already answered the caller with a 422 refusal.
//
// Why the pin exists (v4-wave2 review B1): the stored Git token and ArgoCD
// token are secrets the caller never typed and, for a viewer or an operator,
// may never have been allowed to see. The rest of the same request body says
// WHERE to send them. Filling in the secret without checking the address is
// what turns a connectivity test into a way to read the stored credentials
// out of the server. Nothing is pinned when there is no stored secret to
// lend, and nothing is pinned when the caller gave no address at all —
// there is nothing to leak in either case.
func backfillSavedCredentials(w http.ResponseWriter, conn, saved *models.Connection) bool {
	// --- Git ---
	// No provider and an address Sharko cannot tell the provider from: the
	// test stops before it reaches any Git host and answers the
	// missing-provider sentence, so there is nothing to lend the saved token
	// to. Comparing the address here would guess GitHub for the host and
	// refuse with "a different Git repository address", which is not the
	// reason (LO-128).
	providerUnknown := conn.Git.Provider == "" && conn.Git.RepoURL != "" &&
		!service.CanWorkOutGitProvider(conn.Git.RepoURL)
	if !providerUnknown && conn.Git.Token == "" && conn.Git.PAT == "" &&
		(saved.Git.Token != "" || saved.Git.PAT != "") &&
		submittedGitAddress(conn.Git) {

		if !sameGitAddress(conn.Git, saved.Git) {
			writeError(w, http.StatusUnprocessableEntity, savedCredentialRefusal("Git repository"))
			return false
		}
		conn.Git.Token = saved.Git.Token
		conn.Git.PAT = saved.Git.PAT
	}

	// --- ArgoCD ---
	if conn.Argocd.Token == "" && saved.Argocd.Token != "" && conn.Argocd.ServerURL != "" {
		if !sameArgocdEndpoint(conn.Argocd.ServerURL, saved.Argocd.ServerURL) {
			writeError(w, http.StatusUnprocessableEntity, savedCredentialRefusal("ArgoCD server"))
			return false
		}
		conn.Argocd.Token = saved.Argocd.Token
	}

	return true
}

// savedCredentialRefusal is the plain-words body of the 422 above. It says
// what happened and what to do instead, and it deliberately does NOT echo the
// saved address back — that would answer "what is this connection pointing
// at?" for a caller who only asked to test something else.
func savedCredentialRefusal(what string) string {
	return "the saved credential for this connection belongs to a different " + what +
		" address than the one you sent, so it was not used. To test a different address, submit its credentials explicitly."
}

// submittedGitAddress reports whether the caller named a Git address at all.
// A body with no address has nowhere to send a token, so there is nothing to
// pin — the test simply fails downstream on the missing configuration, the
// same as it always did.
func submittedGitAddress(g models.GitRepoConfig) bool {
	return g.RepoURL != "" || g.Owner != "" || g.Organization != ""
}

// sameGitAddress reports whether the submitted Git block points at the same
// place the saved connection does.
//
// The comparison runs over the SAME derivation the test path itself uses:
// ParseRepoURL fills in the provider from the URL's host when the caller left
// it out, and the provider is what decides whether the token goes to
// api.github.com or to a self-hosted address taken straight out of repo_url.
// Comparing the derived provider plus the URL therefore covers every way the
// token's destination host can be chosen. Differences BELOW the host —
// owner, repo, project — are not part of the check: those stay on the saved
// connection's own host, which the token already belongs to.
func sameGitAddress(submitted, saved models.GitRepoConfig) bool {
	probe := submitted // copy — ParseRepoURL mutates its receiver
	_ = probe.ParseRepoURL()
	if probe.Provider != saved.Provider {
		return false
	}
	return sameEndpoint(probe.RepoURL, saved.RepoURL)
}

// sameArgocdEndpoint is sameEndpoint for the ArgoCD address, with the
// credential taken off both sides first.
//
// # Why the credential must not count towards "same address"
//
// An operator who saved an address with a token written into it — which
// Sharko used to accept — now reads that address back with the token removed,
// because that is all any screen may show. So the address they send back is
// not byte-identical to the one Sharko stored, and a plain comparison would
// call it a different ArgoCD and refuse to lend them their own saved token.
// The two addresses point at the same server; only the part nobody may see is
// different.
//
// # Why this does not weaken the pin
//
// The pin exists so the stored token is not sent somewhere the caller chose.
// Where a request goes is decided by the scheme, the host and the port — the
// userinfo section, the query and the fragment redirect nothing. Those three
// are exactly what is stripped, so a caller cannot use them to point the
// stored token at a server of their own.
//
// When either side cannot be taken apart with confidence, the raw comparison
// is used instead: an address Sharko cannot parse must match exactly, which is
// the stricter of the two answers.
func sameArgocdEndpoint(a, b string) bool {
	safeA, safeB := models.SafeArgocdServerURL(a), models.SafeArgocdServerURL(b)
	if safeA == "" || safeB == "" {
		return sameEndpoint(a, b)
	}
	return sameEndpoint(safeA, safeB)
}

// sameEndpoint compares two addresses the way a Git host or an ArgoCD server
// would: case-insensitively, ignoring a trailing slash and the optional .git
// suffix. Anything beyond that cosmetic difference counts as a different
// address.
func sameEndpoint(a, b string) bool {
	return strings.EqualFold(normalizeEndpoint(a), normalizeEndpoint(b))
}

func normalizeEndpoint(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "/")
	s = strings.TrimSuffix(s, ".git")
	return strings.TrimSuffix(s, "/")
}

// handleDiscoverArgocd godoc
//
// @Summary Discover ArgoCD URL
// @Description Attempts to auto-discover the ArgoCD server URL from the Kubernetes cluster
// @Tags connections
// @Produce json
// @Security BearerAuth
// @Param namespace query string false "Kubernetes namespace to search (default: argocd)"
// @Success 200 {object} map[string]interface{} "Discovered ArgoCD URL"
// @Router /connections/discover-argocd [get]
func (s *Server) handleDiscoverArgocd(w http.ResponseWriter, r *http.Request) {
	ns := discoverArgocdNamespace(r.URL.Query().Get("namespace"))
	url := s.connSvc.DiscoverArgocdURL(ns)
	hasEnvToken := os.Getenv("ARGOCD_TOKEN") != ""

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"server_url":    url,
		"has_env_token": hasEnvToken,
		"namespace":     ns,
	})
}

// handleGitDefaults godoc
//
// @Summary Git settings declared in the Helm chart
// @Description Returns the Git provider and repository address the operator set in the Helm chart connection settings for Git. Both are empty strings when the chart does not set them. A user name or password written into the address is never sent back: it is taken out, and an address Sharko cannot read safely comes back empty. The first-run wizard uses this to pre-pick the provider and fill in the address.
// @Tags connections
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{} "Declared Git provider and repository address"
// @Router /connections/git-defaults [get]
func (s *Server) handleGitDefaults(w http.ResponseWriter, r *http.Request) {
	provider, repoURL := config.DeclaredGitDefaults()
	// The chart value is the operator's own text and nothing checks it for a
	// credential, so a token written into the address (https://x:TOKEN@host)
	// would otherwise come straight back. SafeRepoURL takes it out, and gives
	// "" for an address it cannot read safely.
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"provider": provider,
		"repo_url": credsafe.SafeRepoURL(repoURL),
	})
}

// handleTestConnection godoc
//
// @Summary Test active connection
// @Description Tests the currently active Git and ArgoCD connection
// @Tags connections
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{} "Connection test result"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Router /connections/test [post]
func (s *Server) handleTestConnection(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "connection.test") {
		// Same as handleTestCredentials: a refused test keeps its own name.
		audit.Enrich(r.Context(), audit.Fields{Event: "connection_tested"})
		return
	}
	gitErr, argocdErr := s.connSvc.TestConnection(r.Context())

	result := map[string]interface{}{
		"git":    map[string]interface{}{"status": "ok"},
		"argocd": map[string]interface{}{"status": "ok"},
	}

	if gitErr != nil {
		result["git"] = connectionErrorFieldsFor(w, connectionKindGit, gitErr)
	}
	if argocdErr != nil {
		result["argocd"] = connectionErrorFieldsFor(w, connectionKindArgoCD, argocdErr)
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event: "connection_tested",
	})
	writeJSON(w, http.StatusOK, result)
}

// roleKeysSent says which provider blocks of an update request carry a
// role_arn key at all, empty or not.
type roleKeysSent struct {
	providerRole    bool
	addonSecretRole bool
}

// providerKeysSent reads the raw update body for role_arn keys. A body that
// is not an object, or a block that is not one, counts as "not sent": the
// real decode has already accepted or refused the body.
func providerKeysSent(raw json.RawMessage) roleKeysSent {
	var probe struct {
		Provider            map[string]json.RawMessage `json:"provider"`
		AddonSecretProvider map[string]json.RawMessage `json:"addon_secret_provider"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return roleKeysSent{}
	}
	_, p := probe.Provider["role_arn"]
	_, a := probe.AddonSecretProvider["role_arn"]
	return roleKeysSent{providerRole: p, addonSecretRole: a}
}

// mergeProviderConfig decides what a connection update does with a provider
// block. Missing keeps the saved block. An empty type clears it. Anything
// else replaces it, except that, for the same backend, a Namespace the
// request leaves empty is kept from the saved block, and so is the RoleARN
// when the request leaves the role_arn key out (roleSent false). A role_arn
// that is sent wins, even an empty one: that is how Settings clears the
// default AWS role. Switching to a different backend starts clean, so a role
// or namespace never follows the user onto a backend it does not belong to.
func mergeProviderConfig(req, saved *models.ProviderConfig, roleSent bool) *models.ProviderConfig {
	if req == nil {
		return saved
	}
	if req.Type == "" {
		return nil
	}
	if saved != nil && sameBackend(req.Type, saved.Type) {
		merged := *req
		if merged.Namespace == "" {
			merged.Namespace = saved.Namespace
		}
		if merged.RoleARN == "" && !roleSent {
			merged.RoleARN = saved.RoleARN
		}
		return &merged
	}
	return req
}

// sameBackend reports whether two provider type strings name the same
// backend, treating the accepted aliases as one.
func sameBackend(a, b string) bool {
	return canonicalBackend(a) == canonicalBackend(b)
}

func canonicalBackend(t string) string {
	switch t {
	case "aws-sm", "aws-secrets-manager":
		return "aws-sm"
	case "k8s-secrets", "kubernetes":
		return "k8s-secrets"
	case "gcp", "gcp-sm", "google-secret-manager":
		return "gcp"
	case "azure", "azure-kv", "azure-key-vault":
		return "azure"
	}
	return t
}

// discoverArgocdNamespace is the namespace the discover-argocd endpoint
// searches: the query value, else the one setting.
func discoverArgocdNamespace(fromQuery string) string {
	if fromQuery != "" {
		return fromQuery
	}
	return providers.ResolveArgoCDNamespace()
}
