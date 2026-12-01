package api

// Release-notes lines for the fixes of MF review 2 on the no-leftovers
// branch. Each entry pins a whole bullet of the v4.1.0 section and the part
// of the section it sits in, the way docs_mf_final_test.go does.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

// mfReview2ReleaseLines: heading, then the whole bullet.
var mfReview2ReleaseLines = []struct{ heading, line string }{
	// finding 6: argocd-cm is read in the ArgoCD namespace.
	{"### Answers that changed", "- When Kubernetes does not let Sharko read `argocd-cm`, `GET /api/v1/argocd/resource-exclusions` now names the ArgoCD namespace where Sharko's service account must be allowed to read ConfigMaps. It used to point at Sharko's own namespace."},
	// findings 9/19 and 14/22: a bad engine file is called a bad file.
	{"### Answers that changed", "- When `sharko-engine.yaml` in Git is not valid, or holds a resource other than an Application or an AppProject, finishing the migration and the first-run setup now say what is wrong with the file. Finishing the migration used to say that Sharko could not get an answer from ArgoCD, and the setup named `root-app.yaml`, a file a v4 repo does not have."},
	// finding 11: the auto-merged migration's warning.
	{"### Answers that changed", "- When a migration is merged straight away but Sharko cannot finish the ArgoCD side, the warning now names the step that failed in Sharko's own words. It used to carry the error text of Kubernetes or ArgoCD."},
	// finding 21: the catalog removal's check of the cluster files.
	{"### Answers that changed", "- Removing an add-on from the catalog first checks which clusters use it. When a cluster file in `cluster-addons/` is not valid, `DELETE /api/v1/catalog/addons/{name}` now answers `422` with the code `cluster_file_invalid`, and the sentence names the file. When Git does not give a cluster file back, the `502` answer names the file and says that nothing was changed. Both used to say that Sharko could not make the change in Git. The preview and the impact report answer the same way."},
	// finding 10: a catalog.yaml that is not valid, when turning add-ons on.
	{"### Answers that changed", "- When `catalog.yaml` in Git is not valid, turning an add-on on for a cluster and changing a cluster's add-ons now say that the file is not valid. They used to say that Sharko could not read the file."},
	// finding 4: the registry's token address.
	{"### Answers that changed", "- When the chart registry gives a token address that is not a valid address, the first-run setup now says so in plain words. It used to quote the address and the error of the address reader."},
	// item B: the add-on catalog answers are picked by the error's type.
	{"### Answers that changed", "- When Sharko could not read the add-on catalog from Git, `PATCH /api/v1/addons/{name}` now answers `502`. It used to answer `404`, as if the add-on were not in the catalog. An add-on that is not in the catalog still gets `404`, and `POST /api/v1/addons` for an add-on that is already in it still gets `409`. The words of a Git error no longer pick these answers."},
	// finding 12: the un-adopt that opened no pull request does not say one merged.
	{"### Answers that changed", "- When a cluster is already gone from Git, an un-adopt opens no pull request. If Sharko then cannot take its marks off the cluster's ArgoCD connection, the `message` field now says that no pull request was needed. It used to say that the pull request was merged."},
	// finding 23: the startup sentence for a refused catalog source names every kind.
	{"### Answers that changed", "- When Sharko refuses an extra catalog source at startup, the message now names every kind of address that Sharko does not read from: the machine itself, a private network, a link-local address, a cloud machine address, an empty address or multicast. It used to call every refused address private, loopback or link-local, which was wrong for a cloud machine address or a multicast address."},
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

// TestEndpointsDoc_CatalogDeleteClusterFileInvalid — MF review 2, finding
// 21: the API page says what the catalog removal answers when a cluster
// file is not valid, with the sentence the API really gives.
func TestEndpointsDoc_CatalogDeleteClusterFileInvalid(t *testing.T) {
	raw := flatDoc(readDocForKindPins(t, "docs/site/api/endpoints.md"))
	const line = "`DELETE /api/v1/catalog/addons/{name}` (remove an addon from the catalog) first checks which clusters use the addon, also for a preview and for the impact report. When a cluster file in `cluster-addons/` is not valid, it answers `422` with code `cluster_file_invalid`: \"<file> is not a valid cluster file, so Sharko could not check which clusters use <addon>. Nothing was changed. Fix that file in Git, then try again.\" When Git does not give a cluster file back, it answers `502` with a sentence that names the file and says that nothing was changed."
	if !strings.Contains(raw, flatDoc(line)) {
		t.Errorf("docs/site/api/endpoints.md is missing: %s", line)
	}
	want := orchestrator.CatalogDeleteClusterFileInvalidMessage("<file>", "<addon>")
	if !strings.Contains(line, want) {
		t.Errorf("the doc line does not carry the sentence the API gives: %q", want)
	}
}
