package api

// Release-notes and docs sentences of the must-fix join of
// NO-LEFTOVERS-2026-11-29. The seven must-fix groups each sent the lines for
// their own fixes; the join put them into the one v4.1.0 text on
// docs/site/release-notes.md, in the part each belongs to, and fixed the
// lines that said less than (or something other than) the merged code does.
// Every entry pins a whole bullet, so a bullet that now says the opposite
// cannot pass. The other v4.1.0 pins (the docs group's) are in
// docs_mf_docs_test.go and docs_lo_f_test.go.

import (
	"strings"
	"testing"
)

// v410ReleaseNotesSection is the v4.1.0 part of the release notes page, flat.
func v410ReleaseNotesSection(t *testing.T) string {
	t.Helper()
	page := flatDoc(readDocForKindPins(t, "docs/site/release-notes.md"))
	i := strings.Index(page, "## v4.1.0")
	j := strings.Index(page, "## v4.0.8")
	if i < 0 || j < i {
		t.Fatalf("the release notes page does not hold a v4.1.0 section above v4.0.8")
	}
	return page[i:j]
}

func TestReleaseNotesV410JoinPins(t *testing.T) {
	section := v410ReleaseNotesSection(t)
	must := []string{
		"- **If you upgrade from 4.0.x and `admin` still uses the password Sharko made, Sharko asks for a new one at the next admin login.** Until the new password is set, a script that logs in as `admin` gets the `403` above. Sharko finds this out from the Secret `sharko-initial-admin-secret`. If that Secret is gone (you deleted it, or set `bootstrapAdmin.writeInitialSecret: false`), Sharko cannot tell, so change the password yourself with `sharko user passwd`.",
		"- **A plain label that you put by hand on a cluster's ArgoCD Secret is taken off.** This is about a cluster Secret that Sharko manages: Git is the truth for its plain labels. The next time Sharko writes this cluster's labels, it takes off a plain label that Git does not name, also with self-heal off. If you want the label to stay, put it in Git.",
		"- **`connection.argocd.publicURL` must start with `https://` or `http://`.** `helm install` and `helm upgrade` now stop with an error when the value is set without one. Add `https://` in front.",
		"- **The first password must be changed.** The first time you log in with the generated admin password, Sharko asks you to pick a new one before anything else. When you have, the first password stops working and Sharko deletes the Secret that held it. Until then, the password is also kept in the Secret `sharko-initial-admin-secret`, and it stays in the log of the first pod that printed it. A new or reset user picks their own password at the first login too.",
		"- `connection.argocd.publicURL`: the address you open ArgoCD at in a browser, starting with `https://` or `http://`. Used only for the \"View in ArgoCD\" links. Leave it empty and the links are not shown.",
		"- `POST /api/v1/upgrade/check` and `POST /api/v1/upgrade/ai-summary` answer `400` with the code `version_not_found` for a version that the chart repository does not list. They used to answer `500`.",
		"- The upgrade check and its AI summary have role actions of their own, `upgrade.check` and `upgrade.ai-summary`. Every logged-in user can still run them.",
		"- Making a user whose name differs from an existing user only in capitals (for example `admin2` and `ADMIN2`) answers `400`.",
		"- A password reset or a user delete that stops half way answers with a plain sentence that names the API keys it already turned off, and with a `request_id`.",
		"- Pull requests that a logged-in user opens now record that user. They used to record `system`.",
		"- `GET /api/v1/prs/merged` answers `502` with the code `pr_provider_unreachable` when Sharko could not read the merged pull requests from your Git provider, or `429` when the Git provider says Sharko asked too often. It used to answer `500` with the Git provider's own error text, which could carry the repository token.",
		"- The pull request list, when you do not ask for a status, now also shows the merged or closed ones where Sharko gave up on the work after the merge, for 30 days. The UI marks them **Not finished**.",
		"- When ArgoCD answers with an error, for example `404` or `500`, Sharko now says that ArgoCD answered with an error. It used to say that it could not reach ArgoCD. The connection test gives the new code `ERR_ANSWERED_WITH_ERROR`, and the cluster and fleet answers give `answered_with_error` as the reason.",
		"- On init, the cluster test and remove add-on, a request body that Sharko cannot read answers `400` with a plain sentence, for example `request body is not valid JSON`. These calls used to go on as if the body were empty.",
		"- When Sharko checks an address before it reads from it (chart repositories, the security notes and the AI web search), `100.64.0.0/10` now counts as a private network, and an inside address written another way (NAT64, 6to4 or `::a.b.c.d`) is refused the same as the address itself.",
		"- A blank `catalog.yaml` gets one plain sentence everywhere, also on the upgrade of one cluster and on the changelog. The changelog answers `422` with the code `empty_catalog_file`. It used to answer `500`.",
		"- `GET /api/v1/addons/{name}/values` answers `200` with empty values for an add-on in the catalog that has no global values file. It used to answer `500`.",
		"- An upgrade that meets a cluster file that is not valid answers `422` with the code `cluster_file_invalid`, and the sentence names the file.",
		"- `PATCH /api/v1/catalog/addons/{name}` that asks for what the entry already has answers `400` with the code `nothing_to_change` and opens no pull request. It used to open an empty one.",
		"- Wrong passwords sent at the same moment now stop at 5 a minute for each address, the same as wrong passwords sent one by one.",
		"- The login limit forgets an address once its minute has passed, so the list no longer grows without end.",
		"- An `X-Sharko-User` header that a client sends is ignored on every path, also on the paths that need no login.",
		"- The first admin is still asked for a new password when Sharko's first save of that request fails.",
		"- A user name with accented letters is no longer called too long when it has 63 letters or fewer.",
		"- A new user no longer gets the GitHub token of an earlier user with the same name whose delete stopped half way.",
		"- The key table on the **Users** page updates after a password reset or a user delete.",
		"- When adopting a cluster or taking ownership of it did not finish, the cluster page and `sharko list-clusters` say so and show the way to finish it.",
		"- When a cluster name clashes with an older adopt or take ownership that did not finish, Sharko says it may be either one, and how to get out of each.",
		"- The cluster page says **Take ownership** everywhere, and an adopt never says take over. The CLI command is still `sharko takeover`.",
		"- When you tick **Keep this cluster's connection in ArgoCD**, the remove window says the connection stays and only Sharko's label comes off.",
		"- When an adopt stops part way, its error field says what kind of failure it was, not Kubernetes' own words.",
		"- A check that is green but still asks you to do something shows its **What to do** line.",
		"- Sharko forgets the token-renewal trouble of a cluster you took out of Git.",
		"- The record of a failed fetch of a cluster's credentials no longer points at a request id that it does not have.",
		"- A version that the chart does not list is refused with a clear message. An unreadable catalog gives `catalog_unreadable`. On the upgrade for all clusters, that is a `502` with one plain sentence, not the error of the YAML reader.",
		"- Other upgrade failures no longer send the raw error text, which could carry what the Git host sent back. The server log line for that request id names the type of the error, not its text.",
		"- When a catalog removal is merged straight away, its warning says that the other open pull request may not merge now, and the add-on page stays open to show it under **Something to check**.",
		"- Long release notes are no longer cut in the middle of a character.",
		"- The upgrades guide shows the version of a cluster that is ahead, the way Sharko writes it.",
		"- The Dashboard no longer says **No open issues** or **all on version** when Sharko could not check. It says `Sharko cannot check for issues right now.`, `checking...` or `could not check` instead.",
		"- An add-on that ArgoCD reports with an error, for example because it cannot load the version, counts as an issue at once, whatever its health. The **Issues** box and the **could not load** tile always agree.",
		"- Apps that went bad in the last few minutes, or since you opened the page, are named in the **Issues** box as **may have a problem, Sharko checks again in a few minutes**. Apps that report no status are named there too. Neither hides behind **No open issues**. Apps whose health is fine but whose version could not load say **need a look**, not **unhealthy**.",
		"- An app with two ArgoCD conditions is counted by its error condition, not by whichever condition ArgoCD listed first.",
		"- The ArgoCD banner on the Dashboard now shows when Sharko could not read from ArgoCD. When ArgoCD refused the token, the note about the token shows instead.",
		"- The note that Sharko's own connection checks are not counted in the add-on apps tile now opens with touch or the keyboard too.",
		"- `sharko pr list --status` takes `finishing` too. The list says `finishing` while Sharko still does the work after a merge. When Sharko gave up on that work, the list says the pull request was merged but the work after it kept failing, and the API sends `finish_gave_up: true`.",
		"- `sharko add-addon` and `sharko configure-addon` keep the pull request link when the server wraps its answer, and print the note about the shared Git credential.",
		"- `sharko reset-admin` now logs `admin` out everywhere within 30 seconds.",
		"- `sharko reset-admin` no longer deletes or changes a `sharko-initial-admin-secret` that you made yourself, and it still shows the new password when it cannot write that Secret. After the reset and the new password, Sharko deletes `sharko-initial-admin-secret` also when the installer chose the password.",
		"- Errors with a status of 500 or higher carry a `request_id`, and the server log line for the error carries the same one, so you can find it.",
		"- A wrong method answers `405` with an `Allow` header, and the header lists `HEAD` and `OPTIONS` too. A bad `page` or `per_page` answers `400`.",
		"- The checks that use POST (the connection, secrets provider and AI tests, the secret check, the upgrade check, and a cluster's diagnose and doctor checks) are limited to 60 a minute, apart from the 30 changes a minute. A `DELETE`, `PUT` or `PATCH` on a cluster or a connection always counts as a change.",
		"- When the public ArgoCD address cannot be used, Sharko logs one warning that says why. It used to drop the address without a word.",
		"- A preview is written in the activity list as a preview (for example `addon_upgrade_checked`), not as the real change. An un-adopt preview says nothing changed, and so does a failed un-adopt.",
		"- A wrong method or an unknown `/api/v1/` path no longer writes a row in the activity list.",
		"- A credentials test that was turned away early keeps its own name in the activity list.",
		"- These finish even when the browser tab closes: removing a cluster or an add-on, the catalog writes, the values edits, writing the AI notes or turning them off, the engine pin upgrade and the repo migration.",
		"- When registering or removing a cluster fails with `502`, the answer no longer passes on the raw error text. It is cleaned the same way as the other answers.",
		"- The pull request list, the read of one pull request and its delete no longer put the error's own words in their answer.",
		"- The AI web search refuses inside addresses and reads at most 1 MB of an answer.",
		"- Only the tag `v<version>` on the commit makes a release build. Another tag on the same commit no longer does.",
		"- The dev scripts no longer print the admin password, and their `export` lines are quoted.",
		"- The dev scripts keep login and GitHub tokens off curl's command line.",
		"- The dev scripts keep a new admin password whose change got no answer, and try it at the next login.",
		"- `source scripts/dev-rebuild.sh` works from zsh.",
	}
	for _, m := range must {
		if !strings.Contains(section, flatDoc(m)) {
			t.Errorf("the v4.1.0 release notes are missing: %s", m)
		}
	}
	// The old wording of the lines the join changed. Each said less than the
	// merged code does, or something it no longer does.
	banned := []string{
		// firstpw hand-over: the pod log keeps the password, Sharko does not
		// print it again.
		"Until then, the password is also printed in the pod log and kept in the Secret `sharko-initial-admin-secret`.",
		// The address now needs https:// or http:// in front.
		"`connection.argocd.publicURL`: the address you open ArgoCD at in a browser. Used only",
		// The UI says Take ownership (UI-4).
		"When an adopt or a take over did not finish",
		// The CLI does not show finish_gave_up; it says the work kept failing.
		"A finish that gave up shows as `finish_gave_up`.",
		// SERVER-1: the log line carries the id too.
		"500 or higher carry a `request_id`.",
		// PRE-SV-5: the header lists HEAD and OPTIONS.
		"A wrong method answers `405` with an `Allow` header. A bad",
		// AUTH-4: diagnose and doctor make things, so the checks are not all
		// read-only; AUTH-3: only a POST to a real check counts.
		"Read-only checks that use POST are limited to 60 a minute.",
		// The server group's line named a preview event that does not exist.
		"addons_upgrade_checked",
		// The upgrade password ask: the line used to leave out that Sharko
		// cannot tell when sharko-initial-admin-secret is gone.
		"Until the new password is set, a script that logs in as `admin` gets the `403` above.\n- **A plain label",
		// "settling" is locked out of the screens, and the Dashboard no
		// longer says it.
		"still settling",
		// SERVER-7 covers more than the catalog writes now.
		"Removing a cluster or an add-on, and the catalog writes, finish even when the browser tab closes.",
	}
	for _, b := range banned {
		if strings.Contains(section, flatDoc(b)) {
			t.Errorf("the v4.1.0 release notes still say: %s", b)
		}
	}
}

// TestReleaseNotesV410SaysEachThingOnce: the join added the lines of seven
// groups; no bullet may be in the section twice.
func TestReleaseNotesV410SaysEachThingOnce(t *testing.T) {
	raw := readDocForKindPins(t, "docs/site/release-notes.md")
	i := strings.Index(raw, "## v4.1.0")
	j := strings.Index(raw, "## v4.0.8")
	if i < 0 || j < i {
		t.Fatalf("the release notes page does not hold a v4.1.0 section above v4.0.8")
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(raw[i:j], "\n") {
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		if seen[line] {
			t.Errorf("the v4.1.0 release notes say this twice: %s", line)
		}
		seen[line] = true
	}
}

// TestDocsMFJoinHandOverPins: the docs hand-overs the groups sent, done at the
// join and checked against the merged code.
func TestDocsMFJoinHandOverPins(t *testing.T) {
	const (
		oldGuide = "docs/user-guide.md"
		contract = "docs/api-contract.md"
		index    = "docs/site/index.md"
		argoPage = "docs/site/operator/argocd-upstream-unreachable.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{oldGuide, contract, index, argoPage} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}
	must := []struct{ doc, text string }{
		// login: the role table names the upgrade check's own actions
		// (internal/authz/authz.go, RoleViewer).
		{oldGuide, "| `cluster.list`, `addon.list`, `upgrade.check`, `upgrade.ai-summary` | Viewer |"},
		{contract, "The upgrade check (`POST /upgrade/check`) and its AI summary (`POST /upgrade/ai-summary`) only read too, and gate on actions of their own, `upgrade.check` and `upgrade.ai-summary`, for viewer and above."},
		// clusters (UI-4): the UI says Take ownership.
		{index, "- Take ownership of clusters that Argo CD already knows about, in one click."},
		// server (SERVER-10): an ArgoCD that answered with an error is not
		// called unreachable.
		{argoPage, "**If ArgoCD answers with another error**, for example `404` or `500`, the log line is also `argocd call failed`, with that `status`. Sharko did reach ArgoCD, so **Test ArgoCD** does not say `Sharko can't reach ArgoCD`. It says `ArgoCD answered the test with an error, so Sharko could not tell if the connection works.` and the test answer carries the code `ERR_ANSWERED_WITH_ERROR`. Where Sharko lists clusters or applications from ArgoCD, the message starts with `ArgoCD answered Sharko with an error`. Check that ArgoCD is running and healthy, and that the ArgoCD address points at the ArgoCD server itself and not at another service."},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], flatDoc(m.text)) {
			t.Errorf("%s is missing: %s", m.doc, m.text)
		}
	}
	banned := []struct{ doc, text string }{
		{oldGuide, "| `cluster.list`, `addon.list` | Viewer |"},
		{index, "- Take over clusters that Argo CD already knows about"},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], flatDoc(b.text)) {
			t.Errorf("%s still says: %s", b.doc, b.text)
		}
	}
}
