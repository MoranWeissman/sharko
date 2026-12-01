package orchestrator

// LO-36 (epic no-leftovers): `sharko pr list` showed USER "system" for every
// pull request, because the person who asked never reached the tracker.

import (
	"context"
	"testing"

	"github.com/MoranWeissman/sharko/internal/audit"
)

func trackedUserFor(t *testing.T, ctx context.Context) string {
	t.Helper()
	tracker := &stubPRTracker{}
	orch := New(nil, defaultCreds(), newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	orch.SetPRTracker(tracker)
	if _, err := orch.RegisterCluster(ctx, RegisterClusterRequest{Name: "prod-eu", Region: "eu-west-1"}); err != nil {
		t.Fatalf("RegisterCluster: %v", err)
	}
	calls := tracker.snapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 TrackPR call, got %d", len(calls))
	}
	return calls[0].User
}

func TestTrackedPR_CarriesThePersonWhoAsked(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "alice")
	if got := trackedUserFor(t, ctx); got != "alice" {
		t.Errorf("tracked user = %q, want alice", got)
	}
}

func TestTrackedPR_SaysSystemOnlyWhenNobodyAsked(t *testing.T) {
	if got := trackedUserFor(t, context.Background()); got != "system" {
		t.Errorf("tracked user = %q, want system", got)
	}
}
