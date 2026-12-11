package serverrender

import (
	"strings"
	"testing"
)

// One value, argocdNamespace, reaches the Role, the RoleBinding and the Pod
// env. Nothing in the render still says "argocd" as a namespace. The old
// name rbac.argocdNamespace keeps working, and the default render is the
// same as before (namespace argocd).
func TestArgoCDNamespaceIsOneSettingInTheServerChart(t *testing.T) {
	custom := renderChart(t, "--set", "argocdNamespace=gitops-x").Raw
	for _, bad := range []string{"namespace: argocd\n", `value: "argocd"`} {
		if strings.Contains(custom, bad) {
			t.Errorf("non-default argocdNamespace left %q in the render", bad)
		}
	}
	if n := strings.Count(custom, "namespace: gitops-x\n"); n < 2 {
		t.Errorf("Role and RoleBinding should be in gitops-x, found %d", n)
	}
	for _, want := range []string{
		"- name: ARGOCD_NAMESPACE\n              value: \"gitops-x\"",
		"- name: SHARKO_CONN_ARGOCD_NAMESPACE\n              value: \"gitops-x\"",
	} {
		if !strings.Contains(custom, want) {
			t.Errorf("render is missing %q", want)
		}
	}
	old := renderChart(t, "--set", "rbac.argocdNamespace=old-x").Raw
	if !strings.Contains(old, "namespace: old-x\n") {
		t.Errorf("the old name rbac.argocdNamespace stopped working")
	}
	def := renderChart(t).Raw
	if !strings.Contains(def, "namespace: argocd\n") || strings.Contains(def, "SHARKO_CONN_ARGOCD_NAMESPACE") {
		t.Errorf("default render changed: must stay in argocd with no connection namespace env")
	}
	for _, gone := range []string{"SHARKO_CLUSTER_REG_TYPE", "SHARKO_CLUSTER_REG_ARGOCD_NAMESPACE"} {
		if strings.Contains(def, gone) {
			t.Errorf("%s is dead and must not be rendered", gone)
		}
	}
}
