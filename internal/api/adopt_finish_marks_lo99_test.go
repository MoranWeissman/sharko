package api

import (
	"context"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MoranWeissman/sharko/internal/argosecrets"
	"github.com/MoranWeissman/sharko/internal/prtracker"
)

// LO-99: a merged adopt pull request used to write sharko.dev/taken-over-at,
// so every adopted cluster came back from the API as taken_over. Now an adopt
// writes sharko.dev/adopted-at, and only a take over writes taken-over-at.
func TestFinishAdopt_WritesAdoptedAt_NotTakenOverAt_LO99(t *testing.T) {
	srv, client := adoptFinishServer(joinWaitingSecret(argosecrets.AnnotationAdoptPendingPR, 12))
	pr := adoptPR(12)
	pr.FollowUp = &prtracker.ClusterFollowUp{Finish: prtracker.FinishAdopt}
	if got, err := srv.FinishAdoptOnPRComplete(context.Background(), pr, "merged"); err != nil || got != adoptFinishAdopted {
		t.Fatalf("outcome = %q (%v), want %q", got, err, adoptFinishAdopted)
	}
	live := liveAdoptSecret(t, client)
	if v, ok := live.Annotations[argosecrets.AnnotationTakenOverAt]; ok {
		t.Fatalf("an adopt wrote the take-over time %q", v)
	}
	first := live.Annotations[argosecrets.AnnotationAdoptedAt]
	if _, err := time.Parse(time.RFC3339, first); err != nil {
		t.Fatalf("adopted-at = %q, want an RFC3339 time: %v", first, err)
	}

	// A second run keeps the first time.
	live.Annotations[argosecrets.AnnotationAdoptedAt] = "2020-01-01T00:00:00Z"
	if _, err := client.CoreV1().Secrets(adoptFinishNS).Update(context.Background(), live, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.FinishAdoptOnPRComplete(context.Background(), pr, "merged"); err != nil {
		t.Fatal(err)
	}
	if got := liveAdoptSecret(t, client).Annotations[argosecrets.AnnotationAdoptedAt]; got != "2020-01-01T00:00:00Z" {
		t.Fatalf("a second run moved the adopt time to %q", got)
	}
}

func TestFinishTakeover_StillWritesTakenOverAt_LO99(t *testing.T) {
	srv, client := adoptFinishServer(joinWaitingSecret(argosecrets.AnnotationTakeoverPendingPR, 12))
	pr := adoptPR(12)
	pr.FollowUp = &prtracker.ClusterFollowUp{Finish: prtracker.FinishTakeover, PreserveLegacyLabels: true}
	if _, err := srv.FinishAdoptOnPRComplete(context.Background(), pr, "merged"); err != nil {
		t.Fatal(err)
	}
	live := liveAdoptSecret(t, client)
	if _, err := time.Parse(time.RFC3339, live.Annotations[argosecrets.AnnotationTakenOverAt]); err != nil {
		t.Fatalf("taken-over-at = %q, want an RFC3339 time", live.Annotations[argosecrets.AnnotationTakenOverAt])
	}
	if v, ok := live.Annotations[argosecrets.AnnotationAdoptedAt]; ok {
		t.Fatalf("a take over wrote the adopt time %q", v)
	}
}
