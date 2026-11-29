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
		iamAuth   = "docs/site/operator/aws-iam-cluster-auth.md"
		hubSpoke  = "docs/site/operator/eks-hub-and-spoke-identity.md"
		network   = "docs/site/operator/security-network-and-addresses.md"
		devGuide  = "docs/developer-guide.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{security, commands, endpoints, iamAuth, hubSpoke, network, devGuide} {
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
		// LO-23: Sharko's own AWS identity is for admins only.
		{security, "**Sharko's own AWS identity is for admins only.** The full identity holds the AWS account number. A viewer or an operator sees on the System page that Sharko has an AWS identity, and the line \"Only an admin can see which AWS identity it is.\" For them, `GET /api/v1/system/capabilities` leaves out `identity_arn`; `detected` and `method` are still there."},
		{iamAuth, "Use an admin's API key for this call: for anyone else, the answer leaves out `identity_arn`, because it holds the AWS account number."},
		{hubSpoke, "Use an admin's API key: for anyone else, the answer leaves out `identity_arn`, because it holds the AWS account number."},
		// LO-20: a typed chart repository address is checked on every door.
		{network, "adding an add-on to the catalog (`POST /api/v1/catalog/addons`), the preview included"},
		{network, "changing an add-on's repository address (`PATCH /api/v1/catalog/addons/{name}`)"},
		{network, "the old v3 add (`POST /api/v1/addons`)"},
		{network, "Adding, changing and the v3 add answer HTTP 422 with `code: \"chart_repo_address_blocked\"` and say why, and nothing is changed."},
		{network, "Then an operator or an admin may use an address in a private network (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`) when they add an add-on, change its repository, or check a chart. A viewer's check still refuses those addresses. Everything else in the table above stays refused, always: this machine, link-local addresses and the cloud machine addresses."},
		{network, "The fixed addresses where some clouds serve a machine's own settings are refused too: `168.63.129.16`, `100.100.100.200`, `fd00:ec2::254` and `fd00:ec2::23`."},
		{devGuide, "A typed chart repository address goes through them on `GET /api/v1/catalog/validate`, `GET /api/v1/catalog/repo-charts`, `POST /api/v1/catalog/addons`, `PATCH /api/v1/catalog/addons/{name}` and `POST /api/v1/addons`"},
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
		// LO-20: the check no longer covers only the two form routes.
		{network, "Two parts of the **Add Addon** form fetch from an address you type"},
		{devGuide, "Wired into every handler that fetches from a user-supplied URL — currently `GET /api/v1/catalog/validate`."},
		{network, "set `SHARKO_URL_ALLOWLIST` to the only host names the form may fetch from"},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], flatDoc(b.text)) {
			t.Errorf("%s still says:\n%s", b.doc, b.text)
		}
	}
}
