package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/remoteclient"
)

// handleListClusterSecrets godoc
//
// @Summary List cluster secrets
// @Description Lists managed addon secrets on a remote cluster. Lists only in the namespaces Sharko could have written an addon secret to (the catalog's addon secret namespaces plus the ones it still remembers for this cluster), never across all namespaces. With no such namespace the list is empty.
// @Tags clusters
// @Produce json
// @Security BearerAuth
// @Param name path string true "Cluster name"
// @Success 200 {object} map[string]interface{} "Cluster secrets"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 503 {object} map[string]interface{} "Credentials provider not configured"
// @Failure 502 {object} map[string]interface{} "Gateway error"
// @Router /clusters/{name}/secrets [get]
func (s *Server) handleListClusterSecrets(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "cluster.secrets.list") {
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "cluster name is required")
		return
	}
	if s.credProvider() == nil {
		writeMissingProviderError(w)
		return
	}

	// PUBLIC BOUNDARY. A credentials-backend error's text never reaches the
	// response body; credsafe.Sentence swaps in the fixed sentence for that
	// case and leaves any other error's text alone.
	creds, err := s.fetchClusterCredentials(r.Context(), name)
	if err != nil {
		logging.LoggerFromContext(r.Context()).Error("[cluster-secrets] listing failed", "cluster", name, "step", "fetch-credentials")
		writeStepFailure(w, r, http.StatusBadGateway, "cluster_secrets_credentials",
			"fetching cluster credentials: "+credsafeOr(err, credsafe.Message), err)
		return
	}

	client, err := remoteclient.NewClientFromKubeconfig(creds.Raw)
	if err != nil {
		// PUBLIC BOUNDARY, and it was safe only by luck: every return in
		// NewClientFromKubeconfig happens to be credsafe.Mark'd today, so
		// err.Error() was already the fixed sentence. That is a property of
		// the function being called, not of this call — one unmarked return
		// added there and this line starts leaking, with nothing here to
		// notice. credsafe.Sentence makes the intent local and checkable, and
		// matches what clusters_doctor.go already does for the same call.
		writeStepFailure(w, r, http.StatusBadGateway, "cluster_secrets_client",
			"connecting to cluster: "+credsafeOr(err, orchestrator.ServerLogHasMoreReason), err)
		return
	}

	// List ONLY in the namespaces Sharko could have written an addon secret
	// to: the addon secret definitions' namespaces plus what the secrets
	// engine knows for this cluster (the catalog's push namespaces and the
	// namespaces still on its record). Never across all namespaces — that
	// would need a cluster-wide "list secrets" right on the spoke, and with
	// it Sharko could read every Secret there. No known namespace means
	// there is nothing Sharko could have put there: an empty list.
	allowedNamespaces := make(map[string]bool)
	s.addonSecretDefsMu.RLock()
	for _, def := range s.addonSecretDefs {
		if def.Namespace != "" {
			allowedNamespaces[def.Namespace] = true
		}
	}
	s.addonSecretDefsMu.RUnlock()
	if s.secretReconciler != nil {
		for _, ns := range s.secretReconciler.KnownSecretNamespaces(name) {
			if ns != "" {
				allowedNamespaces[ns] = true
			}
		}
	}
	namespaces := make([]string, 0, len(allowedNamespaces))
	for ns := range allowedNamespaces {
		namespaces = append(namespaces, ns)
	}
	sort.Strings(namespaces)

	allSecrets := make([]remoteclient.ManagedSecretInfo, 0)
	var lastErr error
	failed := 0
	for _, ns := range namespaces {
		secrets, err := remoteclient.ListManagedSecrets(r.Context(), client, ns)
		if err != nil {
			// Log but continue — one namespace failing must not hide the
			// others.
			logging.LoggerFromContext(r.Context()).Warn("listing secrets in namespace", "namespace", ns, "error", err)
			failed++
			lastErr = err
			continue
		}
		allSecrets = append(allSecrets, secrets...)
	}
	if len(namespaces) > 0 && failed == len(namespaces) {
		// PUBLIC BOUNDARY. Not one namespace could be read, so an empty list
		// would be a lie. ListManagedSecrets is a plain Kubernetes List and
		// nothing marks its error, so the raw *apierrors.StatusError never
		// goes into the response body. It is classified by type — the same
		// three outcomes the doctor's connection-Secret read uses.
		logging.LoggerFromContext(r.Context()).Error("[cluster-secrets] listing managed secrets failed", "cluster", name, "step", "list-secrets")
		writeError(w, http.StatusBadGateway, listManagedSecretsSentence(name, lastErr))
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"cluster": name,
		"secrets": allSecrets,
	})
}

// listManagedSecretsSentence is the safe sentence for a failed
// "list the secrets Sharko manages on this cluster" read. Classified by TYPE
// (the typed Kubernetes Status code), never by matching the message's words,
// so it keeps working when client-go rephrases itself. The Kubernetes error's
// own text — which can name the ServiceAccount out of a 403 or the API server
// host — goes to the log line at the call site and no further.
func listManagedSecretsSentence(cluster string, err error) string {
	switch {
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		return fmt.Sprintf("Sharko is not allowed to list secrets on cluster %q. Grant its service account permission to list secrets there and try again.", cluster)
	case apierrors.IsNotFound(err):
		return fmt.Sprintf("Sharko could not find the namespace it manages secrets in on cluster %q. Check that the addon secret definitions name a namespace that exists.", cluster)
	default:
		return fmt.Sprintf("Sharko could not list the secrets it manages on cluster %q. Check that the cluster is reachable from Sharko and try again.", cluster)
	}
}

// handleRefreshClusterSecrets godoc
//
// @Summary Refresh cluster secrets from Git
// @Description Delivers every addon-values secret the GIT CATALOG defines for this cluster, right now, through the same Git-backed engine the automatic delivery uses (task #152). What to deliver — backend paths, destination namespaces, Secret names, key lists — comes exclusively from Git; any request body is ignored entirely. Pass ?addon= to narrow the push to one addon, which must already be defined in Git for this cluster or the call is refused.
// @Tags clusters
// @Produce json
// @Security BearerAuth
// @Param name path string true "Cluster name"
// @Param addon query string false "Refresh only this addon's secrets (must be defined in the Git catalog for this cluster)"
// @Success 200 {object} map[string]interface{} "Secrets refreshed from Git"
// @Success 207 {object} map[string]interface{} "Some secrets refreshed, some failed"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 404 {object} map[string]interface{} "The cluster or addon is not defined in Git"
// @Failure 503 {object} map[string]interface{} "The part of Sharko that delivers addon secrets is not running on this server"
// @Failure 502 {object} map[string]interface{} "Git or upstream error"
// @Router /clusters/{name}/secrets/refresh [post]
func (s *Server) handleRefreshClusterSecrets(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "cluster.secrets.refresh") {
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "cluster name is required")
		return
	}
	// The ONLY inputs this endpoint takes are the cluster name in the path
	// and an optional addon name in the query. The request body is
	// deliberately never read (task #152, story 152.A): a caller could
	// once smuggle a whole secret definition — backend path, destination
	// namespace, Secret name, key list — through this door, and the Git
	// catalog is the only source of those now.
	addon := r.URL.Query().Get("addon")

	if s.secretReconciler == nil {
		// Same structured 503 shape writeMissingProviderError uses (code +
		// hint + error), with the code naming the real missing precondition:
		// the git-backed secrets reconciler, which only exists once a
		// secrets provider is configured.
		writeUnavailable(w, map[string]string{
			"error": secretsEngineNotRunning,
			"code":  secretsEngineNotConfiguredCode,
			"hint":  secretsEngineNotRunningHint,
		})
		return
	}

	refreshed, failed, err := s.secretReconciler.SyncCluster(r.Context(), name, addon)
	if err != nil {
		status, msg := clusterSecretsRefreshRefusal(name, addon, err.Error())
		// AC: a refresh Git does not back is refused AND the refusal is
		// audited — the audit middleware emits this entry with the
		// failure result it derives from the status code.
		audit.Enrich(r.Context(), audit.Fields{
			Event:    "cluster_secret_refresh_refused",
			Resource: fmt.Sprintf("cluster:%s", name),
			Detail:   msg,
		})
		writeError(w, status, msg)
		return
	}

	audit.Enrich(r.Context(), audit.Fields{
		Event:    "cluster_secret_synced",
		Resource: fmt.Sprintf("cluster:%s", name),
		Detail:   fmt.Sprintf("refreshed %s from the Git catalog, %d failed", plural(len(refreshed), "secret", "secrets"), len(failed)),
	})

	if refreshed == nil {
		refreshed = []string{}
	}
	resp := map[string]interface{}{
		"cluster":           name,
		"secrets_refreshed": refreshed,
	}
	status := http.StatusOK
	if len(failed) > 0 {
		resp["failed_secrets"] = failed
		resp["note"] = "Some secrets could not be delivered — the Managed Secrets page shows the reason for each row."
		status = http.StatusMultiStatus
	}
	writeJSON(w, status, resp)
}

// clusterSecretsRefreshRefusal maps a SyncCluster error to an HTTP status
// and a safe, canned sentence — the same substring convention
// addonValuesSecretSyncFailureSentence uses (see its doc comment for why
// raw reconciler error text must never reach a response body). The two
// not-in-Git refusals and the no-Git-connection case are Sharko's own
// fixed sentences, rebuilt here with the caller's own cluster/addon names
// (which came from the URL, so they leak nothing the caller didn't send).
func clusterSecretsRefreshRefusal(cluster, addon, errMsg string) (int, string) {
	switch {
	case strings.Contains(errMsg, "is not in the managed clusters list in Git"):
		return http.StatusNotFound, fmt.Sprintf(
			"Cluster %q is not in the managed clusters list in Git — nothing to refresh.", cluster)
	case strings.Contains(errMsg, "does not define an addon-values secret"):
		return http.StatusNotFound, fmt.Sprintf(
			"Git does not define an addon-values secret for addon %q on cluster %q — nothing to refresh. Add it to the catalog first.", addon, cluster)
	case strings.Contains(errMsg, "no Git connection is configured"):
		return http.StatusBadGateway, "Sharko has no Git connection configured — there is nothing to refresh."
	case strings.Contains(errMsg, "could not read the addon catalog or managed clusters list"):
		return http.StatusBadGateway, "Sharko couldn't read the addon catalog or managed-clusters file in Git. Check that Sharko can reach your Git host, then try again."
	default:
		return http.StatusBadGateway, "Sharko could not refresh this cluster's secrets. The Managed Secrets page shows the reason for each row."
	}
}
