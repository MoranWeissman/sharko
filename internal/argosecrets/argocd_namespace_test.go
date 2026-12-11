package argosecrets

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// The cluster Secret manager (used by the writer, adopt and take-over)
// looks in the namespace it was built with, not in "argocd".
func TestManagerReadsOnlyItsOwnNamespace(t *testing.T) {
	mk := func(ns string) *corev1.Secret {
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "c1", Namespace: ns,
			Labels: map[string]string{"argocd.argoproj.io/secret-type": "cluster"}}}
	}
	client := fake.NewSimpleClientset(mk("gitops-x"))
	if _, found, err := NewManager(client, "gitops-x").GetSecretOwnership(context.Background(), "c1"); err != nil || !found {
		t.Fatalf("manager in gitops-x did not find its Secret: found=%v err=%v", found, err)
	}
	if _, found, _ := NewManager(client, "argocd").GetSecretOwnership(context.Background(), "c1"); found {
		t.Fatal("manager in argocd found a Secret that lives in gitops-x")
	}
}
