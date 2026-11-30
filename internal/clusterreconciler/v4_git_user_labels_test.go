package clusterreconciler

import (
	"context"
	"slices"
	"testing"

	"k8s.io/client-go/kubernetes/fake"

	"github.com/MoranWeissman/sharko/internal/argosecrets"
	"github.com/MoranWeissman/sharko/internal/models"
)

// LO-95: on a v4 repo, a label a person puts in managed-clusters.yaml's
// labels block for a cluster (env: prod, team: payments — the kind of label
// an ArgoCD cluster generator picks clusters by) must reach that cluster's
// ArgoCD Secret on the normal tick, the same way the addon labels do. Before
// the fix it only reached the Secret when the Secret was first made, or when
// the opt-in self-heal setting was on: add the label later and the cluster
// sat OutOfSync forever with the label missing.

// managedClustersWithLabels is a v4 managed-clusters.yaml with one cluster
// that carries a labels block.
func managedClustersWithLabels(name string, labels map[string]string) []byte {
	body := "apiVersion: sharko.dev/v1\n" +
		"kind: ManagedClusters\n" +
		"metadata:\n" +
		"  name: managed-clusters\n" +
		"spec:\n" +
		"  clusters:\n" +
		"    - name: " + name + "\n"
	if len(labels) > 0 {
		body += "      labels:\n"
		for k, v := range labels {
			body += "        " + k + ": " + v + "\n"
		}
	}
	return []byte(body)
}

// TestV4GitUserLabel_AddedLaterReachesTheSecretWithSelfHealOff is the repro:
// the cluster already runs cert-manager (its addon label is in place), then
// somebody adds env: prod to the cluster's labels block in Git. Self-heal is
// off. The label must be on the Secret after the next tick.
func TestV4GitUserLabel_AddedLaterReachesTheSecretWithSelfHealOff(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	key := models.V4AddonLabelKey("cert-manager")
	gp := &fakeGit{files: map[string][]byte{
		V4ManagedClustersPath:          managedClustersWithLabels("spoke-eu", map[string]string{"env": "prod"}),
		"cluster-addons/spoke-eu.yaml": clusterAddonsYAML("spoke-eu", map[string]bool{"cert-manager": true}),
	}}
	client := fake.NewSimpleClientset()
	seedClusterSecret(t, client, "spoke-eu", map[string]string{key: models.LabelEnabled}, nil)

	r := newReconcilerForTest(t, gp, client, v4TestVault("spoke-eu"), &auditCollector{}, nil)
	selfHealAsked := 0
	r.deps.SelfHealFn = countingSelfHeal(&selfHealAsked)

	r.pollOnce(ctx)

	secret := getSecret(t, client, "spoke-eu")
	if got := secret.Labels["env"]; got != "prod" {
		t.Errorf("the label set in Git did not reach the cluster Secret — env = %q, want %q (labels: %v)", got, "prod", secret.Labels)
	}
	if got := secret.Labels[key]; got != models.LabelEnabled {
		t.Errorf("the addon label was lost: %v", secret.Labels)
	}
	if !IsManagedBySharko(secret) {
		t.Errorf("the write dropped Sharko's ownership label: %v", secret.Labels)
	}
	if selfHealAsked != 0 {
		t.Errorf("a label set in Git waited on the opt-in self-heal setting (%d asks)", selfHealAsked)
	}
	if rec, ok := r.LastReconcile("spoke-eu"); ok && rec.LabelDrift != nil {
		t.Errorf("the cluster still shows drift after the label was put on: %+v", rec.LabelDrift)
	}
}

// TestV4GitUserLabel_ChangedValueReachesTheSecret: a value changed in Git
// (env: staging -> env: prod) is put on the Secret on the next tick too.
func TestV4GitUserLabel_ChangedValueReachesTheSecret(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	gp := &fakeGit{files: map[string][]byte{
		V4ManagedClustersPath:          managedClustersWithLabels("spoke-eu", map[string]string{"env": "prod"}),
		"cluster-addons/spoke-eu.yaml": clusterAddonsYAML("spoke-eu", map[string]bool{}),
	}}
	client := fake.NewSimpleClientset()
	seedClusterSecret(t, client, "spoke-eu", map[string]string{"env": "staging"}, nil)

	r := newReconcilerForTest(t, gp, client, v4TestVault("spoke-eu"), &auditCollector{}, nil)
	r.deps.SelfHealFn = countingSelfHeal(new(int))
	r.pollOnce(ctx)

	if got := getSecret(t, client, "spoke-eu").Labels["env"]; got != "prod" {
		t.Errorf("a label value changed in Git was not put on the Secret — env = %q, want %q", got, "prod")
	}
}

// CLUSTERS-2 / PRE-CL-5: Git is the truth for the plain labels on a
// connection Secret Sharko manages. A plain label somebody put on the Secret
// by hand, which Git does not name, shows as a difference, and it is taken
// off the next time Sharko writes this cluster's labels — with self-heal
// off too. That holds on both write paths: a Git label change and an addon
// change. Only labels kept from a take over stay. The tests below pin that
// rule, so the docs and the code cannot say different things again.

// TestV4GitUserLabel_HandLabelAloneShowsAsADifferenceUntilAWrite: with no
// write to do (Git's labels and addons already match), a hand-set label is
// not taken off on its own — but it shows in the cluster's differences.
func TestV4GitUserLabel_HandLabelAloneShowsAsADifferenceUntilAWrite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	gp := &fakeGit{files: map[string][]byte{
		V4ManagedClustersPath:          managedClustersWithLabels("spoke-eu", nil),
		"cluster-addons/spoke-eu.yaml": clusterAddonsYAML("spoke-eu", map[string]bool{}),
	}}
	client := fake.NewSimpleClientset()
	seedClusterSecret(t, client, "spoke-eu", map[string]string{"owner": "someone"}, nil)

	r := newReconcilerForTest(t, gp, client, v4TestVault("spoke-eu"), &auditCollector{}, nil)
	r.deps.SelfHealFn = countingSelfHeal(new(int))
	r.pollOnce(ctx)

	if got := getSecret(t, client, "spoke-eu").Labels["owner"]; got != "someone" {
		t.Errorf("a hand-set label was taken off with no label write to do: owner = %q", got)
	}
	rec, ok := r.LastReconcile("spoke-eu")
	if !ok || rec.LabelDrift == nil || !slices.Contains(rec.LabelDrift.Removed, "owner") {
		t.Errorf("a hand-set label Git does not name did not show as a difference: %+v", rec.LabelDrift)
	}
}

// TestV4GitUserLabel_GitLabelWriteTakesOffAHandLabel_CLUSTERS2 is the Git
// label path: Git has env: prod, the Secret has owner: someone and no env.
// Self-heal is off. The write that puts env on also takes owner off.
func TestV4GitUserLabel_GitLabelWriteTakesOffAHandLabel_CLUSTERS2(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	key := models.V4AddonLabelKey("cert-manager")
	gp := &fakeGit{files: map[string][]byte{
		V4ManagedClustersPath:          managedClustersWithLabels("spoke-eu", map[string]string{"env": "prod"}),
		"cluster-addons/spoke-eu.yaml": clusterAddonsYAML("spoke-eu", map[string]bool{"cert-manager": true}),
	}}
	client := fake.NewSimpleClientset()
	seedClusterSecret(t, client, "spoke-eu", map[string]string{key: models.LabelEnabled, "owner": "someone"}, nil)

	r := newReconcilerForTest(t, gp, client, v4TestVault("spoke-eu"), &auditCollector{}, nil)
	selfHealAsked := 0
	r.deps.SelfHealFn = countingSelfHeal(&selfHealAsked)
	r.pollOnce(ctx)

	secret := getSecret(t, client, "spoke-eu")
	if got := secret.Labels["env"]; got != "prod" {
		t.Errorf("the label set in Git did not reach the Secret — env = %q (labels: %v)", got, secret.Labels)
	}
	if got, there := secret.Labels["owner"]; there {
		t.Errorf("a hand-set label Git does not name stayed after a Git label write — owner = %q; Git is the truth for plain labels", got)
	}
	if got := secret.Labels[key]; got != models.LabelEnabled {
		t.Errorf("the addon label was lost: %v", secret.Labels)
	}
	if selfHealAsked != 0 {
		t.Errorf("the Git label write waited on the opt-in self-heal setting (%d asks)", selfHealAsked)
	}
}

// TestV4AddonChange_TakesOffAHandLabel_PRECL5 is the addon path: Git has
// env: prod and turns cert-manager on; the Secret has env: prod and
// owner: someone and no addon label yet. Self-heal is off. The addon write
// puts cert-manager on and takes owner off — the same rule as the Git label
// path.
func TestV4AddonChange_TakesOffAHandLabel_PRECL5(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	key := models.V4AddonLabelKey("cert-manager")
	gp := &fakeGit{files: map[string][]byte{
		V4ManagedClustersPath:          managedClustersWithLabels("spoke-eu", map[string]string{"env": "prod"}),
		"cluster-addons/spoke-eu.yaml": clusterAddonsYAML("spoke-eu", map[string]bool{"cert-manager": true}),
	}}
	client := fake.NewSimpleClientset()
	seedClusterSecret(t, client, "spoke-eu", map[string]string{"env": "prod", "owner": "someone"}, nil)

	r := newReconcilerForTest(t, gp, client, v4TestVault("spoke-eu"), &auditCollector{}, nil)
	selfHealAsked := 0
	r.deps.SelfHealFn = countingSelfHeal(&selfHealAsked)
	r.pollOnce(ctx)

	secret := getSecret(t, client, "spoke-eu")
	if got := secret.Labels[key]; got != models.LabelEnabled {
		t.Errorf("the addon turned on in Git did not reach the Secret: %v", secret.Labels)
	}
	if got, there := secret.Labels["owner"]; there {
		t.Errorf("a hand-set label Git does not name stayed after an addon write — owner = %q; both write paths must keep the same rule", got)
	}
	if got := secret.Labels["env"]; got != "prod" {
		t.Errorf("the label set in Git was lost by the addon write — env = %q", got)
	}
	if selfHealAsked != 0 {
		t.Errorf("the addon write waited on the opt-in self-heal setting (%d asks)", selfHealAsked)
	}
}

// TestV4LabelWrites_KeepALabelKeptFromATakeOver: a label kept from a take
// over (recorded on the Secret) is not in Git, and it still stays, on both
// write paths. A plain hand label next to it is taken off.
func TestV4LabelWrites_KeepALabelKeptFromATakeOver(t *testing.T) {
	t.Parallel()
	key := models.V4AddonLabelKey("cert-manager")
	kept := map[string]string{argosecrets.AnnotationTakeoverPreservedLabels: "legacy-team"}
	cases := []struct {
		name   string
		secret map[string]string
	}{
		// Git label path: env is missing on the Secret, the addon label is there.
		{"Git label write", map[string]string{key: models.LabelEnabled, "legacy-team": "core", "owner": "someone"}},
		// Addon path: env is there, the addon label is missing.
		{"addon write", map[string]string{"env": "prod", "legacy-team": "core", "owner": "someone"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gp := &fakeGit{files: map[string][]byte{
				V4ManagedClustersPath:          managedClustersWithLabels("spoke-eu", map[string]string{"env": "prod"}),
				"cluster-addons/spoke-eu.yaml": clusterAddonsYAML("spoke-eu", map[string]bool{"cert-manager": true}),
			}}
			client := fake.NewSimpleClientset()
			seedClusterSecret(t, client, "spoke-eu", tc.secret, kept)

			r := newReconcilerForTest(t, gp, client, v4TestVault("spoke-eu"), &auditCollector{}, nil)
			r.deps.SelfHealFn = countingSelfHeal(new(int))
			r.pollOnce(context.Background())

			secret := getSecret(t, client, "spoke-eu")
			if got := secret.Labels["legacy-team"]; got != "core" {
				t.Errorf("a label kept from a take over was taken off — legacy-team = %q (labels: %v)", got, secret.Labels)
			}
			if _, there := secret.Labels["owner"]; there {
				t.Errorf("the write did not run, or kept a hand label: %v", secret.Labels)
			}
			if secret.Labels["env"] != "prod" || secret.Labels[key] != models.LabelEnabled {
				t.Errorf("the write did not put Git's labels on: %v", secret.Labels)
			}
		})
	}
}

// TestDriftTouchesGitLabels_Boundary pins which drift asks for a write: only
// a plain key Git's labels block names, missing or changed. A "/"-qualified
// key from Git, an addon key, and a key Git does not name never do.
func TestDriftTouchesGitLabels_Boundary(t *testing.T) {
	t.Parallel()
	git := models.ClusterLabels{"env": "prod", "example.com/team": "payments"}
	cases := []struct {
		name  string
		drift *LabelDrift
		want  bool
	}{
		{"nil drift", nil, false},
		{"plain Git key missing", &LabelDrift{Added: []string{"env"}}, true},
		{"plain Git key changed", &LabelDrift{Changed: []string{"env"}}, true},
		{"plain Git key only on the Secret", &LabelDrift{Removed: []string{"env"}}, false},
		{"qualified Git key", &LabelDrift{Added: []string{"example.com/team"}}, false},
		{"key Git does not name", &LabelDrift{Added: []string{"owner"}}, false},
		{"addon key", &LabelDrift{Added: []string{models.V4AddonLabelKey("cert-manager")}}, false},
	}
	for _, tc := range cases {
		if got := driftTouchesGitLabels(tc.drift, git); got != tc.want {
			t.Errorf("%s: driftTouchesGitLabels = %v, want %v", tc.name, got, tc.want)
		}
	}
	if driftTouchesGitLabels(&LabelDrift{Added: []string{"env"}}, nil) {
		t.Error("a cluster with no labels block in Git asked for a write")
	}
}
