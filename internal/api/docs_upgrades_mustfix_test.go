package api

// Docs sentences that the must-fix round for upgrades changed. Where the docs
// show a sentence Sharko sends, the expected text is built by the same
// function the server uses, so the page cannot drift from the code.

import (
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/service"
)

// reloaderRemovalPR is the open pull request the docs examples name.
var reloaderRemovalPR = []gitprovider.PullRequest{{ID: 1, Title: "sharko: remove reloader from the catalog"}}

func TestDocsUpgradesMustFixPins(t *testing.T) {
	const (
		upgrades  = "docs/site/user-guide/upgrades.md"
		addons    = "docs/site/user-guide/addons.md"
		commands  = "docs/site/cli/commands.md"
		endpoints = "docs/site/api/endpoints.md"
	)
	docs := map[string]string{}
	for _, rel := range []string{upgrades, addons, commands, endpoints} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}

	must := []struct{ doc, text string }{
		// UPGRADES-1: the cluster that is ahead is named with its version,
		// the way the server writes it.
		{upgrades, orchestrator.UpgradeNothingToDoClustersAheadMessage("podinfo", "6.7.1", []string{"spoke-2 (6.8.0)"})},
		// UPGRADES-2: an auto-merged removal says the other pull request
		// may not merge now, with the sentence the server sends.
		{addons, "If the removal is merged straight away (auto-merge), the warning says so instead, and the UI shows it under **Something to check**:"},
		{addons, orchestrator.OpenCatalogPRsMergedMessage(reloaderRemovalPR)},
		{addons, orchestrator.OpenCatalogPRsMessage(reloaderRemovalPR)},
		{commands, "If the removal is merged straight away (auto-merge), the line says so instead:"},
		{commands, "Warning: " + orchestrator.OpenCatalogPRsMergedMessage(reloaderRemovalPR)},
		{commands, "Warning: " + orchestrator.OpenCatalogPRsMessage(reloaderRemovalPR)},
		// PRE-UP-4: a target version the chart repository does not list.
		{endpoints, "`POST /api/v1/upgrade/check` and `POST /api/v1/upgrade/ai-summary` answer `400` with code `version_not_found` for a `target_version` that the chart repository does not list: \"" +
			service.UpgradeTargetVersionNotFoundMessage("<addon>", "<version>", "<repository>") + "\" That used to answer `500` too."},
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
