package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/providers"
)

// I2: the Settings page has one item named "Connection" (Git and ArgoCD) and
// one named "Secrets Provider" (where the secrets backend is chosen). Server
// sentences used to send people to "Settings → Connections" or
// "Settings -> Connections", a name the page never had, and some sent them
// there to choose a secrets backend, which lives under Secrets Provider.
// These tests pin each new sentence exactly and ban the old names.

func TestDoctorFixes_NameTheRealSettingsItem_I2(t *testing.T) {
	srv := newDoctorTestServer(t)

	check, _ := srv.doctorCheckCredentials(context.Background(), "prod-eu")
	const wantCredFix = "Choose a secrets backend (ArgoCD, AWS Secrets Manager or Kubernetes Secrets) in Settings → Secrets Provider."
	if check.Fix != wantCredFix {
		t.Errorf("credentials Fix = %q, want exactly %q", check.Fix, wantCredFix)
	}

	const wantArgoDefault = "Re-check this cluster's connection on the Cluster connections page."
	if got := doctorFixForArgoCDError(&providers.ArgoCDProviderError{Code: "some-new-code"}); got != wantArgoDefault {
		t.Errorf("ArgoCD-error default Fix = %q, want exactly %q", got, wantArgoDefault)
	}

	addon := srv.doctorCheckAddonSecretPaths(context.Background(), "prod-eu")
	const wantNoGitFix = "Connect a Git repository in Settings → Connection, then run the doctor again."
	if addon.Fix != wantNoGitFix {
		t.Errorf("no-Git Fix = %q, want exactly %q", addon.Fix, wantNoGitFix)
	}
}

func TestBoundaryHints_NameSettingsConnection_I2(t *testing.T) {
	w := httptest.NewRecorder()
	writeMissingProviderError(w)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	const wantHint = `"hint":"choose a secrets backend in Settings → Secrets Provider (UI), or POST /api/v1/connections/ with provider config (API)"`
	if !strings.Contains(w.Body.String(), wantHint) {
		t.Errorf("missing-provider body = %s, want it to carry exactly %s", w.Body.String(), wantHint)
	}
}

// The doctor sentences below are only reached with a live addon-secret
// backend or ArgoCD client, so they are pinned in the source the binary is
// built from, and the old names are banned in every shipped Go file.
func TestShippedGoSentences_UseTheSettingsNames_I2(t *testing.T) {
	src, err := os.ReadFile("clusters_doctor.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"Choose a backend for addon secrets (AWS Secrets Manager or Kubernetes Secrets) in Settings → Secrets Provider."`,
		`"Check the addon secrets backend in Settings → Secrets Provider."`,
		`"Configure an ArgoCD connection in Settings → Connection, then run the doctor again."`,
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("clusters_doctor.go no longer carries %s", want)
		}
	}

	banned := []string{"Settings → Connections", "Settings -> Connections", "Settings -> Connection\"", "Settings, under ", "Vault / AWS Secrets Manager", "file-store)"}
	for _, root := range []string{".", "../orchestrator", "../notifications", "../../cmd/sharko"} {
		files, err := filepath.Glob(filepath.Join(root, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			t.Fatalf("no Go files under %s: the scan would pass on nothing", root)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, old := range banned {
				if strings.Contains(string(b), old) {
					t.Errorf("%s still says %q; the Settings items are \"Connection\" and \"Secrets Provider\"", f, old)
				}
			}
		}
	}
}
