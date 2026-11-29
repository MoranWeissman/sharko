package credsafe

import "testing"

// Each sentence is pinned by exact text: the page shows these to a person.
func TestArgocdProblemReason_Sentences(t *testing.T) {
	cases := []struct {
		name  string
		types []string
		phase string
		want  string
	}{
		{"broken yaml shows as a comparison error", []string{"ComparisonError"}, "", "ArgoCD could not build this add-on from the files in your Git repo. The usual causes are a values file with broken YAML, a chart version that does not exist, or a chart repository ArgoCD cannot reach. Check the add-on's files in your Git repo."},
		{"invalid spec", []string{"InvalidSpecError"}, "", "ArgoCD says this add-on's setup is not valid. Check the add-on's entry and its values files in your Git repo."},
		{"sync error", []string{"SyncError"}, "", "ArgoCD could not apply this add-on to the cluster. Check the add-on's files in your Git repo. Open the add-on in ArgoCD to read what the cluster said."},
		{"failed sync with no condition", nil, "Failed", "ArgoCD could not apply this add-on to the cluster. Check the add-on's files in your Git repo. Open the add-on in ArgoCD to read what the cluster said."},
		{"deletion error", []string{"DeletionError"}, "", "ArgoCD could not remove this add-on from the cluster. Open the add-on in ArgoCD to read what the cluster said."},
		{"unknown error", []string{"UnknownError"}, "", "ArgoCD reported a problem with this add-on and did not say which kind. Open the add-on in ArgoCD to read it."},
		{"comparison beats sync", []string{"SyncError", "ComparisonError"}, "", ArgocdReasonComparison},
		{"a warning is not a failure", []string{"SharedResourceWarning"}, "Succeeded", ""},
		{"a type Sharko does not know gives nothing", []string{"SomethingNew"}, "", ""},
		{"nothing wrong", nil, "Succeeded", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ArgocdProblemReason(tc.types, tc.phase); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
