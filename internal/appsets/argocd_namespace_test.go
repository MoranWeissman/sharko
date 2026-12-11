package appsets

import (
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
)

func TestNewDynamicReaderUsesTheNamespaceItIsGiven(t *testing.T) {
	c := fake.NewSimpleDynamicClient(runtime.NewScheme())
	if got := NewDynamicReader(c, "gitops-x").namespace; got != "gitops-x" {
		t.Fatalf("namespace = %q, want gitops-x", got)
	}
}
