// Package buildversion pins LO-118: a build from main must not say it is the
// last release.
//
// version.txt holds the number of the last release (4.0.8 while v4.1.0 is
// being built), and the Makefile and the Dockerfile both read it. A binary
// built from main therefore said "4.0.8" in the corner of the UI, as if it were
// that release. scripts/build-version.sh now holds the one rule, and both
// build paths call it. Only the release build (release.yml passes
// RELEASE_BUILD=true) says the plain number.
package buildversion

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func root(t *testing.T) string {
	t.Helper()
	r, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root(t), rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func versionFor(t *testing.T, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{filepath.Join(root(t), "scripts", "build-version.sh")}, args...)...)
	out, err := cmd.Output()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatal(err)
		}
		code = ee.ExitCode()
	}
	return strings.TrimSpace(string(out)), code
}

func TestBuildVersionSaysDevUnlessItIsTheReleaseBuild(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"a build from main", []string{"4.0.8", "6f7f2171aaaa", "false"}, "4.0.8-dev+6f7f217"},
		{"a build with no third word is not a release", []string{"4.0.8", "6f7f2171aaaa"}, "4.0.8-dev+6f7f217"},
		{"a build with a word that is not true is not a release", []string{"4.0.8", "6f7f2171aaaa", "yes"}, "4.0.8-dev+6f7f217"},
		{"no commit known", []string{"4.0.8", "", "false"}, "4.0.8-dev"},
		{"the commit is the word dev", []string{"4.0.8", "dev", "false"}, "4.0.8-dev"},
		{"the release build", []string{"4.1.0", "6f7f2171aaaa", "true"}, "4.1.0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, code := versionFor(t, c.args...)
			if code != 0 || got != c.want {
				t.Errorf("build-version.sh %v = %q (exit %d), want %q", c.args, got, code, c.want)
			}
		})
	}
	if got, code := versionFor(t); code == 0 {
		t.Errorf("build-version.sh with no version printed %q and exit 0; it must refuse", got)
	}
}

// The two build paths and the release job are wired to the one script.
func TestBothBuildsAndTheReleaseJobUseTheScript(t *testing.T) {
	mk := read(t, "Makefile")
	if !strings.Contains(mk, `sh scripts/build-version.sh "$$(cat version.txt)"`) {
		t.Error("the Makefile's build-go does not get the version from scripts/build-version.sh")
	}
	if strings.Contains(mk, "-X main.version=$$(cat version.txt) ") {
		t.Error("the Makefile still puts version.txt straight into the binary")
	}
	if !strings.Contains(mk, `sh scripts/is-release-build.sh "$$(cat version.txt)"`) {
		t.Error("the Makefile does not tell the build of the release tag from a build from main")
	}
	if strings.Contains(mk, "git tag --points-at HEAD") {
		t.Error("the Makefile again treats any tag on the commit as a release build")
	}

	df := read(t, "Dockerfile")
	for _, want := range []string{
		"COPY scripts/build-version.sh scripts/build-version.sh",
		"ARG RELEASE_BUILD=false",
		`sh scripts/build-version.sh "$(cat version.txt)" "${COMMIT}" "${RELEASE_BUILD}"`,
		"-X main.version=${V}",
	} {
		if !strings.Contains(df, want) {
			t.Errorf("the Dockerfile does not contain %q", want)
		}
	}
	if strings.Contains(df, "-X main.version=$(cat version.txt)") {
		t.Error("the Dockerfile still puts version.txt straight into the binary")
	}
	n := 0
	for _, line := range strings.Split(df, "\n") {
		if t := strings.TrimSpace(line); !strings.HasPrefix(t, "#") && strings.Contains(t, "go build") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the Dockerfile has %d `go build` lines, want exactly 1 (a log guard counts them)", n)
	}

	rel := read(t, ".github/workflows/release.yml")
	if n := strings.Count(rel, "RELEASE_BUILD=true"); n != 1 {
		t.Errorf("release.yml must pass RELEASE_BUILD=true exactly once, to the image build; found %d", n)
	}
	entries, err := os.ReadDir(filepath.Join(root(t), ".github", "workflows"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() == "release.yml" {
			continue
		}
		if strings.Contains(read(t, filepath.Join(".github", "workflows", e.Name())), "RELEASE_BUILD=true") {
			t.Errorf("%s passes RELEASE_BUILD=true; only release.yml builds a release", e.Name())
		}
	}
}

// PRE-DOC-2: a stray tag on a dev commit must not make a release build. Only
// the tag v<version> counts.
func TestOnlyTheReleaseTagMakesAReleaseBuild(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.test", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "dev commit")
	run := func() string {
		t.Helper()
		cmd := exec.Command("sh", filepath.Join(root(t), "scripts", "is-release-build.sh"), "4.1.0")
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	if got := run(); got != "false" {
		t.Errorf("no tag: got %q, want false", got)
	}
	git("tag", "test-build")
	if got := run(); got != "false" {
		t.Errorf("a stray tag: got %q, want false", got)
	}
	git("tag", "v4.0.8")
	if got := run(); got != "false" {
		t.Errorf("the tag of another version: got %q, want false", got)
	}
	git("tag", "v4.1.0")
	if got := run(); got != "true" {
		t.Errorf("the release tag: got %q, want true", got)
	}
}
