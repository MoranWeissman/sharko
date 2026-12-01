package security

import (
	"net"
	"net/netip"
	"strings"
	"testing"
)

// mf_last_shared_rule_test.go — MF-LAST 2 (NO-LEFTOVERS-2026-11-29).
//
// BlockedAddress is the rule the extra catalog sources use, at startup and on
// every fetch. It must give the same answer as the typed-address check here,
// for every address form the must-fix round pinned (NAT64, 6to4, ::a.b.c.d,
// 100.64.0.0/10), so the copies that did not read those forms cannot come
// back by a different road.

func hostToAddr(t *testing.T, host string) netip.Addr {
	t.Helper()
	a, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		t.Fatalf("%s: %v", host, err)
	}
	return a
}

func TestBlockedAddress_SameAnswerAsTheTypedAddressCheck(t *testing.T) {
	for _, c := range addressFormCases {
		a := hostToAddr(t, c.host)
		if got, want := BlockedAddress(a), c.reason != ""; got != want {
			t.Errorf("%s: BlockedAddress = %v, want %v (the typed-address check gives %q)", c.host, got, want, c.reason)
		}
	}
}

func TestBlockedAddress_TheFormsThatGotThrough(t *testing.T) {
	for _, s := range []string{
		"64:ff9b::7f00:1",    // 127.0.0.1
		"64:ff9b::a9fe:a9fe", // 169.254.169.254
		"2002:7f00:1::",      // 127.0.0.1
		"::127.0.0.1",        // 127.0.0.1, IPv4-compatible
		"100.64.0.1",         // shared address space
		"::ffff:127.0.0.1",   // IPv4-mapped, as before
	} {
		if !BlockedAddress(netip.MustParseAddr(s)) {
			t.Errorf("%s must be refused", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "64:ff9b::808:808", "2002:808:808::", "2001:4860:4860::8888"} {
		if BlockedAddress(netip.MustParseAddr(s)) {
			t.Errorf("%s is public, like 8.8.8.8, and must be allowed", s)
		}
	}
	if !BlockedAddress(netip.Addr{}) {
		t.Error("an address that is not valid must be refused")
	}
}

func TestEmbeddedIPv4_ReadsTheInsideAddress(t *testing.T) {
	cases := map[string]string{
		"64:ff9b::7f00:1":    "127.0.0.1",
		"64:ff9b::a9fe:a9fe": "169.254.169.254",
		"64:ff9b::808:808":   "8.8.8.8",
		"2002:7f00:1::":      "127.0.0.1",
		"2002:a9fe:a9fe::1":  "169.254.169.254",
		"::127.0.0.1":        "127.0.0.1",
		"::a9fe:a9fe":        "169.254.169.254",
	}
	for in, want := range cases {
		got := EmbeddedIPv4(net.ParseIP(in))
		if got == nil || !got.Equal(net.ParseIP(want)) {
			t.Errorf("EmbeddedIPv4(%s) = %v, want %s", in, got, want)
		}
	}
	for _, in := range []string{"127.0.0.1", "8.8.8.8", "::1", "::", "2001:4860:4860::8888", "fe80::1", "::ffff:10.0.0.5"} {
		if got := EmbeddedIPv4(net.ParseIP(in)); got != nil {
			t.Errorf("EmbeddedIPv4(%s) = %v, want nil", in, got)
		}
	}
}
