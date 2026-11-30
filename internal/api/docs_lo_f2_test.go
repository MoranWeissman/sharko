package api

// Docs sentences written by story F2 of NO-LEFTOVERS-2026-11-29. Each entry
// pins a sentence that must be in a page, word for word, or bans one that was
// true before the leftovers work and is false after it.

import (
	"strings"
	"testing"
)

func TestDocsLoF2Pins(t *testing.T) {
	const (
		clusters  = "docs/site/user-guide/clusters.md"
		connect   = "docs/site/user-guide/connections.md"
		notif     = "docs/site/user-guide/notifications.md"
		status    = "docs/site/user-guide/status-vocabulary.md"
		secrets   = "docs/site/user-guide/secrets-provider.md"
		drift     = "docs/site/user-guide/drift-and-sync.md"
		commands  = "docs/site/cli/commands.md"
		endpoints = "docs/site/api/endpoints.md"
		overview  = "docs/site/api/overview.md"
		security  = "docs/site/operator/security.md"
		config    = "docs/site/operator/configuration.md"
		gitea     = "docs/site/operator/gitea-provider.md"
		reconc    = "docs/site/operator/cluster-reconciler.md"
		selfman   = "docs/site/operator/self-managed-connections.md"
		adoptFail = "docs/site/operator/adopt-cluster-entry-write-failed.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{clusters, connect, notif, status, secrets, drift, commands, endpoints, overview, security, config, gitea, reconc, selfman, adoptFail} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}
	must := []struct{ doc, text string }{
		{clusters, "**Add-on choice** shows which add-ons are turned on for this cluster in Git."},
		{clusters, "**Deploy check failed** (an amber badge)"},
		{clusters, "Sharko cannot read the login for N clusters."},
		{clusters, "The adopt of <name> did not finish. To finish it, run: sharko adopt <name>"},
		{clusters, "**Confirm Adoption** stays grey until you click **Preview changes**."},
		{clusters, "Add an EKS access entry (or an aws-auth mapping) on this cluster for the AWS role Sharko uses, then run the check again."},
		{clusters, "Only its current context is sent; every other cluster and login in the file stays on your machine."},
		{clusters, "set to **Me, or ArgoCD already has it**"},
		{notif, "While a connection problem is open, it asks more often"},
		{notif, "**Open Cluster connections**"},
		{status, "A cluster whose EKS renewal is failing counts as not connected"},
		{connect, "Cluster logins not read yet."},
		{connect, "**Check all now** only checks."},
		{connect, "in the **Git provider** field. The field offers **Work it out from the address**, **GitHub (including GitHub Enterprise)** and **Gitea**."},
		{gitea, "You can also pick it later in **Settings → Connection**, in the **Git provider** field."},
		{secrets, "**Default AWS role (optional)**"},
		{secrets, "a value that is not an IAM role ARN is refused with `400`"},
		{secrets, "Sharko never deletes a cluster's login from AWS Secrets Manager."},
		{drift, "This field was called `self_heals` before. The old name is still sent for now."},
		{reconc, "`sharko.dev/adopted-at`, `sharko.dev/taken-over-at`, `sharko.dev/takeover-preserved-labels`"},
		{selfman, "pick **Me, or ArgoCD already has it**."},
		{adoptFail, "`<cluster> is not ready to adopt yet: 1 thing to fix first.`"},
		{commands, "`--status open|merged|closed|finishing`"},
		{commands, "Skipping <name>: it is already registered as <other>."},
		{commands, "`4.0.8-dev+<commit>`"},
		{commands, "Only its current context is sent; every other cluster and login in the file stays on your machine."},
		{endpoints, "`puts_back_on_its_own`"},
		{endpoints, "`ERR_AWS_LOGIN_REFUSED`"},
		{endpoints, "`ERR_UPSTREAM_RATE_LIMIT`"},
		{endpoints, "`ERR_UNKNOWN_CLUSTER`"},
		{endpoints, "`?page=<n>&per_page=<n>`"},
		{overview, "also carries a `request_id`"},
		{overview, "answers `405` with an `Allow` header"},
		{overview, "too many failed login attempts, please try again later"},
		{overview, "version `4.0` and names no fixed host"},
		{security, "It also gives `create` and `patch` on Events"},
		{security, "60 requests per minute for each client address, counted apart from the 30 above"},
		{config, "`catalog.urlsSecret.name`"},
		{config, "The chart ships a `values.schema.json`."},
	}
	banned := []struct{ doc, text string }{
		{connect, "does not have a Provider field"},
		{gitea, "does not have a Provider field"},
		{clusters, "Manage a cluster ArgoCD already connects to"},
		{selfman, "Manage a cluster ArgoCD already connects to"},
		{adoptFail, "`<cluster> is not ready to take over yet: 1 thing to fix first.` |"},
		{endpoints, "`?page=<n>&limit=<n>`"},
		{drift, "not other labels."},
		{commands, "`--status open|merged|closed` and"},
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
}
