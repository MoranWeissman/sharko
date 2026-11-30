package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/auth"
	"github.com/MoranWeissman/sharko/internal/authz"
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
		// What the caller asked for was wrong: 400. Anything else is a
		// storage failure on our side: 500. The text holds no password or
		// hash (see createUserK8s).
		writeError(w, userErrorStatus(err), err.Error())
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
		writeError(w, userErrorStatus(err), err.Error())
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
		// The user may already be out of the user list (see DeleteUser), so
		// their logins end even on this path.
		if s.authStore.GetUser(username) == nil {
			endSessionsForUser(username, "")
		}
		writeJSON(w, userErrorStatus(err), map[string]interface{}{
			"error":            err.Error(),
			"revoked_api_keys": revoked,
		})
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
		// The text holds no password or hash (see auth.ResetPassword).
		writeJSON(w, userErrorStatus(err), map[string]interface{}{
			"error":            err.Error(),
			"revoked_api_keys": revoked,
		})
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

// CreateUserMessage is the sentence the create-user answer carries. Since
// leftover LO-24 Sharko makes a new user pick their own password at the
// first login, so the sentence says so.
const CreateUserMessage = "User created. Share the temporary password with them. They must pick a new password when they log in."

// ResetPasswordMessage is the sentence the reset-password answer carries.
// The user must pick a new password at the next login (leftover LO-24).
const ResetPasswordMessage = "Password reset. Share the new temporary password with the user. They must pick a new password when they log in."

// userErrorStatus picks the status for an error from CreateUser,
// UpdateUser, DeleteUser or ResetPassword: 404 when the user does not exist,
// 400 when anything else the caller asked for was wrong, 500 when saving to
// storage failed.
func userErrorStatus(err error) int {
	if auth.IsNotFoundError(err) {
		return http.StatusNotFound
	}
	if auth.IsInputError(err) {
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}
