package clusterreconciler

import (
	"context"
	"testing"

	"k8s.io/client-go/kubernetes/fake"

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

// TestV4GitUserLabel_HandLabelNotInGitIsLeftAlone: a plain label somebody
// put on the Secret by hand, which Git does not name, is NOT removed by this
// path with self-heal off — keeping Git's labels must not turn into
// stripping everybody else's.
func TestV4GitUserLabel_HandLabelNotInGitIsLeftAlone(t *testing.T) {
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
		t.Errorf("a hand-set label Git does not name was removed with self-heal off: owner = %q", got)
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
