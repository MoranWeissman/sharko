package config

import (
	"errors"
	"testing"
)

// mf_last_address_forms_test.go — MF-LAST 2 (NO-LEFTOVERS-2026-11-29).
//
// The address check for the extra catalog sources (SHARKO_CATALOG_URLS) had
// its own copy of the private-address rule. That copy did not read an IPv4
// address written inside an IPv6 address, and did not count 100.64.0.0/10,
// so https://[64:ff9b::7f00:1]/ (127.0.0.1 through NAT64) was accepted. It
// now uses security.BlockedAddress, the rule the typed-address check uses.

// insideAddressForms are written forms of a loopback, link-local or shared
// address that the old copy let through.
var insideAddressForms = []string{
	"64:ff9b::7f00:1",    // 127.0.0.1, NAT64
	"64:ff9b::a9fe:a9fe", // 169.254.169.254, NAT64
	"2002:7f00:1::",      // 127.0.0.1, 6to4
	"::127.0.0.1",        // 127.0.0.1, IPv4-compatible
	"100.64.0.1",         // shared address space
}

func bracket(ip string) string {
	for _, r := range ip {
		if r == ':' {
			return "[" + ip + "]"
		}
	}
	return ip
}

func noLookup(host string) ([]string, error) {
	return nil, errors.New("no lookup expected for " + host)
}

func TestCatalogSourceAddressForms_LiteralRefused(t *testing.T) {
	t.Parallel()
	for _, ip := range insideAddressForms {
		raw := "https://" + bracket(ip) + "/catalog.yaml"
		_, err := validateAndCanonicalize(raw, 0, false, noLookup)
		if !errors.Is(err, errPrivateAddress) {
			t.Errorf("%s: got %v, want it refused by the SSRF guard", raw, err)
		}
	}
}

func TestCatalogSourceAddressForms_HostNameResolvingThereRefused(t *testing.T) {
	t.Parallel()
	for _, ip := range insideAddressForms {
		lookup := func(string) ([]string, error) { return []string{ip}, nil }
		_, err := validateAndCanonicalize("https://catalog.example.com/catalog.yaml", 0, false, lookup)
		if !errors.Is(err, errPrivateAddress) {
			t.Errorf("a name that resolves to %s: got %v, want it refused", ip, err)
		}
	}
}

func TestCatalogSourceAddressForms_PublicFormsAllowed(t *testing.T) {
	t.Parallel()
	// 64:ff9b::808:808 is 8.8.8.8 through NAT64: the same answer as 8.8.8.8.
	for _, ip := range []string{"8.8.8.8", "64:ff9b::808:808", "2002:808:808::"} {
		raw := "https://" + bracket(ip) + "/catalog.yaml"
		if _, err := validateAndCanonicalize(raw, 0, false, noLookup); err != nil {
			t.Errorf("%s is public and must be allowed: %v", raw, err)
		}
		lookup := func(string) ([]string, error) { return []string{ip}, nil }
		if _, err := validateAndCanonicalize("https://catalog.example.com/catalog.yaml", 0, false, lookup); err != nil {
			t.Errorf("a name that resolves to %s must be allowed: %v", ip, err)
		}
	}
}

// TestCatalogSourceAddressForms_AllowPrivateStillSkipsTheCheck: the setting
// SHARKO_CATALOG_URLS_ALLOW_PRIVATE=true skips the whole check, as before.
func TestCatalogSourceAddressForms_AllowPrivateStillSkipsTheCheck(t *testing.T) {
	t.Parallel()
	for _, ip := range insideAddressForms {
		raw := "https://" + bracket(ip) + "/catalog.yaml"
		if _, err := validateAndCanonicalize(raw, 0, true, noLookup); err != nil {
			t.Errorf("%s with the allow-private setting: got %v, want it accepted", raw, err)
		}
	}
}

func TestCatalogSourceAddressForms_FromTheEnvironment(t *testing.T) {
	setEnvs(t, map[string]string{EnvCatalogURLs: "https://[64:ff9b::a9fe:a9fe]/catalog.yaml"})
	if _, err := LoadCatalogSourcesFromEnv(); !errors.Is(err, errPrivateAddress) {
		t.Errorf("SHARKO_CATALOG_URLS with 64:ff9b::a9fe:a9fe: got %v, want it refused", err)
	}
	setEnvs(t, map[string]string{
		EnvCatalogURLs:         "https://[64:ff9b::a9fe:a9fe]/catalog.yaml",
		EnvCatalogAllowPrivate: "true",
	})
	cfg, err := LoadCatalogSourcesFromEnv()
	if err != nil || cfg == nil || len(cfg.Sources) != 1 {
		t.Errorf("with %s=true the address must be accepted, got cfg=%v err=%v", EnvCatalogAllowPrivate, cfg, err)
	}
}
