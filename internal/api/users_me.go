package api

// users_me.go — endpoints for the authenticated caller's own profile.
//
// In v1.20 these power the "My Account" section of the Settings UI:
//   GET    /api/v1/users/me                 — return profile + has_github_token
//   PUT    /api/v1/users/me/github-token    — set/replace per-user GitHub PAT
//   DELETE /api/v1/users/me/github-token    — clear per-user GitHub PAT
//
// The PAT is encrypted at rest (AES-256-GCM, SHARKO_ENCRYPTION_KEY) and is never
// returned to the client — only a `has_github_token` boolean is exposed on GET.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// meResponse is the shape returned from GET /api/v1/users/me.
type meResponse struct {
	Username       string `json:"username"`
	Role           string `json:"role"`
	HasGitHubToken bool   `json:"has_github_token"`
	// APIKey is true when the caller came in with an API key. Username is
	// then the name of the key, not a person.
	APIKey bool `json:"api_key"`
	// AuthType is "api_key" or "session" (a login with user name and
	// password).
	AuthType string `json:"auth_type" enums:"api_key,session"`
	// MustChangePassword is true when the user must pick a new password
	// before Sharko does anything else for them. Always false for an API
	// key.
	MustChangePassword bool `json:"must_change_password"`
}

// handleGetMe godoc
//
// @Summary Get current user profile
// @Description Returns the authenticated caller's profile. `has_github_token` indicates whether a per-user GitHub PAT is configured for tiered attribution.
// @Tags auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} api.meResponse "Current user"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Router /users/me [get]
func (s *Server) handleGetMe(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "user.me") {
		return
	}

	username := r.Header.Get("X-Sharko-User")
	if username == "" {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	role := r.Header.Get("X-Sharko-Role")
	if role == "" {
		role = "viewer"
	}

	apiKey := isAPIKeyRequest(r)
	authType := authKindLogin
	if apiKey {
		authType = authKindAPIKey
	}
	resp := meResponse{
		Username: username,
		Role:     role,
		// A key has no saved personal Git token of its own. The lookup is
		// by name, so it is skipped for a key on purpose.
		HasGitHubToken: !apiKey && s.authStore.HasUserGitHubToken(username),
		APIKey:         apiKey,
		AuthType:       authType,
		// The same name can belong to a key and a user only in old data
		// (see LO-26), so the mark is read for a login only.
		MustChangePassword: !apiKey && s.authStore.MustChangePassword(username),
	}
	writeJSON(w, http.StatusOK, resp)
}

// setMyGitHubTokenRequest is the request body for PUT /api/v1/users/me/github-token.
type setMyGitHubTokenRequest struct {
	Token string `json:"token"`
}

// handleSetMyGitHubToken godoc
//
// @Summary Set personal GitHub token
// @Description Stores an encrypted personal GitHub PAT for the authenticated user. The PAT is preferred over the service token when the user performs Tier 2 (configuration) actions, so the resulting Git commit is authored by the user rather than the Sharko service account.
// @Tags auth
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body api.setMyGitHubTokenRequest true "Token payload"
// @Success 200 {object} map[string]interface{} "Token saved"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Router /users/me/github-token [put]
func (s *Server) handleSetMyGitHubToken(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "user.me.set-token") {
		return
	}

	username := r.Header.Get("X-Sharko-User")
	if username == "" {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	var req setMyGitHubTokenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	if req.Token == "" {
		writeError(w, http.StatusBadRequest, "token is required")
		return
	}

	encKey := os.Getenv("SHARKO_ENCRYPTION_KEY")
	if encKey == "" {
		writeError(w, http.StatusInternalServerError, "encryption key not configured")
		return
	}

	if err := s.authStore.SetUserGitHubToken(username, req.Token, encKey); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "user_github_token_set",
		Resource: fmt.Sprintf("user:%s", username),
		Tier:     audit.TierPersonal,
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":           "saved",
		"has_github_token": true,
	})
}

// handleClearMyGitHubToken godoc
//
// @Summary Clear personal GitHub token
// @Description Removes the authenticated user's personal GitHub PAT. After clearing, Tier 2 actions fall back to the service token with a co-author trailer for attribution.
// @Tags auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{} "Token cleared"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Router /users/me/github-token [delete]
func (s *Server) handleClearMyGitHubToken(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "user.me.clear-token") {
		return
	}

	username := r.Header.Get("X-Sharko-User")
	if username == "" {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	if err := s.authStore.ClearUserGitHubToken(username); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "user_github_token_cleared",
		Resource: fmt.Sprintf("user:%s", username),
		Tier:     audit.TierPersonal,
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":           "cleared",
		"has_github_token": false,
	})
}

// handleTestMyGitHubToken godoc
//
// @Summary Test personal Git token
// @Description Validates the authenticated user's stored personal Git token. On a GitHub connection it calls GitHub's `/user` endpoint and returns the GitHub login. On a Gitea or Azure DevOps connection it reads the active GitOps repo with the token and returns the provider name (git_provider) on success.
// @Tags auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{} "Token valid"
// @Failure 400 {object} map[string]interface{} "Token invalid or not set"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Router /users/me/github-token/test [post]
func (s *Server) handleTestMyGitHubToken(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "user.me.set-token") {
		return
	}

	username := r.Header.Get("X-Sharko-User")
	if username == "" {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	encKey := os.Getenv("SHARKO_ENCRYPTION_KEY")
	if encKey == "" {
		writeError(w, http.StatusInternalServerError, "encryption key not configured")
		return
	}

	token, err := s.authStore.GetUserGitHubToken(username, encKey)
	if err != nil {
		writeStepFailure(w, r, http.StatusInternalServerError, "unlock_personal_token", PersonalTokenUnlockFailedSentence, err)
		return
	}
	if token == "" {
		writeError(w, http.StatusBadRequest, "no personal Git token configured")
		return
	}

	// v4.0.4 U9c: on a Gitea or Azure DevOps connection, asking
	// api.github.com about the token says nothing useful. Test it against
	// the connection's own Git host instead, by reading the GitOps repo
	// with it — the same thing Sharko does with the token when it writes.
	if conn, cerr := s.connSvc.GetActiveConnectionInfo(); cerr == nil && conn != nil &&
		conn.Git.Provider != "" && conn.Git.Provider != models.GitProviderGitHub {
		status, body := s.testPersonalTokenOnHost(r.Context(), conn, token)
		if status == http.StatusOK {
			audit.Enrich(r.Context(), audit.Fields{
				Event:    "user_github_token_tested",
				Resource: fmt.Sprintf("user:%s", username),
				Tier:     audit.TierPersonal,
			})
		}
		writeJSON(w, status, body)
		return
	}

	login, err := validateGitHubToken(r.Context(), token)
	if err != nil {
		writeError(w, http.StatusBadRequest, "token validation failed: "+err.Error())
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "user_github_token_tested",
		Resource: fmt.Sprintf("user:%s", username),
		Tier:     audit.TierPersonal,
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":       "ok",
		"github_login": login,
	})
}

// PersonalTokenHostTestFailed is the message returned when a personal token
// cannot read the GitOps repo on a non-GitHub Git host. It never carries the
// underlying error: that can name the server address or echo the request.
const PersonalTokenHostTestFailed = "token validation failed: this token could not read the GitOps repo on your Git host. Check that it is still valid and can read and write that repo."

// PersonalTokenHostNotSupported is returned when the connection's Git host
// is one Sharko cannot test a personal token against. Nothing was checked.
const PersonalTokenHostNotSupported = "token test is not available for this Git host, so the token was not checked."

// testPersonalTokenOnHost checks a personal token on a non-GitHub Git host
// by building the same provider Sharko writes with and reading the repo
// through it (TestConnection). Returns the HTTP status and JSON body.
func (s *Server) testPersonalTokenOnHost(ctx context.Context, conn *models.Connection, token string) (int, map[string]interface{}) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Fail closed: only hosts where providerFromConnectionWithToken builds
	// a provider from THIS token. For any other value (and for an empty
	// token) it hands back the service provider, and the test would check
	// the service token instead of the user's.
	switch conn.Git.Provider {
	case models.GitProviderGitea, models.GitProviderAzureDevOps:
	default:
		slog.Info("personal token test: git host not supported", "provider", string(conn.Git.Provider))
		return http.StatusBadRequest, map[string]interface{}{"error": PersonalTokenHostNotSupported}
	}
	if token == "" {
		return http.StatusBadRequest, map[string]interface{}{"error": PersonalTokenHostTestFailed}
	}
	gp, err := s.providerFromConnectionWithToken(conn, token)
	if err != nil || gp == nil {
		slog.Info("personal token test: could not build git provider", "provider", string(conn.Git.Provider))
		return http.StatusBadRequest, map[string]interface{}{"error": PersonalTokenHostTestFailed}
	}
	if err := gp.TestConnection(ctx); err != nil {
		slog.Info("personal token test: repo read failed", "provider", string(conn.Git.Provider))
		return http.StatusBadRequest, map[string]interface{}{"error": PersonalTokenHostTestFailed}
	}
	return http.StatusOK, map[string]interface{}{
		"status":       "ok",
		"git_provider": string(conn.Git.Provider),
	}
}

// PersonalTokenUnlockFailedSentence is the answer when the saved personal
// token cannot be decrypted. The decrypt error's own words go to the server
// log only.
const PersonalTokenUnlockFailedSentence = "Sharko could not unlock your saved personal Git token with this server's encryption key. The key may have changed since you saved it. Save the token again."

// What the token test says when GitHub could not be asked, or its answer
// could not be read. Each follows "token validation failed: ". The error's
// own words (an address, a network error) go to the server log only.
const (
	GitHubTokenCheckUnreachableReason = "Sharko could not reach GitHub to check the token. The server log has more detail."
	GitHubTokenCheckUnreadableReason  = "Sharko could not read GitHub's answer about the token. The server log has more detail."
)

// githubUserAPIURL is where validateGitHubToken asks GitHub who the token
// belongs to. A var so tests can point it at a local server.
var githubUserAPIURL = "https://api.github.com/user"

// validateGitHubToken calls GET https://api.github.com/user to validate the
// PAT, returning the login on success or an error otherwise. Every error it
// returns is in Sharko's own words; a failed call's own words go to the
// server log with the request id.
func validateGitHubToken(ctx context.Context, token string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubUserAPIURL, nil)
	if err != nil {
		orchestrator.LogAnswerFailure(ctx, "github_token_check", "", err)
		return "", errors.New(GitHubTokenCheckUnreachableReason)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		orchestrator.LogAnswerFailure(ctx, "github_token_check", "", err)
		return "", errors.New(GitHubTokenCheckUnreachableReason)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return "", fmt.Errorf("token rejected (401)")
	}
	if resp.StatusCode == http.StatusForbidden {
		return "", fmt.Errorf("token forbidden (403) — check scopes")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("github returned status %d", resp.StatusCode)
	}

	var body struct {
		Login string `json:"login"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		orchestrator.LogAnswerFailure(ctx, "github_token_check", "", err)
		return "", errors.New(GitHubTokenCheckUnreadableReason)
	}
	return body.Login, nil
}
