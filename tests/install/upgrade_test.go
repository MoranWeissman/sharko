//go:build e2e && install

package install

import (
	"testing"
	"time"
)

// TestUpgradeAndRollback installs the last published Sharko the way its own
// docs said, uses it, then does `helm upgrade` to the candidate, `helm
// rollback`, and `helm upgrade` again, checking after each move what
// docs/site/operator/upgrading-and-rollback.md promises: users, passwords, API
// keys, connections, pull requests Sharko is waiting on, clusters and add-ons
// are kept; sign-ins and Activity History are lost.
//
// Steps 0 to 5 are the shared start. P is the previous release, U is an
// upgrade, R is a rollback, C is a rollback between two candidate revisions.
// "Legacy" and "owned" are the two kinds of previous release (see
// UsersOwnedSince): one that keeps users in the chart, and one that keeps them
// in objects Sharko makes itself.
func TestUpgradeAndRollback(t *testing.T) {
	s, o := newSuite(t, suiteOpts{Spokes: 1, NameCode: "up", DefaultOnly: "the upgrade path from the last release runs in the default variant only (an old release may not support another ArgoCD namespace)"})
	u := newUp(s)
	steps := []stepDef{
		{0, "Preflight", time.Minute, s.stepPreflight},
		{1, "Build the candidate", 12 * time.Minute, s.stepBuildOnce},
		{2, "Kind clusters", 5 * time.Minute, s.stepClusters},
		{3, "ArgoCD", 6 * time.Minute, s.stepArgoCD},
		{4, "ArgoCD account", 3 * time.Minute, s.stepArgoAccount},
		{5, "Gitea", 3 * time.Minute, s.stepGitea},
		{6, "P1 fetch and check the previous release", 4 * time.Minute, u.stepP1},
		{7, "P2 install it the old docs way", 4 * time.Minute, u.stepP2},
		{8, "P3 first run on the old release", 7 * time.Minute, u.stepP3},
		{9, "P4 use it: a cluster, two add-ons, a waiting pull request", 8 * time.Minute, u.stepP4},
		{10, "P5 people and keys", time.Minute, u.stepP5},
		{11, "U1 helm upgrade from the docs", 6 * time.Minute, u.stepU1},
		{12, "U2 what survives, checked", 3 * time.Minute, u.stepU2},
		{13, "U3 the pull request Sharko was waiting on", 5 * time.Minute, u.stepU3},
		{14, "U4 move the engine pin, the docs way", 5 * time.Minute, u.stepU4},
		{15, "U5 changes made on the candidate", time.Minute, u.stepU5},
		{16, "R1 helm rollback from the docs", 6 * time.Minute, u.stepR1},
		{17, "R2 admin's password", time.Minute, u.stepR2},
		// R6 comes before R3 on purpose: after a legacy rollback the first
		// password comes back and Sharko makes the person pick a new one before
		// it does anything else, so `user list` needs it done first.
		{18, "R6 what the page says to do next", time.Minute, u.stepR6},
		{19, "R3 users", time.Minute, u.stepR3},
		{20, "R4 API keys", 30 * time.Second, u.stepR4},
		{21, "R5 repo and add-ons", 2 * time.Minute, u.stepR5},
		{22, "U6 helm upgrade again", 5 * time.Minute, u.stepU6},
		{23, "C1 a second candidate revision", 4 * time.Minute, u.stepC1},
		{24, "C2 roll back between two new versions", 4 * time.Minute, u.stepC2},
	}
	runSteps(s, o, steps)
}

func TestPodReplacement(t *testing.T) {
	old := []string{"sharko-aaa-1"}
	cases := []struct {
		name string
		pods []podView
		ok   bool
	}{
		{"old pod still shutting down, listed first", []podView{{Name: "sharko-aaa-1", Terminating: true}, {Name: "sharko-bbb-2", Ready: true}}, true},
		{"old pod still running", []podView{{Name: "sharko-aaa-1", Ready: true}}, false},
		{"new pod not ready", []podView{{Name: "sharko-bbb-2"}}, false},
		{"no pods", nil, false},
		{"only the old pod, shutting down", []podView{{Name: "sharko-aaa-1", Terminating: true}}, false},
	}
	for _, c := range cases {
		if got := podReplacement(old, c.pods); (got == "") != c.ok {
			t.Errorf("%s: podReplacement said %q, want ok=%v", c.name, got, c.ok)
		}
	}
}
