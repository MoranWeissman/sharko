//go:build e2e

package harness

// diagnostics_test.go proves, with no kind and no docker, that a failed test
// saves its own clusters' state BEFORE DestroyTopology deletes them, that it
// only ever talks to those clusters through their own kubeconfig file, and
// that a passing test saves nothing. kind, kubectl and docker are small shell
// stubs that write down every call.
//
// t.Failed() cannot be faked from inside a passing test, so the failing test
// runs as a child process of this test binary (TestDiagnosticsChild).

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const diagChildEnv = "SHARKO_DIAG_CHILD"

const stubKind = `#!/bin/sh
echo "kind $*" >> "$STUB_LOG"
case "$1 $2" in
  "get clusters") echo "$STUB_CLUSTER" ;;
  "export logs") mkdir -p "$3" && echo "stub kubelet: node not ready" > "$3/kubelet.log" ;;
esac
exit 0
`

const stubKubectl = `#!/bin/sh
echo "kubectl KUBECONFIG=$KUBECONFIG $*" >> "$STUB_LOG"
case "$*" in
  *"--raw /readyz"*) echo "[+]ping ok"; echo "readyz check passed" ;;
  *"get nodes -o wide"*) echo "NAME STATUS"; echo "stub-node NotReady" ;;
  *"get events"*) echo "stub event: kubelet is not ready" ;;
  *"deploy/argocd-application-controller"*) echo "not found" >&2; exit 1 ;;
  *"logs deploy/argocd-server"*) echo "stub argocd-server log" ;;
  *) echo "stub: $*" ;;
esac
exit 0
`

const stubDocker = `#!/bin/sh
echo "docker $*" >> "$STUB_LOG"
echo "stub docker"
exit 0
`

// TestDiagnosticsChild is the child process. It does nothing in a normal run.
func TestDiagnosticsChild(t *testing.T) {
	mode := os.Getenv(diagChildEnv)
	if mode == "" {
		t.Skip("only runs as the child of TestFailedTestSavesItsClustersBeforeTheyAreDeleted")
	}
	c := KindCluster{
		Name:       os.Getenv("STUB_CLUSTER"),
		Kubeconfig: os.Getenv("STUB_KUBECONFIG"),
		Role:       "mgmt",
	}
	t.Cleanup(func() { DestroyTopology(t, []KindCluster{c}) })
	if mode == "fail" {
		t.Error("child test fails on purpose")
	}
}

func TestFailedTestSavesItsClustersBeforeTheyAreDeleted(t *testing.T) {
	if os.Getenv(diagChildEnv) != "" {
		t.Skip("child process")
	}
	const cluster = "sharko-e2e-mgmt-stub1"

	run := func(t *testing.T, mode string, withDiagDir bool) (diagDir, log, kubeconfig string, failed bool) {
		t.Helper()
		dir := t.TempDir()
		bin := filepath.Join(dir, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, body := range map[string]string{"kind": stubKind, "kubectl": stubKubectl, "docker": stubDocker} {
			if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		kubeconfig = filepath.Join(dir, cluster+".kubeconfig")
		if err := os.WriteFile(kubeconfig, []byte("apiVersion: v1\nkind: Config\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		log = filepath.Join(dir, "calls.log")
		diagDir = filepath.Join(dir, "diag")

		cmd := exec.Command(os.Args[0], "-test.run", "^TestDiagnosticsChild$", "-test.count", "1")
		env := []string{}
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, DiagDirEnv+"=") && !strings.HasPrefix(kv, "KUBECONFIG=") {
				env = append(env, kv)
			}
		}
		env = append(env,
			diagChildEnv+"="+mode,
			"E2E_KIND_BIN="+filepath.Join(bin, "kind"),
			"E2E_KUBECTL_BIN="+filepath.Join(bin, "kubectl"),
			"E2E_DOCKER_BIN="+filepath.Join(bin, "docker"),
			"STUB_LOG="+log,
			"STUB_CLUSTER="+cluster,
			"STUB_KUBECONFIG="+kubeconfig,
			// A kubeconfig the diagnostics must never use.
			"KUBECONFIG="+filepath.Join(dir, "the-default-context-must-not-be-used"),
		)
		if withDiagDir {
			env = append(env, DiagDirEnv+"="+diagDir)
		}
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if _, isExit := err.(*exec.ExitError); err != nil && !isExit {
			t.Fatalf("child did not run: %v\n%s", err, out)
		}
		return diagDir, log, kubeconfig, err != nil
	}

	readLog := func(t *testing.T, path string) []string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}

	t.Run("a failed test saves its clusters, then they are deleted", func(t *testing.T) {
		diagDir, logPath, kubeconfig, failed := run(t, "fail", true)
		if !failed {
			t.Fatal("the child test should have failed")
		}
		saved := filepath.Join(diagDir, "TestDiagnosticsChild", cluster)
		for file, want := range map[string]string{
			"nodes.txt":                "stub-node NotReady",
			"events.txt":               "kubelet is not ready",
			"argocd-server.log":        "stub argocd-server log",
			"kind-export/kubelet.log":  "node not ready",
			"nodes-describe.txt":       "describe nodes",
			"argocd-pods-describe.txt": "-n argocd describe pods",
		} {
			b, err := os.ReadFile(filepath.Join(saved, file))
			if err != nil {
				t.Errorf("%s was not saved: %v", file, err)
				continue
			}
			if !strings.Contains(string(b), want) {
				t.Errorf("%s = %q, want it to hold %q", file, b, want)
			}
		}
		if _, err := os.Stat(filepath.Join(diagDir, "TestDiagnosticsChild", "host.txt")); err != nil {
			t.Errorf("host.txt was not saved: %v", err)
		}
		if matches, _ := filepath.Glob(filepath.Join(diagDir, "*", "*", "*kubeconfig*")); len(matches) > 0 {
			t.Errorf("a kubeconfig was copied into the uploaded folder: %v", matches)
		}

		lines := readLog(t, logPath)
		deleteAt, exportAt, nodesAt := -1, -1, -1
		for i, l := range lines {
			switch {
			case strings.HasPrefix(l, "kind delete cluster --name "+cluster) && deleteAt < 0:
				deleteAt = i
			case strings.HasPrefix(l, "kind export logs ") && strings.HasSuffix(l, "--name "+cluster):
				exportAt = i
			case strings.HasPrefix(l, "kubectl ") && strings.Contains(l, "get nodes -o wide"):
				nodesAt = i
			}
			if strings.HasPrefix(l, "kubectl ") {
				if !strings.HasPrefix(l, "kubectl KUBECONFIG="+kubeconfig+" --kubeconfig "+kubeconfig+" ") {
					t.Errorf("a kubectl call did not use the cluster's own kubeconfig: %s", l)
				}
			}
		}
		if deleteAt < 0 || exportAt < 0 || nodesAt < 0 {
			t.Fatalf("missing calls (delete %d, export %d, nodes %d):\n%s", deleteAt, exportAt, nodesAt, strings.Join(lines, "\n"))
		}
		if exportAt > deleteAt || nodesAt > deleteAt {
			t.Errorf("diagnostics ran after the cluster was deleted:\n%s", strings.Join(lines, "\n"))
		}
	})

	t.Run("a passing test saves nothing", func(t *testing.T) {
		diagDir, logPath, _, failed := run(t, "pass", true)
		if failed {
			t.Fatal("the child test should have passed")
		}
		if _, err := os.Stat(diagDir); !os.IsNotExist(err) {
			t.Errorf("a passing test made %s (err %v)", diagDir, err)
		}
		if got := strings.Join(readLog(t, logPath), "\n"); !strings.Contains(got, "kind delete cluster --name "+cluster) {
			t.Errorf("the cluster was not deleted:\n%s", got)
		}
	})

	t.Run("without E2E_DIAG_DIR nothing is saved", func(t *testing.T) {
		_, logPath, _, failed := run(t, "fail", false)
		if !failed {
			t.Fatal("the child test should have failed")
		}
		for _, l := range readLog(t, logPath) {
			if strings.HasPrefix(l, "kubectl ") || strings.HasPrefix(l, "kind export") {
				t.Errorf("diagnostics ran with no E2E_DIAG_DIR: %s", l)
			}
		}
	})
}
