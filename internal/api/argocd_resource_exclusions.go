package api

import (
	"context"
	"errors"
	"fmt"
	"github.com/MoranWeissman/sharko/internal/providers"
	"net/http"
	"strings"

	"github.com/MoranWeissman/sharko/internal/authz"
	"github.com/MoranWeissman/sharko/internal/orchestrator"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// handleCheckResourceExclusions godoc
//
// @Summary Check ArgoCD resource exclusions
// @Description Reads the argocd-cm ConfigMap and checks whether the Sharko-managed
// @Description Secret exclusion label (app.kubernetes.io/managed-by: sharko) is
// @Description configured. Returns configured=true when the exclusion is present, plus
// @Description a human-readable recommendation when it is missing.
// @Tags system
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{} "Exclusion status"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Router /argocd/resource-exclusions [get]
func (s *Server) handleCheckResourceExclusions(w http.ResponseWriter, r *http.Request) {
	if !authz.RequireWithResponse(w, r, "argocd.resource-exclusions") {
		return
	}

	configured, detail := checkArgoCDResourceExclusions(r.Context())
	resp := map[string]interface{}{
		"configured": configured,
		"detail":     detail,
	}
	if !configured {
		resp["recommendation"] = "Add the following to your argocd-cm ConfigMap so ArgoCD does not manage or delete Sharko-provisioned secrets:\n\n" +
			"resource.exclusions: |\n" +
			"  - apiGroups: [\"\"]\n" +
			"    kinds: [\"Secret\"]\n" +
			"    clusters: [\"*\"]\n" +
			"    labelSelector:\n" +
			"      matchLabels:\n" +
			"        app.kubernetes.io/managed-by: sharko\n\n" +
			"See the Sharko operator documentation for full details."
	}
	writeJSON(w, http.StatusOK, resp)
}

// checkArgoCDResourceExclusions reads argocd-cm and tests whether the sharko
// label exclusion is present. It returns (true, detail) when configured and
// (false, reason) when not configured or when the check cannot be performed
// (e.g. not running in-cluster).
//
// The detail never carries Kubernetes' own words (the service account, the
// namespace's RBAC rules, an address); those go to the server log with the
// request id, and the detail names the kind of failure in Sharko's words.
func checkArgoCDResourceExclusions(ctx context.Context) (bool, string) {
	client, err := resourceExclusionsClient()
	if errors.Is(err, errResourceExclusionsNotInCluster) {
		// Not running in-cluster (local dev); report unknown.
		return false, "not running in-cluster — cannot read argocd-cm; configure resource exclusions manually"
	}
	if err != nil {
		orchestrator.LogAnswerFailure(ctx, "resource_exclusions_client", "", err)
		return false, ResourceExclusionsClientFailedDetail
	}

	namespace := providers.ResolveArgoCDNamespace()

	cm, err := client.CoreV1().ConfigMaps(namespace).Get(ctx, "argocd-cm", metav1.GetOptions{})
	if err != nil {
		orchestrator.LogAnswerFailure(ctx, "resource_exclusions_read", "", err)
		if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
			// argocd-cm lives in ArgoCD's namespace, not Sharko's, so the
			// general "in its namespace" hint pointed at the wrong place
			// (MF review 2, finding 6).
			return false, fmt.Sprintf(ResourceExclusionsReadNotAllowedFmt, namespace, namespace)
		}
		return false, "could not read argocd-cm in namespace " + namespace + ". " + orchestrator.KubernetesReason(err)
	}

	exclusions, ok := cm.Data["resource.exclusions"]
	if !ok || exclusions == "" {
		return false, "argocd-cm has no resource.exclusions configured"
	}

	// Look for a mention of both the sharko label and Secrets in the exclusions block.
	lower := strings.ToLower(exclusions)
	if strings.Contains(lower, "sharko") && strings.Contains(lower, "secret") {
		return true, "resource.exclusions is configured with a sharko Secret exclusion"
	}

	return false, "resource.exclusions exists but does not include a sharko Secret exclusion"
}

// ResourceExclusionsReadNotAllowedFmt is the detail when Kubernetes refused
// Sharko's read of argocd-cm. Both verbs are ArgoCD's namespace. Exported
// so tests pin it by exact text.
const ResourceExclusionsReadNotAllowedFmt = "could not read argocd-cm in namespace %s. Kubernetes did not let Sharko read it. Check that Sharko's service account is allowed to read ConfigMaps in the %s namespace."

// ResourceExclusionsClientFailedDetail is the detail when Sharko runs in a
// cluster but could not make a Kubernetes client from the pod's own
// settings. Exported so tests pin it by exact text.
const ResourceExclusionsClientFailedDetail = "could not create Kubernetes client. " + orchestrator.ServerLogHasMoreReason

// errResourceExclusionsNotInCluster is resourceExclusionsClient finding no
// in-cluster settings (rest.InClusterConfig failed): local dev.
var errResourceExclusionsNotInCluster = errors.New("not running in a cluster")

// resourceExclusionsClient is the Kubernetes client the check reads argocd-cm
// with: the pod's own, from rest.InClusterConfig. A var so a test can hand in
// a fake clientset. Any InClusterConfig failure is
// errResourceExclusionsNotInCluster, as it always was.
var resourceExclusionsClient = func() (kubernetes.Interface, error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return nil, errResourceExclusionsNotInCluster
	}
	return kubernetes.NewForConfig(cfg)
}
