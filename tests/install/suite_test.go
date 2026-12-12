//go:build e2e && install

package install

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MoranWeissman/sharko/tests/e2e/harness"
)

// state is what a kept run saves, so that INSTALL_RESUME can carry on from a
// later step while writing the suite. It holds credentials of throwaway
// clusters and lives in _dist, which Git ignores. A normal run never reads it.
type state struct {
	RunID                                   string
	Hub, Spoke1, Spoke2                     harness.KindCluster
	Commit, ImageRef, ImageID, Version      string
	CLIPath, ChartTgz                       string
	ArgoPass, ArgoToken, GiteaPass, GiteaTk string
	AdminPass, OldPass                      string
	Done                                    int
}

func (s *suite) saveState(done int) {
	st := state{RunID: s.runID, Hub: s.hub, Spoke1: s.spoke1, Spoke2: s.spoke2,
		Commit: s.commit, ImageRef: s.imageRef, ImageID: s.imageID, Version: s.version,
		CLIPath: s.cliPath, ChartTgz: s.chartTgz, ArgoPass: s.argoPass, ArgoToken: s.argoToken,
		GiteaPass: s.giteaPass, GiteaTk: s.giteaToken, AdminPass: s.adminPass, OldPass: s.oldPass, Done: done}
	b, _ := json.Marshal(st)
	_ = os.WriteFile(filepath.Join(s.runDir, "state.json"), b, 0o600)
}

func (s *suite) loadState() int {
	b, err := os.ReadFile(filepath.Join(s.runDir, "state.json"))
	if err != nil {
		s.t.Fatalf("INSTALL_RESUME: no saved state in %s: %v", s.runDir, err)
	}
	var st state
	must(s.t, json.Unmarshal(b, &st))
	s.runID, s.hub, s.spoke1, s.spoke2 = st.RunID, st.Hub, st.Spoke1, st.Spoke2
	s.commit, s.imageRef, s.imageID, s.version = st.Commit, st.ImageRef, st.ImageID, st.Version
	s.setImage(st.ImageRef)
	s.cliPath, s.chartTgz = st.CLIPath, st.ChartTgz
	s.argoPass, s.argoToken, s.giteaPass, s.giteaToken = st.ArgoPass, st.ArgoToken, st.GiteaPass, st.GiteaTk
	s.adminPass, s.oldPass = st.AdminPass, st.OldPass
	for _, v := range []string{s.argoPass, s.argoToken, s.giteaPass, s.giteaToken, s.adminPass, s.oldPass} {
		s.hide(v)
	}
	return st.Done
}

func repoRoot(t *testing.T) string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// runOpts are the settings a developer can give a run with environment
// variables. They are the same for every test in this package.
type runOpts struct {
	keep      bool
	stopAfter int
	from      int
	resume    string
}

// stepDef is one numbered step of a test.
type stepDef struct {
	n     int
	name  string
	limit time.Duration
	fn    func()
}

// newSuite is the shared start of every install test: the run folder, the safe
// environment, the transcript, and the clean-up that saves diagnostics and
// deletes the clusters.
func newSuite(t *testing.T) (*suite, runOpts) {
	o := runOpts{keep: os.Getenv("INSTALL_KEEP") == "1", resume: os.Getenv("INSTALL_RESUME")}
	o.stopAfter, _ = strconv.Atoi(os.Getenv("INSTALL_STOP_AFTER"))
	o.from, _ = strconv.Atoi(os.Getenv("INSTALL_FROM"))
	keep, stopAfter, resume := o.keep, o.stopAfter, o.resume

	root := repoRoot(t)
	dist := filepath.Join(root, "_dist", "install")
	must(t, os.MkdirAll(dist, 0o755))
	runName := "run-" + time.Now().Format("20060102-150405")
	if resume != "" {
		runName = resume
	}
	s := &suite{t: t, root: root, dist: dist, runDir: filepath.Join(dist, runName),
		httpc: &http.Client{Timeout: 60 * time.Second}}
	must(t, os.MkdirAll(s.runDir, 0o755))
	s.cliDir = filepath.Join(s.runDir, "cli-config")
	must(t, os.MkdirAll(s.cliDir, 0o755))
	s.makeBaseEnv()
	if os.Getenv(harness.DiagDirEnv) == "" {
		_ = os.Setenv(harness.DiagDirEnv, filepath.Join(dist, "diagnostics"))
	}

	var err error
	s.transcript, err = os.OpenFile(filepath.Join(s.runDir, "cli-transcript.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	must(t, err)
	s.apiLog, err = os.OpenFile(filepath.Join(s.runDir, "api-calls.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	must(t, err)

	t.Cleanup(func() {
		s.argoPF.Stop()
		s.giteaPF.Stop()
		s.sharkoPF.Stop()
		failed := t.Failed()
		if failed {
			s.saveDiagnostics()
		}
		if s.hub.Name != "" {
			if keep && (failed || stopAfter > 0) {
				t.Logf("INSTALL_KEEP=1: the clusters stay. Delete them with: make test-install-clean   (run folder: %s)", s.runDir)
			} else {
				harness.DestroyTopology(t, []harness.KindCluster{s.hub, s.spoke1, s.spoke2})
			}
		}
		s.printSummary()
		if s.transcript != nil {
			_ = s.transcript.Close()
		}
		if s.apiLog != nil {
			_ = s.apiLog.Close()
		}
		s3mu.Lock()
		delete(s3byS, s)
		s3mu.Unlock()
	})
	return s, o
}

// coreSteps are steps 0 to 9, the part every install test shares: from nothing
// to two registered clusters, with auto-merge on and the k8s-secrets provider
// set. The numbers, names and limits are the same in every test.
func (s *suite) coreSteps() []stepDef {
	return []stepDef{
		{0, "Preflight", time.Minute, s.stepPreflight},
		{1, "Build the candidate", 12 * time.Minute, s.stepBuildOnce},
		{2, "Kind clusters", 5 * time.Minute, s.stepClusters},
		{3, "ArgoCD", 6 * time.Minute, s.stepArgoCD},
		{4, "ArgoCD account", 3 * time.Minute, s.stepArgoAccount},
		{5, "Gitea", 3 * time.Minute, s.stepGitea},
		{6, "Install Sharko with the chart", 3 * time.Minute, s.stepInstallSharko},
		{7, "Admin password, the docs way", 30 * time.Second, s.stepAdminSecret},
		{8, "First run with the CLI", 12 * time.Minute, s.stepFirstRun},
		{9, "Register 2 clusters", 8 * time.Minute, s.stepRegister},
	}
}

// runSteps runs the steps in order. A step that fails stops the test: every
// later step needs the one before it. INSTALL_STOP_AFTER, INSTALL_FROM,
// INSTALL_RESUME and INSTALL_KEEP are for writing the suite, not for CI.
func runSteps(s *suite, o runOpts, steps []stepDef) {
	t := s.t
	keep, stopAfter, from, resume := o.keep, o.stopAfter, o.from, o.resume
	doneSteps := 0
	if resume != "" {
		doneSteps = s.loadState()
		if from == 0 {
			from = doneSteps + 1
		}
		t.Logf("resuming run %s: steps up to %d were done; starting at step %d", filepath.Base(s.runDir), doneSteps, from)
	}
	for _, st := range steps {
		if st.n < from && resume != "" {
			continue
		}
		if stopAfter > 0 && st.n > stopAfter {
			t.Logf("INSTALL_STOP_AFTER=%d: stopping before step %d", stopAfter, st.n)
			break
		}
		if resume != "" && st.n == from {
			s.reconnect(st.n)
		}
		t.Logf("=== STEP %d: %s (limit %s) ===", st.n, st.name, st.limit)
		start := time.Now()
		st.fn()
		took := time.Since(start)
		s.stepLog = append(s.stepLog, stepResult{n: st.n, name: st.name, took: took, limit: st.limit})
		if took > st.limit {
			t.Fatalf("STEP %d (%s) took %s, longer than its limit of %s", st.n, st.name, took.Round(time.Second), st.limit)
		}
		if keep || stopAfter > 0 {
			s.saveState(st.n)
		}
		t.Logf("=== STEP %d done in %s ===", st.n, took.Round(time.Second))
	}
}

// TestInstallAndUse is the whole story of a new user, in order. A step that
// fails stops the test: every later step needs the one before it.
func TestInstallAndUse(t *testing.T) {
	s, o := newSuite(t)
	steps := append(s.coreSteps(),
		stepDef{10, "Add 3 catalog add-ons (2 and the quickstart one)", 4 * time.Minute, s.stepCatalog},
		stepDef{11, "Turn the add-ons on", 10 * time.Minute, s.stepEnable},
		stepDef{12, "Turn off and remove, nothing left", 12 * time.Minute, s.stepRemove},
	)
	runSteps(s, o, steps)
}

// TestInstallChangeAddons carries on from two registered clusters: change an
// add-on's values by editing files in Git, then move it up and down between
// versions. It has its own three kind clusters, so a failure here never spoils
// another test.
func TestInstallChangeAddons(t *testing.T) {
	s, o := newSuite(t)
	steps := append(s.coreSteps(),
		stepDef{10, "kube-state-metrics on both clusters", 5 * time.Minute, s.stepKsmBoth},
		stepDef{11, "Gitea webhook to ArgoCD, the docs way", time.Minute, s.stepWebhook},
		stepDef{12, "Change values by editing files in Git", 7 * time.Minute, s.stepValuesInGit},
		stepDef{13, "Upgrade and downgrade", 8 * time.Minute, s.stepUpgradeDowngrade},
		stepDef{14, "Turn off and remove, nothing left", 6 * time.Minute, s.stepChangeAddonsEnd},
	)
	runSteps(s, o, steps)
}

// TestInstallClustersAndPeople carries on from two registered clusters: users,
// roles and API keys, a restart of Sharko, removing a cluster, and adopting a
// cluster that ArgoCD already has.
func TestInstallClustersAndPeople(t *testing.T) {
	s, o := newSuite(t)
	steps := append(s.coreSteps(),
		stepDef{10, "kube-state-metrics on both clusters", 5 * time.Minute, s.stepKsmBoth},
		stepDef{11, "Users, roles and API keys", 4 * time.Minute, s.stepPeople},
		stepDef{12, "Restart Sharko, nothing is lost", 4 * time.Minute, s.stepRestart},
		stepDef{13, "Remove a cluster", 5 * time.Minute, s.stepRemoveCluster},
		stepDef{14, "Adopt a cluster ArgoCD already has", 6 * time.Minute, s.stepAdopt},
		stepDef{15, "Turn off and remove, nothing left", 6 * time.Minute, s.stepPeopleEnd},
	)
	runSteps(s, o, steps)
}

// reconnect starts the port-forwards a resumed run needs for steps that come
// after the ones it skipped.
func (s *suite) reconnect(next int) {
	if next > 3 {
		s.argoPF = s.forward(s.hub, argoNS, "svc/argocd-server", 80)
	}
	if next > 5 {
		s.giteaPF = s.forward(s.hub, giteaNS, "svc/gitea", 3000)
	}
	if next > 6 {
		s.sharkoPF = s.forward(s.hub, sharkoNS, "svc/sharko", 80)
		s.api = &apiClient{s: s, base: s.sharkoPF.URL(), auth: "Bearer"}
	}
	if next > 8 {
		s.loginAPI(s.adminPass)
	}
}

func (s *suite) printSummary() {
	var b strings.Builder
	b.WriteString("\nInstall suite timings:\n")
	var total time.Duration
	for _, r := range s.stepLog {
		fmt.Fprintf(&b, "  step %2d %-40s %8s (limit %s)\n", r.n, r.name, r.took.Round(time.Second), r.limit)
		total += r.took
	}
	fmt.Fprintf(&b, "  total %s\n", total.Round(time.Second))
	s.t.Log(b.String())
	_ = os.WriteFile(filepath.Join(s.runDir, "timings.txt"), []byte(b.String()), 0o644)
}
