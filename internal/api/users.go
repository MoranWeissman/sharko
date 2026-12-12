package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/auth"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// handleListUsers godoc
//
// @Summary List users
// @Description Returns all configured users (admin only)
// @Tags auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{} "User list"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Router /users [get]
func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "user.list") {
		return
	}
	users := s.authStore.ListUsers()
	writeJSON(w, http.StatusOK, users)
}

// handleCreateUser godoc
//
// @Summary Create user
// @Description Creates a new user with a generated temporary password (admin only)
// @Tags auth
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body map[string]interface{} true "Create user request with username and role"
// @Success 201 {object} map[string]interface{} "User created with temp password"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Failure 500 {object} map[string]interface{} "The user could not be saved"
// @Router /users [post]
func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "user.create") {
		return
	}

	var req struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}
	if req.Username == "" {
		writeError(w, http.StatusBadRequest, "username is required")
		return
	}

	tempPassword, err := s.authStore.CreateUser(req.Username, req.Role)
	if err != nil {
		// A bad user name gets the one plain sentence, exactly.
		if errors.Is(err, auth.ErrInvalidUsername) {
			writeError(w, http.StatusBadRequest, auth.InvalidUsernameSentence)
			return
		}
		if errors.Is(err, auth.ErrUsernameTooLong) {
			writeError(w, http.StatusBadRequest, auth.UsernameTooLongSentence)
			return
		}
		// The user list write reported an error and Sharko could not read
		// the list back: the user may be saved. "could not save" would be
		// wrong, and a retry would only hear "already exists" (MF review 2,
		// finding 7).
		var maybe *auth.UserMaybeSavedError
		if errors.As(err, &maybe) {
			writeStepFailure(w, r, http.StatusInternalServerError, "create_user",
				UserMaybeSavedSentence(maybe.Username)+orchestrator.KubernetesReason(err), err)
			return
		}
		// What the caller asked for was wrong: 400. Anything else is a
		// storage failure on our side: 500. The text holds no password or
		// hash (see createUserK8s).
		writeUserStoreError(w, r, "create_user", "save the new user", err)
		return
	}

	// The role the user really got. A request with no role makes a viewer,
	// and the answer used to show the empty role that was sent.
	role := req.Role
	if created := s.authStore.GetUser(req.Username); created != nil {
		role = created.Role
	}
	audit.Enrich(r.Context(), audit.Fields{
		Event:    "user_created",
		Resource: fmt.Sprintf("user:%s", req.Username),
		Detail:   fmt.Sprintf("role=%s", role),
	})
	writeJSON(w, http.StatusCreated, map[string]string{
		"username":      req.Username,
		"role":          role,
		"temp_password": tempPassword,
		"message":       CreateUserMessage,
	})
}

// handleUpdateUser godoc
//
// @Summary Update user
// @Description Updates a user's role and enabled status (admin only)
// @Tags auth
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param username path string true "Username"
// @Param body body map[string]interface{} true "Update user request with enabled flag and role"
// @Success 200 {object} map[string]interface{} "Updated user"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Failure 404 {object} map[string]interface{} "No user has this name"
// @Failure 409 {object} map[string]interface{} "The change would leave no admin who can log in"
// @Failure 500 {object} map[string]interface{} "The user could not be saved"
// @Router /users/{username} [put]
func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "user.change-role") {
		return
	}

	username := r.PathValue("username")
	if username == "" {
		writeError(w, http.StatusBadRequest, "username is required")
		return
	}

	var req struct {
		Enabled *bool  `json:"enabled"`
		Role    string `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
		return
	}

	// A part that is left out is kept as it is saved. A request that only
	// changes the role must never turn a disabled account back on (it used
	// to: a missing "enabled" was read as true).
	before := s.authStore.GetUser(username)

	if err := s.authStore.UpdateUserFields(username, req.Enabled, req.Role); err != nil {
		writeUserStoreError(w, r, "update_user", "save the changes to this user", err)
		return
	}

	user := s.authStore.GetUser(username)

	// A changed role or a switched-off account ends every login of that
	// user right away. They log in again and get the new role.
	ended := 0
	if before != nil && user != nil && (before.Role != user.Role || (before.Enabled && !user.Enabled)) {
		ended = endSessionsForUser(username, "")
	}

	detail := ""
	if user != nil {
		detail = fmt.Sprintf("role=%s enabled=%t logins ended: %d", user.Role, user.Enabled, ended)
	}
	audit.Enrich(r.Context(), audit.Fields{
		Event:    "user_updated",
		Resource: fmt.Sprintf("user:%s", username),
		Detail:   detail,
	})
	writeJSON(w, http.StatusOK, user)
}

// handleDeleteUser godoc
//
// @Summary Delete user
// @Description Permanently deletes a user account (admin only)
// @Tags auth
// @Produce json
// @Security BearerAuth
// @Param username path string true "Username"
// @Success 200 {object} map[string]interface{} "User deleted"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Failure 404 {object} map[string]interface{} "No user has this name"
// @Failure 409 {object} map[string]interface{} "The change would leave no admin who can log in"
// @Failure 500 {object} map[string]interface{} "The user could not be removed"
// @Router /users/{username} [delete]
func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "user.delete") {
		return
	}

	username := r.PathValue("username")
	if username == "" {
		writeError(w, http.StatusBadRequest, "username is required")
		return
	}

	if s.authStore.GetUser(username) == nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("user %q not found", username))
		return
	}

	// A delete that would leave no admin who can log in is refused here,
	// before any key is revoked, so a refused delete keeps the user's keys.
	// DeleteUser checks again on the list it writes, for two changes at the
	// same time.
	if err := s.authStore.CheckNotLastAdmin(username); err != nil {
		writeUserStoreError(w, r, "delete_user", "check the user list", err)
		return
	}

	// The keys go first. A delete that stopped half way (the user list was
	// written, the Secret was not) used to leave every key the user made
	// still working, because the keys were only revoked after a delete that
	// worked. Now, if the keys cannot be revoked, nothing is deleted.
	revoked, revokeErr := s.authStore.RevokeTokensCreatedBy(username)
	if revokeErr != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf(UserNotDeletedKeysNotRevokedSentence, username))
		return
	}

	if err := s.authStore.DeleteUser(username); err != nil {
		// The store's text names the storage step that failed. It goes to
		// the server log, found by the request id. The answer says in
		// plain words what happened, and names the keys that were already
		// revoked (AUTH-11).
		slog.Warn("a user delete stopped half way", "username", username,
			"api_keys_revoked", len(revoked), "error", err,
			"request_id", logging.RequestID(r.Context()))
		status := userErrorStatus(err)
		sentence := fmt.Sprintf(UserNotDeletedSentence, username)
		if len(revoked) > 0 {
			sentence = fmt.Sprintf(UserNotDeletedKeysRevokedSentence, username)
		}
		switch {
		case auth.IsNotFoundError(err), auth.IsLastAdminError(err):
			sentence = err.Error()
		case s.authStore.GetUser(username) == nil:
			// The user is already out of the user list (see DeleteUser),
			// so they cannot log in, and their logins end here too.
			endSessionsForUser(username, "")
			sentence = fmt.Sprintf(UserDeletedEntriesLeftSentence, username)
		}
		writeUserHalfFailure(w, status, sentence+revokedKeysNote(revoked), revoked)
		return
	}

	// A deleted user is cut off at once: every login ends. A key the user
	// made between the first revoke and the delete is revoked now.
	ended := endSessionsForUser(username, "")
	late, lateErr := s.authStore.RevokeTokensCreatedBy(username)
	revoked = append(revoked, late...)
	sort.Strings(revoked)

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "user_deleted",
		Resource: fmt.Sprintf("user:%s", username),
		Detail:   fmt.Sprintf("logins ended: %d, API keys revoked: %d", ended, len(revoked)),
	})
	if lateErr != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf(UserDeletedKeysNotRevokedSentence, username))
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"message":          "user deleted",
		"revoked_api_keys": revoked,
	})
}

// ResetPasswordRequest is the optional body of a password reset.
type ResetPasswordRequest struct {
	// RevokeAPIKeys says whether the API keys the user created are revoked
	// with the reset. Left out, they are revoked.
	RevokeAPIKeys *bool `json:"revoke_api_keys,omitempty"`
}

// handleResetPassword godoc
//
// @Summary Reset user password
// @Description Resets a user's password and returns a new temporary password (admin only). The API keys the user created are revoked too, unless the body says "revoke_api_keys": false. The body can be left out.
// @Tags auth
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param username path string true "Username"
// @Param body body ResetPasswordRequest false "Whether the user's API keys are revoked too (default true)"
// @Success 200 {object} map[string]interface{} "Temp password, and the API keys that were revoked"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Forbidden"
// @Failure 404 {object} map[string]interface{} "No user has this name"
// @Failure 500 {object} map[string]interface{} "The new password could not be saved"
// @Router /users/{username}/reset-password [post]
func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "user.reset-password") {
		return
	}

	username := r.PathValue("username")
	if username == "" {
		writeError(w, http.StatusBadRequest, "username is required")
		return
	}

	// The body is optional. Left out, the keys are revoked: a reset is most
	// often done because someone else may have used the account, and a key
	// they made would still let them in.
	var req ResetPasswordRequest
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
			return
		}
	}
	revokeKeys := req.RevokeAPIKeys == nil || *req.RevokeAPIKeys

	if s.authStore.GetUser(username) == nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("user %q not found", username))
		return
	}

	// The keys go first, so a reset that was asked to cut the user off
	// never ends with a new password and the old keys still working.
	revoked := []string{}
	if revokeKeys {
		names, err := s.authStore.RevokeTokensCreatedBy(username)
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf(PasswordNotResetKeysNotRevokedSentence, username))
			return
		}
		revoked = append(revoked, names...)
	}

	tempPassword, err := s.authStore.ResetPassword(username)
	if err != nil {
		// The keys may already be revoked. The answer says so in plain
		// words. The store's error (no password or hash in it, see
		// auth.ResetPassword) goes to the server log, found by the request
		// id (AUTH-11).
		slog.Warn("a password reset stopped half way", "username", username,
			"api_keys_revoked", len(revoked), "error", err,
			"request_id", logging.RequestID(r.Context()))
		sentence := fmt.Sprintf(PasswordNotResetSentence, username)
		if len(revoked) > 0 {
			sentence = fmt.Sprintf(PasswordNotResetKeysRevokedSentence, username)
		}
		writeUserHalfFailure(w, userErrorStatus(err), sentence+revokedKeysNote(revoked), revoked)
		return
	}

	// The old password is gone, so every login made with it ends now.
	ended := endSessionsForUser(username, "")

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "password_reset",
		Resource: fmt.Sprintf("user:%s", username),
		Detail:   fmt.Sprintf("logins ended: %d, API keys revoked: %d", ended, len(revoked)),
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"username":         username,
		"temp_password":    tempPassword,
		"message":          ResetPasswordMessage,
		"revoked_api_keys": revoked,
	})
}

// PasswordNotResetKeysNotRevokedSentence is the answer when a reset was asked
// to revoke the user's API keys and they could not be revoked, so the
// password was not reset either. The %q is the user name.
const PasswordNotResetKeysNotRevokedSentence = "The password of %q was not reset, because the API keys they created could not be revoked. Nothing was changed. Try again, or reset without revoking the keys."

// UserNotDeletedKeysNotRevokedSentence is the answer when the API keys a user
// created could not be revoked, so the user was not deleted either. The %q is
// the user name.
const UserNotDeletedKeysNotRevokedSentence = "User %q was not deleted, because the API keys they created could not be revoked. Nothing was changed. Try again."

// UserDeletedKeysNotRevokedSentence is the answer when a user was deleted but
// a key they made during the delete could not be revoked. The %q is the user
// name.
const UserDeletedKeysNotRevokedSentence = "User %q was deleted, but the API keys they created could not be revoked. Revoke them in Settings, API Keys."

// PasswordNotResetSentence is the answer when the new password could not be
// saved and no API key was revoked first. The %q is the user name.
const PasswordNotResetSentence = "The password of %q was not reset. Nothing was changed. Try again."

// PasswordNotResetKeysRevokedSentence is the answer when the user's API keys
// were revoked and then the new password could not be saved. The names of
// the keys follow it (see revokedKeysNote). The %q is the user name.
const PasswordNotResetKeysRevokedSentence = "The password of %q was not reset. Try again."

// UserNotDeletedSentence is the answer when the user could not be taken out
// of the user list and no API key was revoked first. The %q is the user name.
const UserNotDeletedSentence = "User %q was not deleted. Nothing was changed. Try again."

// UserNotDeletedKeysRevokedSentence is the answer when the user's API keys
// were revoked and then the user could not be taken out of the user list.
// The names of the keys follow it. The %q is the user name.
const UserNotDeletedKeysRevokedSentence = "User %q was not deleted. Try again."

// UserDeletedEntriesLeftSentence is the answer when the user was taken out of
// the user list, but their old password and saved GitHub token could not be
// cleared. Nobody can log in with them, and a new user made with the same
// name does not get them (see auth.CreateUser). The %q is the user name.
const UserDeletedEntriesLeftSentence = "User %q was deleted and cannot log in any more, but their old password and any saved GitHub token could not be cleared. Nobody can use them, and a new user with this name starts without them."

// revokedKeysNote names the API keys a half-done reset or delete revoked, as
// a sentence that follows the main one. No keys, no sentence.
func revokedKeysNote(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf(" The API key they created, %s, was revoked. A revoked key stops working for good.", names[0])
	default:
		return fmt.Sprintf(" The API keys they created were revoked: %s. A revoked key stops working for good.", strings.Join(names, ", "))
	}
}

// writeUserHalfFailure answers a reset or a delete that stopped half way:
// the plain sentence, the keys that were revoked, and, for a server-side
// failure, the request id the server log carries.
func writeUserHalfFailure(w http.ResponseWriter, status int, sentence string, revoked []string) {
	if revoked == nil {
		revoked = []string{}
	}
	body := map[string]interface{}{
		"error":            sentence,
		"revoked_api_keys": revoked,
	}
	if id := requestIDFor(w, status); id != "" {
		body["request_id"] = id
	}
	writeJSON(w, status, body)
}

// CreateUserMessage is the sentence the create-user answer carries. Since
// leftover LO-24 Sharko makes a new user pick their own password at the
// first login, so the sentence says so.
const CreateUserMessage = "User created. Share the temporary password with them. They must pick a new password when they log in."

// ResetPasswordMessage is the sentence the reset-password answer carries.
// The user must pick a new password at the next login (leftover LO-24).
const ResetPasswordMessage = "Password reset. Share the new temporary password with the user. They must pick a new password when they log in."

// UserMaybeSavedSentence opens the 500 answer for a new user that may or
// may not have been saved; the Kubernetes reason follows it. Exported so
// tests pin it by exact text.
func UserMaybeSavedSentence(username string) string {
	return fmt.Sprintf("Sharko could not tell whether the new user %q was saved. "+
		"If they are in the user list, reset their password to get a temporary password for them. ", username)
}

// writeUserStoreError answers a failed user change. What the caller asked
// for was wrong (4xx): the store's own sentence, which says what to fix. A
// storage failure on Sharko's side (5xx): Sharko's sentence for the step,
// with Kubernetes' words in the server log only. what is the step, as in
// "Sharko could not save the new user".
func writeUserStoreError(w http.ResponseWriter, r *http.Request, step, what string, err error) {
	status := userErrorStatus(err)
	if status < http.StatusInternalServerError {
		writeError(w, status, err.Error())
		return
	}
	writeStepFailure(w, r, status, step, kubernetesFailedSentence(what, err), err)
}

// userErrorStatus picks the status for an error from CreateUser,
// UpdateUser, DeleteUser or ResetPassword: 404 when the user does not exist,
// 409 when the change would leave no enabled admin, 400 when anything else the caller asked for was wrong, 500 when saving to
// storage failed.
func userErrorStatus(err error) int {
	if auth.IsNotFoundError(err) {
		return http.StatusNotFound
	}
	if auth.IsLastAdminError(err) {
		return http.StatusConflict
	}
	if auth.IsInputError(err) {
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}
