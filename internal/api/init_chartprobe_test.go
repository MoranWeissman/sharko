package api

import (
	"context"
	"testing"

	"github.com/MoranWeissman/sharko/internal/engineversion"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

func initProbeOrch(s *Server) *orchestrator.Orchestrator {
	return s.newInitOrchestrator(nil, nil, orchestrator.GitOpsConfig{RepoURL: "https://example.invalid/org/repo"}, nil)
}

// A probe set on the Server is the one init uses, and it is asked about the
// bundled engine chart and version.
func TestInitOrchestrator_UsesServerChartProbe(t *testing.T) {
	s := newTestServer()
	var gotChart, gotVersion string
	calls := 0
	s.SetChartProbe(func(_ context.Context, _, chart, version string) error {
		calls++
		gotChart, gotVersion = chart, version
		return nil
	})
	if _, err := initProbeOrch(s).CollectBootstrapFiles(context.Background()); err != nil {
		t.Fatalf("stubbed probe should let init pass: %v", err)
	}
	if calls != 1 || gotChart != engineversion.BundledChartName || gotVersion != engineversion.BundledVersion {
		t.Fatalf("probe calls=%d chart=%q version=%q", calls, gotChart, gotVersion)
	}
}

// With no probe set, init keeps the real registry check. A cancelled context
// makes the real check fail before any network call; the stub would pass.
func TestInitOrchestrator_DefaultsToRealChartProbe(t *testing.T) {
	s := newTestServer()
	if s.chartProbe != nil {
		t.Fatal("a new Server must have no chart probe set")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := initProbeOrch(s).CollectBootstrapFiles(ctx); err == nil {
		t.Fatal("default must be the real registry check, which fails on a cancelled context")
	}
}
