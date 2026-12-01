package orchestrator

// MF-LAST 3. When the Git side of an un-adopt was done but the marks could
// not come off the cluster's ArgoCD connection, the answer said "...could
// not take its marks off the ArgoCD cluster Secret for <name>: <error>", and
// the error field carried the same error text. That text quotes the Secret,
// the namespace and whatever Kubernetes said. Now both say which kind of
// failure it was, read from the error's type, and the error goes to the
// server log on a line that carries the request id.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/MoranWeissman/sharko/internal/logging"
)

const mfLastK8sWords = "zz9-k8s-words"

// The old answer, up to the colon that came before the error text.
const oldUnadoptMarksPrefix = "The pull request was merged, but Sharko could not take its marks off the ArgoCD cluster Secret for cluster-a: "

// mfLastForbidden is the error Kubernetes gives when Sharko may not update
// the Secret. finishUnadopt wraps it with its own step words.
func mfLastForbidden() error {
	return apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "cluster-a",
		errors.New(`User "system:serviceaccount:sharko:sharko" cannot update resource "secrets" `+mfLastK8sWords))
}

func TestUnadoptMarksNotRemovedMessage_ExactSentences(t *testing.T) {
	gr := schema.GroupResource{Resource: "secrets"}
	inner := errors.New(mfLastK8sWords)
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"not allowed", fmt.Errorf("removing managed-by label from ArgoCD secret for cluster %q: %w", "cluster-a", mfLastForbidden()),
			"The pull request was merged, but Sharko could not take its marks off the ArgoCD cluster Secret for cluster-a. Kubernetes did not let Sharko change the cluster's ArgoCD connection. Check that Sharko is allowed to update Secrets in the ArgoCD namespace."},
		{"conflict", apierrors.NewConflict(gr, "cluster-a", inner),
			"The pull request was merged, but Sharko could not take its marks off the ArgoCD cluster Secret for cluster-a. Something else changed the cluster's ArgoCD connection while Sharko was writing to it."},
		{"gone", apierrors.NewNotFound(gr, "cluster-a"),
			"The pull request was merged, but Sharko could not take its marks off the ArgoCD cluster Secret for cluster-a. The cluster's ArgoCD connection was not there when Sharko tried to change it."},
		{"timeout", apierrors.NewServerTimeout(gr, "update", 5),
			"The pull request was merged, but Sharko could not take its marks off the ArgoCD cluster Secret for cluster-a. Kubernetes did not answer in time when Sharko tried to change the cluster's ArgoCD connection."},
		{"anything else", fmt.Errorf("taking the un-adopt keep mark off the ArgoCD secret for cluster %q: %w", "cluster-a", inner),
			"The pull request was merged, but Sharko could not take its marks off the ArgoCD cluster Secret for cluster-a. Sharko could not change the cluster's ArgoCD connection. The server log has more detail."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := UnadoptMarksNotRemovedMessage("cluster-a", tc.err)
			if got != tc.want {
				t.Errorf("message:\n got %q\nwant %q", got, tc.want)
			}
			if strings.Contains(got, mfLastK8sWords) || strings.HasPrefix(got, oldUnadoptMarksPrefix) {
				t.Errorf("the answer carries the error's own text: %q", got)
			}
		})
	}
}

// TestUnadopt_MarksStayOn_AnswerHasNoKubernetesWords runs both places the
// answer is built: right after the pull request merged, and the "nothing
// left in Git" path that only has the ArgoCD side to do.
func TestUnadopt_MarksStayOn_AnswerHasNoKubernetesWords(t *testing.T) {
	cases := []struct {
		name     string
		registry string
		wantPR   bool
		want     string
	}{
		{"after the pull request merged", "clusters:\n  - name: cluster-a\n    labels: {}\n", true,
			"The pull request was merged, but Sharko could not take its marks off the ArgoCD cluster Secret for cluster-a. Kubernetes did not let Sharko change the cluster's ArgoCD connection. Check that Sharko is allowed to update Secrets in the ArgoCD namespace."},
		// No pull request was opened on this path, so the answer must not
		// say one was merged (MF-REVIEW2 12).
		{"nothing left in Git", "clusters:\n  - name: cluster-b\n    labels: {}\n", false,
			"Cluster cluster-a was already gone from Git, so no pull request was needed, but Sharko could not take its marks off the ArgoCD cluster Secret for cluster-a. Kubernetes did not let Sharko change the cluster's ArgoCD connection. Check that Sharko is allowed to update Secrets in the ArgoCD namespace."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			git := newMockGitProvider()
			git.files["configuration/managed-clusters.yaml"] = []byte(tc.registry)
			asm := newMockArgoSecretManager()
			asm.annotations["cluster-a"] = map[string]string{AnnotationAdopted: "true"}
			asm.unadoptErr = mfLastForbidden()

			orch := New(nil, nil, newMockArgocd(), git, autoMergeGitOps(), defaultPaths(), nil)
			orch.SetArgoSecretManager(asm, "")

			ctx := logging.WithRequestID(context.Background(), "req-mf-last-unadopt")
			logBuf := captureServeChainLogs(t)
			result, err := orch.UnadoptCluster(ctx, "cluster-a", UnadoptClusterRequest{Yes: true})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			logs := logBuf.String()

			if (result.Git != nil) != tc.wantPR {
				t.Fatalf("pull request = %v, want %v (the test did not reach the path it names)", result.Git != nil, tc.wantPR)
			}
			if result.Status != "partial" || result.Message != tc.want {
				t.Errorf("status %q, message:\n got %q\nwant %q", result.Status, result.Message, tc.want)
			}
			if !tc.wantPR && strings.Contains(result.Message, "The pull request was merged") {
				t.Errorf("no pull request was opened, but the answer says one was merged: %q", result.Message)
			}
			if result.Error != ConnectionWriteNotAllowedError {
				t.Errorf("error field = %q, want %q", result.Error, ConnectionWriteNotAllowedError)
			}
			raw, _ := json.Marshal(result)
			for _, banned := range []string{mfLastK8sWords, "system:serviceaccount", "is forbidden", "removing managed-by label", oldUnadoptMarksPrefix} {
				if strings.Contains(string(raw), banned) {
					t.Errorf("the answer carries %q: %s", banned, raw)
				}
			}

			found := false
			for _, line := range strings.Split(logs, "\n") {
				var rec map[string]any
				if json.Unmarshal([]byte(line), &rec) != nil || rec["msg"] != "un-adopt: Git is done, but Sharko could not take its marks off the cluster's ArgoCD connection" {
					continue
				}
				found = true
				if rec["request_id"] != "req-mf-last-unadopt" || rec["cluster"] != "cluster-a" || rec["error"] == nil {
					t.Errorf("the log line lacks the request id, the cluster or the error: %s", line)
				}
			}
			if !found {
				t.Errorf("no log line for the failure in:\n%s", logs)
			}
		})
	}
}
