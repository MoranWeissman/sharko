package main

import (
	"os"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/providers"
)

// TestSecretJobShouldStart (RC-420, finding 2): inside a cluster the add-on
// secret delivery job always starts, even with no store chosen yet — that is
// a fresh install, where the store is picked in Settings after start. It
// used to start only when a store was already chosen at start, so every
// secret action on a fresh install answered 503 until a restart.
//
// Break-test: put the old gate back (`return addonCfg != nil && addonCfg.Type != ""`
// for both cases) and the in-cluster rows fail.
func TestSecretJobShouldStart(t *testing.T) {
	cases := []struct {
		name      string
		inCluster bool
		cfg       *providers.AddonSecretProviderConfig
		want      bool
	}{
		{"in cluster, fresh install, no store", true, nil, true},
		{"in cluster, empty store type", true, &providers.AddonSecretProviderConfig{}, true},
		{"in cluster, store chosen", true, &providers.AddonSecretProviderConfig{Type: "aws-sm"}, true},
		{"outside a cluster, no store", false, nil, false},
		{"outside a cluster, empty store type", false, &providers.AddonSecretProviderConfig{}, false},
		{"outside a cluster, store chosen", false, &providers.AddonSecretProviderConfig{Type: "k8s-secrets"}, true},
	}
	for _, tc := range cases {
		if got := secretJobShouldStart(tc.inCluster, tc.cfg); got != tc.want {
			t.Errorf("%s: secretJobShouldStart = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestSecretJobReadsTheServersLiveStores pins the wiring: the job is given
// the server's live lookups, not stores captured at start (the bug), and the
// start gate is the in-cluster one.
func TestSecretJobReadsTheServersLiveStores(t *testing.T) {
	src, err := os.ReadFile("serve.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	for _, want := range []string{
		"reconciler.SetLiveProviders(srv.ClusterCredsRouter, srv.AddonSecretProviderConfig)",
		"secretJobShouldStart(inClusterProbeErr == nil, addonCfgPtr)",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("serve.go no longer contains %q", want)
		}
	}
	if strings.Contains(s, "reconciler.SetSourceType(") {
		t.Error("serve.go sets a fixed source type on the secret job again; the type must come from the live store setting")
	}
}
