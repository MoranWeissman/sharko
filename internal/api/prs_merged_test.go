package api

import (
	"testing"
)

// TestInferCluster covers the title/branch heuristics used to label merged
// PRs in the dashboard's Merged tab. These come up only for display; the
// underlying PR lookup is by ID so a wrong inference here is cosmetic.
func TestInferCluster(t *testing.T) {
	cases := []struct {
		name   string
		title  string
		branch string
		want   string
	}{
		{
			name:   "extracts cluster from 'on cluster <name>' suffix",
			title:  "Update prometheus overrides on cluster prod-eu",
			branch: "sharko/values-prometheus-prod-eu",
			want:   "prod-eu",
		},
		{
			name:   "extracts cluster from middle of title",
			title:  "Register cluster staging-1 with default addons",
			branch: "sharko/register-staging-1",
			want:   "staging-1",
		},
		{
			name:   "falls back to last branch segment",
			title:  "Some unrelated title",
			branch: "sharko/register-prod",
			want:   "prod",
		},
		{
			// Walk 1: the Merged tab showed the random branch suffix as the
			// "cluster" of an add-to-catalog pull request.
			name:   "a catalog pull request has no cluster, never the branch hash",
			title:  "Add reloader to the catalog",
			branch: "sharko/add-reloader-to-the-catalog-30fbe9d6",
			want:   "",
		},
		{
			name:   "the random suffix is taken off before the cluster name is read",
			title:  "Some unrelated title",
			branch: "sharko/register-prod-30fbe9d6",
			want:   "prod",
		},
		{
			// A pull request someone else opened is not Sharko's, so Sharko
			// does not guess a cluster for it from a word in its title.
			name:   "a pull request Sharko did not open has no cluster",
			title:  "Update cluster configs for the quarterly review",
			branch: "feature/quarterly-review",
			want:   "",
		},
		{
			name:   "returns empty when nothing matches",
			title:  "Bump dependency",
			branch: "feature/bump-deps",
			want:   "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := inferCluster(tc.title, tc.branch)
			if got != tc.want {
				t.Errorf("inferCluster(%q, %q) = %q, want %q", tc.title, tc.branch, got, tc.want)
			}
		})
	}
}

// TestInferAddon documents the second-word heuristic for addon names. We
// deliberately skip leading verbs that don't carry an addon (Register,
// Deregister, Adopt, Init) so cluster lifecycle PRs don't end up tagged
// with a stray "cluster" addon name.
func TestInferAddon(t *testing.T) {
	cases := []struct {
		title string
		want  string
	}{
		{title: "Update prometheus overrides on cluster prod", want: "prometheus"},
		{title: "Upgrade external-dns to 1.14.0", want: "external-dns"},
		{title: "Register cluster prod", want: ""},
		{title: "Adopt clusters batch-1", want: ""},
		{title: "single-word", want: ""},
	}
	for _, tc := range cases {
		got := inferAddon(tc.title, "")
		if got != tc.want {
			t.Errorf("inferAddon(%q) = %q, want %q", tc.title, got, tc.want)
		}
	}
}

// TestInferOperation documents the verb-extraction used to label the PR
// category in the dashboard. Not part of any contract — purely cosmetic.
func TestInferOperation(t *testing.T) {
	if got := inferOperation("Upgrade external-dns to 1.14.0", ""); got != "upgrade" {
		t.Errorf("inferOperation upgrade: got %q", got)
	}
	if got := inferOperation("", ""); got != "" {
		t.Errorf("inferOperation empty: got %q", got)
	}
}
