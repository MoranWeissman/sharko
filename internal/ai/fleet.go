package ai

import (
	"context"
	"errors"
	"fmt"

	"github.com/MoranWeissman/sharko/internal/argocd"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/models"
)

// FleetReader is the read side of the services the API and the UI answer
// with: the cluster list (GET /api/v1/clusters), one cluster's page
// (GET /api/v1/clusters/{name}), the add-on catalog (GET /api/v1/addons/catalog)
// and the dashboard numbers (GET /api/v1/dashboard/stats).
//
// WHY THIS EXISTS (walk C4, finding 1): the assistant's read tools used to
// parse the old v3 files (configuration/managed-clusters.yaml,
// configuration/addons-catalog.yaml) themselves. A v4 repo has neither, so
// list_clusters, list_addons, get_cluster_addons, find_addon_deployments,
// get_addon_on_cluster and search_addons all failed on the layout every new
// install has. internal/service already knows both layouts, and it is what
// the screens read, so the assistant now reads through it too: one parser,
// and the assistant's numbers are the dashboard's numbers.
//
// It is an interface, not a *service.ClusterService, because
// internal/service imports internal/orchestrator, which imports this
// package. internal/api supplies the adapter (aiFleetReader).
type FleetReader interface {
	// ListClusters is ClusterService.ListClusters: every cluster in Git
	// (Managed true) plus the clusters only ArgoCD knows. ArgoCD's own
	// in-cluster entry is not in it.
	ListClusters(ctx context.Context) (*models.ClustersResponse, error)
	// GetClusterDetail is ClusterService.GetClusterDetail. (nil, nil) means
	// the cluster is not in Git.
	GetClusterDetail(ctx context.Context, name string) (*models.ClusterDetailResponse, error)
	// ListAddons is AddonService.ListAddons: the approved catalog with the
	// chart address as written (needed to fetch the chart). Never put
	// RepoURL from here into text without credsafe.SafeRepoURL.
	ListAddons(ctx context.Context) ([]models.AddonCatalogEntry, error)
	// GetCatalog is AddonService.GetCatalog: the catalog with, for each
	// add-on, the clusters it is switched on for.
	GetCatalog(ctx context.Context) (*models.AddonCatalogResponse, error)
	// DashboardStats is DashboardService.GetStats.
	DashboardStats(ctx context.Context) (*models.DashboardStatisticsResponse, error)
}

// SetFleetReader wires the API's read services into the executor. Without
// one, the tools that list clusters and add-ons answer
// fleetUnavailableMessage instead of guessing from files.
func (e *ToolExecutor) SetFleetReader(f FleetReader) {
	e.fleet = f
}

// fleetUnavailableMessage is the tool result when no FleetReader is wired.
// It is a result, not an error, so the model passes it on instead of
// retrying.
const fleetUnavailableMessage = "The assistant cannot read the cluster and add-on lists right now. They are on the Clusters and Add-ons screens."

// ToolFailureSentence is what the model is told when a tool failed (and so
// what the user may read in the answer). It used to be credsafe's long
// sentence followed by "[unclassified chain=*errors.errorString]" — Go type
// names, which tell a person nothing (walk C4).
//
// Same rule as before: the error's own words never travel, because a
// failure from a chart repository, a Git host or a credentials backend can
// quote an address that carries an access token. The reason is picked from
// sentinels and Sharko's own error types only.
func ToolFailureSentence(err error) string {
	return "That step did not complete: " + toolFailureReason(err) + ". The server log has more detail."
}

// toolFailureReason names the KIND of failure in plain words, without
// reading err.Error().
func toolFailureReason(err error) string {
	var refused *argocd.WriteRefusedError
	if errors.As(err, &refused) {
		switch refused.Code {
		case argocd.WriteRefusalPermissionDenied:
			return "ArgoCD did not allow Sharko's ArgoCD account to do this"
		case argocd.WriteRefusalTokenInvalid:
			return "ArgoCD did not accept Sharko's ArgoCD token"
		case argocd.WriteRefusalNotFound:
			return "ArgoCD did not find it"
		case argocd.WriteRefusalRejected:
			return "ArgoCD would not do it"
		default:
			return "ArgoCD had a problem of its own"
		}
	}
	switch {
	case errors.Is(err, argocd.ErrPermissionDenied):
		return "ArgoCD did not allow Sharko's ArgoCD account to read this"
	case errors.Is(err, argocd.ErrTokenInvalid):
		return "ArgoCD did not accept Sharko's ArgoCD token"
	case errors.Is(err, argocd.ErrEndpointNotFound):
		return "ArgoCD did not find it"
	case errors.Is(err, gitprovider.ErrFileNotFound):
		return "a file it needed is not in the Git repo"
	}
	return credsafe.PlainFailureReason(err)
}

// clusterStateWord turns a cluster's connection_status (as the cluster list
// carries it) into the word the Clusters screen uses.
func clusterStateWord(status string) string {
	switch status {
	case "Successful", "Connected":
		return "connected"
	case "", "Unknown", "unknown":
		return "not checked by ArgoCD yet"
	case "missing":
		return "missing from ArgoCD"
	case "not_in_git":
		return "only in ArgoCD"
	case "Failed":
		return "connection failed"
	default:
		return "state unknown"
	}
}

// enabledAddonCount counts the "<addon>: enabled" labels. ClusterService
// synthesises the same labels from cluster-addons/<name>.yaml on a v4 repo,
// so this works on both layouts.
func enabledAddonCount(labels map[string]string) int {
	n := 0
	for _, v := range labels {
		if v == "enabled" {
			n++
		}
	}
	return n
}

// deploymentStatusWord is one add-on deployment's state, from Sharko's own
// status word (never ArgoCD's text).
func deploymentStatusWord(d models.AddonDeploymentInfo) string {
	switch d.Status {
	case "missing":
		return "no ArgoCD application yet"
	case "":
		return "unknown"
	}
	return d.Status
}

// argocdStateSuffix is ", health=X, sync=Y" with the ArgoCD words passed
// through credsafe, or "" when ArgoCD has nothing for it.
func argocdStateSuffix(health, sync string) string {
	if health == "" && sync == "" {
		return ", no ArgoCD application yet"
	}
	return fmt.Sprintf(", health=%s, sync=%s", credsafe.SafeHealthStatus(health), credsafe.SafeSyncStatus(sync))
}

// catalogLine is one add-on of the catalog, as list_addons and
// search_addons print it.
func catalogLine(a models.AddonCatalogItem) string {
	// B11: the repository address is routinely written with the access
	// token inside it, and this text goes to the AI provider.
	return fmt.Sprintf("- %s: chart=%s, version=%s, repo=%s, enabled on %d cluster(s)\n",
		a.AddonName, a.Chart, a.Version, credsafe.SafeRepoURL(a.RepoURL), a.EnabledClusters)
}

// chartFor finds an add-on's chart address and name in the catalog, for the
// tools that fetch the chart. found is false when the add-on is not in the
// catalog (or no FleetReader is wired).
func (e *ToolExecutor) chartFor(ctx context.Context, addonName string) (repoURL, chart string, found bool, err error) {
	if e.fleet == nil || addonName == "" {
		return "", "", false, nil
	}
	addons, err := e.fleet.ListAddons(ctx)
	if err != nil {
		return "", "", false, err
	}
	for _, a := range addons {
		if a.Name == addonName && a.RepoURL != "" {
			return a.RepoURL, a.Chart, true, nil
		}
	}
	return "", "", false, nil
}

// toolOffered reports whether name is one of the tools the model was
// offered: GetToolDefinitions(writeEnabled) is the one list.
func toolOffered(name string, writeEnabled bool) bool {
	for _, t := range GetToolDefinitions(writeEnabled) {
		if t.Function.Name == name {
			return true
		}
	}
	return false
}

// toolNotOfferedSentence is the result for a tool the model was not offered.
func toolNotOfferedSentence(name string) string {
	for _, t := range GetWriteToolDefinitions() {
		if t.Function.Name == name {
			return fmt.Sprintf("The tool %q is not available in this chat, so it was not run. The assistant can only make changes when an admin turns on gitops.actions.enabled in the Helm values.", name)
		}
	}
	return fmt.Sprintf("There is no tool called %q, so nothing was run.", name)
}
