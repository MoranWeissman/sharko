package clusterreconciler

import (
	"context"
	"testing"
	"time"
)

// CLUSTERS-1: the pass itself must forget the token-renewal trouble of a
// cluster that was taken out of Git. The older test calls the prune function
// directly, so a pass that stopped calling it went unnoticed.

// otherClusterOnlyBody is a cluster list from Git that no longer holds
// renewalCluster. It still names one cluster, so the list is not empty.
func otherClusterOnlyBody() []byte {
	return []byte(`apiVersion: sharko.dev/v1
kind: ManagedClusters
metadata:
  name: managed-clusters
spec:
  clusters:
    - name: still-here
      region: us-east-1
`)
}

func TestTokenRenewal_PassForgetsTroubleOfAClusterTakenOutOfGit_CLUSTERS1(t *testing.T) {
	g, fv := newFactsRenewalRig(t)
	fv.factsFail = true

	// The renewal fails, so the cluster is marked as failing.
	g.advance(11 * time.Minute)
	g.r.pollOnce(context.Background())
	if !g.r.TokenRenewalFailing(renewalCluster) {
		t.Fatal("setup: a failed renewal did not mark the cluster as failing, so nothing below proves anything")
	}

	// The cluster is taken out of Git. The next pass must forget its trouble.
	g.git.files[DefaultManagedClustersPath] = otherClusterOnlyBody()
	g.advance(time.Minute)
	g.r.pollOnce(context.Background())

	if g.r.TokenRenewalFailing(renewalCluster) {
		t.Fatal("a cluster taken out of Git still shows as failing its token renewal after a full pass")
	}
}

func TestTokenRenewal_PassKeepsTroubleOfAClusterStillInGit_CLUSTERS1(t *testing.T) {
	g, fv := newFactsRenewalRig(t)
	fv.factsFail = true

	g.advance(11 * time.Minute)
	g.r.pollOnce(context.Background())
	if !g.r.TokenRenewalFailing(renewalCluster) {
		t.Fatal("setup: a failed renewal did not mark the cluster as failing")
	}

	// Still in Git, still failing: a pass inside the retry wait keeps the mark.
	g.advance(time.Second)
	g.r.pollOnce(context.Background())
	if !g.r.TokenRenewalFailing(renewalCluster) {
		t.Fatal("the pass forgot the trouble of a cluster that is still in Git")
	}
}
