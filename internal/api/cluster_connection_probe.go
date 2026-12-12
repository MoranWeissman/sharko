package api

import (
	"context"
	"log/slog"
	"time"

	"github.com/MoranWeissman/sharko/internal/notifications"
	"github.com/MoranWeissman/sharko/internal/remoteclient"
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

// clusterCheckTimeout bounds the read-only check of ONE cluster.
const clusterCheckTimeout = 20 * time.Second

// CheckClusterConnections is the slow, read-only check of every cluster with
// the login Sharko stores for it. It is what notices a stored login that
// went bad (a swapped or expired token) when nobody presses Test: ArgoCD
// keeps its own copy of the login and never sees the change.
//
// Per cluster it reads the login from the secrets store, builds a client and
// runs verify.Stage1Preview: the server version and one namespace GET, no
// writes. What it finds is saved through recordReadOnlyCheck; the bell note
// and the cluster page follow from the saved result. A cluster whose login
// cannot be read is skipped (the credential-check note covers that), and
// nothing here logs the login: only the cluster name and an error code.
func (s *Server) CheckClusterConnections(ctx context.Context) {
	if s.credProvider() == nil {
		return
	}
	ac, err := s.ConnectionService().GetActiveOrchestratorArgocdClient()
	if err != nil || ac == nil {
		return
	}
	clusters, err := ac.ListClusters(ctx)
	if err != nil {
		return
	}
	for _, c := range clusters {
		if ctx.Err() != nil {
			return
		}
		if c.Name == "" || c.Name == "in-cluster" {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, clusterCheckTimeout)
		res, ok := s.checkClusterReadOnly(cctx, c.Name)
		cancel()
		if !ok {
			continue
		}
		s.recordReadOnlyCheck(ctx, c.Name, res)
	}
}

// checkClusterReadOnly reads the cluster's stored login and runs the
// read-only preview against it. ok is false when the login could not be read
// or turned into a client: that says nothing about the cluster.
func (s *Server) checkClusterReadOnly(ctx context.Context, name string) (verify.Result, bool) {
	creds, err := s.fetchClusterCredentials(ctx, name)
	if err != nil || creds == nil {
		return verify.Result{}, false
	}
	client, err := remoteclient.NewClientFromKubeconfig(creds.Raw)
	if err != nil {
		return verify.Result{}, false
	}
	return verify.Stage1Preview(ctx, client, verify.TestNamespace()), true
}

// recordReadOnlyCheck saves what the read-only check found.
//
//   - A failure is always saved.
//   - A success is saved only when the last saved result was a failure for a
//     reason other than ERR_RBAC. The preview makes no write, so a pass must
//     never wipe a write-permission failure that a full test found.
func (s *Server) recordReadOnlyCheck(ctx context.Context, name string, res verify.Result) {
	s.obsMu.RLock()
	store := s.obsStore
	s.obsMu.RUnlock()
	if store == nil {
		return
	}
	if !res.Success {
		if err := store.RecordTestResult(ctx, name, res); err != nil {
			slog.Warn("cluster check could not save its result", "cluster", name, "component", "notifications")
		}
		return
	}
	last, err := store.GetObservation(ctx, name)
	if err != nil || last == nil {
		return
	}
	if last.LastTestOutcome != "failure" || last.LastTestErrorCode == string(verify.ERR_RBAC) {
		return
	}
	if err := store.RecordTestResult(ctx, name, res); err != nil {
		slog.Warn("cluster check could not save its result", "cluster", name, "component", "notifications")
	}
}
