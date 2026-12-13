//go:build e2e && install

package install

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/tests/verifyinstall"
)

// ---------------------------------------------------------------------------
// The extra checks of the variants. They run after step 12 of TestInstallAndUse
// (the default variant has none), and they check only what a user can see.
// ---------------------------------------------------------------------------

// variantStepLimit is the time limit of the variant checks step.
func (s *suite) variantStepLimit() time.Duration {
	switch {
	case s.v.GitopsNS:
		return 12 * time.Minute // the user check may take 10 minutes
	case s.v.GitHub:
		return 5*time.Minute + s.v.GitWaitExtra
	default:
		return 3 * time.Minute
	}
}

// stepVariantChecks is the last step of a variant run.
func (s *suite) stepVariantChecks() {
	switch {
	case s.v.GitopsNS:
		s.gitopsNSChecks()
	case s.v.Oldest:
		s.oldestChecks()
	case s.v.GitHub:
		s.requireGitHubClean()
	}
}

// requireConnectionNamespace reads the saved connection the way Settings does
// and requires the namespace field to be the run's ArgoCD namespace. It is the
// B2 check: an empty field saved as the default namespace after a connect with
// no --argocd-namespace.
func (s *suite) requireConnectionNamespace(when string) {
	s.t.Helper()
	var l struct {
		Connections []struct {
			Name            string `json:"name"`
			ArgocdNamespace string `json:"argocd_namespace"`
		} `json:"connections"`
	}
	s.api.call("GET", "/api/v1/connections", nil, &l, 200)
	for _, c := range l.Connections {
		if c.Name == "main" {
			if c.ArgocdNamespace != s.argoNS {
				s.t.Fatalf("%s: the saved connection says the ArgoCD namespace is %q, but Sharko was installed with argocdNamespace=%s and connect left --argocd-namespace out, so it must say %q", when, c.ArgocdNamespace, s.argoNS, s.argoNS)
			}
			return
		}
	}
	s.t.Fatalf("%s: no connection called main in GET /api/v1/connections", when)
}

// kubectlLines runs a kubectl read and returns the non-empty lines.
func (s *suite) kubectlLines(args ...string) []string {
	s.t.Helper()
	out := s.kubectlOK(s.hub, args...)
	var l []string
	for _, x := range strings.Split(out, "\n") {
		if x = strings.TrimSpace(x); x != "" {
			l = append(l, x)
		}
	}
	return l
}

// gitopsNSChecks are checks 5 to 7, 9 and 10 of the gitops-ns run (checks 1 to
// 4 are in steps 3, 6 and 8, and 8 is steps 9 to 12 running with the field).
func (s *suite) gitopsNSChecks() {
	t := s.t
	ns := s.argoNS

	// 5. The engine pin a user can read says the namespace twice, and the engine app is good in it.
	pin := s.giteaFileText("sharko-engine.yaml")
	for _, want := range []*regexp.Regexp{
		regexp.MustCompile(`(?m)^  namespace: ` + regexp.QuoteMeta(ns) + `$`),
		regexp.MustCompile(`(?m)^    namespace: ` + regexp.QuoteMeta(ns) + `$`),
		regexp.MustCompile(`- name: argocd\.namespace\s+value: ` + regexp.QuoteMeta(ns) + `\b`),
	} {
		if !want.MatchString(pin) {
			t.Fatalf("sharko-engine.yaml in Git does not say the namespace %s (looked for %s):\n%s", ns, want, pin)
		}
	}
	s.waitAppsGood(time.Minute, "sharko-engine")

	// 6. The engine's AppProject and every ApplicationSet are in the run's namespace, and nowhere else.
	for _, kind := range []string{"appprojects.argoproj.io", "applicationsets.argoproj.io", "applications.argoproj.io"} {
		lines := s.kubectlLines("get", kind, "-A", "-o", `jsonpath={range .items[*]}{.metadata.namespace}/{.metadata.name}{"\n"}{end}`)
		if len(lines) == 0 {
			t.Fatalf("no %s at all", kind)
		}
		for _, l := range lines {
			if !strings.HasPrefix(l, ns+"/") {
				t.Fatalf("%s %s is not in the namespace %s. All ArgoCD objects of this install must be there.", kind, l, ns)
			}
		}
		if kind == "appprojects.argoproj.io" {
			found := false
			for _, l := range lines {
				found = found || l == ns+"/sharko-addons"
			}
			if !found {
				t.Fatalf("the AppProject sharko-addons is not in %s. AppProjects: %v", ns, lines)
			}
		}
	}

	// 7. Sharko's Role and RoleBinding for ArgoCD Secrets, and the cluster Secrets (names and labels only), are in the namespace.
	roles := strings.Join(s.kubectlLines("get", "role,rolebinding", "-n", ns, "-o", "name"), "\n")
	for _, want := range []string{"role.rbac.authorization.k8s.io/sharko-argocd-secrets", "rolebinding.rbac.authorization.k8s.io/sharko-argocd-secrets"} {
		if !strings.Contains(roles, want) {
			t.Fatalf("%s is not in the namespace %s. Found:\n%s", want, ns, roles)
		}
	}
	secrets := strings.Join(s.kubectlLines("get", "secrets", "-n", ns, "-l", "argocd.argoproj.io/secret-type=cluster", "-o", `jsonpath={range .items[*]}{.metadata.name}{"\n"}{end}`), "\n")
	for _, n := range []string{"spoke1", "spoke2"} {
		if !strings.Contains(secrets, n) {
			t.Fatalf("no ArgoCD cluster Secret for %s in %s. Found:\n%s", n, ns, secrets)
		}
	}

	// 9. Nothing made or used a namespace called argocd. This catches a new hard-coded one.
	r := s.kubectl(s.hub, "get", "namespace", defaultArgoNS)
	if r.Err == nil || !strings.Contains(r.Out, "NotFound") {
		t.Fatalf("the namespace %s exists on the hub, but ArgoCD is in %s and nothing in Sharko, its chart or the engine should make or use %s:\n%s", defaultArgoNS, ns, defaultArgoNS, tail(r.Out, 400))
	}

	// 10. The user check of "Check your install", against spoke1 of this install.
	s.userCheck()
}

// userCheck runs `make verify-install`'s own code (tests/verifyinstall) against
// this install: the suite's port-forward, spoke1, the admin login, and the
// spoke's own kubeconfig file (so no context is ever named).
func (s *suite) userCheck() {
	s.t.Helper()
	w := &transcriptWriter{s: s}
	fmt.Fprintf(s.transcript, "# Check your install (docs/site/getting-started/check-your-install.md), the docs way\n")
	cfg := verifyinstall.Config{
		URL: s.sharkoPF.URL(), Cluster: "spoke1", User: "admin", Password: s.adminPass,
		CLI: s.cliPath, Kubeconfig: s.spoke1.Kubeconfig, Timeout: 10 * time.Minute,
		DocsRoot: filepath.Join(s.root, "docs", "site"), WorkDir: filepath.Join(s.runDir, "verify"),
	}
	if err := verifyinstall.Run(context.Background(), cfg, w); err != nil {
		s.t.Fatalf("the user check failed:\n%s", s.redact(err.Error()))
	}
	if !strings.Contains(w.String(), "Your Sharko install works: it added a test add-on to spoke1, saw it run, and removed it.") {
		s.t.Fatalf("the user check did not print its one-line result:\n%s", s.redact(w.String()))
	}
	// Nothing left in the cluster: no pod in sharko-verify, and no application of it.
	r := s.kubectl(s.spoke1, "get", "pods", "-n", "sharko-verify", "-o", "name")
	if r.Err == nil && strings.TrimSpace(r.Out) != "" {
		s.t.Fatalf("the user check left pods in sharko-verify on spoke1:\n%s", r.Out)
	}
	if apps, err := s.argoApps(); err == nil {
		for n := range apps {
			if strings.Contains(n, "sharko-verify") {
				s.t.Fatalf("the user check left the ArgoCD application %s", n)
			}
		}
	}
}

// transcriptWriter keeps what the user check prints, hides secrets, and writes it to the transcript.
type transcriptWriter struct {
	s   *suite
	buf strings.Builder
}

func (w *transcriptWriter) Write(p []byte) (int, error) {
	w.buf.Write(p)
	if w.s.transcript != nil {
		fmt.Fprint(w.s.transcript, w.s.redact(string(p)))
	}
	return len(p), nil
}

func (w *transcriptWriter) String() string { return w.buf.String() }

// oldestChecks are the checks that the oldest tested ArgoCD really runs: the
// version ArgoCD itself reports (checked at install), and the version Sharko
// reports on the System page data, inside the tested range.
func (s *suite) oldestChecks() {
	t := s.t
	var ov struct {
		ControlPlane struct {
			ArgocdVersion string `json:"argocd_version"`
		} `json:"control_plane"`
	}
	s.waitFor(time.Minute, "the System page data shows the ArgoCD version", func() string {
		st, b, err := s.api.do("GET", "/api/v1/observability/overview", nil)
		if err != nil || st != 200 {
			return fmt.Sprintf("status %d err %v", st, err)
		}
		_ = json.Unmarshal(b, &ov)
		if ov.ControlPlane.ArgocdVersion == "" {
			return "control_plane.argocd_version is empty"
		}
		return ""
	})
	got := strings.TrimPrefix(ov.ControlPlane.ArgocdVersion, "v")
	if !sameVersion(got, s.argoWant) {
		t.Fatalf("the System page data says ArgoCD %s, but this run installed %s (the first tested version in %s)", ov.ControlPlane.ArgocdVersion, s.argoWant, testedRangeFile)
	}
	min, max := s.testedMinMax()
	if cmpMinor(got, min) < 0 || cmpMinor(got, max) > 0 {
		t.Fatalf("ArgoCD %s is outside the tested range %s to %s that the System page shows", got, min, max)
	}
}

func (s *suite) testedMinMax() (string, string) {
	b, err := os.ReadFile(filepath.Join(s.root, filepath.FromSlash(testedRangeFile)))
	must(s.t, err)
	var r struct {
		Min string `json:"tested_min"`
		Max string `json:"tested_max"`
	}
	must(s.t, json.Unmarshal(b, &r))
	return strings.TrimPrefix(r.Min, "v"), strings.TrimPrefix(r.Max, "v")
}

// cmpMinor compares two versions by major and minor only, as the System page does.
// sameVersion says whether got is the version want, comparing whole numbers
// (3.3.1 is not 3.3.10). A leading v and anything after "+" or "-" (build
// text) are ignored. A want with fewer numbers (3.3) matches every patch of it.
func sameVersion(got, want string) bool {
	nums := func(v string) []string {
		v = strings.TrimPrefix(v, "v")
		if i := strings.IndexAny(v, "+-"); i >= 0 {
			v = v[:i]
		}
		return strings.Split(v, ".")
	}
	g, w := nums(got), nums(want)
	if len(w) > len(g) || len(w) == 0 || w[0] == "" {
		return false
	}
	for i := range w {
		if g[i] != w[i] {
			return false
		}
	}
	return true
}

func cmpMinor(a, b string) int {
	pa, pb := minorOf(a), minorOf(b)
	for i := 0; i < 2; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func minorOf(v string) [2]int {
	p := strings.Split(strings.TrimPrefix(v, "v"), ".")
	var out [2]int
	for i := 0; i < 2 && i < len(p); i++ {
		out[i], _ = strconv.Atoi(p[i])
	}
	return out
}
