package takeover

import (
	"testing"

	"github.com/MoranWeissman/sharko/internal/models"
)

// PRE-CL-2: an adopt finish and a take over hand the ownership swap one
// shared classifier. These are the keys it must sort the same way for both.
func TestIsLegacyLabelKey_PRECL2(t *testing.T) {
	cases := []struct {
		key  string
		want bool
	}{
		{ArgoCDSecretTypeLabel, false},
		{"app.kubernetes.io/managed-by", false},
		{models.LabelConnectivityCheck, false},
		{models.LabelConnectivityCheckLegacy, false},
		{models.V4AddonLabelPrefix + "cert-manager", false},
		{"env", true},
		{"team", true},
		{"region", true},
	}
	for _, tc := range cases {
		if got := IsLegacyLabelKey(tc.key); got != tc.want {
			t.Errorf("IsLegacyLabelKey(%q) = %v, want %v", tc.key, got, tc.want)
		}
	}

	// LegacyLabels keeps exactly the keys the classifier calls legacy.
	live := map[string]string{}
	for _, tc := range cases {
		live[tc.key] = "x"
	}
	got := LegacyLabels(live)
	for _, tc := range cases {
		if _, kept := got[tc.key]; kept != tc.want {
			t.Errorf("LegacyLabels kept %q = %v, want %v", tc.key, kept, tc.want)
		}
	}
}
