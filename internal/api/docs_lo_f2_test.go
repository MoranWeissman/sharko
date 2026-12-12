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
		{clusters, "**Deploy check failed** (an amber badge) means Sharko's own deploy check for this cluster did not pass."},
		{clusters, "When Sharko cannot read the login for more than one cluster from your secrets store, a bar at the top of every page says \"Sharko cannot read the login for N clusters.\" (N is the number)."},
		{clusters, "On the command line, `sharko list-clusters` prints \"The adopt of <name> did not finish. To finish it, run: sharko adopt <name>\", or the same for `sharko takeover <name>`."},
		{clusters, "On the adopt screen, **Confirm Adoption** stays grey until you click **Preview changes**."},
		{clusters, "Add an EKS access entry (or an aws-auth mapping) on this cluster for the AWS role Sharko uses, then run the check again."},
		{clusters, "Only its current context is sent; every other cluster and login in the file stays on your machine."},
		{clusters, "Click it to open **Add Cluster** with **Connection managed by** set to **Me, or ArgoCD already has it**."},
		{notif, "While a connection problem is open, it asks more often, so the note goes away soon after you fix the problem."},
		{notif, "A connection note has an **Open Cluster connections** link that takes you to the page where you can fix it."},
		{status, "A cluster whose EKS renewal is failing counts as not connected, even when ArgoCD last reported it as connected."},
		{connect, "The cluster logins page tells you when Sharko last read the logins from your secrets store (\"Cluster logins last read ...\") or says \"Cluster logins not read yet.\" if it has not read them since it started."},
		{connect, "**Check all now** only checks. It does not change anything."},
		{connect, "in the **Git provider** field. The field offers **Work it out from the address**, **GitHub (github.com)** and **Gitea**. GitHub Enterprise Server is not supported yet."},
		{gitea, "You can also pick it later in **Settings → Connection**, in the **Git provider** field."},
		{secrets, "In **Settings → Secrets Provider**, **Default AWS role (optional)** is the role Sharko signs in to your EKS clusters with when a cluster has no role of its own."},
		{secrets, "When you save the connection through `PUT /api/v1/connections/{name}`, an empty `role_arn` that you send clears the role, a `role_arn` you leave out keeps it, and a value that is not an IAM role ARN is refused with `400`."},
		{secrets, "Sharko never deletes a cluster's login from AWS Secrets Manager."},
		{drift, "This field was called `self_heals` before. The old name is still sent for now."},
		{reconc, "`sharko.dev/adopted-at`, `sharko.dev/taken-over-at`, `sharko.dev/takeover-preserved-labels`"},
		{selfman, "In the **Connection managed by** list, pick **Me, or ArgoCD already has it**. The default choice is **Sharko (default)**."},
		{adoptFail, "`<cluster> is not ready to adopt yet: 1 thing to fix first.` (for a take over it says \"not ready to take over yet\")"},
		{commands, "`sharko pr list` takes `--cluster <name>`, `--user <name>`, `--status open|merged|closed|finishing` and `-o table|json`."},
		{commands, "The command prints `Skipping <name>: it is already registered as <other>.` Sharko counts a cluster as already registered when its name is in Git or ArgoCD, when its secret path is used, when a register pull request for it is open, or when ArgoCD has the same address."},
		{commands, "A build of a release says the plain number, for example `4.1.0`. A build from the main branch says the number of the last release, then `-dev+` and the commit, for example `4.1.0-dev+6f7f217`, so it does not look like the release."},
		{commands, "Only its current context is sent; every other cluster and login in the file stays on your machine."},
		{endpoints, "The managed secrets answer (`GET /api/v1/system/managed-secrets`) lists each engine with `puts_back_on_its_own`. It says whether Sharko puts a changed or deleted connection back without anyone clicking Sync. The old name, `self_heals`, is still sent next to it for now, with the same value, and will be removed in a later version. Read `puts_back_on_its_own`."},
		{endpoints, "A secrets store test that AWS turned down answers with `ERR_AWS_LOGIN_REFUSED`. One that never got an answer from AWS says `ERR_AWS_UNREACHABLE`. One where Sharko has no AWS login at all says `ERR_AWS_NO_LOGIN`."},
		{endpoints, "A Git or ArgoCD test that the host turned away because Sharko asked too often says `ERR_UPSTREAM_RATE_LIMIT`. Wait a minute or two, then test again."},
		{endpoints, "`POST /api/v1/clusters/{name}/test` for a name Sharko does not know says `ERR_UNKNOWN_CLUSTER`."},
		{endpoints, "List endpoints support pagination via `?page=<n>&per_page=<n>` query params."},
		{overview, "An error with a status of 500 or higher also carries a `request_id`."},
		{overview, "A path that exists, called with a method it does not take, answers `405` with an `Allow` header that lists the methods it does take."},
		{overview, "After that, Sharko answers HTTP 429 with \"too many failed login attempts, please try again later\"."},
		{overview, "The API description (`/swagger/doc.json`) says version `4.0` and names no fixed host, so the \"Try it out\" buttons call the address you opened it from."},
		{security, "It also gives `create` and `patch` on Events, so Sharko can write its events and count a repeat on the event that is already there."},
		{security, "60 requests per minute for each client address, counted apart from the 30 above"},
		{config, "Put the addresses in a Secret you make yourself, and name it with `catalog.urlsSecret.name`:"},
		{config, "The chart ships a `values.schema.json`. Helm checks your values against it on `helm install`, `helm upgrade`, `helm lint` and `helm template`, and stops with a message when a value is wrong."},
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
		{commands, "`4.0.8-dev+<commit>`"},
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
