package prtracker

import (
	"context"
	"testing"
)

// SERVER-3 and I2-A: StatusPending lists the open ones, the finishing ones
// and the given-up ones; the empty status still leaves the given-up ones
// out, because the code inside Sharko that acts on what is still owed
// (adopt follow-up, waiting marks) relies on that.
func TestListPRsFiltered_PendingStatusKeepsGaveUpRows_SERVER3(t *testing.T) {
	tracker, _ := newTestTracker(&mockGitProvider{statuses: map[int]string{}})
	ctx := context.Background()
	for _, pr := range []PRInfo{
		{PRID: 1, LastStatus: "open"},
		{PRID: 2, LastStatus: "merged"},
		{PRID: 3, LastStatus: "merged", GaveUp: true},
		{PRID: 4, LastStatus: "closed", GaveUp: true},
	} {
		if err := tracker.TrackPR(ctx, pr); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(status string) map[int]bool {
		t.Helper()
		got, err := tracker.ListPRsFiltered(ctx, status, "", "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		m := map[int]bool{}
		for _, p := range got {
			m[p.PRID] = true
		}
		return m
	}
	if p := ids(StatusPending); len(p) != 4 {
		t.Errorf("pending = %v, want all four", p)
	}
	if e := ids(""); len(e) != 2 || !e[1] || !e[2] {
		t.Errorf("empty status = %v, want only 1 and 2 (no given-up rows)", e)
	}
}
