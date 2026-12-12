//go:build e2e && install

package install

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// buildCandidate makes the three things a user would get from a release, from
// THIS commit: the Docker image, the CLI binary and the Helm chart package.
//
//   - The image is loaded into the hub cluster only, and installed with
//     pullPolicy=Never, so a published image can never be pulled by mistake.
//   - The chart is installed from the .tgz (not the folder), so a file missing
//     from the package is caught.
//
// Environment (all optional):
//
//	SHARKO_INSTALL_IMAGE   an image that is already built (CI pre-builds it with a cache)
//	INSTALL_RELEASE_BUILD  "true" on the release lane: the image says the plain release version
//	INSTALL_CHART_VERSION  chart and app version for the package (release lane: from the tag)
//	INSTALL_APP_VERSION
func (s *suite) buildCandidate() {
	s.t.Helper()
	s.commit = strings.TrimSpace(s.mustRun(30*time.Second, "git", "rev-parse", "HEAD"))
	release := os.Getenv("INSTALL_RELEASE_BUILD") == "true"

	base := strings.TrimSpace(readFile(s.t, filepath.Join(s.root, "version.txt")))
	rel := "false"
	if release {
		rel = "true"
	}
	s.version = strings.TrimSpace(s.mustRun(30*time.Second, "sh", filepath.Join(s.root, "scripts", "build-version.sh"), base, s.commit, rel))

	if ref := os.Getenv("SHARKO_INSTALL_IMAGE"); ref != "" {
		if r := s.run(30*time.Second, "", nil, "", "docker", "image", "inspect", ref); r.Err == nil {
			s.t.Logf("using the pre-built image %s", ref)
			s.setImage(ref)
			goto image
		}
		s.t.Logf("SHARKO_INSTALL_IMAGE=%s does not exist here, building it", ref)
	}
	{
		tag := s.commit[:12]
		if dirty := s.run(30*time.Second, "", nil, "", "git", "status", "--porcelain", "--untracked-files=no"); dirty.Err == nil && strings.TrimSpace(dirty.Out) != "" {
			tag += "-dirty"
		}
		ref := "sharko-install:" + tag
		args := []string{"build", "-t", ref,
			"--build-arg", "CACHE_BUST=" + s.commit,
			"--build-arg", "COMMIT=" + s.commit,
			"--build-arg", "RELEASE_BUILD=" + rel,
			"--build-arg", "VERSION=" + s.version,
			s.root}
		s.t.Logf("docker build %s (version %s)", ref, s.version)
		// One retry, for a network problem while the base images or the
		// npm and Go packages are fetched. This is setup, not the user path.
		s.retrySetup(1, "docker build", func() error {
			r := s.run(11*time.Minute, "", nil, "", "docker", args...)
			if r.Err != nil {
				return fmt.Errorf("%v\n%s", r.Err, tail(r.Out, 1500))
			}
			return nil
		})
		s.setImage(ref)
	}
image:
	s.imageID = strings.TrimSpace(s.mustRun(30*time.Second, "docker", "image", "inspect", "--format", "{{.Id}}", s.imageRef))

	// The CLI, built the way `make build-go` builds it.
	pkg := filepath.Join(s.dist, "pkg")
	_ = os.MkdirAll(pkg, 0o755)
	s.cliPath = filepath.Join(pkg, "sharko")
	short := s.commit[:7]
	s.mustRun(5*time.Minute, "go", "build",
		"-ldflags", fmt.Sprintf("-X main.version=%s -X main.commit=%s", s.version, short),
		"-o", s.cliPath, "./cmd/sharko")

	// The chart package.
	args := []string{"package", "charts/sharko", "-d", pkg}
	if v := os.Getenv("INSTALL_CHART_VERSION"); v != "" {
		args = append(args, "--version", v)
		av := os.Getenv("INSTALL_APP_VERSION")
		if av == "" {
			av = "v" + v
		}
		args = append(args, "--app-version", av)
	}
	out := s.mustRun(2*time.Minute, "helm", args...)
	idx := strings.Index(out, "saved it to:")
	if idx < 0 {
		s.t.Fatalf("helm package did not say where it saved the chart: %s", out)
	}
	s.chartTgz = strings.TrimSpace(out[idx+len("saved it to:"):])

	// The CLI must say the version of this commit.
	r := s.run(30*time.Second, "", []string{"SHARKO_CONFIG_DIR=" + s.cliDir}, "", s.cliPath, "version")
	if r.Err != nil || !strings.Contains(r.Out, s.version) {
		s.t.Fatalf("`sharko version` does not say %q.\ngot: %s (err %v)", s.version, r.Out, r.Err)
	}
}

func (s *suite) setImage(ref string) {
	s.imageRef = ref
	i := strings.LastIndex(ref, ":")
	if i < 0 {
		s.t.Fatalf("image %q has no tag", ref)
	}
	s.imageRepo, s.imageTag = ref[:i], ref[i+1:]
}

func readFile(t interface{ Fatalf(string, ...any) }, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("cannot read %s: %v", p, err)
	}
	return string(b)
}

// kindLoad copies the candidate image into the hub cluster only.
func (s *suite) kindLoad() {
	s.t.Helper()
	s.mustRun(5*time.Minute, "kind", "load", "docker-image", s.imageRef, "--name", s.hub.Name)
}

var _ = exec.Command

// imageConfigDigest reads the config digest of the built image from a
// `docker save` archive. It returns "" when it cannot, and the caller then
// compares with the Docker Id alone, which still fails on a stale image.
func (s *suite) imageConfigDigest() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "save", s.imageRef)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return ""
	}
	d := configDigestFromArchive(out)
	cancel() // stop docker save once the manifest is read
	_ = cmd.Wait()
	return d
}
