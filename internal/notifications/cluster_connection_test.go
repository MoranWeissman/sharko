package notifications

import (
	"context"
	"testing"
	"time"
)

func clusterNotes(s *Store) []Notification {
	var out []Notification
	for _, n := range s.List() {
		if n.Code == CodeClusterConnectionFailed {
			out = append(out, n)
		}
	}
	return out
}

func TestClusterConnection_WordsPinnedExactly(t *testing.T) {
	n := New(CodeClusterConnectionFailed, ReasonCredentials, Params{Cluster: "spoke-2"}, time.Now())
	if want := "Connection to spoke-2 failed"; n.Title != want {
		t.Fatalf("title = %q, want %q", n.Title, want)
	}
	if want := "cluster-connection-spoke-2"; n.ID != want {
		t.Fatalf("id = %q, want %q", n.ID, want)
	}
	want := "The last connection check for this cluster failed, so changes to it may not roll out. " +
		"Open the cluster page to see the reason, fix it, then run the connection test again. " +
		"The sign-in details Sharko uses were refused, or Sharko could not read them. " +
		"The server log for this check says which step failed."
	if n.Description != want {
		t.Fatalf("description =\n%q\nwant\n%q", n.Description, want)
	}
	if n.Type != TypeConnection {
		t.Fatalf("type = %q, want connection", n.Type)
	}
}

func TestClusterConnection_RaisedThenClearedOnRecovery(t *testing.T) {
	p, _, _, store := newTestPoller()
	failing := ClusterConnectionResult{Determined: true, Failing: []ClusterProblem{
		{Cluster: "spoke-2", Reason: ReasonCredentials},
		{Cluster: "spoke-3", Reason: ReasonUnreachable},
	}}
	cur := failing
	p.SetClusterProbe(func(context.Context) ClusterConnectionResult { return cur })

	p.check()
	if got := len(clusterNotes(store)); got != 2 {
		t.Fatalf("want 2 cluster notes, got %d", got)
	}
	p.check() // no re-nag
	if got := len(clusterNotes(store)); got != 2 {
		t.Fatalf("second check changed the count to %d", got)
	}

	// spoke-2 recovers, spoke-3 still failing.
	cur = ClusterConnectionResult{Determined: true, Failing: failing.Failing[1:]}
	p.check()
	notes := clusterNotes(store)
	if len(notes) != 1 || notes[0].ID != "cluster-connection-spoke-3" {
		t.Fatalf("want only spoke-3 left, got %+v", notes)
	}

	// All recover.
	cur = ClusterConnectionResult{Determined: true}
	p.check()
	if got := len(clusterNotes(store)); got != 0 {
		t.Fatalf("want 0 after recovery, got %d", got)
	}
}

func TestClusterConnection_UndeterminedLeavesTheBellAlone(t *testing.T) {
	p, _, _, store := newTestPoller()
	cur := ClusterConnectionResult{Determined: true, Failing: []ClusterProblem{{Cluster: "spoke-2", Reason: ReasonUnreachable}}}
	p.SetClusterProbe(func(context.Context) ClusterConnectionResult { return cur })
	p.check()
	cur = ClusterConnectionResult{} // could not list clusters
	p.check()
	if got := len(clusterNotes(store)); got != 1 {
		t.Fatalf("an unanswered check cleared the note: %d left", got)
	}
}

func TestClusterConnection_BadNameIsSkipped(t *testing.T) {
	p, _, _, store := newTestPoller()
	p.SetClusterProbe(func(context.Context) ClusterConnectionResult {
		return ClusterConnectionResult{Determined: true, Failing: []ClusterProblem{{Cluster: "bad name!/x", Reason: ReasonUnreachable}}}
	})
	p.check()
	if got := len(store.List()); got != 0 {
		t.Fatalf("a bad name produced %d notes", got)
	}
}

func TestPoller_RunsTheSlowClusterCheck(t *testing.T) {
	p, _, _, _ := newTestPoller()
	ran := make(chan struct{}, 4)
	p.SetClusterCheck(5*time.Millisecond, func(context.Context) { ran <- struct{}{} })
	p.Start()
	defer p.Stop()
	select {
	case <-ran:
	case <-time.After(3 * time.Second):
		t.Fatal("the slow cluster check never ran")
	}
}
