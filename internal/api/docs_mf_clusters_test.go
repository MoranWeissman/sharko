package api

// Docs sentences written by the clusters group of the must-fix round of
// NO-LEFTOVERS-2026-11-29. Each entry pins a sentence that must be in a page,
// word for word, or bans one that was false.

import (
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// TestDocsMFClustersPins: CLUSTERS-2 / PRE-CL-5. Git is the truth for the
// plain labels on a connection Sharko manages. The pages said a label Git
// does not name "is not taken off" — every label write takes it off.
func TestDocsMFClustersPins(t *testing.T) {
	const (
		reconc = "docs/site/operator/cluster-reconciler.md"
		drift  = "docs/site/user-guide/drift-and-sync.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{reconc, drift} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}
	must := []struct{ doc, text string }{
		{reconc, "Git is the truth for the plain labels on a Secret Sharko manages."},
		{reconc, "A plain label that somebody put on the Secret by hand, and that Git does not name, shows as a difference."},
		{reconc, "Sharko takes it off the next time it writes this cluster's labels, also with self-heal off: when an addon is turned on or off, when a label changes in Git, or when you click **Sync addon labels**."},
		{reconc, "To keep such a label, put it in the cluster's `labels` in `managed-clusters.yaml`."},
		{reconc, "Labels kept from a take over stay."},
		{reconc, "On a Secret Sharko manages, it makes the plain labels match Git, so a plain label that Git does not name is taken off."},
		{drift, "A plain label put on the Secret by hand, which Git does not name, shows as a difference."},
		{drift, "Sharko takes it off the next time it writes the cluster's labels, also with self-heal off."},
		{drift, "To keep it, put it in Git. Labels kept from a take over stay."},
		{drift, "A plain label that Git does not name is taken off, unless a take over kept it."},
		{drift, "It makes the plain labels and the addon labels match Git."},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], m.text) {
			t.Errorf("%s must say, word for word: %q", m.doc, m.text)
		}
	}
	banned := []struct{ doc, text string }{
		{reconc, "A label that Git does not name is not taken off."},
		{reconc, "It only writes Sharko's own addon label keys."},
		{drift, "a label that Git does not name is not taken off"},
		{drift, "Sync does NOT touch annotations or non-addon labels."},
		{drift, "It only reconciles the addon label keys Sharko owns."},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], b.text) {
			t.Errorf("%s still says %q — every label write takes such a label off", b.doc, b.text)
		}
	}
}

// TestDocsMFClustersKeepConnectionPins: UI-3. A removal that keeps the
// connection still takes Sharko's own label off it, and the consequences
// read can be asked about that removal.
func TestDocsMFClustersKeepConnectionPins(t *testing.T) {
	const playbook = "docs/site/operator/takeover-playbook.md"
	doc := flatDoc(readDocForKindPins(t, playbook))
	for _, want := range []string{
		"Sharko drops its own records and keeps the connection. It only takes its own label off it.",
		"To read the consequences of that removal first, add `?cleanup=git` to the address above.",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("%s must say, word for word: %q", playbook, want)
		}
	}
	if bad := "leaves the connection exactly as it is"; strings.Contains(doc, bad) {
		t.Errorf("%s still says %q — Sharko takes its own label off a kept connection", playbook, bad)
	}
}

// TestDocsMFClustersJoinWordsPins: UI-4 and UI-7. The page calls a take over
// "Take ownership", and an adopt has its own words: it never takes anything
// over.
func TestDocsMFClustersJoinWordsPins(t *testing.T) {
	const (
		clusters = "docs/site/user-guide/clusters.md"
		commands = "docs/site/cli/commands.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{clusters, commands} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}
	must := []struct{ doc, text string }{
		{clusters, "When the pull request already merged, Sharko starts managing the ArgoCD connection without a new pull request."},
		{clusters, `A dry run tells you which it is: "Sharko already has X in its list, from an earlier adopt that did not finish. Adopting it again makes Sharko start managing its ArgoCD connection. No pull request is opened."`},
		{clusters, "When the pull request is merged, Sharko starts managing the ArgoCD connection (the old labels stay) and marks the cluster as adopted."},
		{clusters, `For a take over it says "Taking ownership of this cluster did not finish" and has **Finish taking ownership**.`},
		{clusters, `In the list of open pull requests, a take over shows as "Take ownership of cluster". In both pull request lists, a finish that gave up shows a **Not finished** mark.`},
		{commands, "When the pull request is merged, Sharko starts managing the ArgoCD connection and marks it adopted."},
		{commands, "or, when that pull request already merged, starts managing the ArgoCD connection without a new pull request."},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], m.text) {
			t.Errorf("%s must say, word for word: %q", m.doc, m.text)
		}
	}
	banned := []struct{ doc, text string }{
		{clusters, "Adopting it again takes over its ArgoCD connection."},
		{clusters, "Sharko takes over the ArgoCD connection without a new pull request"},
		{clusters, "Sharko takes over the ArgoCD connection (the old labels stay)"},
		{clusters, "The take over of this cluster did not finish"},
		{clusters, "**Finish take over**"},
		{clusters, `a take over shows as "Take over cluster"`},
		{commands, "Sharko takes over the ArgoCD connection and marks it adopted"},
		{commands, "takes over the ArgoCD connection without a new pull request"},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], b.text) {
			t.Errorf("%s still says %q — the page and the server no longer say it", b.doc, b.text)
		}
	}
}

// TestDocsMFClustersAdoptErrorFieldPins: PRE-CL-4. The adopt runbook says
// what the error field holds when the Secret could not be changed, with
// the same words the server uses.
func TestDocsMFClustersAdoptErrorFieldPins(t *testing.T) {
	const runbook = "docs/site/operator/adopt-cluster-entry-write-failed.md"
	doc := flatDoc(readDocForKindPins(t, runbook))
	for _, want := range []string{
		`When Sharko could not change the ArgoCD Secret, the ` + "`error`" + ` field says which kind of failure it was, for example "` + orchestrator.ConnectionWriteNotAllowedError + `"`,
		"The words Kubernetes gave are only in the Sharko log line above, not in the answer.",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("%s must say, word for word: %q", runbook, want)
		}
	}
}

// TestDocsMFLastUnreadableAddonFilePins: MF-LAST 1. On a v4 repo, when
// Sharko cannot read a cluster's addon file in Git, the reconciler writes
// nothing to that cluster's labels on that check — also with self-heal on —
// and records the check as skipped. Both pages say it in the same sentence,
// and neither may say that self-heal or the v4 addon write still runs then.
func TestDocsMFLastUnreadableAddonFilePins(t *testing.T) {
	const (
		reconc = "docs/site/operator/cluster-reconciler.md"
		drift  = "docs/site/user-guide/drift-and-sync.md"
	)
	const sentence = "If Sharko cannot read a cluster's addon file in Git, it leaves all of that cluster's labels alone on that check, even with self-heal on, and records the check as `skipped`."
	docs := map[string]string{}
	for _, rel := range []string{reconc, drift} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}
	must := []struct{ doc, text string }{
		{reconc, sentence + " The reason in `last_reconcile` says so."},
		{drift, sentence + " The cluster page then shows **Skipped** beside **Add-on choice**, and **Last checked** gives the reason. The **Diff** says the last check did not compare the labels, with the reason under it."},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], m.text) {
			t.Errorf("%s must say, word for word: %q", m.doc, m.text)
		}
	}
	banned := []string{
		"leaving labels alone",
		"self-heal takes the addon labels off when Sharko cannot read",
		"records the check as `succeeded` when Sharko cannot read",
		// LO L1: the page used to show a skipped check as Synced. The guide
		// now says what the page shows; the old line said nothing about it.
		"`skipped`. The **Diff** then says",
	}
	for rel, doc := range docs {
		for _, b := range banned {
			if strings.Contains(doc, b) {
				t.Errorf("%s says %q — an unreadable addon file means no label write at all", rel, b)
			}
		}
	}
}

// TestDocsMFLastAddressFormsPins: MF-LAST 2. The catalog source check and
// the AI address check now read an IPv4 address written inside an IPv6
// address, and the catalog source check refuses 100.64.0.0/10 and the cloud
// machine addresses, the same as the chart repository check.
func TestDocsMFLastAddressFormsPins(t *testing.T) {
	const (
		catalog = "docs/site/operator/catalog-sources.md"
		network = "docs/site/operator/security-network-and-addresses.md"
		aiPage  = "docs/site/operator/ai-config.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{catalog, network, aiPage} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}
	must := []struct{ doc, text string }{
		{catalog, "- private networks: `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, `fc00::/7`;"},
		{catalog, "- the fixed addresses where some clouds serve a machine's own settings: `168.63.129.16`, `100.100.100.200`, `fd00:ec2::254` and `fd00:ec2::23`;"},
		{catalog, "- empty addresses (`0.0.0.0`, `::`) and multicast addresses."},
		{catalog, "An IPv6 address that carries one of these IPv4 addresses inside it gets the same answer as the IPv4 address: NAT64 addresses (`64:ff9b::/96`), 6to4 addresses (`2002::/16`) and the old `::a.b.c.d` form. For example `64:ff9b::7f00:1` is the machine itself. The check runs again before every download, on the addresses the host name gives then and on every redirect."},
		// MF review 2 finding 15: the setting reaches SHARKO_CATALOG_URLS
		// only; the catalog sources file always keeps the check on.
		{network, "Catalog sources in `SHARKO_CATALOG_URLS` and the catalog sources file have their own check for private addresses. It refuses the same addresses as the check above, also when an IPv6 address carries one inside it. On a home lab you can turn that one off for `SHARKO_CATALOG_URLS` with `SHARKO_CATALOG_URLS_ALLOW_PRIVATE=true`. Do not do that on a network you do not trust. The catalog sources file always keeps the check on, and that setting does not change it. To use a source on a private network, take it out of the file, or delete the file and list every source in `SHARKO_CATALOG_URLS`. While the file exists, Sharko does not read `SHARKO_CATALOG_URLS`."},
		{aiPage, "- An IPv6 address that carries an IPv4 address inside it (NAT64 `64:ff9b::/96`, 6to4 `2002::/16`, or `::a.b.c.d`) gets the same answer as that IPv4 address. So `64:ff9b::a9fe:a9fe` is never called, because it is `169.254.169.254`, and `64:ff9b::7f00:1` is allowed, because it is `127.0.0.1`."},
		// MF review 2 finding 8.
		{aiPage, "- The local NAT64 range `64:ff9b:1::/48` is never called, because Sharko cannot tell which IPv4 address it leads to."},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], flatDoc(m.text)) {
			t.Errorf("%s must say, word for word: %q", m.doc, m.text)
		}
	}
	banned := []struct{ doc, text string }{
		{catalog, "- private networks: `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`;"},
		{catalog, "- empty addresses: `0.0.0.0`, `::`."},
		// The old line said the setting turns the check off for both
		// places; it never reached the catalog sources file.
		{network, "On a home lab you can turn that one off with `SHARKO_CATALOG_URLS_ALLOW_PRIVATE=true`."},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], flatDoc(b.text)) {
			t.Errorf("%s still says %q — the check now refuses more than that", b.doc, b.text)
		}
	}
}
