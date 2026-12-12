//go:build e2e && install

package install

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/tests/e2e/harness"
	"github.com/MoranWeissman/sharko/tests/install/docsteps"
)

// The suite does not carry its own copies of the commands a user types. It
// reads them out of the marked blocks in docs/site (see tests/install/docsteps)
// and runs those. This file is the one place where a block becomes a command.

// loadDocs reads and checks every marked block once, in step 0, so a missing
// or broken block fails in the first minute and not at minute 20.
func (s *suite) loadDocs() {
	s.t.Helper()
	if s.docs != nil {
		return
	}
	d, probs := docsteps.Load(filepath.Join(s.root, "docs", "site"), docsteps.Manifest)
	if len(probs) > 0 {
		var b strings.Builder
		for _, p := range probs {
			b.WriteString("  " + p.Error() + "\n")
		}
		s.t.Fatalf("the marked blocks in docs/site are not ready (%d problem(s)). The install suite runs these blocks, so it cannot start:\n%s", len(probs), b.String())
	}
	if err := d.CheckTokenBlock(); err != nil {
		s.t.Fatalf("%v", err)
	}
	s.docs = d
}

// docCmd binds the picked command of a marked block with this run's values.
// kv is pairs of key, value for values that belong to one call (cluster,
// addon, version, ...). The values every call has are added here.
func (s *suite) docCmd(id, pick string, kv ...string) docsteps.Bound {
	s.t.Helper()
	s.loadDocs()
	v := map[string]string{
		"chart":      s.chartTgz,
		"image-repo": s.imageRepo,
		"image-tag":  s.imageTag,
		// ArgoCD's namespace and chart version are the run's (see variants.go).
		"argocd-ns":            s.argoNS,
		"argocd-chart-version": s.argoChartVer,
	}
	if s.sharkoPF != nil {
		v["server"] = s.sharkoPF.URL()
	}
	if len(kv)%2 != 0 {
		s.t.Fatalf("docCmd(%s): odd number of key/value arguments", id)
	}
	for i := 0; i < len(kv); i += 2 {
		v[kv[i]] = kv[i+1]
	}
	b, err := s.docs.Bind(id, pick, v)
	if err != nil {
		s.t.Fatalf("%s", s.redact(err.Error()))
	}
	return b
}

// sayDocs writes where a command came from, and the command, in the transcript.
func (s *suite) sayDocs(b docsteps.Bound) {
	if s.transcript == nil {
		return
	}
	fmt.Fprintf(s.transcript, "# %s\n$ %s\n", b.Source(), s.redact(b.Text()))
}

// docKubectl runs a docs kubectl command against ONE cluster. The suite adds
// the cluster's own --kubeconfig; a docs block cannot name a cluster.
func (s *suite) docKubectl(c harness.KindCluster, b docsteps.Bound) runResult {
	s.t.Helper()
	if b.Words[0] != "kubectl" {
		s.t.Fatalf("%s: this is not a kubectl command: %s", b.Source(), s.redact(b.Text()))
	}
	s.sayDocs(b)
	full := append([]string{"--kubeconfig", c.Kubeconfig, "--request-timeout", "30s"}, b.Args()...)
	r := s.run(5*time.Minute, "", nil, "", "kubectl", full...)
	if !b.PipeBase64 { // its output is a password, only base64-coded
		s.echoResult(r)
	}
	return r
}

func (s *suite) docKubectlOK(c harness.KindCluster, b docsteps.Bound) string {
	s.t.Helper()
	r := s.docKubectl(c, b)
	if r.Err != nil {
		s.t.Fatalf("%s\n`%s` (cluster %s) failed: %v\n%s", b.Source(), s.redact(b.Text()), c.Name, s.redact(r.Err.Error()), s.redact(tail(r.Out, 3000)))
	}
	return r.Out
}

// docHelm runs a docs helm command against one cluster's own kubeconfig.
func (s *suite) docHelm(c harness.KindCluster, timeout time.Duration, b docsteps.Bound) runResult {
	s.t.Helper()
	if b.Words[0] != "helm" {
		s.t.Fatalf("%s: this is not a helm command: %s", b.Source(), s.redact(b.Text()))
	}
	s.sayDocs(b)
	full := append([]string{"--kubeconfig", c.Kubeconfig}, b.Args()...)
	r := s.run(timeout, "", nil, "", "helm", full...)
	s.echoResult(r)
	return r
}

func (s *suite) echoResult(r runResult) {
	if s.transcript == nil {
		return
	}
	fmt.Fprintf(s.transcript, "%s", s.redact(tail(r.Out, 4000)))
	if r.Err != nil {
		fmt.Fprintf(s.transcript, "[exit: %s]\n", s.redact(r.Err.Error()))
	}
	fmt.Fprintln(s.transcript)
}
