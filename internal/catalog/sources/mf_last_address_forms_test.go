package sources

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
)

// mf_last_address_forms_test.go — MF-LAST 2 (NO-LEFTOVERS-2026-11-29).
//
// The fetch-time check for the extra catalog sources had its own copy of the
// private-address rule, which did not read an IPv4 address written inside an
// IPv6 address. A catalog address, or a name that resolved, or a redirect
// that pointed to 64:ff9b::a9fe:a9fe (169.254.169.254 through NAT64) got
// through on every fetch. It now uses security.BlockedAddress.

var fetchInsideAddressForms = []string{
	"64:ff9b::7f00:1",    // 127.0.0.1, NAT64
	"64:ff9b::a9fe:a9fe", // 169.254.169.254, NAT64
	"2002:7f00:1::",      // 127.0.0.1, 6to4
	"::127.0.0.1",        // 127.0.0.1, IPv4-compatible
	"100.64.0.1",         // shared address space
}

func urlFor(ip string) string {
	u := url.URL{Scheme: "https", Host: ip, Path: "/catalog.yaml"}
	for _, r := range ip {
		if r == ':' {
			u.Host = "[" + ip + "]"
			break
		}
	}
	return u.String()
}

func TestFetchAddressForms_LiteralRefused(t *testing.T) {
	for _, ip := range fetchInsideAddressForms {
		ips, err := runtimeSSRFCheckResolvedIPs(urlFor(ip))
		if err == nil || ips != nil {
			t.Errorf("%s: got ips=%v err=%v, want it refused", ip, ips, err)
		}
	}
}

func TestFetchAddressForms_HostNameResolvingThereRefused(t *testing.T) {
	orig := lookupHostFn
	t.Cleanup(func() { lookupHostFn = orig })
	for _, ip := range fetchInsideAddressForms {
		lookupHostFn = func(string) ([]string, error) { return []string{"203.0.113.9", ip}, nil }
		ips, err := runtimeSSRFCheckResolvedIPs("https://catalog.example.invalid/catalog.yaml")
		if err == nil || ips != nil {
			t.Errorf("a name that resolves to %s: got ips=%v err=%v, want it refused", ip, ips, err)
		}
	}
}

func TestFetchAddressForms_PublicFormsAllowed(t *testing.T) {
	orig := lookupHostFn
	t.Cleanup(func() { lookupHostFn = orig })
	// 64:ff9b::808:808 is 8.8.8.8 through NAT64: the same answer as 8.8.8.8.
	for _, ip := range []string{"8.8.8.8", "64:ff9b::808:808", "2002:808:808::"} {
		if ips, err := runtimeSSRFCheckResolvedIPs(urlFor(ip)); err != nil || len(ips) != 1 {
			t.Errorf("%s is public and must be allowed: ips=%v err=%v", ip, ips, err)
		}
		lookupHostFn = func(string) ([]string, error) { return []string{ip}, nil }
		if ips, err := runtimeSSRFCheckResolvedIPs("https://catalog.example.invalid/catalog.yaml"); err != nil || len(ips) != 1 {
			t.Errorf("a name that resolves to %s must be allowed: ips=%v err=%v", ip, ips, err)
		}
	}
}

// TestFetchAddressForms_RedirectRefusedUnlessAllowPrivate: a redirect to one
// of these forms is refused with the guard on, and the allow-private setting
// still lets it through, as before.
func TestFetchAddressForms_RedirectRefusedUnlessAllowPrivate(t *testing.T) {
	guarded := &Fetcher{cfg: &config.CatalogSourcesConfig{AllowPrivate: false}}
	open := &Fetcher{cfg: &config.CatalogSourcesConfig{AllowPrivate: true}}
	for _, ip := range fetchInsideAddressForms {
		req, err := http.NewRequest(http.MethodGet, urlFor(ip), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := guarded.checkRedirectSSRF(req, nil); err == nil {
			t.Errorf("a redirect to %s was let through with the guard on", ip)
		}
		if err := open.checkRedirectSSRF(req, nil); err != nil {
			t.Errorf("a redirect to %s with the allow-private setting: got %v, want it let through", ip, err)
		}
	}
}
