package config

// MF-REVIEW2 15 and 23.
//
// 15: the release notes said SHARKO_CATALOG_URLS_ALLOW_PRIVATE lets a
// private catalog source through, for the env source and for the catalog
// sources file. It reaches only the env source; the file always keeps the
// check on. The file's rejection used to tell the operator to set the
// variable anyway.
//
// 23: the SSRF rejection said "a private, loopback, or link-local address"
// for every refused address, also a cloud machine address or multicast.

import (
	"errors"
	"strings"
	"testing"
)

const wantSSRFReason = "resolves to an address Sharko does not read from (the machine itself, a private network, a link-local address, a cloud machine address, an empty address or multicast) — rejected by the SSRF guard"

const oldSSRFReason = "private, loopback, or link-local"

func noDNS(string) ([]string, error) { return nil, errors.New("no DNS in tests") }

func TestSSRFRejection_NamesEveryKindTheGuardRefuses(t *testing.T) {
	if errPrivateAddress.Error() != wantSSRFReason {
		t.Fatalf("reason:\n got %q\nwant %q", errPrivateAddress.Error(), wantSSRFReason)
	}
	for _, addr := range []string{"168.63.129.16", "100.100.100.200", "239.1.1.1"} {
		_, err := validateAndCanonicalize("https://"+addr+"/catalog.yaml", 1, false, noDNS)
		if !errors.Is(err, errPrivateAddress) {
			t.Fatalf("%s: not refused by the SSRF guard: %v", addr, err)
		}
		want := "the 1st source (redacted): " + wantSSRFReason + " (set SHARKO_CATALOG_URLS_ALLOW_PRIVATE=true to override — only safe on trusted networks)"
		if err.Error() != want {
			t.Errorf("%s:\n got %q\nwant %q", addr, err.Error(), want)
		}
		if strings.Contains(err.Error(), oldSSRFReason) || strings.Contains(err.Error(), addr) {
			t.Errorf("%s: the old words or the address are back: %q", addr, err.Error())
		}
	}
}

func TestAllowPrivate_ReachesTheEnvSourceOnly(t *testing.T) {
	t.Setenv(EnvCatalogAllowPrivate, "true")
	t.Setenv(EnvCatalogRefreshInterval, "")

	// The env source: the variable lets it through.
	t.Setenv(EnvCatalogURLs, "https://100.64.1.10/catalog.yaml")
	cfg, err := LoadCatalogSourcesFromEnv()
	if err != nil {
		t.Fatalf("the env source was refused with %s=true: %v", EnvCatalogAllowPrivate, err)
	}
	if len(cfg.Sources) != 1 || !cfg.AllowPrivate {
		t.Fatalf("env config = %+v", cfg)
	}

	// The file: the same address is refused, the variable does not help,
	// and the answer says what does.
	body := []byte(`apiVersion: sharko.dev/v1
kind: MarketplaceSources
metadata:
  name: marketplace-sources
spec:
  sources:
    - url: https://100.64.1.10/catalog.yaml
`)
	_, err = LoadMarketplaceSourcesFromFile(body)
	if !errors.Is(err, errPrivateAddress) {
		t.Fatalf("the file source was not refused by the SSRF guard: %v", err)
	}
	const want = "marketplace-sources.yaml: the 1st source (redacted): " + wantSSRFReason +
		" (the catalog sources file always keeps this check on — take this source out of marketplace-sources.yaml, or delete the file and list every source in SHARKO_CATALOG_URLS)"
	if err.Error() != want {
		t.Errorf("file rejection:\n got %q\nwant %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), EnvCatalogAllowPrivate) || strings.Contains(err.Error(), "to override") {
		t.Errorf("the file rejection points at a setting that does not reach the file: %q", err.Error())
	}
}
