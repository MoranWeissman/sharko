package orchestrator

import (
	"context"
	"errors"
	"testing"

	"github.com/MoranWeissman/sharko/internal/credsafe"
)

// LO-108, the case with no secrets store set up: Sharko did not look for the
// cluster's login at all, yet the register step said the same thing as for a
// login that was looked for and is not there ("skip_credentials"), so
// `sharko add-clusters` printed "no login found". The server now adds the
// step "credentials_no_store" for it. The cluster is still registered with
// no connection, exactly as before, so "skip_credentials" stays.

func lo108RegisterNoStore(t *testing.T, req RegisterClusterRequest) []string {
	t.Helper()
	orch := New(nil, nil, newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	result, err := orch.RegisterCluster(context.Background(), req)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	return result.CompletedSteps
}

func TestRegisterCluster_NoSecretsStore_SaysNoStore_LO108(t *testing.T) {
	for _, dry := range []bool{true, false} {
		steps := lo108RegisterNoStore(t, RegisterClusterRequest{
			Name:   "prod-eu",
			Addons: map[string]bool{"monitoring": true},
			DryRun: dry,
		})
		if !hasStep(steps, "skip_credentials") || !hasStep(steps, StepCredentialsNoStore) {
			t.Errorf("dry run %v: with no secrets store the steps should say skip_credentials and %s, got %v", dry, StepCredentialsNoStore, steps)
		}
		if hasStep(steps, StepCredentialsUnreadable) {
			t.Errorf("dry run %v: nothing was read, so nothing was unreadable, got %v", dry, steps)
		}
	}
}

// A pasted login with nothing pasted is not about the secrets store: the
// store is never asked on that path, set up or not.
func TestRegisterCluster_EmptyPastedLogin_IsNotNoStore_LO108(t *testing.T) {
	steps := lo108RegisterNoStore(t, RegisterClusterRequest{
		Name:     "prod-eu",
		Provider: "kubeconfig",
		Addons:   map[string]bool{"monitoring": true},
		DryRun:   true,
	})
	if hasStep(steps, StepCredentialsNoStore) {
		t.Errorf("an empty pasted login is not a missing secrets store, got %v", steps)
	}
}

// With a secrets store set up, a login that is not there or that the store
// refused is never called "no secrets store".
func TestRegisterCluster_WithAStore_IsNotNoStore_LO108(t *testing.T) {
	for name, lookupErr := range map[string]error{
		"missing": credsafe.MarkNotFound(errors.New("secret for cluster \"prod-eu\" not found")),
		"refused": credsafe.Mark(errors.New("AccessDeniedException: not authorized")),
	} {
		for _, dry := range []bool{true, false} {
			if steps := lo108Register(t, lookupErr, dry); hasStep(steps, StepCredentialsNoStore) {
				t.Errorf("%s, dry run %v: a store is set up, got %v", name, dry, steps)
			}
		}
	}
}

func TestStepCredentialsNoStore_IsPinned_LO108(t *testing.T) {
	// A wire value the CLI reads (cmd/sharko/batch.go).
	if StepCredentialsNoStore != "credentials_no_store" {
		t.Errorf("StepCredentialsNoStore = %q", StepCredentialsNoStore)
	}
}
