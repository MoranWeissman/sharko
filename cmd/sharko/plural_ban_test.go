package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// LO-70: text a person reads says "1 cluster" or "2 clusters", never
// "cluster(s)". The words listed are the ones that used to be written with
// "(s)" in the command line's own text.
func TestCLITextHasNoOptionalPlurals(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	banned := []string{"cluster(s)", "file(s)", "part(s)", "label(s)", "check(s)", "setting(s)"}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			trim := strings.TrimSpace(line)
			if strings.HasPrefix(trim, "//") {
				continue
			}
			for _, w := range banned {
				if strings.Contains(line, w) {
					t.Errorf("%s:%d writes %q; use plural() so it reads 1 cluster or 2 clusters", f, i+1, w)
				}
			}
		}
	}
	if got := plural(1, "cluster", "clusters"); got != "1 cluster" {
		t.Errorf("plural(1) = %q", got)
	}
	if got := plural(2, "cluster", "clusters"); got != "2 clusters" {
		t.Errorf("plural(2) = %q", got)
	}
}
