//go:build e2e && install

package install

import "testing"

func TestOpenPRReadsTheEnableAddonLine(t *testing.T) {
	out := "Enabling metrics-server on spoke1... done\n\n  PR: http://gitea.gitea.svc.cluster.local:3000/sharko/fleet/pulls/6 (open — merge manually)\n"
	if got := openPR(out); got != "6" {
		t.Fatalf("openPR = %q, want 6", got)
	}
	if got := openPR("Enabling x on y... done\n"); got != "" {
		t.Fatalf("openPR = %q, want empty", got)
	}
}
