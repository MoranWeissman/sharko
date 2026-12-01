package orchestrator

import (
	"context"
	"errors"
	"testing"

	"github.com/MoranWeissman/sharko/internal/credsafe"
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
