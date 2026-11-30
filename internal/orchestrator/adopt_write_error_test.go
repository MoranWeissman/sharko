package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/models"
)

// kubeWords is text only Kubernetes' own error carries. It must never reach
// an adopt result's error field (PRE-CL-4).
const kubeWords = `secrets "cluster-10.0.0.5-1" is forbidden: User "system:serviceaccount:sharko:sharko" cannot update`

var secretsResource = schema.GroupResource{Resource: "secrets"}

func TestConnectionWriteError_SaysTheKindNeverTheWords_PRECL4(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"forbidden", apierrors.NewForbidden(secretsResource, "cluster-10.0.0.5-1", errors.New(kubeWords)), ConnectionWriteNotAllowedError},
		{"unauthorized", apierrors.NewUnauthorized(kubeWords), ConnectionWriteNotAllowedError},
		{"conflict", apierrors.NewConflict(secretsResource, "cluster-10.0.0.5-1", errors.New(kubeWords)), ConnectionWriteConflictError},
		{"not found", apierrors.NewNotFound(secretsResource, "cluster-10.0.0.5-1"), ConnectionWriteGoneError},
		{"server timeout", apierrors.NewServerTimeout(secretsResource, "update", 1), ConnectionWriteTimeoutError},
		{"deadline", fmt.Errorf("update %s: %w", kubeWords, context.DeadlineExceeded), ConnectionWriteTimeoutError},
		{"wrapped forbidden", fmt.Errorf("swap: %w", apierrors.NewForbidden(secretsResource, "x", errors.New(kubeWords))), ConnectionWriteNotAllowedError},
		{"anything else", errors.New(kubeWords), ConnectionWriteFailedError},
	}
	for _, c := range cases {
		if got := connectionWriteError(c.err); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// The words, exactly.
	for got, want := range map[string]string{
		ConnectionWriteNotAllowedError: "Kubernetes did not let Sharko change the cluster's ArgoCD connection. Check that Sharko is allowed to update Secrets in the ArgoCD namespace.",
		ConnectionWriteConflictError:   "Something else changed the cluster's ArgoCD connection while Sharko was writing to it.",
		ConnectionWriteGoneError:       "The cluster's ArgoCD connection was not there when Sharko tried to change it.",
		ConnectionWriteTimeoutError:    "Kubernetes did not answer in time when Sharko tried to change the cluster's ArgoCD connection.",
		ConnectionWriteFailedError:     "Sharko could not change the cluster's ArgoCD connection. The server log has the error Kubernetes gave.",
	} {
		if got != want {
			t.Errorf("sentence = %q, want %q", got, want)
		}
	}
}

func adoptMergedSetup(t *testing.T) (*Orchestrator, *mockArgoSecretManager) {
	t.Helper()
	argocd := newMockArgocd()
	argocd.existingClusters = []models.ArgocdCluster{{Name: "prod-eu", Server: "https://prod-eu.example.com"}}
	asm := newMockArgoSecretManager()
	asm.secretDetails = map[string]ClusterSecretDetail{"prod-eu": {Found: true, Server: "https://prod-eu.example.com"}}
	orch := New(nil, nil, argocd, adoptV4Git(), autoMergeGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(asm, "")
	orch.SetApplicationSetManager(newFakeAppSetManager())
	return orch, asm
}

func adoptOne(t *testing.T, orch *Orchestrator) AdoptClusterResult {
	t.Helper()
	result, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{
		AcknowledgedFindings: []string{"secret-owner"},
		Clusters:             []string{"prod-eu"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return result.Results[0]
}

func assertNoKubeWords(t *testing.T, cr AdoptClusterResult) {
	t.Helper()
	for _, part := range []string{"is forbidden", "system:serviceaccount", "cluster-10.0.0.5-1", "cannot update"} {
		if strings.Contains(cr.Error+" "+cr.Message, part) {
			t.Fatalf("Kubernetes' own words reached the result: error %q message %q", cr.Error, cr.Message)
		}
	}
}

// The swap after the merge fails: the error field says which kind of
// failure it was, not what Kubernetes said.
func TestAdoptV4_SwapFails_ErrorFieldHasNoKubernetesWords_PRECL4(t *testing.T) {
	orch, asm := adoptMergedSetup(t)
	asm.takeOverErr = apierrors.NewForbidden(secretsResource, "cluster-10.0.0.5-1", errors.New(kubeWords))
	cr := adoptOne(t, orch)
	if cr.Status != "partial" || cr.Error != ConnectionWriteNotAllowedError {
		t.Fatalf("status %q error %q, want partial and %q", cr.Status, cr.Error, ConnectionWriteNotAllowedError)
	}
	assertNoKubeWords(t, cr)
}

// The adopted mark after the merge fails.
func TestAdoptV4_AdoptedMarkFails_ErrorFieldHasNoKubernetesWords_PRECL4(t *testing.T) {
	orch, asm := adoptMergedSetup(t)
	asm.annotationErr = errors.New(kubeWords)
	asm.annotationErrKey = AnnotationAdopted
	cr := adoptOne(t, orch)
	if cr.Status != "partial" || cr.Error != ConnectionWriteFailedError || cr.Message != AdoptMarkFailedMessage {
		t.Fatalf("status %q error %q message %q", cr.Status, cr.Error, cr.Message)
	}
	assertNoKubeWords(t, cr)
}

// The waiting mark on a new pull request fails: the error field is
// Sharko's own sentence for that step.
func TestAdoptV4_WaitingMarkFails_ErrorFieldHasNoKubernetesWords_PRECL4(t *testing.T) {
	orch, _, asm := adoptPendingSetup(t)
	asm.annotationErr = errors.New(kubeWords)
	cr := adoptOne(t, orch)
	if cr.Status != "partial" || cr.Error != ErrMarkNotWritten.Error() {
		t.Fatalf("status %q error %q, want partial and %q", cr.Status, cr.Error, ErrMarkNotWritten.Error())
	}
	assertNoKubeWords(t, cr)
}

// A re-run that finds its own open pull request cannot put the waiting
// mark back.
func TestAdoptV4_ExistingPR_MarkFails_ErrorFieldHasNoKubernetesWords_PRECL4(t *testing.T) {
	orch, git, asm := adoptPendingSetup(t)
	git.prs = append(git.prs, &gitprovider.PullRequest{
		ID: 7, Title: "sharko: adopt cluster prod-eu", URL: "https://github.com/example/repo/pull/7",
	})
	asm.annotationErr = apierrors.NewConflict(secretsResource, "cluster-10.0.0.5-1", errors.New(kubeWords))
	cr := adoptOne(t, orch)
	if cr.Status != "partial" || cr.Error != ConnectionWriteConflictError {
		t.Fatalf("status %q error %q, want partial and %q", cr.Status, cr.Error, ConnectionWriteConflictError)
	}
	assertNoKubeWords(t, cr)
}

// The tracker cannot record the pull request: the error field is Sharko's
// own sentence for that step.
func TestAdoptV4_NotRecorded_ErrorFieldHasNoKubernetesWords_PRECL4(t *testing.T) {
	orch, _, _ := adoptPendingSetup(t)
	orch.SetPRTracker(prTrackerFunc(func(context.Context, TrackedPR) error { return errors.New(kubeWords) }))
	cr := adoptOne(t, orch)
	if cr.Status != "partial" || cr.Error != ErrPRNotRecorded.Error() {
		t.Fatalf("status %q error %q, want partial and %q", cr.Status, cr.Error, ErrPRNotRecorded.Error())
	}
	assertNoKubeWords(t, cr)
}

// The older (v3) adopt path has the same adopted-mark step.
func TestAdoptV3_AdoptedMarkFails_ErrorFieldHasNoKubernetesWords_PRECL4(t *testing.T) {
	argocd := newMockArgocd()
	argocd.existingClusters = []models.ArgocdCluster{{Name: "cluster-a", Server: "https://a.example.com"}}
	git := newMockGitProvider()
	git.files["configuration/managed-clusters.yaml"] = []byte("clusters:\n")
	asm := newMockArgoSecretManager()
	asm.annotationErr = errors.New(kubeWords)
	asm.annotationErrKey = AnnotationAdopted
	orch := New(nil, nil, argocd, git, autoMergeGitOps(), defaultPaths(), nil)
	orch.SetArgoSecretManager(asm, "")
	result, err := orch.AdoptClusters(context.Background(), AdoptClustersRequest{Clusters: []string{"cluster-a"}})
	if err != nil {
		t.Fatal(err)
	}
	cr := result.Results[0]
	if cr.Status != "partial" || cr.Error != ConnectionWriteFailedError {
		t.Fatalf("status %q error %q, want partial and %q", cr.Status, cr.Error, ConnectionWriteFailedError)
	}
	assertNoKubeWords(t, cr)
}
