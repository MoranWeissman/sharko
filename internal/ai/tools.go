package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/MoranWeissman/sharko/internal/argocd"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/gitprovider"
	"github.com/MoranWeissman/sharko/internal/helm"
	"github.com/MoranWeissman/sharko/internal/models"
	"gopkg.in/yaml.v3"
)

// ToolDefinition describes a tool for the Ollama API.
type ToolDefinition struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolFunction describes a callable function for the LLM.
type ToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ToolPRTracker is the subset of prtracker.Tracker that the AI write tools
// use to surface the PRs they create on the dashboard PR panel. Defined
// locally to avoid an import cycle (internal/ai cannot import
// internal/prtracker because the audit dependency would close back).
type ToolPRTracker interface {
	TrackPR(ctx context.Context, pr ToolTrackedPR) error
}

// ToolTrackedPR mirrors prtracker.PRInfo for the small subset the AI write
// tools need. The api-side adapter converts this back to prtracker.PRInfo.
type ToolTrackedPR struct {
	PRID      int
	PRUrl     string
	PRBranch  string
	PRTitle   string
	PRBase    string
	Cluster   string
	Addon     string
	Operation string
	User      string
	Source    string
}

// ToolExecutor can execute tools against the platform's data sources.
type ToolExecutor struct {
	parser              *config.Parser
	fetcher             *helm.Fetcher
	gp                  gitprovider.GitProvider // default/active connection
	ac                  *argocd.Client
	memory              *MemoryStore
	connections         map[string]gitprovider.GitProvider // named connections for multi-repo operations
	managedClustersPath string                             // path in Git repo to managed-clusters.yaml
	prTracker           ToolPRTracker                      // optional — surface AI-tool PRs on the dashboard panel
	fleet               FleetReader                        // the API's read services (clusters, catalog, dashboard); see fleet.go

	// baseBranchFn is the per-instance test seam (matches the identical
	// convention in internal/service/addon.go) for the configured GitOps
	// base branch. Wired via SetBaseBranchFn to api.Server.GitopsBaseBranch
	// in production so the write tools (enable_addon, disable_addon,
	// update_addon_version) read from and PR against the connection's
	// configured branch instead of a hardcoded "main" (v4-wave2 review
	// H-3). nil (the zero value — tests, and any caller that never wires
	// it) falls back to "main" via branch() below.
	baseBranchFn func() string
}

// NewToolExecutor creates a new ToolExecutor with the given providers.
// connections is an optional map of named GitProviders for multi-repo operations (can be nil).
// managedClustersPath is the Git repo path to managed-clusters.yaml; defaults to
// "configuration/managed-clusters.yaml" when empty.
func NewToolExecutor(gp gitprovider.GitProvider, ac *argocd.Client, memory *MemoryStore, connections map[string]gitprovider.GitProvider, managedClustersPath string) *ToolExecutor {
	if managedClustersPath == "" {
		managedClustersPath = "configuration/managed-clusters.yaml"
	}
	return &ToolExecutor{
		parser:              config.NewParser(),
		fetcher:             helm.NewFetcher(),
		gp:                  gp,
		ac:                  ac,
		memory:              memory,
		connections:         connections,
		managedClustersPath: managedClustersPath,
	}
}

// SetPRTracker wires the dashboard PR tracker into the executor so PRs
// created by the write tools (enable_addon, disable_addon,
// update_addon_version) surface on the Pull Requests panel under the
// "AI" filter chip. nil disables tracking (test seam).
func (e *ToolExecutor) SetPRTracker(t ToolPRTracker) {
	e.prTracker = t
}

// SetBaseBranchFn wires in a live accessor for the configured GitOps base
// branch (e.g. api.Server.GitopsBaseBranch). The function is called on every
// read rather than snapshotted once, so it stays correct across
// ReinitializeFromConnection hot-reloads — same contract as
// AddonService.SetBaseBranchFn.
func (e *ToolExecutor) SetBaseBranchFn(fn func() string) {
	e.baseBranchFn = fn
}

// branch returns the configured GitOps base branch, defaulting to "main"
// when no seam is wired (tests, e2e harness) or it resolves to "".
func (e *ToolExecutor) branch() string {
	if e.baseBranchFn == nil {
		return "main"
	}
	if b := e.baseBranchFn(); b != "" {
		return b
	}
	return "main"
}

// resolveProvider returns the GitProvider for the given connection name,
// falling back to the default provider if the name is empty or not found.
func (e *ToolExecutor) resolveProvider(connectionName string) gitprovider.GitProvider {
	if connectionName != "" && e.connections != nil {
		if gp, ok := e.connections[connectionName]; ok {
			return gp
		}
	}
	return e.gp
}

// GetToolDefinitions returns all available tool definitions.
// When writeEnabled is true, write tools (enable_addon, disable_addon, etc.) are included.
func GetToolDefinitions(writeEnabled bool) []ToolDefinition {
	tools := []ToolDefinition{
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "list_clusters",
				Description: "List all Kubernetes clusters managed by this platform with their connection status",
				Parameters:  json.RawMessage(`{"type":"object","properties":{}}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_cluster_addons",
				Description: "Get the list of addons enabled on a specific cluster with their health status",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"cluster_name":{"type":"string","description":"Name of the cluster"}},"required":["cluster_name"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "list_addons",
				Description: "List all addons defined in the catalog (NOT necessarily deployed). This shows what addons COULD be deployed, not what IS deployed. To see what is actually deployed/running, use get_argocd_app_health instead.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{}}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_addon_values",
				Description: "Get the global default values configuration for a specific addon",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"addon_name":{"type":"string","description":"Name of the addon"}},"required":["addon_name"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_cluster_values",
				Description: "Get the per-cluster configuration overrides for a specific cluster",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"cluster_name":{"type":"string","description":"Name of the cluster"}},"required":["cluster_name"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "find_addon_deployments",
				Description: "Find which clusters have a specific addon installed and its status on each. Use this when asked 'where is addon X deployed' or 'which clusters have addon X'",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"addon_name":{"type":"string","description":"Name of the addon to search for, e.g. datadog, istio-base, keda"}},"required":["addon_name"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_argocd_app_health",
				Description: "Get what addons are ACTUALLY DEPLOYED and running in ArgoCD with their health and sync status. Use this when asked 'what is deployed' or 'what addons are running'. Optionally filter by cluster name.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"cluster_name":{"type":"string","description":"Optional cluster name to filter by"}}}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "compare_chart_versions",
				Description: "Compare values.yaml between two versions of a Helm chart to find changes",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"addon_name":{"type":"string","description":"Name of the addon"},"current_version":{"type":"string","description":"Current version"},"target_version":{"type":"string","description":"Target version to compare"}},"required":["addon_name","current_version","target_version"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "list_chart_versions",
				Description: "List available versions for a Helm chart",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"addon_name":{"type":"string","description":"Name of the addon"}},"required":["addon_name"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_addon_on_cluster",
				Description: "Get detailed information about a specific addon on a specific cluster, including version, health status, and whether it's enabled. Use this when asked about a specific addon on a specific cluster.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"addon_name":{"type":"string","description":"Name of the addon (e.g. datadog, istio-base)"},"cluster_name":{"type":"string","description":"Name of the cluster"}},"required":["addon_name","cluster_name"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_unhealthy_addons",
				Description: "Find all addons that are not healthy across all clusters. Returns addons with Degraded, Progressing, or Unknown health status.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{}}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_cluster_status",
				Description: "Get the connection status of all clusters (Connected, Failed, Unknown). Use this to find disconnected or problematic clusters.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{}}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_recent_syncs",
				Description: "Get recent sync/deployment activity across all ArgoCD applications. Shows what was deployed recently.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"limit":{"type":"string","description":"Maximum number of results (default 10)"}}}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_platform_info",
				Description: "Get platform information including ArgoCD version, total clusters, total applications, and overall health summary.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{}}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_addon_config_on_cluster",
				Description: "Get the specific configuration values for an addon on a particular cluster, including both global defaults and cluster-specific overrides.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"addon_name":{"type":"string","description":"Name of the addon"},"cluster_name":{"type":"string","description":"Name of the cluster"}},"required":["addon_name","cluster_name"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "search_addons",
				Description: "Search for addons by name (partial match). Use this when the user mentions an addon name that might not be exact.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","description":"Search term to match against addon names"}},"required":["query"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_release_notes",
				Description: "Fetch release notes for a specific version of a Helm chart addon from GitHub",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"addon_name":{"type":"string","description":"Name of the addon"},"version":{"type":"string","description":"Version to get release notes for"}},"required":["addon_name","version"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_app_resources",
				Description: "Get all Kubernetes resources (pods, services, configmaps, deployments, CRDs, etc.) managed by an ArgoCD application. Shows resource health and sync status. Never returns secrets.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"app_name":{"type":"string","description":"Name of the ArgoCD application"},"resource_kind":{"type":"string","description":"Optional: filter by resource kind like Pod, Service, ConfigMap"}},"required":["app_name"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_app_events",
				Description: "Get recent Kubernetes events for an ArgoCD application's resources. Useful for debugging issues, seeing deployment progress, or understanding failures.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"app_name":{"type":"string","description":"Name of the ArgoCD application"}},"required":["app_name"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_app_details",
				Description: "Get detailed information about an ArgoCD application including source repo, sync policy, operation history, conditions, and deployment timestamps.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"app_name":{"type":"string","description":"Name of the ArgoCD application"}},"required":["app_name"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "web_search",
				Description: "Search the internet for information about Kubernetes addons, Helm charts, CVEs, best practices, documentation, or troubleshooting. Use this when the user asks about something that requires external knowledge.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","description":"Search query"}},"required":["query"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_pod_logs",
				Description: "Get recent log lines from a pod managed by an ArgoCD application. ArgoCD proxies the request to the remote cluster. Use this to debug pod issues, check error messages, or understand what a pod is doing.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"app_name":{"type":"string","description":"ArgoCD application name (e.g. datadog-devops-argocd-addons-dev-eks)"},"namespace":{"type":"string","description":"Kubernetes namespace of the pod"},"pod_name":{"type":"string","description":"Name of the pod"},"container":{"type":"string","description":"Optional: specific container name"},"tail_lines":{"type":"string","description":"Number of log lines to return (default 50)"}},"required":["app_name","namespace","pod_name"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "save_memory",
				Description: "Save an important observation or learning for future conversations. Use this to remember user preferences, platform patterns, frequently asked questions, or useful discoveries. Only save genuinely useful information.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"content":{"type":"string","description":"The observation or learning to remember"},"category":{"type":"string","description":"Category: user_preference, platform_observation, addon_info, troubleshooting, or faq"}},"required":["content","category"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "recall_memories",
				Description: "Search through saved memories from previous conversations. Use this to recall previously learned information.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","description":"Search term to find relevant memories"}},"required":["query"]}`),
			},
		},
		{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_argocd_cluster_connection",
				Description: "Get the ArgoCD connection state and error message for a specific cluster. Use this FIRST when investigating cluster connection failures.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"cluster_name":{"type":"string","description":"Name of the cluster to check"}},"required":["cluster_name"]}`),
			},
		},
	}
	if writeEnabled {
		tools = append(tools, GetWriteToolDefinitions()...)
	}
	return tools
}

// ExecuteTool runs a tool and returns the result as a string.
func (e *ToolExecutor) ExecuteTool(ctx context.Context, name string, args json.RawMessage, callerRole authz.Role) (string, error) {
	var params map[string]string
	json.Unmarshal(args, &params) //nolint:errcheck // best-effort parse

	// Gate write tools on the caller's role. A write tool invoked on behalf of
	// a user who lacks permission is refused with the SAME authz decision the
	// equivalent direct REST endpoint uses. Read tools are never gated.
	if err := authorizeWriteTool(callerRole, name); err != nil {
		// Return the refusal as the tool result (not a hard error) so the LLM
		// relays it to the user instead of the chat turn failing outright.
		return err.Error(), nil
	}

	switch name {
	case "list_clusters":
		return e.listClusters(ctx)
	case "get_cluster_addons":
		// Accept both cluster_name and name as parameter (LLMs sometimes use wrong key)
		cn := params["cluster_name"]
		if cn == "" {
			cn = params["name"]
		}
		if cn == "" {
			cn = params["cluster"]
		}
		return e.getClusterAddons(ctx, cn)
	case "list_addons":
		return e.listAddons(ctx)
	case "get_addon_values":
		return e.getAddonValues(ctx, params["addon_name"])
	case "get_cluster_values":
		return e.getClusterValues(ctx, params["cluster_name"])
	case "find_addon_deployments":
		an := params["addon_name"]
		if an == "" {
			an = params["name"]
		}
		if an == "" {
			an = params["addon"]
		}
		return e.findAddonDeployments(ctx, an)
	case "get_argocd_app_health":
		return e.getArgocdHealth(ctx, params["cluster_name"])
	case "compare_chart_versions":
		return e.compareVersions(ctx, params["addon_name"], params["current_version"], params["target_version"])
	case "list_chart_versions":
		return e.listChartVersions(ctx, params["addon_name"])
	case "get_addon_on_cluster":
		return e.getAddonOnCluster(ctx, params["addon_name"], params["cluster_name"])
	case "get_unhealthy_addons":
		return e.getUnhealthyAddons(ctx)
	case "get_cluster_status":
		return e.getClusterStatus(ctx)
	case "get_recent_syncs":
		limit := 10
		if l, ok := params["limit"]; ok && l != "" {
			fmt.Sscanf(l, "%d", &limit)
		}
		return e.getRecentSyncs(ctx, limit)
	case "get_platform_info":
		return e.getPlatformInfo(ctx)
	case "get_addon_config_on_cluster":
		return e.getAddonConfigOnCluster(ctx, params["addon_name"], params["cluster_name"])
	case "search_addons":
		return e.searchAddons(ctx, params["query"])
	case "get_release_notes":
		return e.getReleaseNotes(ctx, params["addon_name"], params["version"])
	case "get_app_resources":
		an := params["app_name"]
		if an == "" {
			an = params["name"]
		}
		return e.getAppResources(ctx, an, params["resource_kind"])
	case "get_app_events":
		an := params["app_name"]
		if an == "" {
			an = params["name"]
		}
		return e.getAppEvents(ctx, an)
	case "get_app_details":
		an := params["app_name"]
		if an == "" {
			an = params["name"]
		}
		return e.getAppDetails(ctx, an)
	case "web_search":
		q := params["query"]
		if q == "" {
			q = params["q"]
		}
		return e.webSearch(ctx, q)
	case "get_pod_logs":
		an := params["app_name"]
		if an == "" {
			an = params["name"]
		}
		tailLines := 50
		if t, ok := params["tail_lines"]; ok && t != "" {
			fmt.Sscanf(t, "%d", &tailLines)
		}
		return e.getPodLogs(ctx, an, params["namespace"], params["pod_name"], params["container"], tailLines)
	case "save_memory", "recall_memories":
		// Whose notes: the signed-in user on ctx (internal/api sets it from
		// the authenticated request). Never a tool argument, so the model
		// cannot read or write another user's notes (walk C4, finding 2).
		owner, ok := memoryOwner(ctx)
		if e.memory == nil || !ok {
			return "Notes are not available in this chat.", nil
		}
		if name == "save_memory" {
			return e.memory.Add(owner, params["content"], params["category"]), nil
		}
		return e.memory.Search(owner, params["query"]), nil
	case "get_argocd_cluster_connection":
		cn := params["cluster_name"]
		if cn == "" {
			cn = params["name"]
		}
		if cn == "" {
			cn = params["cluster"]
		}
		return e.getArgoCDClusterConnection(ctx, cn)
	case "enable_addon":
		return e.enableAddon(ctx, params["connection"], params["cluster_name"], params["addon_name"])
	case "disable_addon":
		return e.disableAddon(ctx, params["connection"], params["cluster_name"], params["addon_name"])
	case "update_addon_version":
		return e.updateAddonVersion(ctx, params["connection"], params["addon_name"], params["version"])
	case "sync_argocd_app":
		an := params["app_name"]
		if an == "" {
			an = params["name"]
		}
		return e.syncArgocdApp(ctx, an)
	case "refresh_argocd_app":
		an := params["app_name"]
		if an == "" {
			an = params["name"]
		}
		hard := strings.EqualFold(params["hard"], "true")
		return e.refreshArgocdApp(ctx, an, hard)
	default:
		return "", fmt.Errorf("unknown tool: %s", name)
	}
}

func (e *ToolExecutor) listClusters(ctx context.Context) (string, error) {
	if e.fleet == nil {
		return fleetUnavailableMessage, nil
	}
	resp, err := e.fleet.ListClusters(ctx)
	if err != nil {
		return "", err
	}

	// Same split as the Clusters screen and the dashboard: the clusters in
	// Git are Sharko's; the rest are only in ArgoCD. The dashboard's cluster
	// total is the first group, so the assistant says that number too.
	var managed, argocdOnly strings.Builder
	nManaged, nArgo, nConnected := 0, 0, 0
	for _, c := range resp.Clusters {
		state := clusterStateWord(c.ConnectionStatus)
		if !c.Managed {
			nArgo++
			fmt.Fprintf(&argocdOnly, "- %s: %s\n", c.Name, state)
			continue
		}
		nManaged++
		if state == "connected" {
			nConnected++
		}
		fmt.Fprintf(&managed, "- %s: %s, %d addons enabled\n", c.Name, state, enabledAddonCount(c.Labels))
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Clusters managed by Sharko: %d (%d connected)\n", nManaged, nConnected)
	if nManaged == 0 {
		sb.WriteString("(none yet)\n")
	}
	sb.WriteString(managed.String())
	if nArgo > 0 {
		fmt.Fprintf(&sb, "\nClusters only ArgoCD knows (not managed by Sharko): %d\n%s", nArgo, argocdOnly.String())
	}
	if resp.ArgocdUnavailableReason != "" {
		sb.WriteString("\nArgoCD could not be read just now, so the connection state of every cluster is unknown.\n")
	}
	return sb.String(), nil
}

func (e *ToolExecutor) findAddonDeployments(ctx context.Context, addonName string) (string, error) {
	if addonName == "" {
		return "Please specify an addon name.", nil
	}
	if e.fleet == nil {
		return fleetUnavailableMessage, nil
	}
	cat, err := e.fleet.GetCatalog(ctx)
	if err != nil {
		return "", err
	}
	for _, item := range cat.Addons {
		if item.AddonName != addonName {
			continue
		}
		var sb strings.Builder
		n := 0
		for _, d := range item.Applications {
			if !d.Enabled {
				continue
			}
			n++
			version := ""
			if d.ConfiguredVersion != "" {
				version = " (version: " + d.ConfiguredVersion + ")"
			}
			fmt.Fprintf(&sb, "- %s%s, status=%s\n", d.ClusterName, version, deploymentStatusWord(d))
		}
		if n == 0 {
			return fmt.Sprintf("Addon '%s' is in the catalog but is not enabled on any cluster.", addonName), nil
		}
		return fmt.Sprintf("Addon '%s' is ENABLED on %d cluster(s):\n%s", addonName, n, sb.String()), nil
	}
	return fmt.Sprintf("Addon '%s' is not in your catalog.", addonName), nil
}

func (e *ToolExecutor) getClusterAddons(ctx context.Context, clusterName string) (string, error) {
	if clusterName == "" {
		return "Please specify a cluster name.", nil
	}
	if e.fleet == nil {
		return fleetUnavailableMessage, nil
	}
	detail, err := e.fleet.GetClusterDetail(ctx, clusterName)
	if err != nil {
		return "", err
	}
	if detail == nil {
		return fmt.Sprintf("Cluster '%s' is not one of the clusters Sharko manages.", clusterName), nil
	}
	var sb strings.Builder
	for _, a := range detail.Addons {
		if !a.Enabled {
			continue
		}
		fmt.Fprintf(&sb, "- %s: version=%s, enabled%s\n", a.AddonName, a.CurrentVersion, argocdStateSuffix(a.ArgocdHealthStatus, a.ArgocdSyncStatus))
	}
	if sb.Len() == 0 {
		return "No addons are enabled on this cluster.", nil
	}
	return sb.String(), nil
}

func (e *ToolExecutor) listAddons(ctx context.Context) (string, error) {
	if e.fleet == nil {
		return fleetUnavailableMessage, nil
	}
	cat, err := e.fleet.GetCatalog(ctx)
	if err != nil {
		return "", err
	}
	if len(cat.Addons) == 0 {
		return "Your catalog has no addons yet.", nil
	}
	var sb strings.Builder
	for _, a := range cat.Addons {
		sb.WriteString(catalogLine(a))
	}
	return sb.String(), nil
}

func (e *ToolExecutor) getAddonValues(ctx context.Context, addonName string) (string, error) {
	// A v4 repo keeps addon values under values/global/. Reading the v3
	// path there would return "no values file found" for an addon that has
	// values — a confident wrong answer. Say what is actually true instead.
	if e.isV4Repo(ctx) {
		return v4ValuesUnsupportedMessage, nil
	}
	data, err := e.gp.GetFileContent(ctx, fmt.Sprintf("configuration/addons-global-values/%s.yaml", addonName), "main")
	if err != nil {
		return fmt.Sprintf("No global values file found for %s", addonName), nil
	}
	// Truncate to 2000 chars to keep context manageable
	s := string(data)
	if len(s) > 2000 {
		s = s[:2000] + "\n... (truncated)"
	}
	return s, nil
}

func (e *ToolExecutor) getClusterValues(ctx context.Context, clusterName string) (string, error) {
	// Same reasoning as getAddonValues — v4 per-cluster overrides live at
	// values/clusters/<cluster>/<addon>.yaml.
	if e.isV4Repo(ctx) {
		return v4ValuesUnsupportedMessage, nil
	}
	data, err := e.gp.GetFileContent(ctx, fmt.Sprintf("configuration/addons-clusters-values/%s.yaml", clusterName), "main")
	if err != nil {
		return fmt.Sprintf("No values file found for cluster %s", clusterName), nil
	}
	s := string(data)
	if len(s) > 2000 {
		s = s[:2000] + "\n... (truncated)"
	}
	return s, nil
}

func (e *ToolExecutor) getArgocdHealth(ctx context.Context, clusterName string) (string, error) {
	apps, err := e.ac.ListApplications(ctx)
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	for _, app := range apps {
		if clusterName != "" && app.DestinationName != clusterName {
			continue
		}
		fmt.Fprintf(&sb, "- %s: health=%s, sync=%s, dest=%s\n", app.Name, app.HealthStatus, app.SyncStatus, app.DestinationName)
	}
	if sb.Len() == 0 {
		return "No applications found.", nil
	}
	return sb.String(), nil
}

func (e *ToolExecutor) compareVersions(ctx context.Context, addonName, currentVersion, targetVersion string) (string, error) {
	repoURL, chart, found, err := e.chartFor(ctx, addonName)
	if err != nil {
		return "", err
	}
	if !found {
		return "Addon not found in catalog.", nil
	}

	oldValues, err := e.fetcher.FetchValues(ctx, repoURL, chart, currentVersion)
	if err != nil {
		return fmt.Sprintf("Could not fetch version %s: %s.", currentVersion, toolFailureReason(err)), nil
	}
	newValues, err := e.fetcher.FetchValues(ctx, repoURL, chart, targetVersion)
	if err != nil {
		return fmt.Sprintf("Could not fetch version %s: %s.", targetVersion, toolFailureReason(err)), nil
	}

	added, removed, changed, err := helm.DiffValues(oldValues, newValues)
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Comparing %s v%s -> v%s:\n", addonName, currentVersion, targetVersion)
	fmt.Fprintf(&sb, "%d added, %d removed, %d changed\n\n", len(added), len(removed), len(changed))

	if len(changed) > 0 {
		sb.WriteString("Key changes:\n")
		for i, c := range changed {
			if i >= 10 {
				fmt.Fprintf(&sb, "... and %d more\n", len(changed)-10)
				break
			}
			fmt.Fprintf(&sb, "  %s: %s -> %s\n", c.Path, c.OldValue, c.NewValue)
		}
	}
	return sb.String(), nil
}

func (e *ToolExecutor) listChartVersions(ctx context.Context, addonName string) (string, error) {
	repoURL, chart, found, err := e.chartFor(ctx, addonName)
	if err != nil {
		return "", err
	}
	if !found {
		return "Addon not found.", nil
	}

	versions, err := e.fetcher.ListVersions(ctx, repoURL, chart)
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	limit := 15
	if len(versions) < limit {
		limit = len(versions)
	}
	for i := 0; i < limit; i++ {
		fmt.Fprintf(&sb, "- %s\n", versions[i].Version)
	}
	if len(versions) > limit {
		fmt.Fprintf(&sb, "... and %d more versions\n", len(versions)-limit)
	}
	return sb.String(), nil
}

func (e *ToolExecutor) getAddonOnCluster(ctx context.Context, addonName, clusterName string) (string, error) {
	if addonName == "" {
		return "Please specify an addon name.", nil
	}
	if clusterName == "" {
		return "Please specify a cluster name.", nil
	}
	if e.fleet == nil {
		return fleetUnavailableMessage, nil
	}
	detail, err := e.fleet.GetClusterDetail(ctx, clusterName)
	if err != nil {
		return "", err
	}
	if detail == nil {
		return fmt.Sprintf("Cluster '%s' not found.", clusterName), nil
	}

	for _, a := range detail.Addons {
		if a.AddonName != addonName {
			continue
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "Addon: %s\n", addonName)
		fmt.Fprintf(&sb, "Cluster: %s\n", clusterName)
		fmt.Fprintf(&sb, "Enabled: %v\n", a.Enabled)
		overrideNote := ""
		if a.HasVersionOverride && a.CustomVersion != "" {
			overrideNote = " (pinned on this cluster)"
		}
		fmt.Fprintf(&sb, "Version: %s%s\n", a.CurrentVersion, overrideNote)

		if a.Enabled {
			if a.ArgocdHealthStatus != "" || a.ArgocdSyncStatus != "" {
				fmt.Fprintf(&sb, "ArgoCD Health: %s\n", credsafe.SafeHealthStatus(a.ArgocdHealthStatus))
				fmt.Fprintf(&sb, "ArgoCD Sync: %s\n", credsafe.SafeSyncStatus(a.ArgocdSyncStatus))
			} else {
				sb.WriteString("ArgoCD: no application for it yet\n")
			}
			if e.ac != nil {
				appName := addonName + "-" + clusterName
				if app, appErr := e.ac.GetApplication(ctx, appName); appErr == nil && app != nil {
					if app.ReconciledAt != "" {
						fmt.Fprintf(&sb, "Last Reconciled: %s\n", app.ReconciledAt)
					}
					if app.OperationMessage != "" {
						// Never ArgoCD's own words (B8).
						fmt.Fprintf(&sb, "Operation Message: %s\n", safeOperationMessage(app))
					}
				}
			}
		}
		return sb.String(), nil
	}
	return fmt.Sprintf("Addon '%s' is not configured on cluster '%s'.", addonName, clusterName), nil
}

func (e *ToolExecutor) getUnhealthyAddons(ctx context.Context) (string, error) {
	apps, err := e.ac.ListApplications(ctx)
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	count := 0
	for _, app := range apps {
		if app.HealthStatus != "Healthy" && app.HealthStatus != "" {
			count++
			fmt.Fprintf(&sb, "- %s: health=%s, sync=%s, cluster=%s\n",
				app.Name, app.HealthStatus, app.SyncStatus, app.DestinationName)
			if app.OperationMessage != "" {
				fmt.Fprintf(&sb, "    message: %s\n", safeOperationMessage(&app))
			}
		}
	}

	if count == 0 {
		return "All addons are healthy.", nil
	}
	return fmt.Sprintf("Found %d unhealthy addons:\n%s", count, sb.String()), nil
}

func (e *ToolExecutor) getClusterStatus(ctx context.Context) (string, error) {
	clusters, err := e.ac.ListClusters(ctx)
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	for _, c := range clusters {
		state := c.ConnectionState
		if state == "" {
			state = "Unknown"
		}
		note := ""
		if c.Name == "in-cluster" || strings.HasPrefix(c.Server, "https://kubernetes.default") {
			// ArgoCD's entry for the cluster it runs in. The dashboard does
			// not count it as a Sharko cluster, so say so.
			note = " — ArgoCD's own cluster, not one Sharko manages"
		}
		fmt.Fprintf(&sb, "- %s: %s (server: %s)%s\n", c.Name, credsafe.SafeConnectionState(state), c.Server, note)
	}

	if sb.Len() == 0 {
		return "No clusters found.", nil
	}
	return fmt.Sprintf("ArgoCD cluster connections (%d entries in ArgoCD):\n%s", len(clusters), sb.String()), nil
}

func (e *ToolExecutor) getArgoCDClusterConnection(ctx context.Context, clusterName string) (string, error) {
	if clusterName == "" {
		return "Please specify a cluster name.", nil
	}
	status, _, err := argocd.NewService(e.ac).GetClusterConnectionInfo(ctx, clusterName)
	if err != nil {
		return fmt.Sprintf("Error fetching connection info for cluster %q: %v", clusterName, err), nil
	}
	// ArgoCD's connectionMessage is the credentials layer's words quoted in
	// full; the assistant gets Sharko's own sentence instead (B8).
	safeStatus := credsafe.SafeConnectionState(status)
	result := fmt.Sprintf("ArgoCD connection to %s: Status=%s", clusterName, safeStatus)
	if safeStatus == "Failed" || safeStatus == credsafe.Unrecognised {
		result += ", Message=" + credsafe.ArgocdClusterConnectionFailureMessage
	}
	return result, nil
}

func (e *ToolExecutor) getRecentSyncs(ctx context.Context, limit int) (string, error) {
	apps, err := e.ac.ListApplications(ctx)
	if err != nil {
		return "", err
	}

	// Sort apps by ReconciledAt descending (most recent first)
	sort.Slice(apps, func(i, j int) bool {
		return apps[i].ReconciledAt > apps[j].ReconciledAt
	})

	if limit <= 0 {
		limit = 10
	}
	if limit > len(apps) {
		limit = len(apps)
	}

	var sb strings.Builder
	for i := 0; i < limit; i++ {
		app := apps[i]
		syncTime := app.ReconciledAt
		if syncTime == "" {
			syncTime = "N/A"
		}
		fmt.Fprintf(&sb, "- %s: health=%s, sync=%s, cluster=%s, reconciledAt=%s\n",
			app.Name, app.HealthStatus, app.SyncStatus, app.DestinationName, syncTime)
	}

	if sb.Len() == 0 {
		return "No applications found.", nil
	}
	return fmt.Sprintf("Recent sync activity (showing %d of %d apps):\n%s", limit, len(apps), sb.String()), nil
}

func (e *ToolExecutor) getPlatformInfo(ctx context.Context) (string, error) {
	var sb strings.Builder

	// ArgoCD version
	version, err := e.ac.GetVersion(ctx)
	if err != nil {
		fmt.Fprintf(&sb, "ArgoCD Version: unable to fetch (%s)\n", toolFailureReason(err))
	} else {
		v := version["Version"]
		if v == "" {
			v = "unknown"
		}
		fmt.Fprintf(&sb, "ArgoCD Version: %s\n", v)
	}

	// The numbers below are the dashboard's own (walk C4: the assistant
	// said 4 clusters / 1 connected / 1 application while the dashboard
	// said 3 / 0 / 0, because it counted ArgoCD's in-cluster entry and
	// Sharko's own engine application).
	if e.fleet == nil {
		sb.WriteString(fleetUnavailableMessage + "\n")
		return sb.String(), nil
	}
	stats, err := e.fleet.DashboardStats(ctx)
	if err != nil {
		fmt.Fprintf(&sb, "Dashboard numbers: unable to fetch (%s)\n", toolFailureReason(err))
		return sb.String(), nil
	}
	c := stats.Clusters
	fmt.Fprintf(&sb, "Clusters managed by Sharko: %d (%d connected, %d pending, %d not tested yet, %d failed, %d missing from ArgoCD",
		c.Total, c.Connected, c.Pending, c.Untested, c.Failed, c.Missing)
	if c.Unknown > 0 {
		fmt.Fprintf(&sb, ", %d unknown because ArgoCD could not be read", c.Unknown)
	}
	sb.WriteString(")\n")
	if c.ArgocdOnly > 0 {
		fmt.Fprintf(&sb, "Clusters only ArgoCD knows (not managed by Sharko): %d\n", c.ArgocdOnly)
	}
	a := stats.Applications
	fmt.Fprintf(&sb, "Addon applications: %d\n", a.Total)
	fmt.Fprintf(&sb, "Health: %d healthy, %d degraded, %d progressing, %d unknown\n",
		a.ByHealthStatus.Healthy, a.ByHealthStatus.Degraded, a.ByHealthStatus.Progressing, a.ByHealthStatus.Unknown)
	fmt.Fprintf(&sb, "Sync: %d synced, %d out-of-sync, %d unknown\n",
		a.BySyncStatus.Synced, a.BySyncStatus.OutOfSync, a.BySyncStatus.Unknown)
	fmt.Fprintf(&sb, "Addons in the catalog: %d (%d enabled on a cluster)\n", stats.Addons.TotalAvailable, stats.Addons.EnabledDeployments)
	fmt.Fprintf(&sb, "Sharko engine application: health=%s, sync=%s\n",
		credsafe.SafeHealthStatus(stats.BootstrapAppHealth), credsafe.SafeSyncStatus(stats.BootstrapAppSync))
	return sb.String(), nil
}

func (e *ToolExecutor) getAddonConfigOnCluster(ctx context.Context, addonName, clusterName string) (string, error) {
	if addonName == "" {
		return "Please specify an addon name.", nil
	}
	if clusterName == "" {
		return "Please specify a cluster name.", nil
	}

	// Both layers this tool reads are v3-only paths.
	if e.isV4Repo(ctx) {
		return v4ValuesUnsupportedMessage, nil
	}

	var sb strings.Builder

	// Fetch global values
	globalData, err := e.gp.GetFileContent(ctx, fmt.Sprintf("configuration/addons-global-values/%s.yaml", addonName), "main")
	if err != nil {
		fmt.Fprintf(&sb, "Global values: not found for addon '%s'\n", addonName)
	} else {
		s := string(globalData)
		if len(s) > 1500 {
			s = s[:1500] + "\n... (truncated)"
		}
		fmt.Fprintf(&sb, "=== Global values for %s ===\n%s\n\n", addonName, s)
	}

	// Fetch cluster values and extract addon section
	clusterData, err := e.gp.GetFileContent(ctx, fmt.Sprintf("configuration/addons-clusters-values/%s.yaml", clusterName), "main")
	if err != nil {
		fmt.Fprintf(&sb, "Cluster values: not found for cluster '%s'\n", clusterName)
	} else {
		// Parse the YAML to extract the addon-specific section
		var raw map[string]interface{}
		if yamlErr := yaml.Unmarshal(clusterData, &raw); yamlErr != nil {
			// Fall back to showing raw content
			s := string(clusterData)
			if len(s) > 1500 {
				s = s[:1500] + "\n... (truncated)"
			}
			fmt.Fprintf(&sb, "=== Cluster values for %s (raw) ===\n%s\n", clusterName, s)
		} else {
			// Look for addon section in the cluster values
			addonSection, found := raw[addonName]
			if !found {
				// Also check under clusterGlobalValues
				if cgv, ok := raw["clusterGlobalValues"]; ok {
					if cgvMap, ok := cgv.(map[string]interface{}); ok {
						addonSection, found = cgvMap[addonName]
					}
				}
			}

			if found {
				addonYAML, marshalErr := yaml.Marshal(addonSection)
				if marshalErr != nil {
					fmt.Fprintf(&sb, "=== Cluster overrides for %s on %s ===\n(could not serialize)\n", addonName, clusterName)
				} else {
					s := string(addonYAML)
					if len(s) > 1500 {
						s = s[:1500] + "\n... (truncated)"
					}
					fmt.Fprintf(&sb, "=== Cluster overrides for %s on %s ===\n%s\n", addonName, clusterName, s)
				}
			} else {
				fmt.Fprintf(&sb, "=== Cluster overrides for %s on %s ===\nNo addon-specific overrides found.\n", addonName, clusterName)
			}
		}
	}

	return sb.String(), nil
}

func (e *ToolExecutor) searchAddons(ctx context.Context, query string) (string, error) {
	if query == "" {
		return "Please specify a search query.", nil
	}
	if e.fleet == nil {
		return fleetUnavailableMessage, nil
	}
	cat, err := e.fleet.GetCatalog(ctx)
	if err != nil {
		return "", err
	}

	queryLower := strings.ToLower(query)
	var sb strings.Builder
	count := 0
	for _, a := range cat.Addons {
		if strings.Contains(strings.ToLower(a.AddonName), queryLower) {
			count++
			sb.WriteString(catalogLine(a))
		}
	}

	if count == 0 {
		return fmt.Sprintf("No addons matching '%s' found.", query), nil
	}
	return fmt.Sprintf("Found %d addons matching '%s':\n%s", count, query, sb.String()), nil
}

func (e *ToolExecutor) getAppResources(ctx context.Context, appName, resourceKind string) (string, error) {
	if appName == "" {
		return "Please specify an application name.", nil
	}

	// Try resource tree first (richer data), fall back to app resources
	tree, treeErr := e.ac.GetResourceTree(ctx, appName)

	var sb strings.Builder
	count := 0

	if treeErr == nil && tree != nil {
		// Parse resource tree nodes
		nodes, _ := tree["nodes"].([]interface{})
		for _, n := range nodes {
			node, ok := n.(map[string]interface{})
			if !ok {
				continue
			}
			kind, _ := node["kind"].(string)
			name, _ := node["name"].(string)
			namespace, _ := node["namespace"].(string)
			group, _ := node["group"].(string)

			// Never return secrets
			if strings.EqualFold(kind, "Secret") {
				continue
			}
			// Filter by kind if requested
			if resourceKind != "" && !strings.EqualFold(kind, resourceKind) {
				continue
			}

			// B10: the resource tree's health word goes into the
			// assistant's context, which is a user-facing surface —
			// whatever goes in comes back out in an answer. Echo it only
			// when it is a word Sharko knows.
			health := "N/A"
			if h, ok := node["health"].(map[string]interface{}); ok {
				if s, ok := h["status"].(string); ok && s != "" {
					health = credsafe.SafeHealthStatus(s)
				}
			}

			count++
			groupPrefix := ""
			if group != "" {
				groupPrefix = group + "/"
			}
			fmt.Fprintf(&sb, "- %s%s/%s (ns: %s) health=%s\n", groupPrefix, kind, name, namespace, health)
		}
	} else {
		// Fall back to app.Resources from basic application fetch
		app, err := e.ac.GetApplication(ctx, appName)
		if err != nil {
			return "", fmt.Errorf("getting application %q: %w", appName, err)
		}

		for _, r := range app.Resources {
			if strings.EqualFold(r.Kind, "Secret") {
				continue
			}
			if resourceKind != "" && !strings.EqualFold(r.Kind, resourceKind) {
				continue
			}
			count++
			// B10 — same as the resource-tree branch above; the sync word
			// gets the same treatment.
			health := credsafe.SafeHealthStatus(r.Health)
			if health == "" {
				health = "N/A"
			}
			fmt.Fprintf(&sb, "- %s/%s (ns: %s) health=%s sync=%s\n", r.Kind, r.Name, r.Namespace, health, credsafe.SafeSyncStatus(r.Status))
		}
	}

	if count == 0 {
		if resourceKind != "" {
			return fmt.Sprintf("No %s resources found for application %s.", resourceKind, appName), nil
		}
		return fmt.Sprintf("No resources found for application %s.", appName), nil
	}

	header := fmt.Sprintf("Resources for %s (%d total):\n", appName, count)
	return header + sb.String(), nil
}

func (e *ToolExecutor) getAppEvents(ctx context.Context, appName string) (string, error) {
	if appName == "" {
		return "Please specify an application name.", nil
	}

	events, err := e.ac.GetApplicationEvents(ctx, appName)
	if err != nil {
		return "", fmt.Errorf("getting events for %q: %w", appName, err)
	}

	if len(events) == 0 {
		return fmt.Sprintf("No recent events for application %s.", appName), nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Events for %s (%d total):\n", appName, len(events))
	for _, event := range events {
		timestamp := ""
		if t, ok := event["lastTimestamp"].(string); ok && t != "" {
			timestamp = t
		} else if t, ok := event["firstTimestamp"].(string); ok && t != "" {
			timestamp = t
		}

		eventType, _ := event["type"].(string)
		reason, _ := event["reason"].(string)
		message, _ := event["message"].(string)

		fmt.Fprintf(&sb, "- %s %s %s: %s\n", timestamp, eventType, reason, message)
	}
	return sb.String(), nil
}

func (e *ToolExecutor) getAppDetails(ctx context.Context, appName string) (string, error) {
	if appName == "" {
		return "Please specify an application name.", nil
	}

	app, err := e.ac.GetApplication(ctx, appName)
	if err != nil {
		return "", fmt.Errorf("getting application %q: %w", appName, err)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Application: %s\n", app.Name)
	fmt.Fprintf(&sb, "Project: %s\n", app.Project)
	fmt.Fprintf(&sb, "Namespace: %s\n", app.Namespace)

	// Source info
	fmt.Fprintf(&sb, "\nSource:\n")
	// The repository address ArgoCD holds is routinely written with the access
	// token inside it, and this text becomes the assistant's context (B7).
	fmt.Fprintf(&sb, "  Repo: %s\n", credsafe.SafeRepoURL(app.SourceRepoURL))
	if app.SourceChart != "" {
		fmt.Fprintf(&sb, "  Chart: %s\n", app.SourceChart)
	}
	if app.SourcePath != "" {
		fmt.Fprintf(&sb, "  Path: %s\n", app.SourcePath)
	}
	fmt.Fprintf(&sb, "  Target Revision: %s\n", app.SourceTargetRevision)

	// Destination
	fmt.Fprintf(&sb, "\nDestination:\n")
	if app.DestinationName != "" {
		fmt.Fprintf(&sb, "  Cluster: %s\n", app.DestinationName)
	}
	if app.DestinationServer != "" {
		fmt.Fprintf(&sb, "  Server: %s\n", app.DestinationServer)
	}
	fmt.Fprintf(&sb, "  Namespace: %s\n", app.DestinationNamespace)

	// Status
	fmt.Fprintf(&sb, "\nStatus:\n")
	fmt.Fprintf(&sb, "  Health: %s\n", app.HealthStatus)
	fmt.Fprintf(&sb, "  Sync: %s\n", app.SyncStatus)
	if app.HealthLastTransition != "" {
		fmt.Fprintf(&sb, "  Health Last Transition: %s\n", app.HealthLastTransition)
	}
	if app.ReconciledAt != "" {
		fmt.Fprintf(&sb, "  Reconciled At: %s\n", app.ReconciledAt)
	}

	// Operation state
	if app.OperationPhase != "" {
		fmt.Fprintf(&sb, "\nOperation:\n")
		fmt.Fprintf(&sb, "  Phase: %s\n", app.OperationPhase)
		if app.OperationStartedAt != "" {
			fmt.Fprintf(&sb, "  Started: %s\n", app.OperationStartedAt)
		}
		if app.OperationFinishedAt != "" {
			fmt.Fprintf(&sb, "  Finished: %s\n", app.OperationFinishedAt)
		}
		if app.OperationMessage != "" {
			fmt.Fprintf(&sb, "  Message: %s\n", safeOperationMessage(app))
		}
	}

	// History (last 5)
	if len(app.History) > 0 {
		fmt.Fprintf(&sb, "\nDeployment History (last %d):\n", min(5, len(app.History)))
		start := 0
		if len(app.History) > 5 {
			start = len(app.History) - 5
		}
		for _, h := range app.History[start:] {
			rev := h.Revision
			if rev == "" {
				rev = "N/A"
			}
			fmt.Fprintf(&sb, "  - #%d deployed=%s revision=%s\n", h.ID, h.DeployedAt, rev)
		}
	}

	return sb.String(), nil
}

func (e *ToolExecutor) getPodLogs(ctx context.Context, appName, namespace, podName, container string, tailLines int) (string, error) {
	if appName == "" {
		return "Please specify an application name.", nil
	}
	if podName == "" {
		return "Please specify a pod name. Use get_app_resources first to find pod names.", nil
	}
	if namespace == "" {
		namespace = "default"
	}

	logs, err := e.ac.GetPodLogs(ctx, appName, namespace, podName, container, tailLines)
	if err != nil {
		return fmt.Sprintf("Could not fetch logs for pod %s: %s.", podName, toolFailureReason(err)), nil
	}

	// Truncate to 3000 chars to keep context manageable
	if len(logs) > 3000 {
		logs = logs[len(logs)-3000:] + "\n... (showing last 3000 chars)"
	}

	if logs == "" {
		return fmt.Sprintf("No logs found for pod %s.", podName), nil
	}
	return fmt.Sprintf("Logs for pod %s (last %d lines):\n%s", podName, tailLines, logs), nil
}

func (e *ToolExecutor) webSearch(ctx context.Context, query string) (string, error) {
	return WebSearch(ctx, query, 5)
}

func (e *ToolExecutor) getReleaseNotes(ctx context.Context, addonName, version string) (string, error) {
	if addonName == "" {
		return "Please specify an addon name.", nil
	}
	if version == "" {
		return "Please specify a version.", nil
	}

	repoURL, chart, found, err := e.chartFor(ctx, addonName)
	if err != nil {
		return "", err
	}
	if !found {
		return "Addon not found in catalog.", nil
	}

	notes, err := e.fetcher.FetchReleaseNotes(ctx, repoURL, chart, version)
	if err != nil {
		return fmt.Sprintf("Could not fetch release notes: %s.", toolFailureReason(err)), nil
	}
	return notes, nil
}

// safeOperationMessage is what the assistant is told about a failing ArgoCD
// operation (B8).
//
// ArgoCD's operationState.message is free-form text written by ArgoCD, Helm,
// the Kubernetes API server or a Git transport, and it routinely quotes the
// repository ArgoCD was syncing from — with the access token inside it. The
// assistant's context is a user-facing surface: whatever goes in comes back out
// in an answer. So the message itself never travels; Sharko's own sentence does,
// with the facts internal/credsafe will vouch for.
func safeOperationMessage(app *models.ArgocdApplication) string {
	if app == nil {
		return ""
	}
	return credsafe.SafeOperationDetail(credsafe.ArgocdSyncFailureMessage, credsafe.OperationFacts{
		Phase:        app.OperationPhase,
		SyncStatus:   app.SyncStatus,
		HealthStatus: app.HealthStatus,
		RepoURL:      app.SourceRepoURL,
	})
}
