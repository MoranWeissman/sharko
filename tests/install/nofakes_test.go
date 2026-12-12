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

// copiedFromDocs are values and command words that belong to the docs blocks.
// The suite reads them from there (tests/install/docsteps). If one shows up in
// the suite's own source, somebody put a copy back, and a docs change that
// breaks the user's path would pass unseen. The words are built from pieces,
// so this file does not trip itself.
var copiedFromDocs = []string{
	"10." + "9.6",       // the ArgoCD chart version
	"argo/" + "argo-cd", // the ArgoCD chart
	`"oci://ghcr.io/moranweissman/sharko/sharko` + `"`, // the Sharko chart (the engine chart has its own, longer name)
	"`oci://ghcr.io/moranweissman/sharko/sharko" + "`",
	`"add-` + `cluster"`,
	`"add-to-` + `catalog"`,
	`"enable-` + `addon"`,
	`"disable-` + `addon"`,
	`"remove-` + `addon"`,
	`"list-` + `addons"`,
	`"list-` + `clusters"`,
	`"test-` + `cluster"`,
	`"--creds-` + `source"`,
	`"--from-` + `marketplace"`,
	`"--git-` + `provider"`,
	`"--secret-` + `path"`,
	`"generic"`,
	`"configmap"`,
	`"repo", "add"`,
}

// TestNoCopiesOfDocsCommands fails when the suite's source holds a value or a
// command word that belongs to a marked docs block. Comments are ignored.
func TestNoCopiesOfDocsCommands(t *testing.T) {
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
		var code []string
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "//") {
				continue
			}
			code = append(code, l)
		}
		text := strings.Join(code, "\n")
		for _, bad := range copiedFromDocs {
			if strings.Contains(text, bad) {
				t.Errorf("%s holds %s, which belongs to a marked docs block. Read it from docs/site through docsteps (see tests/install/docsteps/manifest.go) instead of copying it.", f, bad)
			}
		}
	}
}

// TestWizardSpecCannotFakeTheNetwork reads the browser test and fails if it
// replaces a request or calls Sharko's own API. The browser may only do what a
// person does on the screen, and call Gitea's API (a person closing or
// merging a pull request in Gitea). Gitea's paths start with /api/v1/repos/;
// Sharko has no such path.
func TestWizardSpecCannotFakeTheNetwork(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("wizard", "*.ts"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no wizard/*.ts files found (err=%v)", err)
	}
	bad := []string{"page." + "route(", "context." + "route(", "route." + "fulfill", "route." + "continue", "route." + "abort", "routeFrom" + "HAR"}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		for _, w := range bad {
			if strings.Contains(text, w) {
				t.Errorf("%s uses %s. The browser test must not replace what the browser sends or receives.", f, w)
			}
		}
		for i, line := range strings.Split(text, "\n") {
			rest := line
			for {
				k := strings.Index(rest, "/api/v1/")
				if k < 0 {
					break
				}
				after := rest[k+len("/api/v1/"):]
				if !strings.HasPrefix(after, "repos/") {
					t.Errorf("%s line %d names Sharko's API (%s...). The browser test may only use the screen, and Gitea's /api/v1/repos/ paths.", f, i+1, "/api/v1/")
					break
				}
				rest = after
			}
		}
	}
}

// TestNoArgoNamespaceLiteral fails when the namespace word of the docs' ArgoCD
// install is spelled out as a namespace anywhere in the suite but variants.go.
// The ArgoCD namespace is a per-run setting (the gitops-ns run puts ArgoCD in
// another one), so a step that hard-codes it passes in the default run and
// breaks only in the other. The pieces are built so this file does not trip
// itself.
func TestNoArgoNamespaceLiteral(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files found (err=%v)", err)
	}
	word := "argo" + "cd"
	bad := []string{`"` + word + `"`, "." + word + ".svc", "-n " + word + " ", "--namespace " + word}
	for _, f := range files {
		if f == "nofakes_test.go" || f == "variants.go" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "//") {
				continue
			}
			for _, w := range bad {
				if strings.Contains(l, w) {
					t.Errorf("%s line %d holds %s. The ArgoCD namespace is a per-run setting: use s.argoNS (see variants.go).", f, i+1, w)
				}
			}
		}
	}
}
