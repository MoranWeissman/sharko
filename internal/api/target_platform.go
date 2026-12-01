package api

import (
	"context"

	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/verify"
)

// Target-cluster platform values (V2-cleanup-88.1). See
// models.Cluster.TargetPlatform.
const (
	targetPlatformEKS     = "eks"
	targetPlatformUnknown = "unknown"
)

// computeTargetPlatform derives whether a registered cluster looks like
// EKS. It is a pure, cheap, string-only computation with NO network calls
// — safe to run on every cluster read (list + detail + comparison),
// mirroring the derived_health_status precedent (see
// connectivity_status.go's computeDerivedHealth).
//
// First match wins:
//
//  1. serverURL's hostname ends in ".eks.amazonaws.com" — the
//     ArgoCD-registered API server URL for an EKS cluster always has this
//     shape.
//  2. credsSource == models.CredsSourceEKSToken (V2-cleanup-60.4) — the
//     cluster's credentials are minted via the EKS STS token path, which
//     only ever applies to EKS clusters. This is also the "structured-EKS
//     secret shape" signal from the design: a structured AWS Secrets
//     Manager secret only sets credsSource to eks-token when it carried an
//     EKS-specific shape (role_arn / cluster_name) at registration time
//     (see internal/providers/aws_sm.go's format auto-detection and
//     models.ManagedClusterEntry.CredsSource).
//  3. otherwise -> "unknown". A cluster Sharko has no signal for reads as
//     "unknown", never as a false-positive "eks".
func computeTargetPlatform(serverURL, credsSource string) string {
	if hasEKSServerURL(serverURL) {
		return targetPlatformEKS
	}
	if credsSource == models.CredsSourceEKSToken {
		return targetPlatformEKS
	}
	return targetPlatformUnknown
}

// hasEKSServerURL reports whether serverURL's hostname ends in
// ".eks.amazonaws.com" — the same pattern the UI's ClusterTypeBadge
// classifies on (ui/src/components/ClusterTypeBadge.tsx), kept in lockstep
// so the backend-derived field and the badge never disagree about what
// "looks like EKS" means. The check itself lives in verify.IsEKSServer, so
// the connection test's EKS wording (LO-100) and this field use one rule.
func hasEKSServerURL(serverURL string) bool {
	return verify.IsEKSServer(serverURL)
}

// clusterIsEKS reports whether the named cluster is an EKS cluster, by the
// same two signals as computeTargetPlatform: its API server address is an
// EKS one, or its managed-clusters.yaml record says its login is an EKS
// token. The connection test and the doctor ask it only after a 401
// (LO-100), so the Git read behind the second signal happens on that
// failure and never on a passing check.
func (s *Server) clusterIsEKS(ctx context.Context, name, server string) bool {
	if hasEKSServerURL(server) {
		return true
	}
	_, credsSource, _ := s.credentialRouting(ctx, name)
	return computeTargetPlatform(server, credsSource) == targetPlatformEKS
}
