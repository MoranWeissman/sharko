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
		gitNative = "docs/site/operator/git-native-config.md"
		values    = "charts/sharko/values.yaml"
	)
	docs := map[string]string{}
	for _, rel := range []string{upgrades, addons, commands, endpoints, gitNative} {
		docs[rel] = flatDoc(readDocForKindPins(t, rel))
	}
	// values.yaml comments run over several lines, each starting with "#".
	docs[values] = strings.ReplaceAll(flatDoc(readDocForKindPins(t, values)), " # ", " ")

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
		// PRE-UP-5: a catalog.yaml Sharko cannot read stops the all-clusters
		// upgrade too, and a cluster file that is not valid is named.
		{upgrades, "When Sharko cannot read `catalog.yaml`, it stops the same way and the answer is `502 catalog_unreadable`. When you upgrade one cluster:"},
		{upgrades, orchestrator.UpgradeCatalogUnreadableMessage("podinfo", "99.0.0")},
		{upgrades, "When you upgrade all clusters:"},
		{upgrades, orchestrator.UpgradeAllCatalogUnreadableMessage([]orchestrator.UpgradeAddonV4Request{{Addon: "podinfo", Version: "6.8.0"}})},
		{upgrades, "When a cluster file that the upgrade has to read is not valid, it stops too, and the answer is `422 cluster_file_invalid`:"},
		{upgrades, orchestrator.UpgradeClusterFileInvalidMessage("cluster-addons/spoke-2.yaml", "podinfo")},
		{endpoints, "| `catalog_unreadable` | 502 | Sharko could not read `catalog.yaml`, so it could not check or change the version. Nothing was changed. |"},
		{endpoints, "| `empty_catalog_file` | 422 | `catalog.yaml` is in the repo but has nothing in it. Nothing was changed. |"},
		{endpoints, "| `cluster_file_invalid` | 422 | A cluster file in `cluster-addons/` is not valid. The message names the file. Nothing was changed. |"},
		// PRE-UP-6: anything else is the cleaned 502.
		{endpoints, "Any other failure (most often Git turning the change down) answers `502` with no code and no details. The reason is in the Sharko server log."},
		// PRE-UP-9: a catalog edit that changes nothing opens no pull request.
		{upgrades, "An edit that asks for what the entry already has opens no pull request, and the answer is `400 nothing_to_change`."},
		{endpoints, "`PATCH /api/v1/catalog/addons/{name}` (edit an addon in the catalog) answers `400` with code `nothing_to_change` when the edit asks for what the entry already has, and opens no pull request: \"" +
			orchestrator.CatalogEditNothingToChangeMessage("<addon>") + "\" That used to open a pull request with no change in it."},
		// UPGRADES-4 / DOCS-11: the public ArgoCD address must start with
		// https:// or http://, the chart refuses it otherwise, and Sharko
		// logs once why it shows no links. The warning lists three
		// addresses, not two.
		{gitNative, `!!! warning "These addresses must carry no credential"`},
		{gitNative, "Set `connection.argocd.publicURL` to the address you type in your browser to reach ArgoCD. It must start with `https://` (or `http://`), for example `https://argocd.example.com`."},
		{gitNative, "The chart refuses an address with no `https://` or `http://` in front. As it does for `serverURL`, it also refuses an address with a password or token written into it. The value reaches Sharko as the environment value `SHARKO_CONN_ARGOCD_PUBLIC_URL`. If that is set some other way and Sharko cannot use it, Sharko shows no links and writes one warning in its log that says why."},
		{gitNative, "You do not have to write `https://` in `connection.git.repoURL`, `connection.argocd.serverURL`, `ai.baseURL` or `ai.ollama.url`. `https://argocd.example.com`, a plain `argocd.example.com` and `localhost:8080` all install there. `connection.argocd.publicURL` is different: a browser opens it, so it must start with `https://` (or `http://`)."},
		{values, `publicURL: "" the address you open in a browser to reach ArgoCD. It must start with https:// (or http://), for example https://argocd.example.com.`},
	}
	for _, m := range must {
		if !strings.Contains(docs[m.doc], flatDoc(m.text)) {
			t.Errorf("%s is missing:\n%s", m.doc, m.text)
		}
	}

	banned := []struct{ doc, text string }{
		// UPGRADES-1: Sharko never sends a cluster name without its version.
		{upgrades, "every cluster except spoke-2, which runs"},
		// PRE-UP-5: the catalog sentence is no longer for one cluster only.
		{upgrades, "When you upgrade one cluster and Sharko cannot read `catalog.yaml`, it stops the same way"},
		{endpoints, "so it could not check the version (upgrade of one cluster)"},
		// UPGRADES-4 / DOCS-11.
		{gitNative, "The two addresses must carry no credential"},
		{gitNative, "You do not have to write `https://`. `https://argocd.example.com`, a plain `argocd.example.com` and `localhost:8080` all install."},
		{gitNative, "The value is also available as the environment value"},
		{values, "the address you open in a browser to reach ArgoCD, for example"},
	}
	for _, b := range banned {
		if strings.Contains(docs[b.doc], flatDoc(b.text)) {
			t.Errorf("%s still says:\n%s", b.doc, b.text)
		}
	}
}
