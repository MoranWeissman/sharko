package orchestrator

import (
	"strings"
	"testing"
)

// The engine pin is written into the ArgoCD the operator named, not
// always "argocd", and tells the engine chart the same namespace.
func TestBuildEnginePin_NonDefaultArgoCDNamespace(t *testing.T) {
	pin := string(buildEnginePin(GitOpsConfig{RepoURL: "https://example.test/o/r.git", ArgoCDNamespace: "gitops-x"}, RepoPathsConfig{}))
	if strings.Contains(pin, "namespace: argocd\n") {
		t.Fatalf("pin still names namespace argocd:\n%s", pin)
	}
	if n := strings.Count(pin, "namespace: gitops-x\n"); n != 2 {
		t.Fatalf("want metadata and destination in gitops-x, found %d:\n%s", n, pin)
	}
	if !strings.Contains(pin, "- name: argocd.namespace\n            value: gitops-x\n") {
		t.Fatalf("pin does not pass argocd.namespace to the engine chart:\n%s", pin)
	}
}

// The one chart setting (env) is used when the connection names nothing.
func TestBuildEnginePin_ReadsTheOneSettingFromEnv(t *testing.T) {
	t.Setenv("ARGOCD_NAMESPACE", "from-env")
	pin := string(buildEnginePin(GitOpsConfig{RepoURL: "https://example.test/o/r.git"}, RepoPathsConfig{}))
	if !strings.Contains(pin, "namespace: from-env\n") || strings.Contains(pin, "namespace: argocd\n") {
		t.Fatalf("pin ignored ARGOCD_NAMESPACE:\n%s", pin)
	}
}

// Default: exactly as before, no extra engine parameter.
func TestBuildEnginePin_DefaultUnchanged(t *testing.T) {
	t.Setenv("ARGOCD_NAMESPACE", "")
	t.Setenv("SHARKO_ARGOCD_NAMESPACE", "")
	pin := string(buildEnginePin(GitOpsConfig{RepoURL: "https://example.test/o/r.git"}, RepoPathsConfig{}))
	if strings.Count(pin, "namespace: argocd\n") != 2 || strings.Contains(pin, "argocd.namespace") {
		t.Fatalf("default pin changed:\n%s", pin)
	}
}
