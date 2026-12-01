package orchestrator

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MoranWeissman/sharko/internal/models"
)

// LO-99. An adopt used to write the take-over time on the connection, so the
// API said taken_over for every adopted cluster, and "written by adopt" in
// managed-clusters.yaml was a guess from a missing credsSource. Now each door
// writes its own mark, and the name-clash check reads only that mark.

func TestAdoptV4_WritesItsOwnMarks_NotTheTakeOverOne_LO99(t *testing.T) {
	orch, git, asm := adoptPendingSetup(t)
	orch.gitops = autoMergeGitOps()

	result, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{
		AcknowledgedFindings: []string{"secret-owner"},
		Clusters:             []string{"prod-eu"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cr := result.Results[0]; cr.Status != "success" {
		t.Fatalf("adopt did not finish: %+v", cr)
	}
	if len(asm.takenOverAt) != 1 || asm.takenOverAt[0] != "" {
		t.Fatalf("an adopt passed a take-over time %q; it must pass none", asm.takenOverAt)
	}
	at := asm.annotations["prod-eu"][AnnotationAdoptedAt]
	if _, perr := time.Parse(time.RFC3339, at); perr != nil {
		t.Fatalf("adopted-at = %q, want an RFC3339 time: %v", at, perr)
	}
	if asm.annotations["prod-eu"][AnnotationAdopted] != "true" {
		t.Fatal("the adopted mark is gone")
	}

	spec, err := models.LoadManagedClusters(git.files[V4ManagedClustersPath])
	if err != nil {
		t.Fatal(err)
	}
	if len(spec.Clusters) != 1 || spec.Clusters[0].AddedBy != models.EntryAddedByAdopt {
		t.Fatalf("the entry does not say an adopt wrote it: %+v\n%s", spec.Clusters, git.files[V4ManagedClustersPath])
	}
}

// An adopt whose last mark could not be written still finished: the time is
// only a record.
func TestAdoptV4_AdoptedAtWriteFails_AdoptStillFinishes_LO99(t *testing.T) {
	orch, _, asm := adoptPendingSetup(t)
	orch.gitops = autoMergeGitOps()
	asm.annotationErr = context.DeadlineExceeded
	asm.annotationErrKey = AnnotationAdoptedAt

	result, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{
		AcknowledgedFindings: []string{"secret-owner"},
		Clusters:             []string{"prod-eu"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cr := result.Results[0]; cr.Status != "success" {
		t.Fatalf("a failed time record undid the adopt: %+v", cr)
	}
}

// An entry with no addedBy mark is never read as "an earlier adopt" any more:
// an old entry Sharko registered before credsSource existed has no
// credsSource and no secretPath either, and the old guess then took over a
// different connection with that name with no pull request.
func TestAdoptV4_OldEntryWithNoMark_IsStillABlockedClash_LO99(t *testing.T) {
	orch, git, asm := adoptedOnceOrchestrator(t, ClusterSecretDetail{
		Found: true, Server: "https://other.example.com", // not owned by Sharko
	})
	git.files[V4ManagedClustersPath] = []byte("clusters:\n  - name: prod-eu\n")
	prs := len(git.prs)

	result, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{
		AcknowledgedFindings: []string{"secret-owner"},
		Clusters:             []string{"prod-eu"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cr := result.Results[0]
	if want := "prod-eu is not ready to adopt yet: 1 thing to fix first, and 1 thing to read before you go ahead."; cr.Status != "failed" || cr.Error != want {
		t.Fatalf("status %q error %q message %q, want the name clash to stop it", cr.Status, cr.Error, cr.Message)
	}
	if len(asm.takenOver) != 0 {
		t.Fatalf("a connection with the same name was taken over on a guess: %v", asm.takenOver)
	}
	if len(git.prs) != prs {
		t.Fatalf("a pull request was opened (%d -> %d)", prs, len(git.prs))
	}
	if strings.Contains(cr.Message, "earlier adopt that did not finish") {
		t.Fatalf("the old guess is back: %q", cr.Message)
	}
	// CLUSTERS-4: still blocked, but the entry may be this same cluster, so
	// it is not called "a different cluster", and it says how to finish.
	want := `Sharko already has a cluster called "prod-eu" in its list. It may be from an older adopt or take over that did not finish, or it may be a different cluster with the same name. ` +
		`If it is this cluster: remove "prod-eu" from Sharko and keep its ArgoCD connection, then adopt it again once that pull request has merged. If it is a different cluster: rename one of them so the names do not clash.`
	var got string
	for _, b := range cr.Blockers {
		if b.ID == "name-collision" {
			got = b.Message
		}
	}
	if got != want {
		t.Fatalf("name check blocker:\n%s\nwant:\n%s", got, want)
	}
}

// CLUSTERS-4: an entry Sharko registered with a login recorded is a real
// clash and keeps the plain clash words.
func TestAdoptV4_EntryWithALoginRecorded_KeepsThePlainClashWords_CLUSTERS4(t *testing.T) {
	orch, git, _ := adoptedOnceOrchestrator(t, ClusterSecretDetail{
		Found: true, Server: "https://other.example.com",
	})
	git.files[V4ManagedClustersPath] = []byte("clusters:\n  - name: prod-eu\n    credsSource: eks-token\n")

	result, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{
		AcknowledgedFindings: []string{"secret-owner"},
		Clusters:             []string{"prod-eu"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got string
	for _, b := range result.Results[0].Blockers {
		if b.ID == "name-collision" {
			got = b.Message
		}
	}
	if !strings.HasPrefix(got, `Sharko already has a different cluster called "prod-eu".`) {
		t.Fatalf("name check blocker = %q, want the plain clash words", got)
	}
}

func TestTakeoverClusterGit_MarksTheEntryAsATakeOver_LO99(t *testing.T) {
	git := v4Git()
	orch := New(nil, defaultCreds(), newMockArgocd(), git, defaultGitOps(), defaultPaths(), nil)
	if _, err := orch.TakeoverClusterGit(context.Background(), TakeoverClusterRequest{Name: "prod-eu", Yes: true}); err != nil {
		t.Fatal(err)
	}
	spec, err := models.LoadManagedClusters(git.files[V4ManagedClustersPath])
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range spec.Clusters {
		if c.Name == "prod-eu" {
			if c.AddedBy != models.EntryAddedByTakeover {
				t.Fatalf("addedBy = %q, want %q", c.AddedBy, models.EntryAddedByTakeover)
			}
			return
		}
	}
	t.Fatal("no prod-eu entry")
}
