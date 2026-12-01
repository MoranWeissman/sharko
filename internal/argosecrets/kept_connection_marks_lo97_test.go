package argosecrets

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/MoranWeissman/sharko/internal/models"
)

// LO-97: `remove-cluster --cleanup git` keeps the connection and hands it
// back. The hand-back used to take only Sharko's label and keep mark off,
// so an adopted, taken-over connection still said "adopted", "taken over
// at" and "these labels are preserved" after Sharko let go of it. Now the
// hand-back takes those marks off too, like un-adopt does. Anything that is
// not Sharko's stays.
func keptAdoptedSecret(prID int) (*fake.Clientset, *Manager) {
	s := argoAddedSecret(argoK8sName, "legacy-1", map[string]string{
		LabelManagedBy: ManagedByValue,
		"team":         "payments",
	})
	s.Annotations = map[string]string{
		AnnotationRemoveKeepPendingPR:        models.PendingPRMark{PR: prID, Op: models.PendingMarkOpRemove}.String(),
		AnnotationAdopted:                    "true",
		AnnotationAdoptedLegacy:              "true",
		AnnotationAdoptedDoubledPrefixLegacy: "true",
		AnnotationTakenOverAt:                "2026-11-20T10:00:00Z",
		AnnotationAdoptedAt:                  "2026-11-20T10:00:00Z",
		AnnotationTakeoverPreservedLabels:    "team",
		"owner-note":                         "keep me",
	}
	client := fake.NewSimpleClientset(s)
	return client, NewManager(client, testNamespace)
}

var lo97Marks = []string{
	AnnotationAdopted,
	AnnotationAdoptedLegacy,
	AnnotationAdoptedDoubledPrefixLegacy,
	AnnotationTakenOverAt,
	AnnotationAdoptedAt, // LO-99
	AnnotationTakeoverPreservedLabels,
}

func assertHandedBackClean(t *testing.T, client *fake.Clientset) {
	t.Helper()
	live, err := client.CoreV1().Secrets(testNamespace).Get(context.Background(), argoK8sName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("the kept connection is gone: %v", err)
	}
	for _, key := range lo97Marks {
		if _, still := live.Annotations[key]; still {
			t.Errorf("mark %s is still on the connection after Sharko handed it back", key)
		}
	}
	if _, still := live.Labels[LabelManagedBy]; still {
		t.Errorf("Sharko's ownership label is still on the connection: %v", live.Labels)
	}
	if live.Annotations["owner-note"] != "keep me" || live.Labels["team"] != "payments" {
		t.Errorf("the hand-back touched something that is not Sharko's: labels %v annotations %v", live.Labels, live.Annotations)
	}
}

func TestReleaseKeptConnection_TakesOffTheAdoptAndTakeOverMarks_LO97(t *testing.T) {
	client, m := keptAdoptedSecret(7)
	released, err := m.ReleaseKeptConnection(context.Background(), "legacy-1", 7)
	if err != nil || !released {
		t.Fatalf("ReleaseKeptConnection = %v, %v", released, err)
	}
	assertHandedBackClean(t, client)
}

func TestStripOwnershipLabel_TakesOffTheAdoptAndTakeOverMarks_LO97(t *testing.T) {
	client, m := keptAdoptedSecret(7)
	stripped, err := m.StripOwnershipLabel(context.Background(), "legacy-1")
	if err != nil || !stripped {
		t.Fatalf("StripOwnershipLabel = %v, %v", stripped, err)
	}
	assertHandedBackClean(t, client)
}

// A Secret Sharko does not label is not Sharko's to change: the adopt
// marks on it stay (only a keep mark of this pull request comes off).
func TestReleaseKeptConnection_UnlabelledSecretKeepsItsMarks_LO97(t *testing.T) {
	client, m := keptAdoptedSecret(7)
	live, _ := client.CoreV1().Secrets(testNamespace).Get(context.Background(), argoK8sName, metav1.GetOptions{})
	delete(live.Labels, LabelManagedBy)
	if _, err := client.CoreV1().Secrets(testNamespace).Update(context.Background(), live, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReleaseKeptConnection(context.Background(), "legacy-1", 7); err != nil {
		t.Fatal(err)
	}
	after, _ := client.CoreV1().Secrets(testNamespace).Get(context.Background(), argoK8sName, metav1.GetOptions{})
	if after.Annotations[AnnotationAdopted] != "true" {
		t.Errorf("a Secret without Sharko's label lost its adopt mark: %v", after.Annotations)
	}
	if _, still := after.Annotations[AnnotationRemoveKeepPendingPR]; still {
		t.Errorf("this pull request's keep mark should come off: %v", after.Annotations)
	}
}
