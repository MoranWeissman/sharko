package api

// Docs sentences changed by the login and limits group of the must-fix round
// (NO-LEFTOVERS-2026-11-29). Each entry pins a sentence that must be in a
// page, word for word, or bans the one it replaced.

import (
	"strings"
	"testing"
)

func TestDocsMustFixLoginPins(t *testing.T) {
	const (
		overview = "docs/site/api/overview.md"
		security = "docs/site/operator/security.md"
		network  = "docs/site/operator/security-network-and-addresses.md"
		devGuide = "docs/developer-guide.md"
		values   = "charts/sharko/values.yaml"
		apiPage  = "docs/site/api/endpoints.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{overview, security, network, devGuide, values, apiPage} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}
	must := []struct{ doc, text string }{
		// AUTH-4: the diagnose and doctor checks do make something on the
		// cluster, and only a POST gets the check allowance (AUTH-3).
		{security, "| Checks that use `POST`: the connection, secrets provider and AI tests, the secret check, the upgrade check, and a cluster's diagnose and doctor checks. A cluster's diagnose and doctor checks make a short-lived test namespace or Secret on that cluster and remove it again; the others change nothing. Only a `POST` to one of these counts here | 60 requests per minute for each client address, counted apart from the 30 above |"},
		{overview, "Calls that change something are limited to 30 per minute per address, and the checks that use POST (the connection, secrets provider and AI tests, the secret check, the upgrade check, and a cluster's diagnose and doctor checks) are limited to 60 per minute;"},
		// PRE-AUTH-2: the shared address space is a private network, and an
		// inside address in an IPv6 form gets the same answer.
		{network, "| `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, `fc00::/7` | Private networks. Some clusters give pods and nodes addresses in `100.64.0.0/10`. |"},
		{network, "An IPv6 address that carries one of these IPv4 addresses inside it gets the same answer as the IPv4 address: NAT64 addresses (`64:ff9b::/96`), 6to4 addresses (`2002::/16`) and the old `::a.b.c.d` form. For example `64:ff9b::7f00:1` is this machine. The local NAT64 range `64:ff9b:1::/48` counts as a private network."},
		{devGuide, "(RFC1918, shared address space `100.64.0.0/10`, loopback, link-local, IPv6 ULA, and those addresses written in a NAT64, 6to4 or IPv4-compatible IPv6 form blocked by default;"},
		{values, "# (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10, fc00::/7) is # refused, and so is the same address written in an IPv6 form (NAT64 # 64:ff9b::, 6to4 2002::)."},
		// AUTH-6: the chart repository addresses in the catalog get the same
		// check, and the Helm setting covers them.
		{network, "Sharko also fetches from the chart repository addresses in the catalog in Git: for an upgrade, the changelog, the values editor, the list of versions, the daily check for new versions, and the security and breaking-change notes on an upgrade. Nobody types those addresses into Sharko, but anyone who can change the catalog in Git can write one there. They get the same check."},
		{network, "For an address in the catalog, a refused fetch also counts the same as a repository Sharko could not read."},
		{network, "The same setting covers the chart repository addresses in the catalog, for every user. Without it, Sharko cannot read a chart repository inside your network or inside the cluster for an upgrade, the changelog, the values editor, the list of versions, the daily check for new versions, or the security and breaking-change notes."},
		{network, "The list is only for addresses someone types: the chart repository addresses in the catalog get the range check without it."},
		{values, "# Every chart repository address is checked before Sharko fetches anything # from it: one someone types (adding an add-on to the catalog, changing an # add-on's repository, checking a chart) and every one in the catalog (an # upgrade, the changelog, the values editor, the list of versions, the daily # check for new versions)."},
		{values, "# Set allowPrivateNetworks to true when your chart repositories live inside # your network or inside the cluster. For an address someone types, it # applies to operators and admins only: a viewer's chart check still refuses # those addresses."},
		// PRE-SV-1: the merged pull request list never quotes the Git
		// provider's error.
		{apiPage, "- `GET /api/v1/prs/merged` says `pr_provider_unreachable` (`502`) when Sharko could not read the merged pull requests from your Git provider, and `upstream_rate_limit` (`429`) when the Git provider says Sharko asked too often. It used to answer `500` with the Git provider's own error text, which could carry the repository token."},
		{devGuide, "A chart repository address from the catalog in Git goes through `UntypedAddressClient()`, the same address ranges on every redirect and at connect time but without `SHARKO_URL_ALLOWLIST`: `helm.NewFetcher()` and the advisories use it through `helm.ChartRepoHTTPClient()` (`internal/helm/chart_repo_client.go`), with private networks let through only when `chartRepos.allowPrivateNetworks` is set."},
	}
	banned := []struct{ doc, text string }{
		{security, "(they only look and change nothing)"},
		{overview, "read-only checks (the POST calls that only look)"},
		{network, "| `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7` | Private networks |"},
		{network, "(`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`)"},
		{devGuide, "(RFC1918, loopback, link-local, IPv6 ULA blocked by default;"},
		{values, "# network (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, fc00::/7) is refused."},
		{values, "# network (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10, fc00::/7) # is refused, and so is the same address written in an IPv6 form (NAT64 # 64:ff9b::, 6to4 2002::)."},
		{values, "# A chart repository address someone types into Sharko (adding an add-on to # the catalog, changing an add-on's repository, checking a chart) is checked # before Sharko fetches anything from it."},
		{values, "# your network. It applies to operators and admins only: a viewer's chart # check still refuses those addresses."},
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
