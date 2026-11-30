package api

import (
	"context"
	"errors"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

	"github.com/MoranWeissman/sharko/internal/audit"
	"github.com/MoranWeissman/sharko/internal/cmstore"
	"github.com/MoranWeissman/sharko/internal/models"
	"github.com/MoranWeissman/sharko/internal/prtracker"
)

// CLUSTERS-3: when the tracked pull requests cannot be read, every
// did-not-finish mark comes off, so the page never offers to finish what
// Sharko may be finishing itself. Until now no test made that read fail.

// unreadableTracker is a tracker whose ConfigMap read always fails.
func unreadableTracker(t *testing.T) *prtracker.Tracker {
	t.Helper()
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "configmaps", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("the tracker store cannot be read")
	})
	return prtracker.NewTracker(cmstore.NewStore(client, "default", "sharko-pending-prs"),
		func() prtracker.GitProvider { return nil }, func(audit.Entry) {})
}

func TestSettleAdoptUnfinished_TrackerReadErrorTakesEveryMarkOff_CLUSTERS3(t *testing.T) {
	tracker := unreadableTracker(t)
	if _, err := tracker.ListPRsFiltered(context.Background(), "", "", "", "", []string{prtracker.OpAdoptCluster}); err == nil {
		t.Fatal("setup: the tracker read did not fail, so nothing below proves anything")
	}
	srv := &Server{}
	srv.SetPRTracker(tracker)

	all := &models.Cluster{Name: "all", AdoptUnfinished: true, TakeoverUnfinished: true, ConnectionNotOwned: true}
	adopt := &models.Cluster{Name: "adopt", AdoptUnfinished: true}
	takeover := &models.Cluster{Name: "takeover", TakeoverUnfinished: true}
	older := &models.Cluster{Name: "older", ConnectionNotOwned: true}
	srv.settleAdoptUnfinished(context.Background(), all, adopt, takeover, older)

	for _, c := range []*models.Cluster{all, adopt, takeover, older} {
		if c.AdoptUnfinished || c.TakeoverUnfinished || c.ConnectionNotOwned {
			t.Errorf("%s: a mark stayed on while the tracked pull requests could not be read (adopt=%v takeover=%v not_owned=%v)",
				c.Name, c.AdoptUnfinished, c.TakeoverUnfinished, c.ConnectionNotOwned)
		}
	}
}

// The same through the cluster list and the cluster page answers.
func TestClusters_TrackerReadErrorShowsNoUnfinishedMark_CLUSTERS3(t *testing.T) {
	srv, h := lo110Server(t)
	srv.SetPRTracker(unreadableTracker(t))

	if got := lo110ListMarks(t, h); got["half"] {
		t.Error("list: a cluster was shown as an adopt that did not finish while the tracked pull requests could not be read")
	}
	if lo110OneMark(t, h, "/api/v1/clusters/half/comparison") {
		t.Error("comparison: a cluster was shown as an adopt that did not finish while the tracked pull requests could not be read")
	}
	if lo110OneMark(t, h, "/api/v1/clusters/half") {
		t.Error("detail: a cluster was shown as an adopt that did not finish while the tracked pull requests could not be read")
	}
}
