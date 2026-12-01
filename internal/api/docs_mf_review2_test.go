package api

// Release-notes lines for the fixes of MF review 2 on the no-leftovers
// branch. Each entry pins a whole bullet of the v4.1.0 section and the part
// of the section it sits in, the way docs_mf_final_test.go does.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mfReview2ReleaseLines: heading, then the whole bullet.
var mfReview2ReleaseLines = []struct{ heading, line string }{
	// finding 6: argocd-cm is read in the ArgoCD namespace.
	{"### Answers that changed", "- When Kubernetes does not let Sharko read `argocd-cm`, `GET /api/v1/argocd/resource-exclusions` now names the ArgoCD namespace where Sharko's service account must be allowed to read ConfigMaps. It used to point at Sharko's own namespace."},
	// findings 9/19 and 14/22: a bad engine file is called a bad file.
	{"### Answers that changed", "- When `sharko-engine.yaml` in Git is not valid, or holds a resource other than an Application or an AppProject, finishing the migration and the first-run setup now say what is wrong with the file. Finishing the migration used to say that Sharko could not get an answer from ArgoCD, and the setup named `root-app.yaml`, a file a v4 repo does not have."},
	// finding 11: the auto-merged migration's warning.
	{"### Answers that changed", "- When a migration is merged straight away but Sharko cannot finish the ArgoCD side, the warning now names the step that failed in Sharko's own words. It used to carry the error text of Kubernetes or ArgoCD."},
	// finding 7: a new user that may or may not be saved.
	{"### Signing in and users", "- When Sharko saves a new user but then cannot tell whether the save landed, the `500` answer says so, and says to reset that user's password if they are in the user list. It used to say that Sharko could not save the user, and a second try then said the user already exists."},
}

func TestReleaseNotesV410MFReview2Pins(t *testing.T) {
	section := v410ReleaseNotesSection(t)
	raw := readDocForKindPins(t, "docs/site/release-notes.md")
	raw = raw[strings.Index(raw, "## v4.1.0"):strings.Index(raw, "## v4.0.8")]
	for _, p := range mfReview2ReleaseLines {
		if !strings.Contains(section, flatDoc(p.line)) {
			t.Errorf("the v4.1.0 release notes are missing: %s", p.line)
			continue
		}
		if got := v410PartOf(raw, p.line); got != p.heading {
			t.Errorf("this line is under %q, want %q: %s", got, p.heading, p.line)
		}
	}
}

// TestDeveloperGuide_OrchestratorFilesAreReal — MF review 2, finding 13:
// the developer guide said init.go holds an "InitRepo workflow", a function
// that no longer exists, and named two files that are not there. Every file
// the guide lists under orchestrator/ must be in internal/orchestrator, and
// init.go's line says what the file really holds.
func TestDeveloperGuide_OrchestratorFilesAreReal(t *testing.T) {
	raw := readDocForKindPins(t, "docs/developer-guide.md")
	start := strings.Index(raw, "    orchestrator/       Workflow engine (the brain)")
	if start < 0 {
		t.Fatal("the developer guide has no orchestrator/ block")
	}
	block := raw[start:]
	if end := strings.Index(block, "\n\n"); end > 0 {
		block = block[:end]
	}
	const initLine = "      init.go           Init steps the /api/v1/init flow calls (collect, commit and PR the bootstrap files, read the root app, bootstrap ArgoCD, wait for sync)"
	if !strings.Contains(block, initLine) {
		t.Errorf("the orchestrator/ block is missing: %s", initLine)
	}
	for _, banned := range []string{"InitRepo workflow", "clusters.go ", "addons.go "} {
		if strings.Contains(block, banned) {
			t.Errorf("the orchestrator/ block still says %q", banned)
		}
	}
	listed := 0
	for _, line := range strings.Split(block, "\n")[1:] {
		f := strings.Fields(line)
		if len(f) == 0 || !strings.HasSuffix(f[0], ".go") {
			continue
		}
		listed++
		if _, err := os.Stat(filepath.Join("..", "orchestrator", f[0])); err != nil {
			t.Errorf("the developer guide lists orchestrator/%s, which is not there", f[0])
		}
	}
	if listed < 10 {
		t.Errorf("read only %d files from the orchestrator/ block; the block was not found right", listed)
	}
}
