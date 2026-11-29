package api

import (
	"strings"
	"testing"
)

// LO-76: a fresh store must not read as "found 0".
func TestProviderTestMessage_LO76(t *testing.T) {
	if got, want := providerTestMessage("k8s-secrets", 0), "Connected to k8s-secrets. It holds no cluster credentials yet. They are saved here when you register a cluster."; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	if got, want := providerTestMessage("aws-sm", 1), "Connected to aws-sm. It holds credentials for 1 cluster."; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	if got, want := providerTestMessage("aws-sm", 3), "Connected to aws-sm. It holds credentials for 3 clusters."; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	for _, n := range []int{0, 1, 3} {
		if strings.Contains(providerTestMessage("x", n), "found") {
			t.Errorf("old wording 'found' came back for %d", n)
		}
	}
}
