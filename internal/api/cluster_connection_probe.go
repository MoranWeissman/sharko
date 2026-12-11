package api

import (
	"context"
	"log/slog"

	"github.com/MoranWeissman/sharko/internal/notifications"
	"github.com/MoranWeissman/sharko/internal/verify"
)

// ClusterConnectionProbe answers, for the bell, which clusters have a failed
// last connection check. A cluster is failing when either
//
//   - ArgoCD reports its own connection to the cluster as Failed, or
//   - Sharko's last test of the cluster (the Test connection button, or the
//     check at registration) failed. Sharko's test uses the login Sharko
//     stores for the cluster, which ArgoCD never looks at, so this is the
//     only way a bad stored login can reach the bell.
//
// It only returns checked values: cluster names and a notifications.Reason.
// Nothing a backend said travels on. When the cluster list cannot be read the
// answer is "undetermined", so the poller leaves the bell as it is.
func (s *Server) ClusterConnectionProbe(ctx context.Context) notifications.ClusterConnectionResult {
	ac, err := s.ConnectionService().GetActiveOrchestratorArgocdClient()
	if err != nil || ac == nil {
		return notifications.ClusterConnectionResult{}
	}
	clusters, err := ac.ListClusters(ctx)
	if err != nil {
		slog.Warn("cluster connection check could not list clusters", "component", "notifications")
		return notifications.ClusterConnectionResult{}
	}

	observed := s.lastTestFailures(ctx)

	res := notifications.ClusterConnectionResult{Determined: true}
	for _, c := range clusters {
		if reason, failed := observed[c.Name]; failed {
			res.Failing = append(res.Failing, notifications.ClusterProblem{Cluster: c.Name, Reason: reason})
			continue
		}
		if c.ConnectionState == "Failed" {
			res.Failing = append(res.Failing, notifications.ClusterProblem{Cluster: c.Name, Reason: notifications.ReasonUnreachable})
		}
	}
	return res
}

// lastTestFailures maps each cluster whose last Sharko test failed to the
// kind of failure. Empty when there is no observation store.
func (s *Server) lastTestFailures(ctx context.Context) map[string]notifications.Reason {
	out := map[string]notifications.Reason{}
	s.obsMu.RLock()
	store := s.obsStore
	s.obsMu.RUnlock()
	if store == nil {
		return out
	}
	obs, err := store.ListObservations(ctx)
	if err != nil {
		return out
	}
	for name, o := range obs {
		if o == nil || o.LastTestOutcome != "failure" {
			continue
		}
		out[name] = reasonForTestCode(verify.ErrorCode(o.LastTestErrorCode))
	}
	return out
}

// reasonForTestCode picks the kind of failure from the test's error CODE,
// never from its words.
func reasonForTestCode(code verify.ErrorCode) notifications.Reason {
	switch code {
	case verify.ERR_AUTH, verify.ERR_AWS_STS, verify.ERR_AWS_ASSUME:
		return notifications.ReasonCredentials
	case verify.ERR_RBAC:
		return notifications.ReasonPermission
	case verify.ERR_NETWORK:
		return notifications.ReasonUnreachable
	case verify.ERR_TLS:
		return notifications.ReasonTLS
	case verify.ERR_TIMEOUT:
		return notifications.ReasonTimeout
	default:
		return notifications.ReasonUnspecified
	}
}
