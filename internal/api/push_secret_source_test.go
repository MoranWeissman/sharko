package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/providers"
)

type fakeAddonSecretStore struct{}

func (fakeAddonSecretStore) GetSecretValue(context.Context, string) ([]byte, error) {
	return []byte("v"), nil
}

// pushSecretSource feeds the addon-enable gate (gap walk C2, finding 1).
// No store set up must read as (nil, nil) — "no store" — so the gate says
// that, instead of an error or a pretend reader.
func TestPushSecretSource(t *testing.T) {
	orig := newAddonSecretProvider
	t.Cleanup(func() { newAddonSecretProvider = orig })

	srv := newTestServer()

	// Nothing published.
	if r, err := srv.pushSecretSource()(); r != nil || err != nil {
		t.Errorf("no config: got (%v, %v), want (nil, nil)", r, err)
	}

	// A config with no type is "no store" too.
	srv.publishProviders(nil, &providers.AddonSecretProviderConfig{}, nil)
	if r, err := srv.pushSecretSource()(); r != nil || err != nil {
		t.Errorf("empty type: got (%v, %v), want (nil, nil)", r, err)
	}

	// A set-up store is opened through the same factory the reconciler uses.
	srv.publishProviders(nil, &providers.AddonSecretProviderConfig{Type: "k8s-secrets", Namespace: "sharko"}, nil)
	var gotCfg providers.AddonSecretProviderConfig
	newAddonSecretProvider = func(cfg providers.AddonSecretProviderConfig) (providers.SecretProvider, error) {
		gotCfg = cfg
		return fakeAddonSecretStore{}, nil
	}
	if r, err := srv.pushSecretSource()(); r == nil || err != nil {
		t.Errorf("set-up store: got (%v, %v), want a reader", r, err)
	}
	if gotCfg.Type != "k8s-secrets" || gotCfg.Namespace != "sharko" {
		t.Errorf("factory got %+v, want the published config", gotCfg)
	}

	// A store that cannot be opened returns the error (the gate turns it
	// into its own sentence).
	newAddonSecretProvider = func(providers.AddonSecretProviderConfig) (providers.SecretProvider, error) {
		return nil, errors.New("boom")
	}
	if r, err := srv.pushSecretSource()(); r != nil || err == nil {
		t.Errorf("broken store: got (%v, %v), want (nil, error)", r, err)
	}
}

type mapAddonSecretStore map[string]string

func (m mapAddonSecretStore) GetSecretValue(_ context.Context, path string) ([]byte, error) {
	v, ok := m[path]
	if !ok {
		// Same as the real stores: a value that is not there is marked.
		return nil, credsafe.MarkNotFound(errors.New("not found: " + path))
	}
	return []byte(v), nil
}

// The handler wires the store into the enable gate: a missing source comes
// back as a 422 naming the Secret (on the preview too), and with the value
// in the store the preview lists the Secret Sharko would create.
func TestEnableAddonV4Handler_ChecksTheSecretSource(t *testing.T) {
	orig := newAddonSecretProvider
	t.Cleanup(func() { newAddonSecretProvider = orig })

	srv, git := newUpgradeWalkServer(t)
	catalogBody, err := config.SaveAddonCatalog(config.AddonCatalogSpec{
		Addons: map[string]config.AddonCatalogEntry{
			"podinfo": {
				RepoURL: walkPodinfoRepo, Chart: "podinfo", Version: "6.7.1", Namespace: "podinfo",
				Secrets: []config.AddonSecretRequirement{{
					Name: "podinfo-token", Description: "token", RequiredFor: "install",
					Push: &models.AddonSecretRef{SecretName: "podinfo-token", Namespace: "podinfo",
						Keys: map[string]string{"token": "src/token"}},
				}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	git.files[config.AddonCatalogPath] = catalogBody
	srv.publishProviders(reconcileFakeVault{}, &providers.AddonSecretProviderConfig{Type: "k8s-secrets", Namespace: "sharko"}, nil)

	store := mapAddonSecretStore{}
	newAddonSecretProvider = func(providers.AddonSecretProviderConfig) (providers.SecretProvider, error) {
		return store, nil
	}
	post := func() *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]interface{}{"dry_run": true})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/v4/clusters/spoke-2/addons/podinfo", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		withRole(req, "admin")
		w := httptest.NewRecorder()
		NewRouter(srv, nil).ServeHTTP(w, req)
		return w
	}

	w := post()
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing source: status = %d, want 422: %s", w.Code, w.Body.String())
	}
	var refused struct {
		Problems []string `json:"problems"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &refused); err != nil {
		t.Fatal(err)
	}
	want := orchestrator.PushSecretSourceMissingMessage("podinfo", "podinfo-token", "token", "src/token")
	if len(refused.Problems) != 1 || refused.Problems[0] != want {
		t.Errorf("problems = %q, want [%q]", refused.Problems, want)
	}
	if strings.Contains(w.Body.String(), "not found:") {
		t.Errorf("the store's own words reached the answer: %s", w.Body.String())
	}

	store["src/token"] = "s3cr3t-never-shown"
	w = post()
	if w.Code != http.StatusOK {
		t.Fatalf("value in store: status = %d, want 200: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "s3cr3t-never-shown") {
		t.Errorf("the preview carries the secret's value: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"secrets_to_create":["podinfo-token in namespace podinfo on cluster spoke-2"]`) {
		t.Errorf("the preview does not list the Secret: %s", w.Body.String())
	}
}
