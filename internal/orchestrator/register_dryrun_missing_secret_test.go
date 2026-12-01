package orchestrator

import (
	"context"
	"errors"
	"testing"

	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/models"
)

// CT-09: a dry run of add-cluster used to say success with no word that the
// secret it looked for is not in the secrets store. It now carries a plain
// warning that names the secret.

const wantMissingSecretWarning = `The secret "prod-eu" is not in your secrets store. Registering this cluster would still work, but the connection test will say the login is missing until that secret exists.`

func dryRunWarnings(t *testing.T, dry bool, secretPath string) (*RegisterClusterResult, []string) {
	t.Helper()
	missing := &mockCredProvider{err: credsafe.MarkNotFound(errors.New("secret for cluster \"prod-eu\" not found"))}
	orch := New(nil, missing, newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	result, err := orch.RegisterCluster(context.Background(), RegisterClusterRequest{
		Name:       "prod-eu",
		SecretPath: secretPath,
		Addons:     map[string]bool{"monitoring": true},
		DryRun:     dry,
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	return result, result.Warnings
}

func TestRegisterClusterDryRun_MissingSecretWarnsByName_CT09(t *testing.T) {
	result, warnings := dryRunWarnings(t, true, "")
	if result.Status != "success" {
		t.Fatalf("status = %q, want success (the register itself still works)", result.Status)
	}
	if len(warnings) != 1 || warnings[0] != wantMissingSecretWarning {
		t.Fatalf("warnings = %q, want exactly [%q]", warnings, wantMissingSecretWarning)
	}
	if got := DryRunMissingSecretWarning("prod-eu"); got != wantMissingSecretWarning {
		t.Errorf("DryRunMissingSecretWarning = %q", got)
	}
}

func TestRegisterClusterDryRun_MissingSecretNamesTheNamedPath_CT09(t *testing.T) {
	_, warnings := dryRunWarnings(t, true, "team/prod-eu-login")
	want := `The secret "team/prod-eu-login" is not in your secrets store. Registering this cluster would still work, but the connection test will say the login is missing until that secret exists.`
	if len(warnings) != 1 || warnings[0] != want {
		t.Fatalf("warnings = %q, want [%q]", warnings, want)
	}
}

// The real (not dry) register is unchanged: no new warning.
func TestRegisterCluster_RealRunMissingSecretAddsNoWarning_CT09(t *testing.T) {
	_, warnings := dryRunWarnings(t, false, "")
	if len(warnings) != 0 {
		t.Fatalf("the real register added warnings %q, want none", warnings)
	}
}

// CT-09 "only when missing": the warning says the secret is not there, so it
// must stay quiet whenever Sharko did not learn that for sure. Each case
// below is a dry run that still succeeds, with no warning at all.
func dryRunNoWarning(t *testing.T, orch *Orchestrator, managedBy string) {
	t.Helper()
	result, err := orch.RegisterCluster(context.Background(), RegisterClusterRequest{
		Name:                "prod-eu",
		Addons:              map[string]bool{"monitoring": true},
		DryRun:              true,
		ConnectionManagedBy: managedBy,
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if result.Status != "success" {
		t.Fatalf("status = %q, want success", result.Status)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("warnings = %q, want none", result.Warnings)
	}
}

// (a) The store could not be read (an error that is not "not found"): the
// secret may well be there, so Sharko must not say it is missing.
func TestRegisterClusterDryRun_UnreadableStoreAddsNoWarning_CT09(t *testing.T) {
	broken := &mockCredProvider{err: errors.New("secrets store refused the request")}
	orch := New(nil, broken, newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	dryRunNoWarning(t, orch, "")
}

// (b) No secrets store is set up: nothing was looked for, so nothing is missing.
func TestRegisterClusterDryRun_NoSecretsStoreAddsNoWarning_CT09(t *testing.T) {
	orch := New(nil, nil, newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	dryRunNoWarning(t, orch, "")
}

// (c) A self-managed cluster: Sharko never writes its connection, so a missing
// secret is not Sharko's concern even when the store says "not found".
func TestRegisterClusterDryRun_SelfManagedAddsNoWarning_CT09(t *testing.T) {
	missing := &mockCredProvider{err: credsafe.MarkNotFound(errors.New("secret for cluster \"prod-eu\" not found"))}
	orch := New(nil, missing, newMockArgocd(), newMockGitProvider(), defaultGitOps(), defaultPaths(), nil)
	dryRunNoWarning(t, orch, models.ConnectionManagedByUser)
}
