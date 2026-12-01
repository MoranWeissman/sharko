package api

// Release-notes lines of the last join of NO-LEFTOVERS-2026-11-29: the three
// mf-last fixes (labels left alone on an unreadable add-on file, one address
// rule for catalog sources and the AI check, cluster answers in Sharko's own
// words) and the last raw error text taken out of the cluster and add-on
// answers. Each entry pins a whole bullet of the v4.1.0 section, the way
// docs_mf_join_test.go pins the others.

import (
	"strings"
	"testing"
)

func TestReleaseNotesV410FinalJoinPins(t *testing.T) {
	section := v410ReleaseNotesSection(t)
	must := []string{
		// act-on (mf-last 2)
		"- **If an extra catalog source is on `100.64.0.0/10`, on one of the cloud machine addresses (`168.63.129.16`, `100.100.100.200`), or is written as an IPv6 address with a private IPv4 address inside it, Sharko now refuses it, at startup and before every download.** Such a source stops Sharko at startup. If the source is in `SHARKO_CATALOG_URLS` and is meant to be on a private network, set `SHARKO_CATALOG_URLS_ALLOW_PRIVATE=true`. If the source is in the catalog sources file, that setting does not help, because the file always keeps the check on. Take the source out of the file, or delete the file and list every source in `SHARKO_CATALOG_URLS`. While the file exists, Sharko does not read `SHARKO_CATALOG_URLS`.",
		// answers that changed (mf-last 3)
		"- When an un-adopt stops before it changes anything, its `502` answer now says in a plain sentence whether Git or the cluster's ArgoCD connection could not be read, with a `request_id`, and a `cause` only where it is safe. It used to send the raw error text.",
		"- When an un-adopt's pull request is merged but Sharko cannot take its marks off the cluster's ArgoCD connection, the `message` and `error` fields now name the kind of failure in Sharko's own words instead of Kubernetes' error text.",
		"- When the Git side of a take over is done but Sharko cannot take ownership of the cluster's ArgoCD connection, the `207` message now names the kind of failure in Sharko's own words (not allowed, changed by something else, not there, no answer in time, or another failure) instead of Kubernetes' error text. The server log line for that request id names the type of the error, not its text.",
		// fixed (mf-last 1, and the screen for it)
		"- On a v4 repo, when Sharko cannot read a cluster's add-on file in Git, it now leaves all of that cluster's labels alone on that check, even with self-heal on, and records the check as `skipped`. The cluster page shows that check as **Skipped**. Before, self-heal could take every add-on label off, and ArgoCD then removed the add-ons.",
		// fixed (mf-last 2)
		"- The address check for extra catalog sources (`SHARKO_CATALOG_URLS` and the catalog sources file, at startup and before every download and redirect) now reads an IPv4 address written inside an IPv6 address (NAT64, 6to4, `::a.b.c.d`). It also refuses `100.64.0.0/10` and the cloud machine addresses, the same as the chart repository check. `SHARKO_CATALOG_URLS_ALLOW_PRIVATE=true` still turns it off for `SHARKO_CATALOG_URLS` only. The catalog sources file always keeps the check on.",
		"- The check on the AI address refuses a link-local or cloud machine address written inside an IPv6 address, for example `64:ff9b::a9fe:a9fe`. Local and private addresses stay allowed in every form, except the local NAT64 range `64:ff9b:1::/48`, which is refused, because Sharko cannot tell which IPv4 address it leads to.",
		// answers that changed (LO L3)
		"- When removing a cluster, registering one, turning an add-on on or off for a cluster, adopting a cluster or un-adopting one fails in Git or on the cluster, the answer now names the step that failed and the kind of failure in Sharko's own words, for example that the Git host did not accept Sharko's Git token, or that Kubernetes did not let Sharko read the cluster's ArgoCD connection. The take over checks and the un-adopt `detail` field do the same. They used to send the Git host's or Kubernetes' own error text. Sharko does not write that text to the server log either. The server log line for the request id names the step and the type of the error. No field name or status code changed.",
		// answers that changed (LO raw API answers)
		"- Every other answer that sent the raw error of Git, Kubernetes, ArgoCD, a chart repository, the AI provider or the secrets store now says in Sharko's own words which step failed, and why where Sharko can tell. This covers, for example, the engine upgrade, the v3 to v4 migration, saving dashboards, the AI test, the observability overview and changing a cluster's secret path. When a file is not valid, the answer names the file but no longer quotes its lines. The server log line with the `request_id` names the step and the type of the error, not its text. The `cause` field no longer carries Kubernetes' own message. It names only the kind of refusal, for example `kubernetes rejected the request (reason: Forbidden)`. No field name or status code changed.",
	}
	for _, m := range must {
		if !strings.Contains(section, flatDoc(m)) {
			t.Errorf("the v4.1.0 release notes are missing: %s", m)
		}
	}
	// Each line must sit in its own part of the section, not only somewhere
	// in it.
	parts := []struct{ heading, line string }{
		{"### Changes you must act on", must[0]},
		{"### Answers that changed", must[1]},
		{"### Answers that changed", must[2]},
		{"### Answers that changed", must[3]},
		{"### Clusters and connections", must[4]},
		{"### Fixes", must[5]},
		{"### Fixes", must[6]},
		{"### Answers that changed", must[7]},
		{"### Answers that changed", must[8]},
	}
	raw := readDocForKindPins(t, "docs/site/release-notes.md")
	raw = raw[strings.Index(raw, "## v4.1.0"):strings.Index(raw, "## v4.0.8")]
	for _, p := range parts {
		if got := v410PartOf(raw, p.line); got != p.heading {
			t.Errorf("this line is under %q, want %q: %s", got, p.heading, p.line)
		}
	}
}

// v410PartOf names the ### heading the bullet sits under in the raw v4.1.0
// section, or "" when the bullet is not there.
func v410PartOf(raw, bullet string) string {
	heading := ""
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "### ") {
			heading = strings.TrimSpace(line)
			continue
		}
		if flatDoc(line) == flatDoc(bullet) {
			return heading
		}
	}
	return ""
}
