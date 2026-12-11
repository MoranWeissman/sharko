package service

import "testing"

// The ArgoCD URL lookup searches the one setting's namespace when the
// connection names none.
func TestDiscoveryNamespaceUsesTheOneSetting(t *testing.T) {
	t.Setenv("SHARKO_ARGOCD_NAMESPACE", "")
	t.Setenv("ARGOCD_NAMESPACE", "gitops-x")
	if got := discoveryNamespace(""); got != "gitops-x" {
		t.Fatalf("got %q, want gitops-x", got)
	}
	if got := discoveryNamespace("conn-ns"); got != "conn-ns" {
		t.Fatalf("got %q, want conn-ns", got)
	}
}
