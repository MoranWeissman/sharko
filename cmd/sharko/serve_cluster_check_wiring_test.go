package main

import (
	"os"
	"strings"
	"testing"
)

// The cluster-status bug had one root cause: the lines that hand Sharko its
// test-result store and start the cluster checks were never in serve.go, and
// every test passed because none of them runs serve.go. serve.go cannot be
// started in a unit test, so this pins the lines themselves.
func TestServe_WiresClusterStatusPieces(t *testing.T) {
	raw, err := os.ReadFile("serve.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	for _, want := range []string{
		"srv.SetObservationsStore(observations.NewStore(",
		"connPoller.SetClusterProbe(srv.ClusterConnectionProbe)",
		"if !demoMode {\n\t\t\tconnPoller.SetClusterCheck(clusterCheckDur, srv.CheckClusterConnections)",
		`"SHARKO_CLUSTER_CHECK_INTERVAL"`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("serve.go no longer contains %q: without it a failed cluster check is never saved or shown", want)
		}
	}
}
