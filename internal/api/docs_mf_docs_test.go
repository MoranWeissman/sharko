package api

// Docs sentences of the must-fix round (group docs) of NO-LEFTOVERS-2026-11-29.
// Every entry pins a whole sentence, not a piece of one, so a sentence that
// now says the opposite cannot pass. A ban names the old wording.

import (
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

func TestDocsMFDocsPins(t *testing.T) {
	const (
		reconc   = "docs/site/operator/cluster-reconciler.md"
		commands = "docs/site/cli/commands.md"
		clusters = "docs/site/user-guide/clusters.md"
		connect  = "docs/site/user-guide/connections.md"
		endpts   = "docs/site/api/endpoints.md"
		config   = "docs/site/operator/configuration.md"
		oldGuide = "docs/user-guide.md"
		notes    = "docs/site/release-notes.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{reconc, commands, clusters, connect, endpts, config, oldGuide, notes} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}
	must := []struct{ doc, text string }{
		// DOCS-4: the older-layout sentence is whole again, and the v4 paragraph
		// comes after the self-heal setting paragraph.
		{reconc, "puts them back on its next check. On a repo still on the older layout, Sharko only does this when the self-heal setting is on. That setting is off by default, and you change it with `PUT /api/v1/settings/managed-cluster-self-heal` (admin only). With the setting off, Sharko only records the difference in `label_drift`. On a v4 repo, a plain label that the cluster names in `managed-clusters.yaml` goes onto the ArgoCD cluster Secret on the next check."},
		// DOCS-9
		{commands, "When the un-adopt did not happen, the command prints why and exits with a non-zero code, for example `API error (HTTP 502): ...`. Nothing was changed. On HTTP 409, another removal of the same cluster is still waiting for its pull request, so merge or close that pull request, then run the command again."},
		// DOCS-10
		{clusters, "To change the secret path of a cluster that is already registered, send `PATCH /api/v1/clusters/{name}` with `secret_path`. Sharko opens a pull request, and the pull request is called `<commit prefix> change the secret name for cluster <name>`. Send `\"dry_run\": true` first to see the changed lines and the same title before anything is opened."},
		// DOCS-14
		{connect, "In the UI, go to **Settings → API Keys** and click **Renew** on the key. A box asks how long the key should run, counted from today: **30 days**, **90 days (default)**, **180 days** or **365 days**. The key itself does not change, so everything that uses it keeps working. From the command line, use `sharko token renew <name> --expires-in-days 180`."},
		{oldGuide, "In the UI, **Settings → API Keys → Renew** asks how long the key should run (30, 90, 180 or 365 days, counted from today); see [Renewing a key](site/user-guide/connections.md#renewing-a-key)."},
		// PRE-DOC-1
		{endpts, "| `POST` | `/api/v1/clusters/{name}/unadopt` | Stop Sharko managing an adopted cluster. Opens a pull request that removes it from Git and keeps the ArgoCD connection (body: `{\"yes\": true}`). Answers `502` when the un-adopt did not happen, or `409` when another removal of the same cluster still waits in its pull request |"},
		// DOCS-12
		{config, "It only checks the settings that used to install without a word when they were wrong, for example an AI provider that is not one of the supported names, AI turned on with no provider, or `chartRepos.allowPrivateNetworks` set to anything other than `true` or `false`."},
		// DOCS-1 and DOCS-3: one text, on the release notes page.
		// Moved with the text at the must-fix join: after AUTH-6 the value also
		// covers every chart repository address in the catalog, for every user,
		// and 100.64.0.0/10 counts as private.
		{notes, "- **If your chart repositories live inside your own network, set `chartRepos.allowPrivateNetworks: true` in the Helm values.** Sharko now refuses a chart repository address that points into a private network (`10.x`, `172.16.x`, `192.168.x`, `100.64.x`). A chart repository that runs inside the cluster counts too. Sharko checks every chart repository address in the catalog, not only the ones someone types, so without the value it cannot read such a repository for an upgrade, the changelog, the values editor, the list of versions, the daily check for new versions, or the security notes. Until you set the value, adding such an add-on answers `422` with the code `chart_repo_address_blocked`. With the value set, only operators and admins may type such an address, and the reads for the catalog work for every user."},
		{notes, "- **Resetting a user's password now turns off that user's API keys.** If a pipeline uses a key that belongs to the user, it stops working after the reset. Add `--keep-api-keys` to `sharko user reset-password` to keep the keys working."},
		{notes, "- **`sharko add-clusters` now always asks before it registers, and a script must say `--yes`.** Before, the command registered at once and asked nothing."},
		{notes, "- **A user who must pick a new password gets `403` with the code `must_change_password` on every call** until the new password is set. A script that logs in as such a user must change the password first (`sharko user passwd`). An API key is not affected."},
		{notes, "- **A field was renamed.** In the managed secrets answer (`GET /api/v1/system/managed-secrets`), `self_heals` is now `puts_back_on_its_own`. The old name is still sent next to it, with the same value, for this version. It will be removed later. Read the new one."},
		{notes, "- **`sharko version` on a build from main** says the number of the last release, then `-dev+` and the commit (`<release>-dev+<commit>`), so it no longer looks like the release. A release build says the plain number."},
		{notes, "- `chartRepos.allowPrivateNetworks`: `true` lets operators and admins add add-ons from chart repositories inside your own network, and lets Sharko read the charts of the catalog from there for every user. The default is `false`. The chart refuses any value that is not `true` or `false`."},
		{notes, "- Asking for an upgrade check of an add-on that is not in the catalog answers `404` with the code `not_in_catalog`. It used to answer `500` or `502`."},
		{notes, "- Asking for the AI upgrade summary while AI is off answers `409` with the code `ai_not_configured`. It used to answer `500` or `502`."},
		{notes, "- An un-adopt that did not happen answers `502`, or `409` when another removal of the same cluster still waits in its pull request. It used to answer `200`."},
		{notes, "- `identity_arn` in `GET /api/v1/system/capabilities` is sent to admins only, because it holds the AWS account number. Everyone else still learns whether Sharko has an AWS identity."},
		{notes, "- Signing in is limited to 5 failed tries a minute, and only failed tries count. The `429` text is now `too many failed login attempts, please try again later`."},
		{notes, "- New command: `sharko user passwd` changes your own password. Every other place where you were logged in is logged out."},
		{notes, "- A version that the chart does not list is refused with a clear message. An unreadable catalog gives `catalog_unreadable`."},
	}
	banned := []struct{ doc, text string }{
		// DOCS-4: the broken half-sentence.
		{reconc, "On a repo still on the older layout, On a v4 repo,"},
		// DOCS-6
		{notes, "`4.0.8-dev+<commit>`"},
		// DOCS-1: chart_repo_unreadable was already on main, it is not new.
		{notes, "gives `chart_repo_unreadable` (502), and an unreadable catalog"},
		// The must-fix join: the two sentences above that said less than the
		// merged code does (AUTH-6).
		{notes, "(`10.x`, `172.16.x`, `192.168.x`). Until you set the value"},
		{notes, "The value applies to operators and admins only."},
		{notes, "add add-ons from chart repositories inside your own network. The default is `false`."},
		{config, "or AI turned on with no provider. Everything else is left open."},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], flatDoc(m.text)) {
			t.Errorf("%s is missing: %s", m.doc, m.text)
		}
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], flatDoc(b.text)) {
			t.Errorf("%s still says: %s", b.doc, b.text)
		}
	}
	// The add-clusters change is on the page once, in the part people must act
	// on, not in a part of its own.
	section := docs[notes]
	i := strings.Index(section, "## v4.1.0")
	j := strings.Index(section, "## v4.0.8")
	if i < 0 || j < i {
		t.Fatalf("the release notes page does not hold a v4.1.0 section above v4.0.8")
	}
	v410 := section[i:j]
	if k := strings.Index(v410, "### Changes you must act on"); k < 0 || k > strings.Index(v410, "### What you will notice first") {
		t.Errorf("the v4.1.0 notes do not open with the changes people must act on")
	}
	if strings.Contains(v410, "### Breaking changes") {
		t.Errorf("the v4.1.0 notes still have a part named Breaking changes next to Changes you must act on")
	}
}

// DOCS-5: the per-cluster block on the values page is what the generator
// really writes for a chart that, like reloader, holds its settings under its
// own name.
func TestValuesPageBlockIsWhatTheGeneratorWrites(t *testing.T) {
	upstream := []byte("global:\n  imageRegistry: \"\"\n  imagePullSecrets: []\nreloader:\n  deployment:\n    nodeSelector: {}\n    replicas: 1\n    resources: {}\n")
	out := string(orchestrator.GenerateGlobalValuesFileV4("reloader", "reloader", "2.2.21", "https://stakater.github.io/stakater-charts", upstream, false, false))
	k := strings.Index(out, "# --- per-cluster overrides template ---")
	if k < 0 {
		t.Fatalf("the generator wrote no per-cluster block:\n%s", out)
	}
	want := strings.TrimRight(out[k:], "\n")
	page := readDocForKindPins(t, "docs/site/user-guide/values-editing.md")
	if !strings.Contains(page, "```yaml\n"+want+"\n```") {
		t.Errorf("the values page does not show the block the generator writes. The generator writes:\n%s", want)
	}
	for _, old := range []string{"#   deployment:\n#     replicas: <set per cluster>\n#     resources: <set per cluster>\n```"} {
		if strings.Contains(page, old) {
			t.Errorf("the values page still shows the old block, which leaves out the add-on name line:\n%s", old)
		}
	}
}
