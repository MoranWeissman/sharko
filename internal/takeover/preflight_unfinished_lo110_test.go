package takeover

import "testing"

// LO-110: an adopt or a take over cut off after its pull request merged is
// finished by running either one again; both keep the entry as it is, so
// neither opens a pull request. The take over door used to tell the person
// to "adopt it again", which sent someone who was taking a cluster over to
// the other door.
func TestPreflight_UnfinishedJoin_WhatToDoNamesTheDoorInUse_LO110(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action Action
		want   string
		banned string
	}{
		{name: "take over", action: ActionTakeOver,
			want:   "Nothing to do. Go ahead and take it over again to finish.",
			banned: "Nothing to do. Go ahead and adopt it again to finish."},
		{name: "adopt", action: ActionAdopt,
			want:   "Nothing to do. Go ahead and adopt it again to finish.",
			banned: "Nothing to do. Go ahead and take it over again to finish."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := cleanInputs()
			in.Action = tc.action
			in.RegisteredClusters = []string{"prod-eu"}
			in.JoinedClusters = []string{"prod-eu"}

			f := findingByID(t, Preflight(in), FindingNameCollision)
			if f.Status != StatusOK {
				t.Fatalf("status = %q, want ok", f.Status)
			}
			if f.WhatToDo != tc.want {
				t.Errorf("what to do:\n%s\nwant:\n%s", f.WhatToDo, tc.want)
			}
			if f.WhatToDo == tc.banned {
				t.Errorf("the %s door names the other door: %q", tc.name, f.WhatToDo)
			}
			const means = "This is the same cluster, not a different one with the same name. Sharko does not own its ArgoCD connection yet, so running it again finishes the job. No new pull request is needed."
			if f.WhatItMeans != means {
				t.Errorf("what it means:\n%s\nwant:\n%s", f.WhatItMeans, means)
			}
		})
	}
}
