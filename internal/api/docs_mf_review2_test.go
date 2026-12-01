package api

// Release-notes lines for the fixes of MF review 2 on the no-leftovers
// branch. Each entry pins a whole bullet of the v4.1.0 section and the part
// of the section it sits in, the way docs_mf_final_test.go does.

import (
	"strings"
	"testing"
)

// mfReview2ReleaseLines: heading, then the whole bullet.
var mfReview2ReleaseLines = []struct{ heading, line string }{
	// finding 6: argocd-cm is read in the ArgoCD namespace.
	{"### Answers that changed", "- When Kubernetes does not let Sharko read `argocd-cm`, `GET /api/v1/argocd/resource-exclusions` now names the ArgoCD namespace where Sharko's service account must be allowed to read ConfigMaps. It used to point at Sharko's own namespace."},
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
