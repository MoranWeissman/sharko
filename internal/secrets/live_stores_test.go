package secrets

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/MoranWeissman/sharko/internal/providers"
	"github.com/MoranWeissman/sharko/internal/remoteclient"
)

// countingCreds is a cluster-login store that counts which lookup keys it
// was asked for.
type countingCreds struct {
	mockCredProvider
	mu    sync.Mutex
	asked []string
}

func (c *countingCreds) GetCredentials(key string) (*providers.Kubeconfig, error) {
	c.mu.Lock()
	c.asked = append(c.asked, key)
	c.mu.Unlock()
	return &providers.Kubeconfig{Raw: []byte("fake-kubeconfig")}, nil
}

func (c *countingCreds) calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.asked)
}

// countingValues is an add-on secret store that answers every key with its
// own tag and counts calls.
type countingValues struct {
	tag   string
	mu    sync.Mutex
	count int
}

func (v *countingValues) GetSecretValue(_ context.Context, path string) ([]byte, error) {
	v.mu.Lock()
	v.count++
	v.mu.Unlock()
	return []byte(v.tag + ":" + path), nil
}

func (v *countingValues) calls() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.count
}

// liveStores is what the server would hand the job: a router and a setting
// that a test can swap at any time, the way a Settings save does.
type liveStores struct {
	mu     sync.Mutex
	router *providers.ClusterCredsRouter
	cfg    *providers.AddonSecretProviderConfig
}

func (l *liveStores) creds() *providers.ClusterCredsRouter {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.router
}

func (l *liveStores) values() *providers.AddonSecretProviderConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

func (l *liveStores) set(router *providers.ClusterCredsRouter, cfg *providers.AddonSecretProviderConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.router, l.cfg = router, cfg
}

// routerOver is a router whose ArgoCD-secret reader is a fake, so nothing in
// these tests can reach a real cluster.
func routerOver(backend providers.ClusterCredentialsProvider, argo providers.ClusterCredentialsProvider) *providers.ClusterCredsRouter {
	return &providers.ClusterCredsRouter{
		Backend: backend,
		ArgoCDReaderFn: func() (providers.ClusterCredentialsProvider, error) {
			if argo == nil {
				return nil, errors.New("argocd reader disabled in this test")
			}
			return argo, nil
		},
	}
}

// liveReconciler builds a job wired the way serve.go wires it: no stores of
// its own, only live lookups, and a fake store builder.
func liveReconciler(t *testing.T, gr GitReader, live *liveStores, stores map[string]providers.SecretProvider, client *fake.Clientset) (*Reconciler, *int) {
	t.Helper()
	r := newReconciler(gr, nil, nil, fakeRemoteClientFn(client))
	r.SetLiveProviders(live.creds, live.values)
	builds := 0
	r.SetValuesStoreBuilder(func(cfg providers.AddonSecretProviderConfig) (providers.SecretProvider, error) {
		builds++
		sp, ok := stores[cfg.Type]
		if !ok {
			return nil, errors.New("unknown store type " + cfg.Type)
		}
		return sp, nil
	})
	return r, &builds
}

func sourceAnnotation(t *testing.T, client *fake.Clientset) string {
	t.Helper()
	s, err := client.CoreV1().Secrets("monitoring").Get(context.Background(), "datadog-secret", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("secret not on the cluster: %v", err)
	}
	return s.Annotations[remoteclient.AnnotationSource]
}

// TestReconcilerUsesLiveStores: after a store is swapped (what a Settings
// save does), the very next pass asks the NEW store and never the old one —
// for the cluster-login store and for the add-on secret store — and the
// sharko.dev/source annotation names the new store.
//
// Break-test: in SetLiveProviders, read each function once and keep the
// result (what the job did before v4.2.1), and the "old store got no new
// calls" checks fail.
func TestReconcilerUsesLiveStores(t *testing.T) {
	credsA, credsB := &countingCreds{}, &countingCreds{}
	valuesA, valuesB := &countingValues{tag: "a"}, &countingValues{tag: "b"}
	live := &liveStores{}
	live.set(routerOver(credsA, nil), &providers.AddonSecretProviderConfig{Type: "aws-sm", Region: "eu-west-1"})
	client := fake.NewSimpleClientset()
	r, builds := liveReconciler(t, standardGitReader(catalogWithSecrets), live,
		map[string]providers.SecretProvider{"aws-sm": valuesA, "k8s-secrets": valuesB}, client)

	r.reconcile()
	if credsA.calls() == 0 || valuesA.calls() == 0 {
		t.Fatalf("first pass did not use store A (creds %d calls, values %d calls)", credsA.calls(), valuesA.calls())
	}
	if got := sourceAnnotation(t, client); got != "aws-sm" {
		t.Fatalf("sharko.dev/source = %q after a pass on aws-sm", got)
	}
	if r.GetStats().Created != 1 {
		t.Fatalf("first pass stats = %+v, want one secret created", r.GetStats())
	}

	// A second pass on the same setting does not build the store again.
	r.reconcile()
	if *builds != 1 {
		t.Fatalf("the add-on store was built %d times for one unchanged setting, want 1", *builds)
	}

	// Swap BOTH stores, as saving a new connection in Settings does.
	credsBefore, valuesBefore := credsA.calls(), valuesA.calls()
	live.set(routerOver(credsB, nil), &providers.AddonSecretProviderConfig{Type: "k8s-secrets", Namespace: "secrets"})
	r.Trigger() // the nudge a Settings save or webhook gives; the pass itself is run directly below
	r.reconcile()

	if credsB.calls() == 0 {
		t.Fatal("after the swap the pass did not ask the new cluster-login store")
	}
	if got := credsA.calls() - credsBefore; got != 0 {
		t.Fatalf("after the swap the OLD cluster-login store was still asked %d times", got)
	}
	if valuesB.calls() == 0 {
		t.Fatal("after the swap the pass did not read values from the new add-on store")
	}
	if got := valuesA.calls() - valuesBefore; got != 0 {
		t.Fatalf("after the swap the OLD add-on store was still asked %d times", got)
	}
	if *builds != 2 {
		t.Fatalf("the add-on store was built %d times, want 2 (once per setting)", *builds)
	}
	if got := sourceAnnotation(t, client); got != "k8s-secrets" {
		t.Fatalf("sharko.dev/source = %q after the swap, want k8s-secrets", got)
	}
	if r.GetStats().Updated != 1 {
		t.Fatalf("pass after the swap: stats = %+v, want the secret updated from the new store", r.GetStats())
	}
}

// TestReconcilerWithNoStoreSkipsCleanly: before any store is chosen (a fresh
// install), a pass asks nobody, records no error, and does not panic. Once a
// store is chosen, the next pass delivers.
func TestReconcilerWithNoStoreSkipsCleanly(t *testing.T) {
	creds := &countingCreds{}
	values := &countingValues{tag: "v"}
	live := &liveStores{}
	live.set(routerOver(nil, nil), nil) // in-cluster fresh install: no store yet
	client := fake.NewSimpleClientset()
	r, _ := liveReconciler(t, standardGitReader(catalogWithSecrets), live,
		map[string]providers.SecretProvider{"aws-sm": values}, client)

	r.reconcile()
	if creds.calls() != 0 || values.calls() != 0 {
		t.Fatalf("a pass with no store asked a store (creds %d, values %d)", creds.calls(), values.calls())
	}
	if msg := r.LastError(); msg != "" {
		t.Fatalf("a pass with no store recorded an error: %q", msg)
	}
	if !r.LastRunTime().IsZero() {
		t.Fatal("a skipped pass was recorded as a run")
	}
	if err := r.CheckAll(context.Background()); !errors.Is(err, ErrNoSecretsStore) {
		t.Fatalf("CheckAll with no store = %v, want ErrNoSecretsStore", err)
	}
	// An empty type is the same as no setting.
	live.set(routerOver(creds, nil), &providers.AddonSecretProviderConfig{Type: ""})
	r.reconcile()
	if values.calls() != 0 || r.LastError() != "" {
		t.Fatalf("a pass with an empty store type did something (values %d, error %q)", values.calls(), r.LastError())
	}

	// The store is chosen in Settings.
	live.set(routerOver(creds, nil), &providers.AddonSecretProviderConfig{Type: "aws-sm"})
	r.reconcile()
	if r.GetStats().Created != 1 {
		t.Fatalf("after a store was chosen: stats = %+v, want one secret created", r.GetStats())
	}
	if creds.calls() == 0 || values.calls() == 0 {
		t.Fatal("after a store was chosen the pass did not use it")
	}
}

// TestReconcilerStoreThatCannotOpenIsAFailure: a store that is chosen but
// cannot be opened is a real failure of the run, shown in plain words — not
// a quiet skip.
func TestReconcilerStoreThatCannotOpenIsAFailure(t *testing.T) {
	live := &liveStores{}
	live.set(routerOver(&countingCreds{}, nil), &providers.AddonSecretProviderConfig{Type: "argocd"})
	r, _ := liveReconciler(t, standardGitReader(catalogWithSecrets), live, map[string]providers.SecretProvider{}, fake.NewSimpleClientset())

	r.reconcile()
	const want = "Sharko couldn't open the secrets store chosen in Settings → Secrets Provider. Check that setting, then click Refresh."
	if got := r.LastError(); got != want {
		t.Fatalf("LastError = %q, want %q", got, want)
	}
}

const inlineClusterYAML = `
clusters:
  - name: prod-cluster
    credsSource: inline-kubeconfig
    labels:
      datadog: enabled
`

// TestReconcilerRoutesClusterLoginLikeTheAPI: a cluster registered with an
// inline kubeconfig keeps its login in the ArgoCD cluster Secret, not in the
// configured store. The job must read it from there, the same way the API
// does (ClusterCredsRouter). It used to ask the configured store for every
// cluster.
//
// Break-test: make clusterCredentials call r.credsRouter().Backend.GetCredentials
// directly and the configured store is asked instead of the ArgoCD reader.
func TestReconcilerRoutesClusterLoginLikeTheAPI(t *testing.T) {
	backend, argo := &countingCreds{}, &countingCreds{}
	live := &liveStores{}
	live.set(routerOver(backend, argo), &providers.AddonSecretProviderConfig{Type: "aws-sm"})
	gr := &mockGitReader{files: map[string][]byte{
		"configuration/addons-catalog.yaml":   []byte(catalogWithSecrets),
		"configuration/managed-clusters.yaml": []byte(inlineClusterYAML),
	}}
	r, _ := liveReconciler(t, gr, live, map[string]providers.SecretProvider{"aws-sm": &countingValues{tag: "v"}}, fake.NewSimpleClientset())

	r.reconcile()
	if r.GetStats().Created != 1 {
		t.Fatalf("stats = %+v, want one secret created (last error %q)", r.GetStats(), r.LastError())
	}
	if argo.calls() == 0 {
		t.Fatal("the inline-registered cluster's login was not read from the ArgoCD cluster Secret")
	}
	if backend.calls() != 0 {
		t.Fatalf("the configured store was asked %d times for an inline-registered cluster", backend.calls())
	}
	if !strings.Contains(strings.Join(argo.asked, ","), "prod-cluster") {
		t.Fatalf("ArgoCD reader asked for %v, want prod-cluster", argo.asked)
	}
}

// TestReconcilerBuiltWithFixedStoresStillWorks: a job built the old way, with
// fixed stores and no live lookups, behaves as before.
func TestReconcilerBuiltWithFixedStoresStillWorks(t *testing.T) {
	creds := &countingCreds{}
	values := &countingValues{tag: "fixed"}
	client := fake.NewSimpleClientset()
	r := newReconciler(standardGitReader(catalogWithSecrets), creds, values, fakeRemoteClientFn(client))
	r.SetSourceType("aws-sm")
	r.reconcile()
	if r.GetStats().Created != 1 || creds.calls() == 0 || values.calls() == 0 {
		t.Fatalf("fixed-store job did not deliver: stats %+v", r.GetStats())
	}
	if got := sourceAnnotation(t, client); got != "aws-sm" {
		t.Fatalf("sharko.dev/source = %q, want aws-sm", got)
	}
}

// TestFailureSentence_StoreStatesExact pins the two new sentences by their
// exact words.
func TestFailureSentence_StoreStatesExact(t *testing.T) {
	cases := map[string]string{
		ErrNoSecretsStore.Error(): "No secrets store is chosen yet. Choose one in Settings → Secrets Provider.",
		"could not open the secrets store: argocd provider is cluster-credentials-only; configure a separate secrets provider": "Sharko couldn't open the secrets store chosen in Settings → Secrets Provider. Check that setting, then click Refresh.",
	}
	for raw, want := range cases {
		if got := FailureSentence(raw); got != want {
			t.Errorf("FailureSentence(%q):\n got %q\nwant %q", raw, got, want)
		}
	}
}
