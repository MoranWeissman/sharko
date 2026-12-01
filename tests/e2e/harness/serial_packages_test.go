package harness

// serial_packages_test.go has no build tag on purpose: it reads the Makefile
// and the workflows, needs no kind and no docker, and runs in the plain
// `go test ./...` of every PR.
//
// It pins the two fixes for the e2e job that kept failing with "node not
// Ready within 90s" and "argocd-server not Available":
//
//   - The Makefile targets that run the kind-backed packages pass -p 1, so
//     tests/e2e/harness and tests/e2e/lifecycle never start their kind
//     clusters at the same time on one CI runner.
//   - Every CI job that runs the full kind suite sets E2E_DIAG_DIR to an
//     absolute folder and uploads that folder when the job fails, so a failed
//     test's own clusters are saved before the harness deletes them.

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func repoFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var makeTarget = regexp.MustCompile(`^([A-Za-z0-9_.-]+):`)

// makeRecipes returns each Makefile target's recipe, with every
// backslash-continued line joined into one command.
func makeRecipes(makefile string) map[string][]string {
	out := map[string][]string{}
	current := ""
	pending := ""
	for line := range strings.SplitSeq(makefile, "\n") {
		if strings.HasPrefix(line, "\t") && current != "" {
			cmd := strings.TrimSpace(line)
			if strings.HasSuffix(cmd, "\\") {
				pending += strings.TrimSuffix(cmd, "\\") + " "
				continue
			}
			out[current] = append(out[current], pending+cmd)
			pending = ""
			continue
		}
		pending = ""
		if m := makeTarget.FindStringSubmatch(line); m != nil && !strings.HasPrefix(line, ".") {
			current = m[1]
			continue
		}
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "#") {
			current = ""
		}
	}
	return out
}

// inProcessOnly are the targets that run ./tests/e2e/... but only the tests
// that need no kind (each lists them with -run), so they may run in parallel.
var inProcessOnly = map[string]bool{
	"test-e2e-fast":          true,
	"test-e2e-fast-coverage": true,
}

func TestKindBackedMakeTargetsRunOnePackageAtATime(t *testing.T) {
	recipes := makeRecipes(repoFile(t, "Makefile"))
	checked := []string{}
	for target, cmds := range recipes {
		for _, cmd := range cmds {
			if !strings.Contains(cmd, "./tests/e2e/...") || !strings.Contains(cmd, "-tags=e2e") {
				continue
			}
			if inProcessOnly[target] {
				if !strings.Contains(cmd, "-run '^(") {
					t.Errorf("%s is allowed to skip -p 1 only because it runs a fixed list of in-process tests, but it no longer has -run '^(...)$': %s", target, cmd)
				}
				continue
			}
			checked = append(checked, target)
			if !regexp.MustCompile(`(^|\s)-p 1(\s|$)`).MatchString(cmd) {
				t.Errorf("%s runs the kind-backed packages without -p 1, so their kind clusters start at the same time on one runner (the \"node not Ready within 90s\" failure): %s", target, cmd)
			}
		}
	}
	sort.Strings(checked)
	want := []string{"test-e2e", "test-e2e-coverage", "test-e2e-domain", "test-e2e-junit", "test-e2e-report"}
	if strings.Join(checked, ",") != strings.Join(want, ",") {
		t.Errorf("targets that run all of ./tests/e2e/... = %v, want %v (the parser or the Makefile changed)", checked, want)
	}
}

type workflowStep struct {
	Name string            `yaml:"name"`
	If   string            `yaml:"if"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	Env  map[string]string `yaml:"env"`
	With map[string]string `yaml:"with"`
}

type workflow struct {
	Jobs map[string]struct {
		Steps []workflowStep `yaml:"steps"`
	} `yaml:"jobs"`
}

func TestFullKindSuiteJobsSaveTheFailedTestsClusters(t *testing.T) {
	const diagPath = "_dist/kind-diagnostics"
	found := 0
	for _, file := range []string{"e2e.yml", "argocd-matrix.yml", "release.yml"} {
		var wf workflow
		if err := yaml.Unmarshal([]byte(repoFile(t, filepath.Join(".github", "workflows", file))), &wf); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for jobName, job := range wf.Jobs {
			runsSuite := false
			uploads := false
			for _, s := range job.Steps {
				if strings.Contains(s.Run, "make test-e2e-report") {
					runsSuite = true
					want := "${{ github.workspace }}/" + diagPath
					if got := s.Env["E2E_DIAG_DIR"]; got != want {
						t.Errorf("%s job %s: step %q sets E2E_DIAG_DIR=%q, want %q (absolute, because each test binary runs from its own package folder)", file, jobName, s.Name, got, want)
					}
				}
				if strings.HasPrefix(s.Uses, "actions/upload-artifact@") && s.With["path"] == diagPath && strings.Contains(s.If, "failure()") {
					uploads = true
				}
			}
			if !runsSuite {
				continue
			}
			found++
			if !uploads {
				t.Errorf("%s job %s runs the kind suite but never uploads %s when it fails", file, jobName, diagPath)
			}
		}
	}
	if found != 3 {
		t.Errorf("found %d jobs that run make test-e2e-report, want 3 (e2e, argocd-matrix, release gate)", found)
	}
}
