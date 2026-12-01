package api

import (
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/audit"
)

// LO-37: a check a person started must not be credited to the background
// reconciler in Recent activity.
func TestCredentialCheckLinesNameThePersonWhoStartedIt(t *testing.T) {
	var got []audit.Entry
	st := newConnectionCredentialCheckStore(func(e audit.Entry) { got = append(got, e) }, nil)
	drifted := connectionComparisonView{Cluster: "c1", Status: "out_of_sync", Scope: "full", CheckedAt: "2026-11-29T10:00:00Z"}

	r := httptest.NewRequest("GET", "/api/v1/clusters/c1/connection/comparison", nil)
	r.Header.Set("X-Sharko-User", "dana")
	st.recordBy("c1", drifted, credentialCheckStarterFrom(r))
	if len(got) == 0 {
		t.Fatal("no activity line was written for a drifted check")
	}
	for _, e := range got {
		if e.User != "dana" {
			t.Errorf("line %q is credited to %q, want the person who clicked: dana", e.Event, e.User)
		}
		if e.User == "sharko" || e.Source == "server" {
			t.Errorf("line %q still says background reconciler (%q via %q)", e.Event, e.User, e.Source)
		}
	}

	// The background loop keeps its own name.
	got = nil
	st2 := newConnectionCredentialCheckStore(func(e audit.Entry) { got = append(got, e) }, nil)
	st2.record("c1", drifted)
	if len(got) == 0 || got[0].User != "sharko" || got[0].Source != "server" {
		t.Errorf("background check lines = %+v, want sharko via server", got)
	}
}
