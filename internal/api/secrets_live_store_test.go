package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MoranWeissman/sharko/internal/providers"
	"github.com/MoranWeissman/sharko/internal/secrets"
)

// emptyRepo is a Git connection whose files all fail to read. Enough to get
// the delivery job past its "is Git connected?" check without a real repo.
type emptyRepo struct{}

func (emptyRepo) GetFileContent(context.Context, string, string) ([]byte, error) {
	return nil, errors.New("no such file in this test repo")
}

type nopValues struct{}

func (nopValues) GetSecretValue(context.Context, string) ([]byte, error) { return []byte("v"), nil }

// TestSecretActionsWorkAfterAStoreIsChosenInSettings (RC-420, finding 2):
// on a fresh in-cluster install the delivery job is built with no store,
// wired to the server's live stores the way serve.go wires it. Secret
// actions answer at once (no 503), and a store published afterwards — what
// a Settings save does — reaches the job with no restart.
//
// Break-test: wire the job with SetLiveProviders(nil, nil) (the job keeps
// the empty store it was built with) and the "after Settings" check still
// answers "no secrets store is chosen yet".
func TestSecretActionsWorkAfterAStoreIsChosenInSettings(t *testing.T) {
	srv := newTestServer()
	job := secrets.NewReconciler(nil, nil,
		func() secrets.GitReader { return emptyRepo{} },
		nil, nil, "main", "configuration/managed-clusters.yaml", time.Minute)
	job.SetLiveProviders(srv.ClusterCredsRouter, srv.AddonSecretProviderConfig)
	builds := 0
	job.SetValuesStoreBuilder(func(providers.AddonSecretProviderConfig) (providers.SecretProvider, error) {
		builds++
		return nopValues{}, nil
	})
	srv.SetSecretReconciler(job)
	router := NewRouter(srv, nil)

	for _, path := range []string{"/api/v1/secrets/reconcile", "/api/v1/secrets/check"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, nil))
		if w.Code != http.StatusAccepted {
			t.Fatalf("POST %s before any store is chosen = %d %s, want 202", path, w.Code, w.Body.String())
		}
	}
	if err := job.CheckAll(context.Background()); !errors.Is(err, secrets.ErrNoSecretsStore) {
		t.Fatalf("before Settings: CheckAll = %v, want ErrNoSecretsStore", err)
	}

	// Settings → Secrets Provider is saved.
	installCredProvider(srv, nil, &providers.AddonSecretProviderConfig{Type: "k8s-secrets", Namespace: "sharko-secrets"}, nil)

	err := job.CheckAll(context.Background())
	if errors.Is(err, secrets.ErrNoSecretsStore) {
		t.Fatal("after a store was chosen in Settings the job still says no store is chosen — it did not read the live setting")
	}
	if builds != 1 {
		t.Fatalf("store built %d times after Settings, want 1", builds)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/secrets/reconcile", nil))
	if w.Code != http.StatusAccepted {
		t.Fatalf("POST /secrets/reconcile after Settings = %d, want 202", w.Code)
	}
}
