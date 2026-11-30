package api

// Docs sentences that the must-fix round for upgrades changed. Where the docs
// show a sentence Sharko sends, the expected text is built by the same
// function the server uses, so the page cannot drift from the code.

import (
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
)

func TestDocsUpgradesMustFixPins(t *testing.T) {
	const upgrades = "docs/site/user-guide/upgrades.md"
	docs := map[string]string{}
	for _, rel := range []string{upgrades} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}

	must := []struct{ doc, text string }{
		// UPGRADES-1: the cluster that is ahead is named with its version,
		// the way the server writes it.
		{upgrades, orchestrator.UpgradeNothingToDoClustersAheadMessage("podinfo", "6.7.1", []string{"spoke-2 (6.8.0)"})},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], flatDoc(m.text)) {
			t.Errorf("%s is missing:\n%s", m.doc, m.text)
		}
	}

	banned := []struct{ doc, text string }{
		// UPGRADES-1: Sharko never sends a cluster name without its version.
		{upgrades, "every cluster except spoke-2, which runs"},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], flatDoc(b.text)) {
			t.Errorf("%s still says:\n%s", b.doc, b.text)
		}
	}
}
