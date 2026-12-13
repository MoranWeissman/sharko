//go:build e2e && install

package install

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// wizardDir is the Node project of the browser test.
func (s *suite) wizardDir() string { return filepath.Join(s.root, "tests", "install", "wizard") }

// wizardOut is where the browser test writes: its report, screenshots, traces.
func (s *suite) wizardOut() string { return filepath.Join(s.runDir, "wizard") }

// prepareBrowser is a SETUP step: node packages and the browser. The
// downloads can fail on a bad network, so each is tried again, twice at most.
// `npm ci` writes only inside tests/install/wizard/node_modules.
func (s *suite) prepareBrowser() {
	t := s.t
	if _, err := lookPath("node"); err != nil {
		t.Fatalf("node is not installed. The wizard test needs Node 22 (it runs Playwright).")
	}
	v := strings.TrimSpace(s.mustRun(30*time.Second, "node", "--version"))
	var major int
	fmt.Sscanf(strings.TrimPrefix(v, "v"), "%d", &major)
	if major < 22 {
		t.Fatalf("node is %s. The wizard test needs Node 22 or newer, the same as CI.", v)
	}
	s.retrySetup(2, "npm ci", func() error {
		r := s.run(5*time.Minute, s.wizardDir(), nil, "", "npm", "ci", "--no-audit", "--no-fund")
		if r.Err != nil {
			return fmt.Errorf("%v: %s", r.Err, tail(r.Out, 600))
		}
		return nil
	})
	s.retrySetup(2, "playwright install chromium", func() error {
		args := []string{"playwright", "install", "chromium"}
		if os.Getenv("CI") == "true" {
			args = []string{"playwright", "install", "--with-deps", "chromium"} // the runner has no browser libraries yet
		}
		r := s.run(8*time.Minute, s.wizardDir(), nil, "", "npx", args...)
		if r.Err != nil {
			return fmt.Errorf("%v: %s", r.Err, tail(r.Out, 600))
		}
		return nil
	})
}

// runWizardSpec runs the browser test once, with no retry. Everything it needs
// goes in by environment, never on the command line. The traces hold what was
// typed, so they are cleaned before anything is left on disk, even when the
// test failed.
func (s *suite) runWizardSpec(newPassword string) {
	t := s.t
	out := s.wizardOut()
	must(t, os.MkdirAll(out, 0o755))
	env := []string{
		"WIZARD_SHARKO_URL=" + s.sharkoPF.URL(),
		"WIZARD_FIRST_PASSWORD=" + s.oldPass,
		"WIZARD_NEW_PASSWORD=" + newPassword,
		"WIZARD_GITEA_URL=" + s.giteaPF.URL(),
		"WIZARD_GITEA_TOKEN=" + s.giteaToken,
		"WIZARD_GITEA_REPO=" + giteaUser + "/" + giteaRepo,
		"WIZARD_REPO_URL=" + s.inClusterRepoURL(),
		"WIZARD_ARGOCD_TOKEN=" + s.argoToken,
		"WIZARD_ARGOCD_NS=" + s.argoNS,
		"WIZARD_OUT=" + out,
		"CI=1",
	}
	r := s.run(15*time.Minute, s.wizardDir(), env, "", "npx", "playwright", "test")
	_ = os.WriteFile(filepath.Join(out, "playwright-log.txt"), []byte(s.redact(r.Out)), 0o644)
	deleted, cerr := CleanWizardOutput(out, s.redact)
	for _, d := range deleted {
		t.Logf("a browser trace could not be cleaned and was deleted, only the screenshots stay: %s", filepath.Base(filepath.Dir(d)))
	}
	if cerr != nil {
		t.Logf("cleaning the browser output: %v", cerr)
	}

	data, rerr := os.ReadFile(filepath.Join(out, "report.json"))
	if rerr != nil {
		t.Fatalf("the browser test left no report (%v). Playwright said:\n%s", rerr, s.redact(tail(r.Out, 3000)))
	}
	ok, step, msg, err := ReadWizardReport(data)
	if err != nil {
		t.Fatalf("%v\nPlaywright said:\n%s", err, s.redact(tail(r.Out, 3000)))
	}
	if !ok {
		s.failNote = "the wizard broke at " + step
		t.Fatalf("the setup wizard broke at %q:\n%s\n(screenshots and a cleaned trace: %s)", step, s.redact(tail(msg, 2500)), out)
	}
	if r.Err != nil {
		t.Fatalf("the browser test passed but Playwright exited with an error: %v\n%s", r.Err, s.redact(tail(r.Out, 2000)))
	}
}

// writeFailedStep leaves the one line the nightly summary shows: the step
// that was running when the test failed. The file name carries the test name,
// because three legs of one job can fail on the same night.
func (s *suite) writeFailedStep() {
	dir := os.Getenv("E2E_DIAG_DIR")
	if dir == "" || s.curStep == "" {
		return
	}
	line := s.curStep
	if s.failNote != "" {
		line += ": " + s.failNote
	}
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "failed-step-"+s.t.Name()+".txt"), []byte(s.redact(line)+"\n"), 0o644)
}

// copyWizardOutput puts the browser test's cleaned output into the diagnostics.
func (s *suite) copyWizardOutput(dir string) {
	src := s.wizardOut()
	dst := filepath.Join(dir, "wizard")
	_ = filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		if os.MkdirAll(filepath.Dir(to), 0o755) != nil {
			return nil
		}
		in, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer in.Close()
		o, err := os.Create(to)
		if err != nil {
			return nil
		}
		defer o.Close()
		_, _ = io.Copy(o, in)
		return nil
	})
}

// inClusterRepoURL is the Git address Sharko uses inside the cluster.
func (s *suite) inClusterRepoURL() string {
	return fmt.Sprintf("http://gitea.%s.svc.cluster.local:3000/%s/%s.git", giteaNS, giteaUser, giteaRepo)
}
