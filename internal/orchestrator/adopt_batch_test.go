package orchestrator

import (
	"context"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/models"
)

func adoptBatchSetup(names ...string) (*Orchestrator, *mockGitProvider, *mockArgoSecretManager) {
	git := adoptV4Git()
	argocd := newMockArgocd()
	asm := newMockArgoSecretManager()
	asm.secretDetails = map[string]ClusterSecretDetail{}
	for _, n := range names {
		argocd.existingClusters = append(argocd.existingClusters, models.ArgocdCluster{Name: n, Server: "https://" + n + ".example.com"})
		asm.secretDetails[n] = ClusterSecretDetail{Found: true, Server: "https://" + n + ".example.com"}
	}
	orch := New(nil, nil, argocd, git, defaultGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(asm, "")
	orch.SetApplicationSetManager(newFakeAppSetManager())
	return orch, git, asm
}

// Three clusters adopted together open ONE pull request that has all three
// in the list, and each cluster carries the waiting mark for that one pull
// request (walk C1, finding 1).
func TestAdoptV4_Batch_ThreeClustersOnePullRequest(t *testing.T) {
	names := []string{"ep3-spoke-1", "ep4-spoke-2", "ep3-legacy-1"}
	orch, git, asm := adoptBatchSetup(names...)
	result, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{
		AcknowledgedFindings: []string{"secret-owner"},
		Clusters:             names,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(git.prs) != 1 {
		t.Fatalf("want exactly 1 pull request, got %d", len(git.prs))
	}
	spec, err := models.LoadManagedClusters(git.files[V4ManagedClustersPath])
	if err != nil {
		t.Fatal(err)
	}
	if len(spec.Clusters) != 3 {
		t.Fatalf("the one pull request must list all 3 clusters, got %+v", spec.Clusters)
	}
	for _, n := range names {
		if _, ok := git.files["cluster-addons/"+n+".yaml"]; !ok {
			t.Errorf("missing cluster-addons file for %s", n)
		}
	}
	if !strings.Contains(git.prs[0].Title, "adopt clusters "+strings.Join(names, ", ")) {
		t.Errorf("title must name all clusters, got %q", git.prs[0].Title)
	}
	prID := result.Results[0].Git.PRID
	for i, n := range names {
		cr := result.Results[i]
		if cr.Name != n || cr.Status != "success" || cr.Git == nil || cr.Git.PRID != prID {
			t.Fatalf("result %d = %+v", i, cr)
		}
		if !strings.Contains(cr.Message, "all 3 clusters") {
			t.Errorf("%s message must say the pull request holds all 3: %q", n, cr.Message)
		}
		if !models.PendingPRMarkNames(asm.annotations[n][AnnotationAdoptPendingPR], prID) {
			t.Errorf("%s lacks the waiting mark for pull request %d", n, prID)
		}
	}
	if len(asm.takenOver) != 0 {
		t.Errorf("nothing may be owned before the merge, got %v", asm.takenOver)
	}
}

// A cluster that fails its checks stays out of the batch; the rest still go
// in one pull request. A single ready cluster keeps the old single title.
func TestAdoptV4_Batch_FailedClusterStaysOut_SingleKeepsOldTitle(t *testing.T) {
	orch, git, _ := adoptBatchSetup("a", "b")
	result, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{
		AcknowledgedFindings: []string{"secret-owner"},
		Clusters:             []string{"a", "missing", "b"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(git.prs) != 1 || result.Results[1].Status != "failed" || result.Results[0].Git.PRID != result.Results[2].Git.PRID {
		t.Fatalf("prs=%d results=%+v", len(git.prs), result.Results)
	}

	orch2, git2, _ := adoptBatchSetup("a", "b")
	if _, err := orch2.AdoptClusters(context.Background(), AdoptClustersRequest{
		AcknowledgedFindings: []string{"secret-owner"},
		Clusters:             []string{"a", "missing"},
	}); err != nil {
		t.Fatal(err)
	}
	if len(git2.prs) != 1 || !strings.HasSuffix(git2.prs[0].Title, "adopt cluster a") {
		t.Fatalf("single adopt must keep its old title, got %+v", git2.prs)
	}
}

// With auto-merge on, every cluster of the batch is adopted at once.
func TestAdoptV4_Batch_AutoMergeAdoptsAll(t *testing.T) {
	orch, git, asm := adoptBatchSetup("a", "b", "c")
	orch.gitops = autoMergeGitOps()
	if _, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{
		AcknowledgedFindings: []string{"secret-owner"},
		Clusters:             []string{"a", "b", "c"},
	}); err != nil {
		t.Fatal(err)
	}
	if len(git.prs) != 1 || len(asm.takenOver) != 3 {
		t.Fatalf("prs=%d takenOver=%v", len(git.prs), asm.takenOver)
	}
}

// A retry while the batch pull request is open finds it for every cluster
// that is in its title and opens nothing new.
func TestAdoptV4_Batch_RetryFindsOpenBatchPR(t *testing.T) {
	orch, git, _ := adoptBatchSetup("a", "b", "c")
	req := AdoptClustersRequest{AcknowledgedFindings: []string{"secret-owner"}, Clusters: []string{"a", "b", "c"}}
	if _, err := orch.AdoptClusters(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	// The mock writes straight to the base branch; put the base back as it
	// is while the pull request is still open.
	delete(git.files, V4ManagedClustersPath)
	for _, n := range []string{"a", "b", "c"} {
		delete(git.files, "cluster-addons/"+n+".yaml")
	}
	res, err := orch.AdoptClusters(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(git.prs) != 1 {
		t.Fatalf("a retry must not open a second pull request, got %d", len(git.prs))
	}
	for _, r := range res.Results {
		if r.Status != "success" {
			t.Errorf("%+v", r)
		}
	}
}
