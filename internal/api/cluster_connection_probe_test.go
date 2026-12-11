package api

import (
	"context"
	"testing"

	"k8s.io/client-go/kubernetes/fake"

	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/notifications"
	"github.com/MoranWeissman/sharko/internal/observations"
	"github.com/MoranWeissman/sharko/internal/verify"
)

// A cluster whose last Sharko test failed is never "healthy" in the cluster
// list, even when an addon on it synced earlier.
func TestApplyObsFields_FailedTestBeatsHealthyAddon(t *testing.T) {
	c := &models.Cluster{Name: "spoke-2", ConnectionStatus: "Successful", DerivedHealthStatus: derivedHealthHealthy}
	obs := &observations.Observation{LastTestStage: "stage1", LastTestOutcome: "failure", LastTestErrorCode: "ERR_AUTH"}
	applyObsFields(c, obs, true)
	if c.DerivedHealthStatus != "failed" {
		t.Fatalf("derived_health_status = %q, want failed", c.DerivedHealthStatus)
	}
	if !c.TestFailing || c.TestErrorCode != "ERR_AUTH" {
		t.Fatalf("reason not carried: failing=%v code=%q", c.TestFailing, c.TestErrorCode)
	}
}

func TestApplyObsFields_PassingTestLeavesHealthAlone(t *testing.T) {
	c := &models.Cluster{Name: "spoke-2", DerivedHealthStatus: derivedHealthHealthy}
	applyObsFields(c, &observations.Observation{LastTestStage: "stage1", LastTestOutcome: "success"}, true)
	if c.DerivedHealthStatus != "healthy" {
		t.Fatalf("derived_health_status = %q, want healthy", c.DerivedHealthStatus)
	}
}

func TestReasonForTestCode(t *testing.T) {
	cases := map[verify.ErrorCode]notifications.Reason{
		verify.ERR_AUTH:    notifications.ReasonCredentials,
		verify.ERR_RBAC:    notifications.ReasonPermission,
		verify.ERR_NETWORK: notifications.ReasonUnreachable,
		verify.ERR_TLS:     notifications.ReasonTLS,
		verify.ERR_TIMEOUT: notifications.ReasonTimeout,
		verify.ERR_UNKNOWN: notifications.ReasonUnspecified,
	}
	for code, want := range cases {
		if got := reasonForTestCode(code); got != want {
			t.Errorf("%s -> %q, want %q", code, got, want)
		}
	}
}

func TestLastTestFailures_OnlyFailuresAreListed(t *testing.T) {
	store := observations.NewStore(fake.NewSimpleClientset(), "sharko")
	ctx := context.Background()
	bad := verify.Result{Stage: "stage1", Success: false, ErrorCode: verify.ERR_AUTH}
	good := verify.Result{Stage: "stage1", Success: true}
	if err := store.RecordTestResult(ctx, "spoke-2", bad); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordTestResult(ctx, "spoke-1", good); err != nil {
		t.Fatal(err)
	}
	s := &Server{}
	s.SetObservationsStore(store)
	got := s.lastTestFailures(ctx)
	if len(got) != 1 || got["spoke-2"] != notifications.ReasonCredentials {
		t.Fatalf("got %v, want only spoke-2 with credentials", got)
	}
}
