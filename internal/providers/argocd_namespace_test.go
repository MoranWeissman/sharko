package providers

import "testing"

// One setting, every reader: the chart's ARGOCD_NAMESPACE reaches the
// cluster-test provider, and the old env still wins when set.
func TestResolveArgoCDNamespace_Order(t *testing.T) {
	t.Setenv(DeprecatedArgoCDNamespaceEnv, "")
	t.Setenv(ChartArgoCDNamespaceEnv, "")
	if got := ResolveArgoCDNamespace(); got != "argocd" {
		t.Fatalf("default = %q, want argocd", got)
	}
	t.Setenv(ChartArgoCDNamespaceEnv, "chart-ns")
	if got := ResolveArgoCDNamespace(); got != "chart-ns" {
		t.Fatalf("chart env = %q, want chart-ns", got)
	}
	if got := resolveArgoCDNamespaceTyped(ClusterTestProviderConfig{}); got != "chart-ns" {
		t.Fatalf("cluster-test reader = %q, want chart-ns", got)
	}
	t.Setenv(DeprecatedArgoCDNamespaceEnv, "old-ns")
	if got := ResolveArgoCDNamespace(); got != "old-ns" {
		t.Fatalf("old env = %q, want old-ns", got)
	}
}
