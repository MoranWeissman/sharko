package api

// The docs sentences written for story C of the no-leftovers round (login,
// roles, keys and AI). Each "must" entry has to be in the page, word for word.
// Each "banned" entry was true before these fixes and is false now.

import (
	"strings"
	"testing"
)

func TestDocsLoginRolesKeysPins(t *testing.T) {
	const (
		security  = "docs/site/operator/security.md"
		commands  = "docs/site/cli/commands.md"
		endpoints = "docs/site/api/endpoints.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{security, commands, endpoints} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}

	must := []struct{ doc, text string }{
		// LO-22: the keys go before the user.
		{security, "Deleting a user logs them out and revokes the API keys they created. The keys are revoked first: if they cannot be revoked, the user is not deleted and nothing is changed."},
		// LO-21: a reset revokes the keys unless the admin keeps them.
		{security, "A reset also revokes the API keys the user created, unless the admin keeps them: untick **Also revoke the API keys this user created** on the reset screen, add `--keep-api-keys` to `sharko user reset-password`, or send `{\"revoke_api_keys\": false}` to `POST /api/v1/users/{username}/reset-password`. The keys are revoked first: if they cannot be revoked, the password is not reset and nothing is changed."},
		{endpoints, "A password reset (`POST /users/{name}/reset-password`) revokes them too and lists them the same way, unless the body is `{\"revoke_api_keys\": false}`."},
		// LO-28: a missing user is 404.
		{endpoints, "A user name that does not exist answers `404` on all three user calls (`PUT`, `DELETE` and the reset)."},
		{commands, "sharko user reset-password <username>     # give a user a new temporary password"},
		{commands, "`sharko user reset-password <username>` makes a new temporary password and prints it once. The user is logged out everywhere, and the API keys they created are revoked. Add `--keep-api-keys` to keep those keys working. An admin can do the same in **Settings → Users**."},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], flatDoc(m.text)) {
			t.Errorf("%s must say:\n%s", m.doc, m.text)
		}
	}

	banned := []struct{ doc, text string }{
		// LO-21: a reset no longer leaves the keys working.
		{security, "A reset does not touch the API keys the user created: they keep working."},
		{commands, "There is no command to change a user's password."},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], flatDoc(b.text)) {
			t.Errorf("%s still says:\n%s", b.doc, b.text)
		}
	}
}
