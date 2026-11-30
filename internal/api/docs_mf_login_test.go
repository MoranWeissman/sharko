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
	)
	docs := map[string]string{}
	for _, rel := range []string{overview, security, network, devGuide, values} {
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
		{values, "# network (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10, fc00::/7) # is refused, and so is the same address written in an IPv6 form (NAT64 # 64:ff9b::, 6to4 2002::)."},
	}
	banned := []struct{ doc, text string }{
		{security, "(they only look and change nothing)"},
		{overview, "read-only checks (the POST calls that only look)"},
		{network, "| `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7` | Private networks |"},
		{network, "(`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`)"},
		{devGuide, "(RFC1918, loopback, link-local, IPv6 ULA blocked by default;"},
		{values, "# network (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, fc00::/7) is refused."},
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
