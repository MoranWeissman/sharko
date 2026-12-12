//go:build e2e

package harness

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const (
	defaultArgoCDNamespace  = "argocd"
	defaultArgoCDInstallURL = "https://raw.githubusercontent.com/argoproj/argo-cd/stable/manifests/install.yaml"
	defaultArgoCDWait       = 6 * time.Minute
)

// argoCDInstallURL returns the upstream install-manifest URL. When
// E2E_ARGOCD_VERSION is set (a git ref of argoproj/argo-cd, e.g.
// "v2.14.11"), that ref replaces the default "stable" — the seam the
// weekly argocd-matrix workflow (V2-cleanup-57.1) uses to run this same
// suite pinned to each of the 3 newest ArgoCD minors. Follows the same
// E2E_* env-override convention as E2E_KIND_IMAGE / E2E_KUBECTL_BIN in
// kind.go.
func argoCDInstallURL() string {
	if v := os.Getenv("E2E_ARGOCD_VERSION"); v != "" {
		return "https://raw.githubusercontent.com/argoproj/argo-cd/" + v + "/manifests/install.yaml"
	}
	return defaultArgoCDInstallURL
}

// InstallArgoCD installs the standard upstream ArgoCD distribution into the
// given kind cluster. Idempotent — silently succeeds when ArgoCD is already
// installed.
//
// The implementation mirrors tests/e2e/setup.sh:
//   - kubectl create namespace argocd      (ignore "already exists")
//   - kubectl apply --server-side --force-conflicts -n argocd -f <install.yaml>
//   - kubectl wait --for=condition=available --timeout=300s deployment/argocd-server -n argocd
//
// Server-side apply is mandatory because the ApplicationSet CRD metadata
// exceeds the 256 KiB limit of client-side apply's last-applied-configuration
// annotation.
//
// NOT invoked by 7-1.2's hello-world tests (too slow — ~90s); lives in the
// harness so downstream story 7-1.4+ lifecycle tests can reuse it.
//
// Calls t.Fatalf on failure — does not return on error.
func InstallArgoCD(t *testing.T, cluster KindCluster) {
	t.Helper()
	if cluster.Kubeconfig == "" {
		t.Fatalf("InstallArgoCD: cluster.Kubeconfig is empty (cluster=%s)", cluster.Name)
	}

	kubectl := defaultKubectlBinFromEnv()
	ns := defaultArgoCDNamespace

	// Idempotent namespace create.
	{
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		out, err := exec.CommandContext(ctx, kubectl,
			"--kubeconfig", cluster.Kubeconfig,
			"create", "namespace", ns,
		).CombinedOutput()
		cancel()
		if err != nil && !strings.Contains(string(out), "AlreadyExists") {
			t.Fatalf("InstallArgoCD: create namespace %s: %v\noutput: %s", ns, err, out)
		}
	}

	// Server-side apply of the upstream install manifest.
	{
		installURL := argoCDInstallURL()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		out, err := exec.CommandContext(ctx, kubectl,
			"--kubeconfig", cluster.Kubeconfig,
			"apply",
			"--server-side", "--force-conflicts",
			"-n", ns,
			"-f", installURL,
		).CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("InstallArgoCD: apply manifest on %s: %v\noutput: %s", cluster.Name, err, out)
		}
		t.Logf("harness: argocd manifest applied on %s (source: %s)", cluster.Name, installURL)
	}

	// Wait for argocd-server deployment to become available.
	{
		ctx, cancel := context.WithTimeout(context.Background(), defaultArgoCDWait)
		out, err := exec.CommandContext(ctx, kubectl,
			"--kubeconfig", cluster.Kubeconfig,
			"wait",
			"--for=condition=available",
			"--timeout=300s",
			"-n", ns,
			"deployment/argocd-server",
		).CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("InstallArgoCD: wait for argocd-server on %s: %v\noutput: %s\n%s",
				cluster.Name, err, out, argoCDWaitDiagnostics(kubectl, cluster.Kubeconfig, ns))
		}
		t.Logf("harness: argocd-server available on %s", cluster.Name)
	}
}

// argoCDWaitDiagnostics gathers pod status, recent events and the
// argocd-server describe output so a failed wait explains itself in the test
// log (for example kube-proxy crashing with "too many open files", or
// `secret "argocd-redis" not found`). Best effort: each command has its own
// short timeout and its errors are printed, never fatal.
func argoCDWaitDiagnostics(kubectl, kubeconfig, ns string) string {
	cmds := [][]string{
		{"get", "pods", "-A", "-o", "wide"},
		{"get", "events", "-n", ns, "--sort-by=.lastTimestamp"},
		{"get", "events", "-n", "kube-system", "--sort-by=.lastTimestamp"},
		{"describe", "deployment/argocd-server", "-n", ns},
		{"describe", "pods", "-n", ns, "-l", "app.kubernetes.io/name=argocd-server"},
	}
	var b strings.Builder
	b.WriteString("---- argocd-server diagnostics ----\n")
	for _, args := range cmds {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		out, err := exec.CommandContext(ctx, kubectl,
			append([]string{"--kubeconfig", kubeconfig}, args...)...).CombinedOutput()
		cancel()
		b.WriteString("$ kubectl " + strings.Join(args, " ") + "\n")
		b.Write(out)
		if err != nil {
			b.WriteString("(error: " + err.Error() + ")\n")
		}
	}
	return b.String()
}
