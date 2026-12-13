//go:build e2e && install

package install

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestSetupWizard drives the real setup wizard in a real browser, from the
// login page to the Dashboard (wizard/wizard.spec.ts), against the candidate
// Sharko installed from its chart in a hub cluster, with a Git repo that has
// no commit at all. Steps 0 to 7 are the shared start; the browser does the
// rest the way a person would, and Go checks what the wizard left behind.
func TestSetupWizard(t *testing.T) {
	s, o := newSuite(t, suiteOpts{Spokes: 0, NameCode: "wz", EmptyRepo: true, DefaultOnly: "the browser pass is one run of the default path"})
	var newPassword string
	steps := []stepDef{
		{0, "Preflight", time.Minute, s.stepPreflight},
		{1, "Build the candidate", 12 * time.Minute, s.stepBuildOnce},
		{2, "Kind cluster", 5 * time.Minute, s.stepClusters},
		{3, "ArgoCD", 6 * time.Minute, s.stepArgoCD},
		{4, "ArgoCD account", 3 * time.Minute, s.stepArgoAccount},
		{5, "Gitea, with an empty repo", 3 * time.Minute, s.stepGitea},
		{6, "Install Sharko with the chart", 3 * time.Minute, s.stepInstallSharko},
		{7, "Admin password, the docs way", 30 * time.Second, s.stepAdminSecret},
		{8, "Node packages and the browser", 8 * time.Minute, s.prepareBrowser},
		{9, "The setup wizard in a browser", 14 * time.Minute, func() {
			newPassword = "Wiz-" + randHex(10)
			s.adminPass = newPassword
			s.hide(newPassword)
			s.runWizardSpec(newPassword)
		}},
		{10, "What the wizard left behind", 3 * time.Minute, func() { s.checkWizardResult() }},
	}
	runSteps(s, o, steps)
}

var enginePinNSRe = regexp.MustCompile(`(?m)^\s*namespace:\s*argocd\s*$`)

// checkWizardResult looks at what a person would find after the wizard:
// the files in Git, the apps in ArgoCD, and the setting the wizard turned on.
func (s *suite) checkWizardResult() {
	t := s.t
	for _, f := range []string{"sharko-engine.yaml", "cluster-addons", "values", "catalog.yaml"} {
		s.waitGiteaFile(time.Minute, f)
	}
	// The namespace box was left empty: Sharko used the server's setting, argocd.
	pin := s.giteaFileText("sharko-engine.yaml")
	if n := len(enginePinNSRe.FindAllString(pin, -1)); n < 2 {
		t.Fatalf("sharko-engine.yaml should name namespace: argocd twice (the app and where it deploys), found %d:\n%s", n, tail(pin, 1500))
	}
	cat := s.giteaFileText("catalog.yaml")
	for _, a := range []string{"metrics-server", "kube-state-metrics"} {
		if !strings.Contains(cat, a) {
			t.Fatalf("catalog.yaml should list %s, which the wizard added:\n%s", a, tail(cat, 1500))
		}
	}
	s.waitAppsGood(5*time.Minute, "sharko-engine")
	s.waitFor(3*time.Minute, "the ApplicationSets of both picked add-ons exist", func() string {
		sets, err := s.argoAppSets()
		if err != nil {
			return err.Error()
		}
		for _, n := range []string{"sharko-metrics-server", "sharko-kube-state-metrics"} {
			if !sets[n] {
				return n + " is missing"
			}
		}
		return ""
	})
	// Settings, GitOps: the browser turned Auto-merge PRs on.
	s.loginAPI(s.adminPass)
	var cfg struct {
		Gitops struct {
			PRAutoMerge bool `json:"pr_auto_merge"`
		} `json:"gitops"`
	}
	st, b, err := s.api.do("GET", "/api/v1/config", nil)
	if err != nil || st != 200 || json.Unmarshal(b, &cfg) != nil {
		t.Fatalf("GET /api/v1/config answered %d (err %v): %s", st, err, tail(string(b), 400))
	}
	if !cfg.Gitops.PRAutoMerge {
		t.Fatalf("the wizard's Settings step turned Auto-merge PRs on, but the server says pr_auto_merge is false")
	}
}
