package clusterreconciler

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// With a non-default ArgoCD namespace the orphan sweep deletes in that
// namespace and leaves the other ArgoCD's namespace alone.
func TestPollOnce_NonDefaultNamespace_OrphanSweepUsesIt(t *testing.T) {
	ctx := context.Background()
	mine := argoAddedClusterSecret("gone-1", "gone-1", map[string]string{LabelManagedBy: LabelValueSharko})
	mine.Namespace = "gitops-x"
	other := argoAddedClusterSecret("gone-2", "gone-2", map[string]string{LabelManagedBy: LabelValueSharko})
	k8sClient := fake.NewSimpleClientset(mine, other, keeperSecret())
	r := newReconcilerForTest(t, nil, k8sClient, &fakeVault{}, &auditCollector{}, envelopedManagedClusters("keeper"))
	d := r.deps
	d.Namespace = "gitops-x"
	r = New(d)
	r.pollOnce(ctx)
	if _, err := k8sClient.CoreV1().Secrets("gitops-x").Get(ctx, "gone-1", metav1.GetOptions{}); err == nil {
		t.Fatal("orphan in gitops-x should have been deleted")
	}
	if _, err := k8sClient.CoreV1().Secrets(DefaultArgoCDNamespace).Get(ctx, "gone-2", metav1.GetOptions{}); err != nil {
		t.Fatalf("the sweep touched the other namespace: %v", err)
	}
}

// With a non-default namespace the reconciler writes the cluster Secret
// into it and nowhere else.
func TestPollOnce_NonDefaultNamespace_WriterUsesIt(t *testing.T) {
	ctx := context.Background()
	k8sClient := fake.NewSimpleClientset(keeperSecret())
	r := newReconcilerForTest(t, nil, k8sClient, checkVault("legacy-1", "keeper"), &auditCollector{}, envelopedManagedClusters("legacy-1", "keeper"))
	d := r.deps
	d.Namespace = "gitops-x"
	r = New(d)
	r.pollOnce(ctx)
	if _, err := k8sClient.CoreV1().Secrets("gitops-x").Get(ctx, "legacy-1", metav1.GetOptions{}); err != nil {
		t.Fatalf("cluster Secret not written into gitops-x: %v", err)
	}
	if n := len(secretsListUnfiltered(t, k8sClient, DefaultArgoCDNamespace)); n > 1 {
		t.Fatalf("wrote %d Secrets into the default namespace", n)
	}
}
