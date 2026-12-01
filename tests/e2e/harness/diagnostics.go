//go:build e2e

package harness

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// DiagDirEnv names the folder where a failed kind-backed test saves what its
// own clusters looked like, just before the harness deletes them. Use an
// absolute path: go test runs every test binary from its own package folder,
// so a relative path lands under tests/e2e/<package>/. When it is empty
// (the default on a laptop) nothing is saved.
//
// CI sets it to $GITHUB_WORKSPACE/_dist/kind-diagnostics and uploads that
// folder when the job fails. Before this, the only diagnostics step ran after
// the job, when t.Cleanup had already deleted every cluster, so the uploaded
// folder only ever said "No kind clusters found."
const DiagDirEnv = "E2E_DIAG_DIR"

const (
	// diagCmdTimeout caps every single kubectl/docker command, so a cluster
	// whose API server is gone cannot hold teardown for long.
	diagCmdTimeout = 45 * time.Second
	// diagExportTimeout caps `kind export logs`, which copies the node's
	// journal, kubelet and containerd logs and takes longer.
	diagExportTimeout = 3 * time.Minute
	// diagRequestTimeout is passed to kubectl so one hung call gives up on
	// its own before diagCmdTimeout kills it.
	diagRequestTimeout = "20s"
)

var unsafePathChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// diagFolderName turns a test name ("TestA/sub case") into one folder name.
func diagFolderName(testName string) string {
	s := unsafePathChars.ReplaceAllString(testName, "_")
	s = strings.Trim(s, "_.")
	if s == "" {
		return "unnamed-test"
	}
	return s
}

// SaveFailureDiagnostics writes, for each cluster, the node status, every pod,
// the events, the ArgoCD pods and logs, the kube-system pods and the kind
// node logs (kubelet, containerd, journal), plus a snapshot of the host (CPU,
// memory, load, running containers). It is what tells a slow node apart from
// a slow image pull or an ArgoCD crash.
//
// It does nothing unless E2E_DIAG_DIR is set. It never fails the test and
// never reads Secrets. Every kubectl call names the cluster's own kubeconfig
// file (and KUBECONFIG points at that same file), so it can never reach the
// default kube context of the machine it runs on.
//
// DestroyTopology calls it when the test has failed, and ProvisionTopology
// calls it before rolling back a provision that failed.
func SaveFailureDiagnostics(t *testing.T, clusters []KindCluster) {
	t.Helper()
	root := os.Getenv(DiagDirEnv)
	if root == "" || len(clusters) == 0 {
		return
	}
	req := ProvisionRequest{}.resolved()
	base := filepath.Join(root, diagFolderName(t.Name()))
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Logf("harness: could not make diagnostics folder %s: %v", base, err)
		return
	}
	t.Logf("harness: test failed, saving diagnostics for %s under %s",
		strings.Join(clusterNames(clusters), ", "), base)
	saveHostDiagnostics(base)
	for _, c := range clusters {
		saveClusterDiagnostics(t, filepath.Join(base, c.Name), c, req)
	}
	t.Logf("harness: diagnostics saved under %s", base)
}

// saveHostDiagnostics records how busy the runner was. Several kind nodes on
// one small runner was the cause of the "node not Ready" failures, so this is
// the first thing to look at.
func saveHostDiagnostics(base string) {
	dockerBin := defaultDockerBinName
	if v := os.Getenv("E2E_DOCKER_BIN"); v != "" {
		dockerBin = v
	}
	var b strings.Builder
	fmt.Fprintf(&b, "saved at %s\n", time.Now().UTC().Format(time.RFC3339))
	for _, c := range [][]string{
		{"nproc"},
		{"cat", "/proc/loadavg"},
		{"free", "-m"},
		{"df", "-h"},
		{dockerBin, "ps", "-a", "--format", "table {{.Names}}\t{{.Status}}\t{{.Image}}"},
		{dockerBin, "stats", "--no-stream"},
	} {
		fmt.Fprintf(&b, "\n$ %s\n", strings.Join(c, " "))
		b.Write(runDiag(nil, diagCmdTimeout, c[0], c[1:]...))
	}
	writeDiag(filepath.Join(base, "host.txt"), []byte(b.String()))
}

func saveClusterDiagnostics(t *testing.T, dir string, c KindCluster, req ProvisionRequest) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Logf("harness: could not make diagnostics folder %s: %v", dir, err)
		return
	}

	// kind export logs needs only docker, so it works even when the API
	// server never came up. It holds the kubelet and containerd logs, which
	// say why a node stayed NotReady.
	exportDir := filepath.Join(dir, "kind-export")
	writeDiag(filepath.Join(dir, "kind-export.txt"),
		runDiag(nil, diagExportTimeout, req.KindBinary, "export", "logs", exportDir, "--name", c.Name))

	kubeconfig, done := diagKubeconfig(c, req)
	defer done()
	if kubeconfig == "" {
		writeDiag(filepath.Join(dir, "kubectl-skipped.txt"),
			[]byte("no kubeconfig for this cluster (kind never wrote one), so no kubectl output\n"))
		return
	}
	env := append(os.Environ(), "KUBECONFIG="+kubeconfig)
	k := func(args ...string) []byte {
		full := append([]string{"--kubeconfig", kubeconfig, "--request-timeout", diagRequestTimeout}, args...)
		return runDiag(env, diagCmdTimeout, req.KubectlBinary, full...)
	}

	// One quick check first: when the API server does not answer, every other
	// call would only wait for its own timeout.
	readyz := k("get", "--raw", "/readyz?verbose")
	writeDiag(filepath.Join(dir, "apiserver-readyz.txt"), readyz)
	if !strings.Contains(string(readyz), "readyz check passed") {
		writeDiag(filepath.Join(dir, "kubectl-skipped.txt"),
			[]byte("the API server did not answer /readyz, so the other kubectl calls were skipped; see kind-export/ for the node logs\n"))
		return
	}

	writeDiag(filepath.Join(dir, "nodes.txt"), k("get", "nodes", "-o", "wide"))
	writeDiag(filepath.Join(dir, "nodes-describe.txt"), k("describe", "nodes"))
	writeDiag(filepath.Join(dir, "pods.txt"), k("get", "pods", "-A", "-o", "wide"))
	writeDiag(filepath.Join(dir, "events.txt"), k("get", "events", "-A", "--sort-by=.lastTimestamp"))
	writeDiag(filepath.Join(dir, "kube-system-pods-describe.txt"), k("-n", "kube-system", "describe", "pods"))
	writeDiag(filepath.Join(dir, "kindnet.log"),
		k("-n", "kube-system", "logs", "-l", "app=kindnet", "--all-containers", "--prefix", "--tail=300"))
	writeDiag(filepath.Join(dir, "argocd-pods-describe.txt"), k("-n", "argocd", "describe", "pods"))
	for _, name := range []string{"argocd-server", "argocd-repo-server", "argocd-application-controller"} {
		writeDiag(filepath.Join(dir, name+".log"), argocdLogs(k, name, false))
		writeDiag(filepath.Join(dir, name+".previous.log"), argocdLogs(k, name, true))
	}
}

// argocdLogs reads one ArgoCD component's logs. The application controller is
// a StatefulSet in current ArgoCD and a Deployment in old ones, so both are
// tried.
func argocdLogs(k func(args ...string) []byte, name string, previous bool) []byte {
	var out []byte
	for _, kind := range []string{"deploy", "statefulset"} {
		args := []string{"-n", "argocd", "logs", kind + "/" + name, "--all-containers", "--tail=300"}
		if previous {
			args = append(args, "--previous")
		}
		got := k(args...)
		if !strings.HasPrefix(string(got), "command failed:") {
			return got
		}
		out = append(out, got...)
	}
	return out
}

// diagKubeconfig returns a kubeconfig file for the cluster and a function that
// removes any temporary copy. It is the harness's own file when it exists.
// When provisioning stopped before kind wrote it, kind is asked for one, and
// that copy goes to a temp file outside the diagnostics folder, so no cluster
// credential is ever uploaded. Returns "" when neither works.
func diagKubeconfig(c KindCluster, req ProvisionRequest) (string, func()) {
	nothing := func() {}
	if c.Kubeconfig != "" {
		if st, err := os.Stat(c.Kubeconfig); err == nil && st.Size() > 0 {
			return c.Kubeconfig, nothing
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), diagCmdTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, req.KindBinary, "get", "kubeconfig", "--name", c.Name).Output()
	if err != nil || len(out) == 0 {
		return "", nothing
	}
	f, err := os.CreateTemp("", "sharko-e2e-diag-*.kubeconfig")
	if err != nil {
		return "", nothing
	}
	remove := func() { _ = os.Remove(f.Name()) }
	if _, err := f.Write(out); err != nil {
		_ = f.Close()
		remove()
		return "", nothing
	}
	if err := f.Close(); err != nil {
		remove()
		return "", nothing
	}
	return f.Name(), remove
}

// runDiag runs one command with a time limit and returns what it printed.
// A failure is written into the output instead of being returned, so the
// caller always has something to save and never stops.
func runDiag(env []string, timeout time.Duration, name string, args ...string) []byte {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if env != nil {
		cmd.Env = env
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return append([]byte(fmt.Sprintf("command failed: %v\n", err)), out...)
	}
	return out
}

func writeDiag(path string, data []byte) {
	_ = os.WriteFile(path, data, 0o644)
}
