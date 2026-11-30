package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/MoranWeissman/sharko/internal/argocd"
	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/events"
	"github.com/MoranWeissman/sharko/internal/logging"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/providers"
	"github.com/MoranWeissman/sharko/internal/remoteclient"
	"github.com/MoranWeissman/sharko/internal/verify"
)

// availableCluster is one cluster ArgoCD already connects to that Sharko
// does not manage yet.
type availableCluster struct {
	// Name is the cluster name ArgoCD shows.
	Name string `json:"name"`
	// ServerURL is the cluster's API server address in ArgoCD.
	ServerURL string `json:"server_url"`
	// SecretName is the Kubernetes name of ArgoCD's connection Secret for
	// this cluster. Left out when Sharko could not read it.
	SecretName string `json:"secret_name,omitempty"`
	// Reachable is ArgoCD's own last word on the connection: true when
	// ArgoCD says Successful, false when it says Failed. Left out when
	// ArgoCD has not said yet.
	Reachable *bool `json:"reachable,omitempty"`
}

// availableClustersResponse is the body of GET /clusters/available.
type availableClustersResponse struct {
	Clusters []availableCluster `json:"clusters"`
}

// reachableFromConnectionState turns ArgoCD's connection state into the
// reachable field. Anything other than Successful or Failed is unknown.
func reachableFromConnectionState(state string) *bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "successful":
		v := true
		return &v
	case "failed":
		v := false
		return &v
	}
	return nil
}

// handleDiscoverClusters godoc
//
// @Summary List clusters ArgoCD knows that Sharko does not manage
// @Description Reads the clusters ArgoCD already connects to and leaves out the ones in Sharko's fleet record in Git, ArgoCD's own in-cluster entry, and the ones being registered (an open register pull request, or a connection with the registration-pending mark).
// @Description Each one can be adopted or taken over. reachable is ArgoCD's own connection state and is left out when ArgoCD has not checked yet.
// @Tags clusters
// @Produce json
// @Security BearerAuth
// @Success 200 {object} availableClustersResponse "Clusters ArgoCD knows that Sharko does not manage"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 502 {object} map[string]interface{} "Sharko could not read ArgoCD or Git"
// @Router /clusters/available [get]
func (s *Server) handleDiscoverClusters(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "cluster.discover") {
		return
	}

	// The orchestrator-interface accessor honours the test override, so
	// the ArgoCD-failure path below is unit-testable with a fake client.
	ac, err := s.connSvc.GetActiveOrchestratorArgocdClient()
	if err != nil {
		writeNoActiveArgocdConnection(w, r)
		return
	}
	argoClusters, ok := s.listArgoClustersOrFail(w, r, ac, "cluster-discover")
	if !ok {
		return
	}

	gp, err := s.connSvc.GetActiveGitProvider()
	if err != nil {
		writeNoActiveGitConnection(w, r)
		return
	}
	managed, err := s.clusterSvc.ManagedClusterNames(r.Context(), gp)
	if err != nil {
		writeUpstreamError(w, "list_available_clusters", err)
		return
	}

	// Secret names come from one list of ArgoCD's cluster Secrets. When
	// that cannot be read the list still goes out, without the names.
	var secretNames map[string]string
	var registering map[string]bool
	if s.argoSecretManager != nil {
		if secretNames, registering, err = s.argoSecretManager.ClusterSecretIndex(r.Context()); err != nil {
			logging.LoggerFromContext(r.Context()).Warn("[cluster-discover] could not read ArgoCD's cluster Secrets, sending the list without secret names", "error", err)
			secretNames, registering = nil, nil
		}
	}
	// A cluster whose register pull request is still open is not
	// available: it shows in the pending list, and adopt or take over
	// would open a second pull request for it (EP3 dry run round R, R7).
	for _, p := range resolvePendingRegistrations(r.Context(), s.readCache, gp, s.gitopsConfig().CommitPrefix) {
		if p.Operation == models.PendingOperationRegister {
			if registering == nil {
				registering = map[string]bool{}
			}
			registering[p.ClusterName] = true
		}
	}

	out := make([]availableCluster, 0, len(argoClusters))
	for _, c := range argoClusters {
		if c.Name == "in-cluster" || strings.HasPrefix(c.Server, "https://kubernetes.default") {
			continue
		}
		if _, isManaged := managed[c.Name]; isManaged {
			continue
		}
		if registering[c.Name] {
			continue
		}
		out = append(out, availableCluster{
			Name:       c.Name,
			ServerURL:  c.Server,
			SecretName: secretNames[c.Name],
			Reachable:  reachableFromConnectionState(c.ConnectionState),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })

	writeJSON(w, http.StatusOK, availableClustersResponse{Clusters: out})
}

// listArgoClustersOrFail lists ArgoCD's clusters. On failure it raises the
// Kubernetes Warning event, writes the 502 with the fixed sentence, and
// returns false.
func (s *Server) listArgoClustersOrFail(w http.ResponseWriter, r *http.Request, ac orchestrator.ArgocdClient, logTag string) ([]models.ArgocdCluster, bool) {
	argoClusters, err := ac.ListClusters(r.Context())
	if err == nil {
		return argoClusters, true
	}
	// V3 E1: surface the host-ArgoCD API failure as a k8s Warning event.
	// A 403 (ErrPermissionDenied) means the token lacks RBAC permission
	// (auth failure); anything else is treated as unreachable. The message
	// carries no token or URL — only the operational condition.
	if errors.Is(err, argocd.ErrPermissionDenied) {
		s.emitWarning(events.ReasonArgoCDAuthFailed,
			"Host ArgoCD refused Sharko's token: the account does not have permission to list clusters.")
	} else {
		s.emitWarning(events.ReasonArgoCDUnreachable,
			"Host ArgoCD is unreachable: Sharko could not list clusters from the ArgoCD API.")
	}
	// PUBLIC BOUNDARY. err can be a *url.Error carrying the full ArgoCD
	// base URL, so the answer is the classified sentence, never err's text.
	logging.LoggerFromContext(r.Context()).Error("listing ArgoCD clusters failed", "handler", logTag, "step", "list-argocd-clusters")
	writeError(w, http.StatusBadGateway, argoListFailureSentence(argoReadClusters, err))
	return nil, false
}

// providerClusterEntry is one cluster in GET /providers/clusters.
type providerClusterEntry struct {
	Name   string `json:"name"`
	Region string `json:"region"`
	// Registered is true when Sharko already has this cluster: by name in
	// Git or ArgoCD, by a cluster whose secret path is this secret, by an
	// open register pull request, or by an ArgoCD cluster with the same
	// address (LO-107).
	Registered bool `json:"registered"`
	// RegisteredAs is the name Sharko knows the cluster by, when that is
	// not Name. Left out otherwise.
	RegisteredAs string `json:"registered_as,omitempty"`
}

// normalizeServerAddress makes two spellings of one API server address
// compare equal: case and a trailing slash do not matter.
func normalizeServerAddress(server string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(server)), "/")
}

// registeredAs says whether Sharko already has the backend cluster pc, and
// under which name. The checks run in order: the same name first, then the
// secret path of a fleet cluster, then an ArgoCD cluster with the same
// address.
func registeredAs(pc providers.ClusterInfo, names map[string]bool, fleet []models.Cluster, argoClusters []models.ArgocdCluster) (string, bool) {
	if names[pc.Name] {
		return pc.Name, true
	}
	for _, c := range fleet {
		key := c.CredentialLookupKey()
		if key == pc.Name || (pc.SecretName != "" && key == pc.SecretName) {
			return c.Name, true
		}
	}
	if server := normalizeServerAddress(pc.Server); server != "" {
		for _, c := range argoClusters {
			if normalizeServerAddress(c.Server) == server {
				return c.Name, true
			}
		}
	}
	return "", false
}

// handleListProviderClusters godoc
//
// @Summary List clusters in the credentials backend
// @Description Lists the clusters the credentials backend has sign-in details for, and marks the ones Sharko already has: the same name in Git or ArgoCD, a cluster in Git whose secret path is this secret, an open register pull request, or an ArgoCD cluster with the same address.
// @Description registered_as gives the name Sharko knows the cluster by when it is another name. This is what GET /clusters/available used to send. The CLI's add-clusters --from-provider uses it.
// @Tags clusters
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{} "Clusters in the credentials backend"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 503 {object} map[string]interface{} "Credentials provider not configured"
// @Failure 502 {object} map[string]interface{} "Sharko could not read the credentials backend, ArgoCD or Git"
// @Router /providers/clusters [get]
func (s *Server) handleListProviderClusters(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "cluster.discover") {
		return
	}
	if s.credProvider() == nil {
		writeMissingProviderError(w)
		return
	}

	ac, err := s.connSvc.GetActiveOrchestratorArgocdClient()
	if err != nil {
		writeNoActiveArgocdConnection(w, r)
		return
	}

	// PUBLIC BOUNDARY. A credentials-backend error gets the fixed sentence
	// instead of the backend's raw text; anything else keeps its text.
	providerClusters, err := s.credProvider().ListClusters()
	if err != nil {
		logging.LoggerFromContext(r.Context()).Error("[provider-clusters] listing provider clusters failed", "step", "list-provider-clusters")
		writeStepFailure(w, r, http.StatusBadGateway, "list_provider_clusters",
			"failed to list provider clusters: "+credsafeOr(err, orchestrator.ServerLogHasMoreReason), err)
		return
	}

	argoClusters, ok := s.listArgoClustersOrFail(w, r, ac, "provider-clusters")
	if !ok {
		return
	}

	// The fleet record in Git is read too. If it cannot be read, no list
	// goes out: a list that marks a cluster as new when Sharko could not
	// check would have add-clusters register it a second time (LO-107).
	gp, err := s.connSvc.GetActiveGitProvider()
	if err != nil {
		writeNoActiveGitConnection(w, r)
		return
	}
	fleet, err := s.clusterSvc.ManagedClusters(r.Context(), gp)
	if err != nil {
		writeUpstreamError(w, "list_provider_clusters", err)
		return
	}

	names := make(map[string]bool, len(argoClusters)+len(fleet))
	for _, c := range argoClusters {
		names[c.Name] = true
	}
	for _, c := range fleet {
		names[c.Name] = true
	}
	for _, p := range resolvePendingRegistrations(r.Context(), s.readCache, gp, s.gitopsConfig().CommitPrefix) {
		if p.Operation == models.PendingOperationRegister {
			names[p.ClusterName] = true
		}
	}

	entries := make([]providerClusterEntry, 0, len(providerClusters))
	for _, pc := range providerClusters {
		entry := providerClusterEntry{Name: pc.Name, Region: pc.Region}
		if as, ok := registeredAs(pc, names, fleet, argoClusters); ok {
			entry.Registered = true
			if as != pc.Name {
				entry.RegisteredAs = as
			}
		}
		entries = append(entries, entry)
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"clusters": entries,
	})
}

// testClusterRequest is the optional JSON body for POST /clusters/{name}/test.
type testClusterRequest struct {
	Deep bool `json:"deep"`
}

// verifyStageCredentials is the `stage` this endpoint reports when fetching
// the cluster's sign-in details failed, before anything was asked of the
// cluster itself.
//
// IT IS A WIRE VALUE THE BROWSER ROUTES ON, so it is named here rather than
// typed inline. The adopt dialog keeps a cluster selected and adoptable when
// it sees this stage, because a failed credential lookup is the normal case
// for adoption (internal/orchestrator/adopt.go) and nothing is known against
// a cluster that was never contacted. It used to work that out by searching
// ErrorMessage for words like "not found" — and once a credentials-backend
// failure started carrying one fixed sentence, that search matched nothing
// and the contract silently stopped working.
//
// Both halves are pinned to a written-out literal:
// TestTestCluster_CredentialFailureStageIsPinned here, and
// VERIFY_STAGE_CREDENTIALS in ui/src/services/api.ts.
const verifyStageCredentials = "credentials"

// testClusterResponse wraps verify.Result with top-level fields so the UI can
// read error details without drilling into a nested "result" object.
type testClusterResponse struct {
	Name          string                 `json:"name"`
	Reachable     bool                   `json:"reachable"`
	Success       bool                   `json:"success"`
	Stage         string                 `json:"stage"`
	ErrorCode     verify.ErrorCode       `json:"error_code,omitempty"`
	ErrorMessage  string                 `json:"error_message,omitempty"`
	DurationMs    int64                  `json:"duration_ms"`
	ServerVersion string                 `json:"server_version,omitempty"`
	Details       map[string]interface{} `json:"details,omitempty"`
	Suggestions   []string               `json:"suggestions,omitempty"`
	Steps         []verify.Step          `json:"steps,omitempty"`
	// Warnings lists test objects Sharko made for this check and could not
	// remove afterwards. A warning never turns a passing test into a failure.
	Warnings []string      `json:"warnings,omitempty"`
	Result   verify.Result `json:"result"`
	// RequestID is set on a failed check. Several of its sentences send the
	// person to the server log "for this request id"; the check answers 200,
	// so the id has to be in the body to be found (SERVER-1).
	RequestID string `json:"request_id,omitempty"`
}

// writeTestClusterResult answers a connectivity check. A failed check carries
// the request id the server log has for it.
func writeTestClusterResult(w http.ResponseWriter, resp testClusterResponse) {
	if !resp.Success {
		resp.RequestID = w.Header().Get("X-Request-ID")
	}
	writeJSON(w, http.StatusOK, resp)
}

// newTestClusterResponse builds a testClusterResponse from a verify.Result,
// copying key fields to the top level for UI consumption.
func newTestClusterResponse(name string, result verify.Result) testClusterResponse {
	return testClusterResponse{
		Name:          name,
		Reachable:     result.Success,
		Success:       result.Success,
		Stage:         result.Stage,
		ErrorCode:     result.ErrorCode,
		ErrorMessage:  result.ErrorMessage,
		DurationMs:    result.DurationMs,
		ServerVersion: result.ServerVersion,
		Details:       result.Details,
		Steps:         result.Steps,
		Warnings:      result.Warnings,
		Result:        result,
	}
}

// handleTestCluster godoc
//
// @Summary Test cluster connectivity
// @Description Verifies connectivity to a cluster by performing a secret CRUD cycle (Stage 1).
// @Description Optionally runs an ArgoCD round-trip test (Stage 2) when {"deep": true} is sent.
// @Tags clusters
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param name path string true "Cluster name"
// @Param body body testClusterRequest false "Optional test options"
// @Success 200 {object} testClusterResponse "Connectivity result"
// @Failure 400 {object} map[string]interface{} "The request body is not valid JSON"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 503 {object} map[string]interface{} "Service unavailable. error_code one of: no_secrets_backend, argocd_provider_iam_required, argocd_provider_exec_unsupported, argocd_provider_unsupported_auth"
// @Router /clusters/{name}/test [post]
// handleTestCluster handles POST /api/v1/clusters/{name}/test — test connectivity to a cluster.
func (s *Server) handleTestCluster(w http.ResponseWriter, r *http.Request) {
	// Every line of this check carries the request_id the answer carries, so the
	// sentences that point at "the server log for this request id" can be
	// followed (SERVER-1).
	log := logging.LoggerFromContext(r.Context())
	if !authz.RequireWithResponse(w, r, "cluster.test") {
		// A refused test is still a test. With no name set here the audit
		// row took its name from the route and read "clusters_created",
		// as if the caller had tried to create a cluster.
		audit.Enrich(r.Context(), audit.Fields{
			Event:    "cluster_tested",
			Resource: fmt.Sprintf("cluster:%s", r.PathValue("name")),
		})
		return
	}

	name := r.PathValue("name")
	log.Info("[cluster-test] testing cluster", "name", name)

	// Parse optional request body.
	var req testClusterRequest
	if r.Body != nil && r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			// A body Sharko cannot read is a bad request, not a test with
			// default options (PRE-SV-4). The row is still a cluster test.
			audit.Enrich(r.Context(), clusterTestAuditFields(name, false))
			writeError(w, http.StatusBadRequest, friendlyBodyDecodeError(err))
			return
		}
	}

	if s.credProvider() == nil {
		// A bare "no credentials provider configured" message would be
		// surfaced by the UI as "Unreachable" — but the cluster isn't
		// unreachable, the *test feature* is unavailable because no
		// secrets backend is wired up on the active connection. Return a
		// structured payload so the UI can render a dedicated "test
		// unavailable" state with a path to Settings → Secrets Provider.
		audit.Enrich(r.Context(), clusterTestAuditFields(name, false))
		writeUnavailable(w, map[string]string{
			"error":      "Cluster connectivity test needs a secrets backend (ArgoCD, AWS Secrets Manager or Kubernetes Secrets). Choose one in Settings → Secrets Provider to turn testing on.",
			"error_code": "no_secrets_backend",
			"hint":       "choose a secrets backend in Settings → Secrets Provider",
		})
		return
	}

	// Routed fetch (V2-cleanup-60.4): resolves the stored secretPath
	// override (V2-cleanup-55.1) AND routes by the cluster's stored
	// creds_source — an inline-registered cluster is read from the ArgoCD
	// cluster Secret regardless of the configured backend type, so Test
	// works on mixed inline + backend fleets.
	log.Info("[cluster-test] fetching credentials", "name", name)
	creds, err := s.fetchClusterCredentials(r.Context(), name)
	if err != nil {
		// When the active credentials provider is ArgoCDProvider (the
		// built-in default for in-cluster installs), it returns a typed
		// *ArgoCDProviderError for any cluster Secret whose auth shape
		// is not the bearerToken happy-path (awsAuthConfig → IAM
		// required; execProviderConfig → exec-plugin auth not supported;
		// unknown shape). Surface those via the same structured-503
		// envelope as the missing-backend case so the UI can render
		// branch-specific copy off the stable error_code field.
		var argoErr *providers.ArgoCDProviderError
		if errors.As(err, &argoErr) {
			log.Warn("[cluster-test] argocd provider unavailable shape",
				"name", name, "step", "fetch-credentials", "code", argoErr.Code, "cluster", argoErr.ClusterName, "server", argoErr.Server)
			// V3 E1: the IAM-required code is returned when Sharko parsed the
			// cluster's AWS-IAM connection shape but could not MINT an EKS
			// token with its own identity — surface that as a Warning event.
			// The message names the cluster only (no server URL, no role ARN).
			if argoErr.Code == providers.ArgoCDProviderCodeIAMRequired {
				s.emitWarning(events.ReasonAWSTokenMintFailed,
					fmt.Sprintf("EKS token mint failed for cluster %q: Sharko has no usable AWS identity to authenticate to this cluster.", name))
			}
			audit.Enrich(r.Context(), clusterTestAuditFields(name, false))
			writeStructuredError(w, http.StatusServiceUnavailable, argoErr.Code, argoErr.Detail)
			return
		}
		// PUBLIC BOUNDARY. err came from a credentials backend, so neither the
		// log line nor the response body carries its text: credsafe.Sentence
		// returns the one fixed sentence for a credentials-backend failure
		// (recognised by TYPE, through the %w chain) and leaves every other
		// error's text alone.
		orchestrator.LogAnswerFailure(r.Context(), "cluster_test_credentials", name, err)
		safeMsg := credsafeOr(err, credsafe.Message)
		// On AWS, say the real cause, picked by the error's TYPES (ep4
		// round T, T2): no AWS login, the login turned down, or no answer
		// from AWS. These are the same sentences the Diagnostics page and
		// the connection page show for the same failure. Nothing AWS wrote
		// is read or sent.
		if sentence, ok := awsBackendReadSentence(providers.ClassifyAWSFailure(err)); ok {
			safeMsg = sentence
		}
		// The secret is simply not there: say so, with the secret names
		// Sharko tried, picked by the error's TYPE (ep4 round S, S3). The
		// names come from the cluster's own settings, never from the store.
		if sentence, ok := secretNotFoundSentence(err); ok {
			safeMsg = sentence
		}
		errorCode := verify.ErrorCode("ERR_AUTH")
		// LO-86: a name Sharko has never heard of is not a login problem.
		if credsafe.IsNotFound(err) && s.clusterUnknownToSharko(r, name) {
			safeMsg = ClusterTestUnknownMessage(name)
			errorCode = verify.ErrorCode("ERR_UNKNOWN_CLUSTER")
		}
		// The log line says the same sentence the answer says. It used to be
		// written before the real cause was picked, so the log kept the
		// general "the server log for this request id says which step
		// failed" sentence while the answer named the cause (LO-73). Every
		// sentence here is one of Sharko's own, picked by the error's TYPES.
		log.Error("[cluster-test] failed", "name", name, "step", "fetch-credentials", "error", safeMsg)
		result := verify.Result{
			Success:      false,
			Stage:        verifyStageCredentials,
			ErrorCode:    errorCode,
			ErrorMessage: safeMsg,
			Steps: []verify.Step{
				{Name: "Fetch credentials", Status: "fail", Detail: safeMsg},
				{Name: "Fetch server version", Status: "skipped"},
				{Name: "Ensure namespace", Status: "skipped"},
				{Name: "Create test secret", Status: "skipped"},
				{Name: "Read back test secret", Status: "skipped"},
				{Name: "Delete test secret", Status: "skipped"},
			},
		}
		resp := newTestClusterResponse(name, result)

		// If the credentials are genuinely MISSING, search for similarly-named
		// secrets and offer them, so the operator can fix a typo in one click.
		//
		// This asks credsafe.IsNotFound, which is errors.Is against a marker the
		// PROVIDER set at the point it actually knew: the AWS SDK returned
		// ResourceNotFoundException, or the Kubernetes read was a real NotFound.
		//
		// It used to be strings.Contains(err.Error(), "not found"), and that was
		// wrong in both directions. It could not survive a backend rephrasing
		// itself, and it fired on any failure whose text happened to contain the
		// words — an AccessDenied that mentions a missing permission got offered
		// a list of secret names, sending the operator to fix a typo that was
		// never there. Now "we were not allowed to look" and "it is not there"
		// give different answers, which is what they always were.
		//
		// Nothing from err reaches the response — only the suggestion list,
		// which is secret NAMES from the operator's own configured prefix.
		if credsafe.IsNotFound(err) {
			suggestions, searchErr := s.credProvider().SearchSecrets(name)
			if searchErr != nil {
				log.Warn("[cluster-test] SearchSecrets failed", "name", name, "error", credsafe.Sentence(searchErr))
			}
			if len(suggestions) > 0 {
				resp.Suggestions = suggestions
				log.Info("[cluster-test] found secret suggestions", "name", name, "count", len(suggestions))
			}
		}

		audit.Enrich(r.Context(), clusterTestAuditFields(name, false))
		writeTestClusterResult(w, resp)
		return
	}
	log.Info("[cluster-test] credentials obtained", "name", name, "server", creds.Server)

	log.Info("[cluster-test] building k8s client", "name", name)
	client, err := remoteclient.NewClientFromKubeconfig(creds.Raw)
	if err != nil {
		// PUBLIC BOUNDARY. The client is built FROM the credential material, so
		// the parse error can quote part of it.
		//
		// The response says the catalog sentence for the classified code, the
		// same wording Stage 1 would use for the same code — a person should
		// not be able to tell from the message whether the check failed while
		// building the client or while talking to the cluster.
		//
		// The cause still reaches the server log, and credsafe.Sentence swaps
		// in the fixed sentence when the error came from the credentials
		// backend.
		code := verify.ClassifyError(err)
		eks := code == verify.ERR_AUTH && s.clusterIsEKS(r.Context(), name, creds.Server)
		safeMsg := verify.FriendlyMessageFor(code, eks).String()
		log.Error("[cluster-test] failed", "name", name, "step", "build-client",
			"code", code, "diagnostic", credsafe.Sentence(err))
		result := verify.Result{
			Success:      false,
			Stage:        "client",
			ErrorCode:    code,
			ErrorMessage: safeMsg,
			Steps: []verify.Step{
				{Name: "Fetch credentials", Status: "pass"},
				{Name: "Fetch server version", Status: "fail", Detail: safeMsg},
				{Name: "Ensure namespace", Status: "skipped"},
				{Name: "Create test secret", Status: "skipped"},
				{Name: "Read back test secret", Status: "skipped"},
				{Name: "Delete test secret", Status: "skipped"},
			},
		}
		audit.Enrich(r.Context(), clusterTestAuditFields(name, false))
		writeTestClusterResult(w, newTestClusterResponse(name, result))
		return
	}

	// Stage 1: secret CRUD cycle.
	log.Info("[cluster-test] running Stage 1 verification", "name", name)
	result := verify.Stage1(r.Context(), client, verify.TestNamespace())
	// An EKS cluster that answers 401 almost always has no access entry for
	// the AWS role Sharko uses; say that, not "make a new token" (LO-100).
	if result.ErrorCode == verify.ERR_AUTH && s.clusterIsEKS(r.Context(), name, creds.Server) {
		result = result.ForEKS()
	}

	// Prepend the "Fetch credentials" step to the result steps.
	credStep := verify.Step{Name: "Fetch credentials", Status: "pass"}
	result.Steps = append([]verify.Step{credStep}, result.Steps...)

	resp := newTestClusterResponse(name, result)

	if result.Success {
		log.Info("[cluster-test] Stage 1 passed", "name", name, "version", result.ServerVersion)
	} else {
		// ErrorMessage is the catalog sentence now, which would make every
		// failure of a given code log identically. Diagnostic() is the real
		// cause — this log line is the one place it is meant to appear.
		log.Error("[cluster-test] Stage 1 failed", "name", name,
			"code", result.ErrorCode, "diagnostic", result.Diagnostic())
		// V3 E1: surface the connectivity-test failure as a k8s Warning event.
		// The message names the cluster and the verify error CODE (an
		// enum like ERR_NETWORK / ERR_RBAC), never the raw error string —
		// keeps secret material and internal detail out of the event.
		s.emitWarning(events.ReasonClusterTestFailed,
			fmt.Sprintf("Connectivity test failed for cluster %q (%s): Sharko could not complete the secret read/write probe.", name, result.ErrorCode))
	}

	// Stage 2: ArgoCD round-trip (stub).
	if req.Deep {
		log.Info("[cluster-test] running Stage 2 (deep) verification", "name", name)
		stage2Result := verify.Stage2(r.Context(), nil, name, 0)
		resp = newTestClusterResponse(name, stage2Result)
		// Stage 1 already ran and may have left something behind; keep
		// saying so even though the response now describes Stage 2.
		resp.Warnings = result.Warnings
	}

	// Record observation for cluster status tracking.
	if s.obsStore != nil {
		if err := s.obsStore.RecordTestResult(r.Context(), name, resp.Result); err != nil {
			log.Error("[cluster-test] failed to record observation", "name", name, "error", err)
		}
	}

	audit.Enrich(r.Context(), clusterTestAuditFields(name, resp.Success))

	writeTestClusterResult(w, resp)
}

// clusterTestAuditFields describes a connection test for the audit log as a
// test of that cluster, whatever way the test ended. Every early return of
// handleTestCluster used to leave the entry blank, so the log fell back to the
// route-derived name "clusters_created" (a POST on /clusters/...) and, because
// the answer is HTTP 200 even when the cluster cannot be reached, "success".
// A failed test is recorded as failed, and the cluster name is always there.
//
// The handler calls audit.Enrich with this itself, at every exit, so the audit
// coverage check (which looks for the call inside the handler) stays honest.
func clusterTestAuditFields(name string, ok bool) audit.Fields {
	f := audit.Fields{
		Event:    "cluster_tested",
		Resource: fmt.Sprintf("cluster:%s", name),
	}
	if ok {
		f.Detail = "result=pass"
		f.Result = "success"
	} else {
		f.Detail = "result=fail"
		f.Result = "failure"
	}
	return f
}

// writeStructuredError emits the {"error", "error_code"} envelope used by
// callers (UI, CLI) that dispatch on a stable machine-readable code
// instead of parsing the human-readable error string. The shape covers
// the no_secrets_backend response and argocd_provider_* codes for the
// ArgoCDProvider's IAM / exec-plugin / unknown-auth branches.
//
// Note: writeMissingProviderError in router.go uses a parallel envelope
// with a "code"+"hint" pair. The cluster-test endpoint deliberately
// uses the "error_code" key — that is what the UI keys off for this
// surface, so a rename would silently break the UI dispatch.
func writeStructuredError(w http.ResponseWriter, status int, code, message string) {
	body := map[string]string{
		"error":      message,
		"error_code": code,
	}
	if id := requestIDFor(w, status); id != "" {
		body["request_id"] = id
	}
	writeJSON(w, status, body)
}
