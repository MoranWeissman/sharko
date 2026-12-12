// Command sweep deletes the kind clusters the install suite made, and only
// those: the name starts with "sharko-inst-" AND the nodes carry the label
// install.sharko.dev/test=true. It is what `make test-install-clean` and the
// CI cleanup step run. It never calls docker container prune and never reads
// the user's default kubeconfig.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/MoranWeissman/sharko/tests/install"
)

func main() {
	dry := len(os.Args) > 1 && os.Args[1] == "--dry-run"
	out, err := exec.Command("kind", "get", "clusters").CombinedOutput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "kind get clusters: %v\n%s", err, out)
		os.Exit(1)
	}
	dir, err := os.MkdirTemp("", "sharko-inst-sweep-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer os.RemoveAll(dir)

	var all []install.Cluster
	for _, name := range strings.Fields(string(out)) {
		if !strings.HasPrefix(name, install.ClusterPrefix) {
			continue // not ours by name: never even look inside
		}
		kc := filepath.Join(dir, name+".kubeconfig")
		kb, err := exec.Command("kind", "get", "kubeconfig", "--name", name).Output() // #nosec G204 -- fixed program; name passed the install-suite prefix check above
		if err != nil {
			fmt.Printf("keep %s: no kubeconfig (%v)\n", name, err)
			continue
		}
		if err := os.WriteFile(kc, kb, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		lb, err := exec.Command("kubectl", "--kubeconfig", kc, "get", "nodes", "-o", // #nosec G204 -- fixed program; kc is a file this tool just wrote in its own temp folder
			`jsonpath={.items[*].metadata.labels.install\.sharko\.dev/test}`).Output()
		labels := map[string]string{}
		if err == nil {
			for _, v := range strings.Fields(string(lb)) {
				if v == install.ClusterLabelValue {
					labels[install.ClusterLabel] = v
				}
			}
		}
		all = append(all, install.Cluster{Name: name, Labels: labels})
	}
	del := install.ClustersToDelete(all)
	if len(del) == 0 {
		fmt.Println("no install-suite clusters found")
		return
	}
	failed := false
	for _, name := range del {
		if dry {
			fmt.Printf("would delete %s\n", name)
			continue
		}
		fmt.Printf("deleting %s\n", name)
		// #nosec G204 -- fixed program; name is on the delete list, which only holds install-suite clusters
		o, err := exec.Command("kind", "delete", "cluster", "--name", name,
			"--kubeconfig", filepath.Join(dir, name+".kubeconfig")).CombinedOutput()
		if err != nil {
			fmt.Printf("kind delete %s failed: %v\n%s", name, err, o)
			// #nosec G204 -- fixed program; same install-suite-only name as above
			o2, err2 := exec.Command("docker", "rm", "-f", name+"-control-plane").CombinedOutput()
			if err2 != nil {
				fmt.Printf("docker rm -f fallback failed: %v\n%s", err2, o2)
				failed = true
			}
		}
	}
	if failed {
		os.Exit(1)
	}
}
