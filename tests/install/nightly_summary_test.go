package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func runSummary(t *testing.T, needs string, stepFiles map[string]string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	_, file, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(file), "..", "..", "scripts", "install-nightly-summary.sh")
	dir := t.TempDir()
	nf := filepath.Join(dir, "needs.json")
	if err := os.WriteFile(nf, []byte(needs), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, body := range stepFiles {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", script, nf, dir)
	cmd.Env = append(os.Environ(), "GITHUB_STEP_SUMMARY="+filepath.Join(dir, "summary.md"))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestNightlySummaryAllPassed(t *testing.T) {
	out, err := runSummary(t, `{"install-e2e":{"result":"success"},"upgrade-e2e":{"result":"success"},"wizard-e2e":{"result":"success"}}`, nil)
	if err != nil {
		t.Fatalf("all passed must exit 0: %v\n%s", err, out)
	}
	for _, want := range []string{
		"| Install and use (three tests) | passed | - |",
		"| Upgrade from the last release | passed | - |",
		"| Setup wizard in a browser | passed | - |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing row %q in:\n%s", want, out)
		}
	}
}

func TestNightlySummaryOneFailed(t *testing.T) {
	out, err := runSummary(t,
		`{"install-e2e":{"result":"success"},"upgrade-e2e":{"result":"failure"},"wizard-e2e":{"result":"success"}}`,
		map[string]string{"failed-step-upgrade-e2e.txt": "STEP 12 (Upgrade with helm) took 7m0s, longer than its limit of 6m0s\n"})
	if err == nil {
		t.Fatalf("a failed job must make the script exit non-zero:\n%s", out)
	}
	want := "| Upgrade from the last release | FAILED | STEP 12 (Upgrade with helm) took 7m0s, longer than its limit of 6m0s |"
	if !strings.Contains(out, want) {
		t.Errorf("missing the failed row.\nwanted: %s\ngot:\n%s", want, out)
	}
}

func TestNightlySummarySkippedIsAFailure(t *testing.T) {
	out, err := runSummary(t, `{"install-e2e":{"result":"skipped"}}`, nil)
	if err == nil || !strings.Contains(out, "skipped (counts as a failure") {
		t.Fatalf("a skipped job must fail the summary:\n%s", out)
	}
}
