package config

import "testing"

// LO-110: the cluster page says when an adopt was cut off half way. For that
// the cluster list must carry the entry's addedBy mark (LO-99), in the v4
// file and in the older shapes.
func TestParseClusterAddons_CarriesAddedBy_LO110(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"v4": `apiVersion: sharko.dev/v1
kind: ManagedClusters
clusters:
  - name: adopted
    addedBy: adopt
  - name: taken
    addedBy: takeover
  - name: plain
`,
		"v3": `apiVersion: sharko.dev/v1
kind: ManagedClusters
metadata:
  name: managed-clusters
spec:
  clusters:
    - name: adopted
      addedBy: adopt
    - name: taken
      addedBy: takeover
    - name: plain
`,
		"bare": `clusters:
- name: adopted
  addedBy: adopt
- name: taken
  addedBy: takeover
- name: plain
`,
	} {
		clusters, err := NewParser().ParseClusterAddons([]byte(body))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := map[string]string{}
		for _, c := range clusters {
			got[c.Name] = c.AddedBy
		}
		want := map[string]string{"adopted": "adopt", "taken": "takeover", "plain": ""}
		for n, w := range want {
			if got[n] != w {
				t.Errorf("%s: %s addedBy = %q, want %q", name, n, got[n], w)
			}
		}
	}
}
