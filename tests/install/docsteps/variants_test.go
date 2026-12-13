package docsteps

import (
	"strings"
	"testing"
)

// The ArgoCD namespace and chart version are the run's, so a run with ArgoCD
// in another namespace (or an older ArgoCD) uses the docs' own commands with
// those two values changed, and nothing else.
func TestArgoCDBlocksTakeTheRunsNamespaceAndVersion(t *testing.T) {
	d, probs := Load(repoDocs(t), Manifest)
	if len(probs) > 0 {
		t.Fatal(probs[0])
	}
	v := DummyValues(Manifest)
	v["argocd-ns"], v["argocd-chart-version"] = "gitops", "9.9.9"
	chartVer, err := d.ArgoCDChartVersion()
	if err != nil || chartVer == "" || chartVer == "9.9.9" {
		t.Fatalf("the docs' chart version: %q %v", chartVer, err)
	}
	for _, c := range []struct{ id, pick, want string }{
		{"argocd-helm", "install", "--namespace gitops"},
		{"argocd-helm", "install", "--version 9.9.9"},
		{"argocd-helm-test-setup", "", "--namespace gitops"},
		{"argocd-helm-test-setup", "", "--version 9.9.9"},
		{"argocd-wait", "", "-n gitops"},
		{"argocd-pods", "", "-n gitops"},
		{"argocd-account-apply", "", "-n gitops"},
		{"argocd-policy-apply", "", "-n gitops"},
	} {
		b, err := d.Bind(c.id, c.pick, v)
		if err != nil {
			t.Fatalf("%s: %v", c.id, err)
		}
		if !strings.Contains(b.Text(), c.want) {
			t.Errorf("%s: %q is not in %q", c.id, c.want, b.Text())
		}
		// Nothing else changes: the release name and the chart stay the docs'.
		if strings.HasPrefix(b.Text(), "helm install") && !strings.Contains(b.Text(), "helm install argocd argo/argo-cd") {
			t.Errorf("%s: the release name or the chart changed: %s", c.id, b.Text())
		}
		if strings.Contains(b.Text(), "-n argocd ") || strings.Contains(b.Text(), "--namespace argocd ") {
			t.Errorf("%s: still names the namespace argocd: %s", c.id, b.Text())
		}
	}
}

func TestSharkoInstallAndConnectForAnotherArgoCDNamespace(t *testing.T) {
	d, probs := Load(repoDocs(t), Manifest)
	if len(probs) > 0 {
		t.Fatal(probs[0])
	}
	v := DummyValues(Manifest)
	v["argocd-ns"] = "gitops"
	plain, err := d.Bind("install-sharko", "", v)
	if err != nil || strings.Contains(plain.Text(), "argocdNamespace") {
		t.Fatalf("the plain install must not set the namespace: %v %s", err, plain.Text())
	}
	ns, err := d.Bind("install-sharko", "argocd-ns", v)
	if err != nil || !strings.Contains(ns.Text(), "--set argocdNamespace=gitops") {
		t.Fatalf("the gitops-ns install must set argocdNamespace: %v %s", err, ns.Text())
	}
	// Besides that one setting, the two installs are the same.
	if strings.TrimSuffix(ns.Text(), " --set argocdNamespace=gitops") != plain.Text() {
		t.Fatalf("the gitops-ns install differs from the plain one by more than the one setting:\n%s\n%s", plain.Text(), ns.Text())
	}
	with, err := d.Bind("cli-connect", "", v)
	if err != nil || !strings.Contains(with.Text(), "--argocd-namespace gitops") {
		t.Fatalf("connect with the namespace: %v %s", err, with.Text())
	}
	without, err := d.Bind("cli-connect", "no-ns", v)
	if err != nil || strings.Contains(without.Text(), "--argocd-namespace") {
		t.Fatalf("connect without the namespace must leave the flag out: %v %s", err, without.Text())
	}
}
