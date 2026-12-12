package orchestrator

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/catalog"
	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/providers"
)

// Gap walk C2, finding 1: the enable preview promised every declared secret
// was checked, the dry run always said "secrets_to_create": [], and a real
// enable opened its pull request with the secret's source missing — the
// addon came up Healthy with no Secret. These tests pin the honest version.

const pushGateSecretValue = "s3cr3t-VALUE-never-shown"

// pushGateStore is a fake secrets store. A path it does not hold answers
// the way the real stores do for a value that is not there: marked
// credsafe.IsNotFound. readErr, when set, is what every read answers
// instead (a store that is down or refuses Sharko).
type pushGateStore struct {
	values  map[string][]byte
	readErr error
}

func (s *pushGateStore) GetSecretValue(_ context.Context, path string) ([]byte, error) {
	if s.readErr != nil {
		return nil, s.readErr
	}
	v, ok := s.values[path]
	if !ok {
		return nil, credsafe.MarkNotFound(errors.New("not there: " + path))
	}
	return v, nil
}

// storeWith returns a PushSecretSourceFn over a fake store holding values.
func storeWith(values map[string][]byte) PushSecretSourceFn {
	return func() (SecretValueFetcher, error) {
		return &pushGateStore{values: values}, nil
	}
}

// pushGateOrch is an orchestrator with credentials for prod-eu, so the
// credentials gate passes and the source gate is what decides.
func pushGateOrch(t *testing.T, git *mockGitProvider) *Orchestrator {
	t.Helper()
	orch := newV4TestOrchestrator(t, git)
	creds := &mockCredProvider{creds: map[string]*providers.Kubeconfig{
		"prod-eu": {Raw: []byte("fake-kubeconfig")},
	}}
	orch.credProvider = creds
	orch.SetCredsRouter(providers.NewClusterCredsRouter(creds, providers.ClusterTestProviderConfig{}))
	return orch
}

// pushGateCatalog is datadog with one push secret, marked requiredFor.
func pushGateCatalog(t *testing.T, requiredFor string) []byte {
	t.Helper()
	body, err := config.SaveAddonCatalog(config.AddonCatalogSpec{
		Addons: map[string]config.AddonCatalogEntry{
			"datadog": {
				RepoURL: "https://helm.datadoghq.com", Chart: "datadog",
				Version: "3.50.0", Namespace: "monitoring",
				Secrets: []config.AddonSecretRequirement{{
					Name:        "datadog-keys",
					Description: "Sharko creates this Secret on every cluster running datadog.",
					RequiredFor: requiredFor,
					Push: &models.AddonSecretRef{
						SecretName: "datadog-keys",
						Namespace:  "monitoring",
						Keys: map[string]string{
							"api-key": "secrets/datadog/api-key",
							"app-key": "secrets/datadog/app-key",
						},
					},
				}},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveAddonCatalog: %v", err)
	}
	return body
}

func wantRefusal(t *testing.T, err error, git *mockGitProvider, want string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected the enable to be refused")
	}
	var verr *V4SemanticValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("expected *V4SemanticValidationError (a 422 listing the problem), got %T: %v", err, err)
	}
	if len(verr.Problems) != 1 || verr.Problems[0] != want {
		t.Errorf("problems = %q\nwant exactly [%q]", verr.Problems, want)
	}
	if strings.Contains(err.Error(), pushGateSecretValue) {
		t.Errorf("the refusal carries the secret's value: %v", err)
	}
	if len(git.branches) != 0 || len(git.prs) != 0 {
		t.Errorf("nothing may be written when the enable is refused: branches=%v prs=%d", git.branches, len(git.prs))
	}
}

// The exact sentences, pinned by text: a change to the wording has to be
// made here on purpose.
func TestPushSecretGate_Sentences(t *testing.T) {
	cases := map[string][2]string{
		"missing": {
			PushSecretSourceMissingMessage("datadog", "datadog-keys", "app-key", "secrets/datadog/app-key"),
			`datadog needs the Kubernetes Secret "datadog-keys" to install, but Sharko cannot read its "app-key" value from "secrets/datadog/app-key" in your secrets store. No pull request was opened. Add the value to your secrets store, or set required_for: runtime on this secret in catalog.yaml if datadog can start without it.`,
		},
		"unreadable": {
			PushSecretSourceUnreadableMessage("datadog", "datadog-keys", "api-key", "secrets/datadog/api-key"),
			`datadog needs the Kubernetes Secret "datadog-keys" to install, but Sharko could not read its "api-key" value from "secrets/datadog/api-key" in your secrets store. No pull request was opened. Check that the secrets store is up and that Sharko is allowed to read that path, then try again.`,
		},
		"no store": {
			PushSecretNoStoreMessage("datadog", "datadog-keys"),
			`datadog needs the Kubernetes Secret "datadog-keys" to install, but no secrets store is set up in Sharko, so Sharko cannot create it. No pull request was opened. Set up a secrets store in Settings, or set required_for: runtime on this secret in catalog.yaml if datadog can start without it.`,
		},
		"unreachable": {
			PushSecretStoreUnreachableMessage("datadog", "datadog-keys"),
			`datadog needs the Kubernetes Secret "datadog-keys" to install, but Sharko could not open your secrets store to check its value. No pull request was opened. Check the secrets store in Settings, then try again.`,
		},
		"line": {
			PushSecretToCreateLine("datadog-keys", "monitoring", "prod-eu"),
			`datadog-keys in namespace monitoring on cluster prod-eu`,
		},
	}
	for name, c := range cases {
		if c[0] != c[1] {
			t.Errorf("%s:\n got %q\nwant %q", name, c[0], c[1])
		}
	}
}

// The walk's case: the source is missing, so the enable is refused, the
// sentence names the Secret, the key and where Sharko looked, and no pull
// request opens. One key is present (its value must not leak), one is not.
func TestEnableAddonV4_RefusesWhenAnInstallSecretSourceIsMissing(t *testing.T) {
	git := newMockGitProvider()
	git.files[config.AddonCatalogPath] = pushGateCatalog(t, "install")
	orch := pushGateOrch(t, git)
	orch.SetPushSecretSource(storeWith(map[string][]byte{
		"secrets/datadog/api-key": []byte(pushGateSecretValue),
	}))

	_, err := orch.EnableAddonV4(context.Background(), EnableAddonV4Request{Cluster: "prod-eu", Addon: "datadog", Yes: true})
	wantRefusal(t, err, git, PushSecretSourceMissingMessage("datadog", "datadog-keys", "app-key", "secrets/datadog/app-key"))
}

// An unclassified secret is read as install (the strict default), so it is
// checked the same way.
func TestEnableAddonV4_UnclassifiedSecretIsCheckedLikeInstall(t *testing.T) {
	git := newMockGitProvider()
	git.files[config.AddonCatalogPath] = pushGateCatalog(t, "")
	orch := pushGateOrch(t, git)
	orch.SetPushSecretSource(storeWith(map[string][]byte{}))

	_, err := orch.EnableAddonV4(context.Background(), EnableAddonV4Request{Cluster: "prod-eu", Addon: "datadog", Yes: true})
	wantRefusal(t, err, git, PushSecretSourceMissingMessage("datadog", "datadog-keys", "api-key", "secrets/datadog/api-key"))
}

// The preview runs the same check, so it never promises a pull request the
// real enable would then refuse.
func TestEnableAddonV4_DryRunRefusesTooWhenTheSourceIsMissing(t *testing.T) {
	git := newMockGitProvider()
	git.files[config.AddonCatalogPath] = pushGateCatalog(t, "install")
	orch := pushGateOrch(t, git)
	orch.SetPushSecretSource(storeWith(map[string][]byte{}))

	_, err := orch.EnableAddonV4(context.Background(), EnableAddonV4Request{Cluster: "prod-eu", Addon: "datadog", DryRun: true})
	wantRefusal(t, err, git, PushSecretSourceMissingMessage("datadog", "datadog-keys", "api-key", "secrets/datadog/api-key"))
}

// No secrets store set up at all: Sharko could never create the Secret,
// so it says so instead of assuming.
func TestEnableAddonV4_RefusesWhenNoSecretsStoreIsSetUp(t *testing.T) {
	git := newMockGitProvider()
	git.files[config.AddonCatalogPath] = pushGateCatalog(t, "install")
	orch := pushGateOrch(t, git)
	orch.SetPushSecretSource(func() (SecretValueFetcher, error) { return nil, nil })

	_, err := orch.EnableAddonV4(context.Background(), EnableAddonV4Request{Cluster: "prod-eu", Addon: "datadog", Yes: true})
	wantRefusal(t, err, git, PushSecretNoStoreMessage("datadog", "datadog-keys"))
}

// A store that is set up but cannot be opened: the store's own words stay
// out of the answer.
func TestEnableAddonV4_RefusesWhenTheStoreCannotBeOpened(t *testing.T) {
	git := newMockGitProvider()
	git.files[config.AddonCatalogPath] = pushGateCatalog(t, "install")
	orch := pushGateOrch(t, git)
	orch.SetPushSecretSource(func() (SecretValueFetcher, error) {
		return nil, errors.New("backend said: arn:aws:iam::000000000000:role/x denied")
	})

	_, err := orch.EnableAddonV4(context.Background(), EnableAddonV4Request{Cluster: "prod-eu", Addon: "datadog", Yes: true})
	wantRefusal(t, err, git, PushSecretStoreUnreachableMessage("datadog", "datadog-keys"))
	if strings.Contains(err.Error(), "backend said") {
		t.Errorf("the store's own error text reached the answer: %v", err)
	}
}

// A read that fails for any other reason than "not there" (the store is
// down, or refuses Sharko) must not tell the user to add a value that may
// well be there, and the store's words stay out of the answer.
func TestEnableAddonV4_StoreReadFailureIsNotCalledMissing(t *testing.T) {
	git := newMockGitProvider()
	git.files[config.AddonCatalogPath] = pushGateCatalog(t, "install")
	orch := pushGateOrch(t, git)
	orch.SetPushSecretSource(func() (SecretValueFetcher, error) {
		return &pushGateStore{readErr: errors.New("AccessDeniedException: role sharko-reader may not read")}, nil
	})

	_, err := orch.EnableAddonV4(context.Background(), EnableAddonV4Request{Cluster: "prod-eu", Addon: "datadog", Yes: true})
	wantRefusal(t, err, git, PushSecretSourceUnreadableMessage("datadog", "datadog-keys", "api-key", "secrets/datadog/api-key"))
	if strings.Contains(err.Error(), "AccessDenied") || strings.Contains(err.Error(), "Add the value") {
		t.Errorf("wrong advice or store words in the answer: %v", err)
	}
}

// A runtime secret is not read and does not block — same as before.
func TestEnableAddonV4_RuntimeSecretIsNotChecked(t *testing.T) {
	git := newMockGitProvider()
	git.files[config.AddonCatalogPath] = pushGateCatalog(t, "runtime")
	orch := pushGateOrch(t, git)
	called := false
	orch.SetPushSecretSource(func() (SecretValueFetcher, error) { called = true; return nil, nil })

	result, err := orch.EnableAddonV4(context.Background(), EnableAddonV4Request{Cluster: "prod-eu", Addon: "datadog", Yes: true})
	if err != nil {
		t.Fatalf("a runtime secret must not block the enable: %v", err)
	}
	if result == nil || result.PRID == 0 {
		t.Errorf("expected a pull request, got %+v", result)
	}
	if called {
		t.Error("the secrets store was opened for a runtime-only secret")
	}
}

// With the value in the store, the dry run lists the Secret Sharko would
// create on the cluster — the name only.
func TestEnableAddonV4_DryRunListsTheSecretsItWouldCreate(t *testing.T) {
	git := newMockGitProvider()
	git.files[config.AddonCatalogPath] = pushGateCatalog(t, "install")
	orch := pushGateOrch(t, git)
	orch.SetPushSecretSource(storeWith(map[string][]byte{
		"secrets/datadog/api-key": []byte(pushGateSecretValue),
		"secrets/datadog/app-key": []byte(pushGateSecretValue),
	}))

	result, err := orch.EnableAddonV4(context.Background(), EnableAddonV4Request{Cluster: "prod-eu", Addon: "datadog", DryRun: true})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if result.DryRun == nil {
		t.Fatal("expected a dry-run result")
	}
	want := []string{"datadog-keys in namespace monitoring on cluster prod-eu"}
	if !reflect.DeepEqual(result.DryRun.SecretsToCreate, want) {
		t.Errorf("secrets_to_create = %q, want %q", result.DryRun.SecretsToCreate, want)
	}
	for _, f := range result.DryRun.FilesToWrite {
		if strings.Contains(f.Diff, pushGateSecretValue) {
			t.Errorf("the preview of %s carries the secret's value", f.Path)
		}
	}
	if len(git.branches) != 0 || len(git.prs) != 0 {
		t.Errorf("a dry run writes nothing: branches=%v prs=%d", git.branches, len(git.prs))
	}
}

// An addon with no secrets: [] in the dry run, and the store is never
// opened.
func TestEnableAddonV4_NoSecretsMeansEmptyListAndNoStoreRead(t *testing.T) {
	git := newMockGitProvider()
	body, err := config.SaveAddonCatalog(config.AddonCatalogSpec{Addons: map[string]config.AddonCatalogEntry{
		"datadog": {RepoURL: "https://helm.datadoghq.com", Chart: "datadog", Version: "3.50.0", Namespace: "monitoring"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	git.files[config.AddonCatalogPath] = body
	orch := pushGateOrch(t, git)
	called := false
	orch.SetPushSecretSource(func() (SecretValueFetcher, error) { called = true; return nil, nil })

	result, err := orch.EnableAddonV4(context.Background(), EnableAddonV4Request{Cluster: "prod-eu", Addon: "datadog", DryRun: true})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if result.DryRun.SecretsToCreate == nil || len(result.DryRun.SecretsToCreate) != 0 {
		t.Errorf("secrets_to_create = %#v, want an empty, non-nil list", result.DryRun.SecretsToCreate)
	}
	if called {
		t.Error("the secrets store was opened for an addon with no secrets")
	}
}

// v4PushSecretsToCreate lists every complete push block, runtime ones too
// (the reconciler delivers those as well), and skips plain notes.
func TestV4PushSecretsToCreate(t *testing.T) {
	addon := catalog.CatalogAddon{Name: "datadog", Secrets: []catalog.SecretRequirement{
		{Name: "note only"},
		{Name: "a", RequiredFor: "runtime", Push: &models.AddonSecretRef{SecretName: "a", Namespace: "ns", Keys: map[string]string{"k": "p"}}},
		{Name: "b", Push: &models.AddonSecretRef{SecretName: "b", Namespace: "ns"}},
	}}
	got := v4PushSecretsToCreate(addon, "c1")
	want := []string{"a in namespace ns on cluster c1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The add-and-enable combo runs the same check as a plain enable, and its
// dry run lists the same Secrets.
func TestAddToCatalog_ComboChecksTheSecretSourceToo(t *testing.T) {
	git := newMockGitProvider()
	git.files[config.AddonCatalogPath] = pushGateCatalog(t, "install")
	registerV4Cluster(t, git, "prod-eu")
	o := newTestOrchestratorForCatalog(t, git)
	creds := &mockCredProvider{creds: map[string]*providers.Kubeconfig{"prod-eu": {Raw: []byte("k")}}}
	o.credProvider = creds
	o.SetCredsRouter(providers.NewClusterCredsRouter(creds, providers.ClusterTestProviderConfig{}))
	o.SetPushSecretSource(storeWith(map[string][]byte{}))

	req := AddToCatalogRequest{
		Addons: []CatalogAddonInput{{
			Name: "datadog", RepoURL: "https://helm.datadoghq.com", Chart: "datadog", Version: "3.50.0",
		}},
		EnableOnCluster: "prod-eu",
		Yes:             true,
	}
	_, err := o.AddToCatalog(context.Background(), req)
	wantRefusal(t, err, git, PushSecretSourceMissingMessage("datadog", "datadog-keys", "api-key", "secrets/datadog/api-key"))

	o.SetPushSecretSource(storeWith(map[string][]byte{
		"secrets/datadog/api-key": []byte(pushGateSecretValue),
		"secrets/datadog/app-key": []byte(pushGateSecretValue),
	}))
	req.Yes = false
	req.DryRun = true
	result, err := o.AddToCatalog(context.Background(), req)
	if err != nil {
		t.Fatalf("combo dry run: %v", err)
	}
	if result.GitResult == nil || result.GitResult.DryRun == nil {
		t.Fatalf("expected a dry-run result, got %+v", result)
	}
	want := []string{"datadog-keys in namespace monitoring on cluster prod-eu"}
	if got := result.GitResult.DryRun.SecretsToCreate; !reflect.DeepEqual(got, want) {
		t.Errorf("secrets_to_create = %q, want %q", got, want)
	}
}
