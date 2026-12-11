package api

import (
	"testing"

	"github.com/MoranWeissman/sharko/internal/providers"
)

// Every API-side reader that used to default to a literal "argocd" goes
// through the one setting.
func TestArgoCDNamespaceReachesAPIReaders(t *testing.T) {
	t.Setenv("ARGOCD_NAMESPACE", "gitops-x")
	t.Setenv("SHARKO_ARGOCD_NAMESPACE", "")
	if got := providers.ResolveArgoCDNamespace(); got != "gitops-x" {
		t.Fatalf("resolver = %q", got)
	}
}
