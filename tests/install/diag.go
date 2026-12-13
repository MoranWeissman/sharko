//go:build e2e && install

package install

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/tests/e2e/harness"
)

// saveDiagnostics writes what is needed to see why the run failed, before the
// clusters are deleted. The cluster state itself (nodes, pods, events, ArgoCD
// logs) is saved by harness.DestroyTopology. This adds what is specific to a
// Sharko install.
//
// Nothing in here reads Secret data. Every file is cleaned of the credentials
// the suite knows before it is left on disk, because CI uploads this folder
// and the repository is public.
func (s *suite) saveDiagnostics() {
	base := os.Getenv(harness.DiagDirEnv)
	if base == "" || s.hub.Kubeconfig == "" {
		return
	}
	dir := filepath.Join(base, s.t.Name(), "install")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		s.t.Logf("could not make the diagnostics folder %s: %v", dir, err)
		return
	}
	w := func(name string, data string) {
		_ = os.WriteFile(filepath.Join(dir, name), []byte(s.redact(data)), 0o644)
	}
	k := func(args ...string) string {
		r := s.kubectl(s.hub, args...)
		if r.Err != nil {
			return "command failed: " + r.Err.Error() + "\n" + r.Out
		}
		return r.Out
	}
	w("sharko-pods.txt", k("get", "pods", "-n", sharkoNS, "-o", "wide"))
	w("sharko-pods-describe.txt", k("describe", "pods", "-n", sharkoNS))
	w("sharko-logs.txt", k("logs", "-n", sharkoNS, "deploy/sharko", "--all-containers", "--tail=2000"))
	w("sharko-logs-previous.txt", k("logs", "-n", sharkoNS, "deploy/sharko", "--all-containers", "--tail=2000", "--previous"))
	w("sharko-events.txt", k("get", "events", "-n", sharkoNS, "--sort-by=.lastTimestamp"))
	hs := s.helm(s.hub, time.Minute, "status", "sharko", "-n", sharkoNS)
	w("helm-status.txt", hs.Out)
	hv := s.helm(s.hub, time.Minute, "get", "values", "sharko", "-n", sharkoNS)
	w("helm-values.txt", hv.Out)
	w("argocd-applications.yaml", k("get", "applications.argoproj.io", "-n", s.argoNS, "-o", "yaml"))
	w("argocd-applicationsets.yaml", k("get", "applicationsets.argoproj.io", "-n", s.argoNS, "-o", "yaml"))
	w("gitea-pods-describe.txt", k("describe", "pods", "-n", giteaNS))
	w("gitea-logs.txt", k("logs", "-n", giteaNS, "deploy/gitea", "--tail=500"))
	for _, c := range []harness.KindCluster{s.spoke1, s.spoke2} {
		if c.Kubeconfig == "" {
			continue
		}
		r := s.kubectl(c, "get", "pods", "-A", "-o", "wide")
		w("spoke-"+c.Role+"-pods.txt", r.Out)
	}
	// What the S3 tests look at. Never Secret data: only names, labels and
	// annotations of the ArgoCD cluster Secrets (never .data), the pull
	// request list, and the users and keys as the CLI prints them (it never
	// prints a key value).
	if s.t.Name() != "TestInstallAndUse" {
		w("argocd-cluster-secrets.txt", k("get", "secrets", "-n", s.argoNS, "-l", "argocd.argoproj.io/secret-type=cluster",
			"-o", "custom-columns=NAME:.metadata.name,LABELS:.metadata.labels,ANNOTATIONS:.metadata.annotations"))
		if s.giteaPF != nil && s.giteaToken != "" {
			var prs []struct {
				Number int
				Title  string
				State  string
				Merged bool
			}
			if st, b, err := s.giteaAPI().do("GET", repoAPI("/pulls?state=all&limit=50"), nil); err == nil && st == 200 && json.Unmarshal(b, &prs) == nil {
				var sb strings.Builder
				for _, p := range prs {
					fmt.Fprintf(&sb, "#%d %s state=%s merged=%v\n", p.Number, p.Title, p.State, p.Merged)
				}
				w("gitea-pull-requests.txt", sb.String())
			}
		}
		if s.cliPath != "" && s.api != nil && s.sharkoPF != nil {
			for name, args := range map[string][]string{"sharko-users.txt": {"user", "list"}, "sharko-tokens.txt": {"token", "list"}} {
				r := s.run(time.Minute, "", []string{"SHARKO_CONFIG_DIR=" + s.cliDir}, "", s.cliPath, append(args, "--server", s.sharkoPF.URL())...)
				w(name, r.Out)
			}
		}
	}

	// A copy of the Git repo. The token goes in a header for this one command
	// and is never written into the copy's own config.
	if s.giteaPF != nil && s.giteaToken != "" {
		clone := filepath.Join(dir, "gitea-repo")
		_ = os.RemoveAll(clone)
		url := fmt.Sprintf("%s/%s/%s.git", s.giteaPF.URL(), giteaUser, giteaRepo)
		r := s.run(2*time.Minute, "", nil, "", "git", "-c", "http.extraHeader=Authorization: token "+s.giteaToken, "clone", "--quiet", url, clone)
		if r.Err != nil {
			// The forward may have dropped on the way down: open a fresh one, once.
			if fresh := s.giteaFreshForward(); fresh != nil {
				defer fresh.Stop()
				url = fmt.Sprintf("%s/%s/%s.git", fresh.URL(), giteaUser, giteaRepo)
				r = s.run(2*time.Minute, "", nil, "", "git", "-c", "http.extraHeader=Authorization: token "+s.giteaToken, "clone", "--quiet", url, clone)
			}
		}
		if r.Err != nil {
			w("gitea-clone-failed.txt", r.Out)
		}
	}
	if s.t.Name() == "TestUpgradeAndRollback" {
		// helm history and the user values of each revision (never the manifest:
		// it holds Secret data), the logs of each pod before each move, the probe.
		w("helm-history.txt", s.helm(s.hub, time.Minute, "history", "sharko", "-n", sharkoNS).Out)
		for _, pat := range []string{"sharko-logs-before-*.txt", "probe-*.txt", "helm-values-revision-*.txt"} {
			files, _ := filepath.Glob(filepath.Join(s.runDir, pat))
			for _, f := range files {
				if b, err := os.ReadFile(f); err == nil {
					w(filepath.Base(f), string(b))
				}
			}
		}
	}
	if s.t.Name() == "TestSetupWizard" {
		s.copyWizardOutput(dir)
	}
	for _, f := range []string{"cli-transcript.txt", "api-calls.txt", "timings.txt"} {
		if b, err := os.ReadFile(filepath.Join(s.runDir, f)); err == nil {
			w(f, string(b))
		}
	}
	s.cleanFolder(dir)
	s.t.Logf("diagnostics saved in %s", dir)
}

// cleanFolder reads every text file under dir once more and removes the
// credentials the suite knows. It is a second net for the first one.
func (s *suite) cleanFolder(dir string) {
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		if info.Size() > 64<<20 {
			// Not read, so not cleaned. Say which file, so a person can look.
			s.t.Logf("diagnostics: %s is over 64 MB, so the clean-up did not read it. Check it by hand before you share it.", p)
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		str := string(b)
		// Sharko prints its first admin password in its log on the first start. A run
		// that fails before it reads that password cannot know the value, so also hide
		// the line by its shape.
		if cleaned := bootstrapPassRe.ReplaceAllString(str, "${1}[hidden]"); cleaned != str {
			str = cleaned
			_ = os.WriteFile(p, []byte(s.redact(str)), info.Mode())
		}
		for _, v := range s.secrets {
			if strings.Contains(str, v) {
				_ = os.WriteFile(p, []byte(s.redact(str)), info.Mode())
				break
			}
		}
		return nil
	})
}

// giteaFreshForward opens a new port-forward to Gitea, for the diagnostics
// copy of the repo. It returns nil when it cannot (never fails the test).
func (s *suite) giteaFreshForward() *portForward {
	p, err := freePort()
	if err != nil {
		return nil
	}
	pf := &portForward{s: s, kc: s.hub.Kubeconfig, ns: giteaNS, target: "svc/gitea", remote: 3000, local: p}
	if pf.start() != nil {
		return nil
	}
	return pf
}

// bootstrapPassRe matches the line "password: ..." that Sharko prints in its
// log with the first admin credential. Kept the text before the value.
var bootstrapPassRe = regexp.MustCompile(`(?m)(BOOTSTRAP ADMIN CREDENTIAL ===(?:[^\n]*\n)+?[^\n]*\bpassword: )\S+`)
