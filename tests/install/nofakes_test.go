package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// forbidden are the things that must never appear on the user path of this
// suite. The words are built from pieces, so this file does not trip itself.
var forbidden = []string{
	"Set" + "ChartProbe",
	"git" + "fake",
	"k8s" + "fake",
	"Set" + "DemoGitProvider",
	"git" + "HostsAllowlist",
	"SHARKO_" + "E2E_",
	"Start" + "Sharko",
}

// TestNoFakesOnTheUserPath reads this package's own source files and fails if
// one of them mentions a fake. A real user has none of them, so a test that
// uses one proves nothing about what a user sees.
func TestNoFakesOnTheUserPath(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files found (err=%v)", err)
	}
	for _, f := range files {
		if f == "nofakes_test.go" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range forbidden {
			if strings.Contains(strings.ToLower(string(b)), strings.ToLower(bad)) {
				t.Errorf("%s mentions %q. The install suite must use the real user path: no fakes, no stubs, no test allowlists.", f, bad)
			}
		}
	}
}
