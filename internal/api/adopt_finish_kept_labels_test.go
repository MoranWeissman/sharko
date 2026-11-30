package api

import (
	"context"
	"testing"

	"github.com/MoranWeissman/sharko/internal/argosecrets"
)

// TestFinishAdopt_RecordsOnlyTheOldOwnersLabelsAsKept_PRECL2: when an adopt
// finishes, the list of labels kept from the old owner names the old owner's
// labels and nothing else. ArgoCD's own secret-type label is not one of them
// (the adopt path and the take over path used two copies of this rule; now
// they share takeover.IsLegacyLabelKey).
func TestFinishAdopt_RecordsOnlyTheOldOwnersLabelsAsKept_PRECL2(t *testing.T) {
	sec := adoptWaitingSecret("12")
	sec.Labels["team"] = "payments"
	srv, client := adoptFinishServer(sec)
	if got, err := srv.FinishAdoptOnPRComplete(context.Background(), adoptPR(12), "merged"); err != nil || got != adoptFinishAdopted {
		t.Fatalf("outcome = %q (%v), want %q", got, err, adoptFinishAdopted)
	}
	live := liveAdoptSecret(t, client)
	want := argosecrets.EncodePreservedLabelKeys([]string{"env", "team"})
	if got := live.Annotations[argosecrets.AnnotationTakeoverPreservedLabels]; got != want {
		t.Fatalf("kept labels = %q, want %q (only the old owner's labels)", got, want)
	}
	if live.Labels[argosecrets.LabelSecretType] != "cluster" {
		t.Fatalf("ArgoCD's secret-type label must stay: %v", live.Labels)
	}
}
