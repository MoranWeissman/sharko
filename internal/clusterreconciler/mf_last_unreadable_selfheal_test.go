package clusterreconciler

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/MoranWeissman/sharko/internal/models"
)

// MF-LAST 1. On a v4 repo, when Sharko could not read
// cluster-addons/<name>.yaml this tick, it does not know which addons should
// be on. The old code wrote a warning that it was "leaving this cluster's
// addon labels alone" and then went on to the opt-in self-heal anyway, with
// a wanted set that named no addons. With managed_cluster_self_heal on, that
// took every addons.sharko.dev/ label off the ArgoCD cluster Secret, so a
// Git hiccup or a YAML typo removed the cluster's addons.
//
// The rule these tests hold: when the assignment file cannot be read, Sharko
// writes nothing to that cluster's labels on that tick — whatever the
// self-heal setting says — and records the tick as skipped with the fixed
// sentence a person reads.

// selfHealSetting returns a SelfHealFn that always answers on.
func selfHealSetting(on bool) func(context.Context) bool {
	return func(context.Context) bool { return on }
}

// secretWrites counts the update/create/delete calls on Secrets. A label
// write is an update, so "no label write at all" is zero here.
func secretWrites(client *fake.Clientset) int {
	n := 0
	for _, a := range client.Actions() {
		if a.GetResource().Resource != "secrets" {
			continue
		}
		switch a.GetVerb() {
		case "create", "update", "patch", "delete":
			n++
		}
	}
	return n
}

// unreadableV4Repo is a v4 repo with spoke-eu registered and its assignment
// file present in the listing, but the read of that file fails this tick.
func unreadableV4Repo() *unreadableFileGit {
	base := &fakeGit{files: v4RepoFiles(map[string]map[string]bool{
		"spoke-eu": {"cert-manager": true},
	}, "spoke-eu")}
	return &unreadableFileGit{fakeGit: base, failPath: "cluster-addons/spoke-eu.yaml"}
}

func assertSkippedUnreadable(t *testing.T, r *Reconciler) {
	t.Helper()
	rec, ok := r.LastReconcile("spoke-eu")
	if !ok {
		t.Fatal("no reconcile record for spoke-eu")
	}
	if rec.Outcome != OutcomeSkipped {
		t.Errorf("outcome = %q, want %q", rec.Outcome, OutcomeSkipped)
	}
	const want = "Sharko couldn't read this cluster's addon assignment file in Git on the last check, so it left the addon labels on your ArgoCD cluster secret as they were."
	if rec.Message != want {
		t.Errorf("message:\n got %q\nwant %q", rec.Message, want)
	}
	// The difference worked out from an empty wanted set is made up: it
	// would list the real addons as labels Git does not name.
	if rec.LabelDrift != nil {
		t.Errorf("a skipped tick recorded a label difference worked out from a file it could not read: %+v", rec.LabelDrift)
	}
	// The old outcome of the self-heal-off path, and the old self-heal
	// outcome, must both be gone.
	for _, old := range []string{
		"cluster Secret present",
		"drift corrected — Git-desired addon labels converged",
	} {
		if rec.Message == old {
			t.Errorf("message is the old %q", old)
		}
	}
}

// TestUnreadableAssignmentFile_SelfHealOn_WritesNoLabel is the serious case:
// self-heal on, addon labels on the Secret, assignment file unreadable.
func TestUnreadableAssignmentFile_SelfHealOn_WritesNoLabel(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	key := models.V4AddonLabelKey("cert-manager")
	client := fake.NewSimpleClientset()
	seedClusterSecret(t, client, "spoke-eu", map[string]string{key: models.LabelEnabled}, nil)
	before := getSecret(t, client, "spoke-eu").Labels
	resetClientActions(client)

	r := newReconcilerForTest(t, unreadableV4Repo(), client, v4TestVault("spoke-eu"), &auditCollector{}, nil)
	r.deps.SelfHealFn = selfHealSetting(true)
	r.pollOnce(ctx)

	if n := secretWrites(client); n != 0 {
		t.Errorf("Sharko wrote the cluster Secret %d time(s) while it could not read the assignment file; want no write at all", n)
	}
	after := getSecret(t, client, "spoke-eu").Labels
	if after[key] != models.LabelEnabled {
		t.Errorf("self-heal took the addon label off over an unreadable file: %v", after)
	}
	if len(after) != len(before) {
		t.Errorf("labels changed:\n before %v\n after  %v", before, after)
	}
	for k, v := range before {
		if after[k] != v {
			t.Errorf("label %q changed from %q to %q", k, v, after[k])
		}
	}
	assertSkippedUnreadable(t, r)
}

// TestUnreadableAssignmentFile_SelfHealOff_WritesNoLabel is the same with the
// setting off. The old code recorded this as "succeeded" with a made-up
// difference, and still worked out the connectivity-check label from zero
// addons.
func TestUnreadableAssignmentFile_SelfHealOff_WritesNoLabel(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	key := models.V4AddonLabelKey("cert-manager")
	client := fake.NewSimpleClientset()
	seedClusterSecret(t, client, "spoke-eu", map[string]string{key: models.LabelEnabled}, nil)
	resetClientActions(client)

	r := newReconcilerForTest(t, unreadableV4Repo(), client, v4TestVault("spoke-eu"), &auditCollector{}, nil)
	r.deps.SelfHealFn = selfHealSetting(false)
	r.pollOnce(ctx)

	if n := secretWrites(client); n != 0 {
		t.Errorf("Sharko wrote the cluster Secret %d time(s) while it could not read the assignment file; want no write at all", n)
	}
	if got := getSecret(t, client, "spoke-eu").Labels[key]; got != models.LabelEnabled {
		t.Errorf("addon label = %q, want it left as %q", got, models.LabelEnabled)
	}
	assertSkippedUnreadable(t, r)
}

// TestUnreadableAssignmentFile_SelfHealOn_OtherDrift_WritesNoLabel is the
// case where the difference touches neither an addon label nor a label Git
// names: a plain label somebody put on by hand. The old code sent this
// straight to self-heal too, with the same empty wanted set.
func TestUnreadableAssignmentFile_SelfHealOn_OtherDrift_WritesNoLabel(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	client := fake.NewSimpleClientset()
	seedClusterSecret(t, client, "spoke-eu", map[string]string{"team": "payments"}, nil)
	before := getSecret(t, client, "spoke-eu").Labels
	resetClientActions(client)

	r := newReconcilerForTest(t, unreadableV4Repo(), client, v4TestVault("spoke-eu"), &auditCollector{}, nil)
	r.deps.SelfHealFn = selfHealSetting(true)
	r.pollOnce(ctx)

	if n := secretWrites(client); n != 0 {
		t.Errorf("Sharko wrote the cluster Secret %d time(s) while it could not read the assignment file; want no write at all", n)
	}
	after := getSecret(t, client, "spoke-eu").Labels
	if after["team"] != "payments" {
		t.Errorf("the hand-put label was taken off over an unreadable file: %v", after)
	}
	if len(after) != len(before) {
		t.Errorf("labels changed:\n before %v\n after  %v", before, after)
	}
	assertSkippedUnreadable(t, r)
}

// TestReadableAssignmentFile_SelfHealOn_StillHeals keeps the other half true:
// once the file reads, self-heal and the addon write work as before.
func TestReadableAssignmentFile_SelfHealOn_StillHeals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	key := models.V4AddonLabelKey("cert-manager")
	gp := &fakeGit{files: v4RepoFiles(map[string]map[string]bool{
		"spoke-eu": {"cert-manager": true},
	}, "spoke-eu")}
	client := fake.NewSimpleClientset()
	// The addon label is missing and a hand-put plain label is there.
	seedClusterSecret(t, client, "spoke-eu", map[string]string{"team": "payments"}, nil)

	r := newReconcilerForTest(t, gp, client, v4TestVault("spoke-eu"), &auditCollector{}, nil)
	r.deps.SelfHealFn = selfHealSetting(true)

	// First tick: the addon label from the file goes on.
	r.pollOnce(ctx)
	if got := getSecret(t, client, "spoke-eu").Labels[key]; got != models.LabelEnabled {
		t.Fatalf("a readable file did not put the addon label on: %v", getSecret(t, client, "spoke-eu").Labels)
	}

	// Put the hand label back (the addon write already took it off) and
	// check the plain self-heal path still takes it off with the setting on.
	s := getSecret(t, client, "spoke-eu")
	s.Labels["team"] = "payments"
	if _, err := client.CoreV1().Secrets(DefaultArgoCDNamespace).Update(ctx, s, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("putting the hand label back: %v", err)
	}
	r.pollOnce(ctx)

	after := getSecret(t, client, "spoke-eu").Labels
	if _, still := after["team"]; still {
		t.Errorf("self-heal on a readable file no longer takes off a label Git does not name: %v", after)
	}
	if after[key] != models.LabelEnabled {
		t.Errorf("self-heal took the addon label off on a readable file: %v", after)
	}
	rec, ok := r.LastReconcile("spoke-eu")
	if !ok {
		t.Fatal("no reconcile record for spoke-eu")
	}
	if rec.Outcome != OutcomeSucceeded {
		t.Errorf("outcome = %q (%q), want %q", rec.Outcome, rec.Message, OutcomeSucceeded)
	}
	if rec.Message == AssignmentFileUnreadableTickMessage {
		t.Error("a readable file was reported as unreadable")
	}
}
