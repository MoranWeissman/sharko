package api

// docs_lo_f_test.go — pins for the docs lines of the no-leftovers epic,
// story F (LO-111, LO-112, LO-114). Each pin says the exact new text is there
// and the old text is gone. LO-113 (the AWS-login sentence names a section,
// not a page) is pinned in connection_aws_failure_sentence_test.go.

import (
	"strings"
	"testing"
)

func TestDocsLOFPins(t *testing.T) {
	docs := map[string]string{}
	for _, p := range []string{
		"docs/site/user-guide/clusters.md",
		"docs/site/api/endpoints.md",
		"docs/site/operator/connection-doctor.md",
		"docs/site/user-guide/drift-and-sync.md",
		"docs/site/release-notes.md",
	} {
		docs[p] = flatDoc(readDocForKindPins(t, p))
	}

	must := []struct{ doc, text string }{
		// LO-111: the doctor has six checks.
		{"docs/site/user-guide/clusters.md", "It runs six real-attempt checks in one call and returns a plain-English fix per failure."},
		{"docs/site/api/endpoints.md", "— six real-attempt checks with plain-English fixes"},
		// LO-112: taking a label off by hand uninstalls the add-on at once.
		{"docs/site/user-guide/drift-and-sync.md", `!!! danger "Taking an addon label off by hand uninstalls the addon"`},
		{"docs/site/user-guide/drift-and-sync.md", "If you remove it (or change `enabled` to anything else) with `kubectl`, ArgoCD deletes the addon's Application and its pods almost at once."},
		{"docs/site/user-guide/drift-and-sync.md", "To turn an addon off on purpose, switch it off in Git"},
		// LO-114: the release notes say what a script must now do.
		{"docs/site/release-notes.md", "## v4.1.0 — Fixes from the test walks"},
		{"docs/site/release-notes.md", "**`sharko add-clusters` now always asks before it registers, and a script must say `--yes`.**"},
		{"docs/site/release-notes.md", "`echo y | sharko add-clusters ...`"},
		{"docs/site/release-notes.md", "Feeding it a `y` through a pipe does not count as an answer."},
		{"docs/site/release-notes.md", "Add `--yes` to go ahead without asking, or `--dry-run` to only check."},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], m.text) {
			t.Errorf("%s no longer says %q", m.doc, m.text)
		}
	}

	banned := []struct{ doc, text string }{
		{"docs/site/user-guide/clusters.md", "runs five real-attempt checks"},
		{"docs/site/api/endpoints.md", "five real-attempt checks"},
		{"docs/site/operator/connection-doctor.md", "five real-attempt"},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], b.text) {
			t.Errorf("%s still says %q", b.doc, b.text)
		}
	}
}
