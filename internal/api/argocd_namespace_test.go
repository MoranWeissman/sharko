package api

import "testing"

// discover-argocd searches the namespace from the one setting when the
// request names none; a named one wins.
func TestDiscoverArgocdNamespaceUsesTheOneSetting(t *testing.T) {
	t.Setenv("SHARKO_ARGOCD_NAMESPACE", "")
	t.Setenv("ARGOCD_NAMESPACE", "gitops-x")
	if got := discoverArgocdNamespace(""); got != "gitops-x" {
		t.Fatalf("got %q, want gitops-x", got)
	}
	if got := discoverArgocdNamespace("named"); got != "named" {
		t.Fatalf("got %q, want named", got)
	}
}
