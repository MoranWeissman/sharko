package secrets

import (
	"context"
	stderrors "errors"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	k8stesting "k8s.io/client-go/testing"
	"testing"

	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// disabled_addon_cleanup_test.go — walk C3 finding 5: turning an addon off on
// a cluster must take away the values Secret Sharko itself delivered there.

const clusterReloaderOff = `
clusters:
  - name: prod-cluster
    labels:
      datadog: enabled
      reloader: disabled
`

const clusterReloaderAbsent = `
clusters:
  - name: prod-cluster
    labels:
      datadog: enabled
`

func cleanupReconciler(clusterYAML string, objs ...*fakeSecretObj) (*Reconciler, *fake.Clientset) {
	client := fake.NewSimpleClientset()
	for _, o := range objs {
		_, _ = client.CoreV1().Secrets(o.s.Namespace).Create(context.Background(), o.s, metav1.CreateOptions{})
	}
	gr := &mockGitReader{files: map[string][]byte{
		"configuration/addons-catalog.yaml":   []byte(catalogWithSecrets),
		"configuration/managed-clusters.yaml": []byte(clusterYAML),
	}}
	r := scanReconciler(gr, client)
	rememberNamespace(r, "prod-cluster", "reloader-ns")
	return r, client
}

func exists(t *testing.T, c *fake.Clientset, ns, name string) bool {
	t.Helper()
	_, err := c.CoreV1().Secrets(ns).Get(context.Background(), name, metav1.GetOptions{})
	if err == nil {
		return true
	}
	if errors.IsNotFound(err) {
		return false
	}
	t.Fatal(err)
	return false
}

func TestDisabledAddon_DeletesOnlyItsOwnLabelledSecret(t *testing.T) {
	unlabelled := labeledSecret("reloader-ns", "reloader-token", "reloader")
	unlabelled.Name = "same-name-no-label"
	unlabelled.Labels = nil
	r, c := cleanupReconciler(clusterReloaderOff,
		&fakeSecretObj{labeledSecret("reloader-ns", "reloader-token", "reloader")},
		&fakeSecretObj{unlabelled},
		&fakeSecretObj{labeledSecret("reloader-ns", "other-addon-secret", "redis")},
		&fakeSecretObj{labeledSecret("reloader-ns", "kubeconfig-like", "")},
	)
	planAndScan(t, r)

	if exists(t, c, "reloader-ns", "reloader-token") {
		t.Error("the secret of the disabled addon is still there")
	}
	for _, n := range []string{"same-name-no-label", "other-addon-secret", "kubeconfig-like"} {
		if !exists(t, c, "reloader-ns", n) {
			t.Errorf("%s was deleted but must be kept", n)
		}
	}
	// the other addon's secret is still reported for a human, not hidden
	if got := r.OrphanedSecrets(); len(got) != 1 || got[0].Name != "other-addon-secret" {
		t.Errorf("OrphanedSecrets() = %+v, want only other-addon-secret", got)
	}
}

func TestDisabledAddon_SameNameWithoutLabelIsKept(t *testing.T) {
	s := labeledSecret("reloader-ns", "reloader-token", "reloader")
	s.Labels = nil // somebody else's Secret with the same name
	r, c := cleanupReconciler(clusterReloaderOff, &fakeSecretObj{s})
	planAndScan(t, r)
	if !exists(t, c, "reloader-ns", "reloader-token") {
		t.Error("a Secret without the managed-by label was deleted")
	}
}

func TestDisabledAddon_AbsentFromClusterIsNotDeleted(t *testing.T) {
	r, c := cleanupReconciler(clusterReloaderAbsent,
		&fakeSecretObj{labeledSecret("reloader-ns", "reloader-token", "reloader")})
	planAndScan(t, r)
	if !exists(t, c, "reloader-ns", "reloader-token") {
		t.Error("deleted although nobody switched the addon off")
	}
	if len(r.OrphanedSecrets()) != 1 {
		t.Errorf("want it reported as a leftover, got %+v", r.OrphanedSecrets())
	}
}

func TestDisabledAddon_DeleteFailsThenConvergesOnNextPass(t *testing.T) {
	r, c := cleanupReconciler(clusterReloaderOff,
		&fakeSecretObj{labeledSecret("reloader-ns", "reloader-token", "reloader")})
	fail := true
	c.PrependReactor("delete", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		if fail {
			return true, nil, stderrors.New("api down")
		}
		return false, nil, nil
	})
	planAndScan(t, r)
	if !exists(t, c, "reloader-ns", "reloader-token") {
		t.Fatal("delete was supposed to fail on the first pass")
	}
	fail = false
	planAndScan(t, r)
	if exists(t, c, "reloader-ns", "reloader-token") {
		t.Error("a later pass did not remove it")
	}
}

type fakeSecretObj struct{ s *corev1.Secret }

// A half-read repo must never delete: with any problem in the plan, even an
// explicitly disabled addon's Secret stays.
func TestDisabledAddon_PlanWithProblemsDeletesNothing(t *testing.T) {
	r, c := cleanupReconciler(clusterReloaderOff,
		&fakeSecretObj{labeledSecret("reloader-ns", "reloader-token", "reloader")})
	plan, err := r.planPushes(context.Background(), r.gitReader())
	if err != nil {
		t.Fatal(err)
	}
	plan.problems = []string{"could not read a cluster file"}
	r.scanOrphans(context.Background(), plan, true)
	if !exists(t, c, "reloader-ns", "reloader-token") {
		t.Error("deleted although part of the repo could not be read")
	}
}

// Label changed between listing and deleting: the live check refuses.
func TestDisabledAddon_AnnotationNamesOtherAddonIsKept(t *testing.T) {
	r, c := cleanupReconciler(clusterReloaderOff,
		&fakeSecretObj{labeledSecret("reloader-ns", "reloader-token", "reloader")})
	c.PrependReactor("get", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		return true, labeledSecret("reloader-ns", "reloader-token", "redis"), nil
	})
	planAndScan(t, r)
	for _, a := range c.Actions() {
		if a.GetVerb() == "delete" {
			t.Error("deleted a Secret whose live annotation names another addon")
		}
	}
}

const clusterReloaderTrue = `
clusters:
  - name: prod-cluster
    labels:
      datadog: enabled
      reloader: "true"
`

const clusterReloaderFalse = `
clusters:
  - name: prod-cluster
    labels:
      datadog: enabled
      reloader: "false"
`

// Old "true" label = still running (the cluster reconciler turns it into
// "enabled"), so its Secret must stay.
func TestDisabledAddon_LegacyTrueLabelKeepsItsSecret(t *testing.T) {
	r, c := cleanupReconciler(clusterReloaderTrue,
		&fakeSecretObj{labeledSecret("reloader-ns", "reloader-token", "reloader")})
	planAndScan(t, r)
	if !exists(t, c, "reloader-ns", "reloader-token") {
		t.Error("an add-on labelled \"true\" (enabled) lost its Secret")
	}
}

func TestDisabledAddon_LegacyFalseLabelDeletes(t *testing.T) {
	r, c := cleanupReconciler(clusterReloaderFalse,
		&fakeSecretObj{labeledSecret("reloader-ns", "reloader-token", "reloader")})
	planAndScan(t, r)
	if exists(t, c, "reloader-ns", "reloader-token") {
		t.Error("an add-on labelled \"false\" kept its Secret")
	}
}

// CheckAll is read-only: it reports the leftover and deletes nothing.
func TestDisabledAddon_CheckAllDeletesNothing(t *testing.T) {
	r, c := cleanupReconciler(clusterReloaderOff,
		&fakeSecretObj{labeledSecret("reloader-ns", "reloader-token", "reloader")})
	if err := r.CheckAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !exists(t, c, "reloader-ns", "reloader-token") {
		t.Error("CheckAll deleted a Secret")
	}
	for _, a := range c.Actions() {
		if a.GetVerb() == "delete" {
			t.Errorf("CheckAll sent a delete: %v", a)
		}
	}
	if got := r.OrphanedSecrets(); len(got) != 1 {
		t.Errorf("want the Secret reported as a leftover, got %+v", got)
	}
}

func TestCleanUpSwitchedOffAddon_DeletesItsSecretOnly(t *testing.T) {
	r, c := cleanupReconciler(clusterReloaderOff,
		&fakeSecretObj{labeledSecret("reloader-ns", "reloader-token", "reloader")},
		&fakeSecretObj{labeledSecret("reloader-ns", "redis-secret", "redis")},
	)
	if err := r.CleanUpSwitchedOffAddon(context.Background(), "reloader"); err != nil {
		t.Fatal(err)
	}
	if exists(t, c, "reloader-ns", "reloader-token") {
		t.Error("the add-on's Secret is still there")
	}
	if !exists(t, c, "reloader-ns", "redis-secret") {
		t.Error("another add-on's Secret was deleted")
	}
}

func TestCleanUpSwitchedOffAddon_EnabledAddonKeepsSecret(t *testing.T) {
	r, c := cleanupReconciler(clusterReloaderTrue,
		&fakeSecretObj{labeledSecret("reloader-ns", "reloader-token", "reloader")})
	if err := r.CleanUpSwitchedOffAddon(context.Background(), "reloader"); err != nil {
		t.Fatal(err)
	}
	if !exists(t, c, "reloader-ns", "reloader-token") {
		t.Error("deleted the Secret of a running add-on")
	}
}

func TestCleanUpSwitchedOffAddon_UnreachableClusterDoesNotFail(t *testing.T) {
	r, c := cleanupReconciler(clusterReloaderOff,
		&fakeSecretObj{labeledSecret("reloader-ns", "reloader-token", "reloader")})
	r.remoteClientFn = func([]byte) (kubernetes.Interface, error) { return nil, stderrors.New("no route") }
	err := r.CleanUpSwitchedOffAddon(context.Background(), "reloader")
	if err == nil {
		t.Error("want an error to log")
	}
	if !exists(t, c, "reloader-ns", "reloader-token") {
		t.Error("Secret vanished although the cluster was not reached")
	}
}

// Two add-ons are off; cleaning up one must leave the other's Secret for the
// normal pass (the clean-up is for the add-on being removed only).
func TestCleanUpSwitchedOffAddon_LeavesOtherSwitchedOffAddonAlone(t *testing.T) {
	r, c := cleanupReconciler(`
clusters:
  - name: prod-cluster
    labels:
      datadog: enabled
      reloader: disabled
      redis: disabled
`,
		&fakeSecretObj{labeledSecret("reloader-ns", "reloader-token", "reloader")},
		&fakeSecretObj{labeledSecret("reloader-ns", "redis-secret", "redis")},
	)
	if err := r.CleanUpSwitchedOffAddon(context.Background(), "reloader"); err != nil {
		t.Fatal(err)
	}
	if exists(t, c, "reloader-ns", "reloader-token") || !exists(t, c, "reloader-ns", "redis-secret") {
		t.Error("clean-up must remove only the named add-on's Secret")
	}
}

// Add-ons "reloader" (off) and "datadog" (on) share the Secret datadog-secret
// in monitoring, whose note still names reloader. Removing reloader must keep
// it: datadog still asks for it.
func TestCleanUpSwitchedOffAddon_KeepsSecretAnotherAddonStillClaims(t *testing.T) {
	r, c := cleanupReconciler(clusterReloaderOff,
		&fakeSecretObj{labeledSecret("monitoring", "datadog-secret", "reloader")})
	if err := r.CleanUpSwitchedOffAddon(context.Background(), "reloader"); err != nil {
		t.Fatal(err)
	}
	if !exists(t, c, "monitoring", "datadog-secret") {
		t.Error("deleted a Secret an enabled add-on still claims")
	}
}
