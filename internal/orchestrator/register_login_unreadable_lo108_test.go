package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/MoranWeissman/sharko/internal/credsafe"
)

// LO-108: when the secrets store refused Sharko, or did not answer, the
// register step said the same thing as for a secret that is not there
// ("skip_credentials"), so `sharko add-clusters` printed "no login found"
// for a login that may well be stored. The server now adds the step
// "credentials_unreadable" when the lookup failed for any reason other than
// "the secret is not there". The cluster is still registered with no
// connection, exactly as before, so "skip_credentials" stays.

func lo108Register(t *testing.T, lookupErr error, dryRun bool) []string {
	t.Helper()
	creds := &mockCredProvider{err: lookupErr}
	orch := New(nil, creds, newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	result, err := orch.RegisterCluster(context.Background(), RegisterClusterRequest{
		Name:   "prod-eu",
		Addons: map[string]bool{"monitoring": true},
		DryRun: dryRun,
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	return result.CompletedSteps
}

func TestRegisterCluster_RefusedLogin_SaysUnreadable_LO108(t *testing.T) {
	refused := credsafe.Mark(fmt.Errorf("getting secret: %w", errors.New("AccessDeniedException: not authorized")))
	for _, dry := range []bool{true, false} {
		steps := lo108Register(t, refused, dry)
		if !hasStep(steps, "skip_credentials") || !hasStep(steps, StepCredentialsUnreadable) {
			t.Errorf("dry run %v: a refused lookup should say skip_credentials and %s, got %v", dry, StepCredentialsUnreadable, steps)
		}
	}
}

func TestRegisterCluster_MissingLogin_IsNotUnreadable_LO108(t *testing.T) {
	missing := credsafe.MarkNotFound(errors.New("secret for cluster \"prod-eu\" not found"))
	for _, dry := range []bool{true, false} {
		steps := lo108Register(t, missing, dry)
		if !hasStep(steps, "skip_credentials") {
			t.Errorf("dry run %v: a missing login should say skip_credentials, got %v", dry, steps)
		}
		if hasStep(steps, StepCredentialsUnreadable) {
			t.Errorf("dry run %v: a missing login is not an unreadable one, got %v", dry, steps)
		}
	}
}

func TestStepCredentialsUnreadable_IsPinned_LO108(t *testing.T) {
	// A wire value the CLI reads (cmd/sharko/batch.go).
	if StepCredentialsUnreadable != "credentials_unreadable" {
		t.Errorf("StepCredentialsUnreadable = %q", StepCredentialsUnreadable)
	}
}
