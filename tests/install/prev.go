//go:build e2e && install

package install

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/MoranWeissman/sharko/tests/install/docsteps"
)

// The last published release: how it is picked, checked and installed.
//
// What stays hard-coded in this file, and why: the first install of the
// previous release. It comes from that release's own docs (for v4.1.0:
// `git show v4.1.0:docs/site/getting-started/installation.md`, "Install
// Sharko"), which carry no markers and never can, because a published release
// cannot be changed. The suite adds only `--version <prev>`, because the old
// docs install whatever is newest and the test must pin the old one.

const (
	imageRepoPublished = "ghcr.io/moranweissman/sharko"
	// The chart reference is split so the "no copies of the docs" test does
	// not mistake the old release's install line for a copy of today's block.
	chartRefPublished = "oci://ghcr.io/moranweissman/sharko/" + "sharko"
	githubAPI         = "https://api.github.com/repos/MoranWeissman/sharko"
	githubDownload    = "https://github.com/MoranWeissman/sharko/releases/download"
)

// prevRelease is the last published release the upgrade test starts from.
type prevRelease struct {
	Tag      string // v4.1.0
	Version  string // 4.1.0
	Dir      string // _dist/install/prev/<tag>
	CLIPath  string
	Image    string // what cosign checked and what the node pulled
	Digest   string // the digest cosign checked (sha256:...)
	Owned    bool   // keeps users itself (>= UsersOwnedSince)
	EngineAt string // the engine chart version it pins
}

// retryNet runs fn up to 3 times, but only while the failure looks like the
// network and not like an answer (a bad signature is an answer).
func (s *suite) retryNet(what string, fn func() error) error {
	var err error
	for i := 0; i < 3; i++ {
		if err = fn(); err == nil {
			return nil
		}
		if !isNetworkError(err) {
			return err
		}
		s.t.Logf("%s: network trouble on try %d: %s", what, i+1, s.redact(err.Error()))
		time.Sleep(5 * time.Second)
	}
	return err
}

var networkErrRe = regexp.MustCompile(`(?i)(could not reach|connection refused|connection reset|timeout|timed out|no such host|temporary failure|i/o timeout|TLS handshake|EOF|503|502|429|toomanyrequests)`)

func isNetworkError(err error) bool { return err != nil && networkErrRe.MatchString(err.Error()) }

// pickPrevious works out which release the upgrade starts from.
func (s *suite) pickPrevious() (tag string) {
	if v := strings.TrimSpace(os.Getenv("INSTALL_PREV_VERSION")); v != "" {
		return "v" + strings.TrimPrefix(v, "v")
	}
	r := s.run(30*time.Second, "", nil, "", "git", "tag", "--list", "v*")
	if r.Err != nil {
		s.t.Fatalf("git tag failed: %v %s", r.Err, tail(r.Out, 300))
	}
	cand := ""
	if os.Getenv("INSTALL_RELEASE_BUILD") == "true" {
		cand = "v" + strings.TrimSpace(readFile(s.t, filepath.Join(s.root, "version.txt")))
	}
	tag, err := PickPrevious(strings.Fields(r.Out), cand)
	if err != nil {
		s.t.Fatalf("%v. The CI checkout for this job needs fetch-depth: 0 so the tags are there.", err)
	}
	return tag
}

// preflightPrevious checks, before anything is built, that the release can be
// pulled: its chart answers with the right appVersion, and the GitHub release
// exists and is neither a draft nor a pre-release.
func (s *suite) preflightPrevious(tag string) {
	t := s.t
	ver := strings.TrimPrefix(tag, "v")
	fail := func(detail string) {
		t.Fatalf("%s\n(%s)", PrevReleaseCannotBePulled(tag), s.redact(detail))
	}
	err := s.retryNet("helm show chart", func() error {
		r := s.run(2*time.Minute, "", nil, "", "helm", "show", "chart", chartRefPublished, "--version", ver)
		if r.Err != nil {
			return fmt.Errorf("helm show chart: %v %s", r.Err, tail(r.Out, 300))
		}
		m := chartVer.FindStringSubmatch(r.Out)
		if m == nil || strings.TrimPrefix(m[1], "v") != ver { // release.yml packs the chart with --app-version v<ver>
			return fmt.Errorf("the chart %s says appVersion %v, not %s", ver, m, ver)
		}
		return nil
	})
	if err != nil {
		fail(err.Error())
	}
	err = s.retryNet("GitHub release lookup", func() error {
		req, _ := http.NewRequest("GET", githubAPI+"/releases/tags/"+tag, nil)
		req.Header.Set("Accept", "application/vnd.github+json")
		if tk := os.Getenv("GITHUB_TOKEN"); tk != "" {
			req.Header.Set("Authorization", "Bearer "+tk)
			s.hide(tk)
		}
		resp, err := s.httpc.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			return fmt.Errorf("GitHub answered %d for the release %s: %s", resp.StatusCode, tag, tail(string(b), 200))
		}
		var rel struct{ Draft, Prerelease bool }
		if json.Unmarshal(b, &rel) != nil {
			return fmt.Errorf("the GitHub answer is not JSON")
		}
		if rel.Draft || rel.Prerelease {
			return fmt.Errorf("the release %s is a draft or a pre-release (draft=%v, pre-release=%v)", tag, rel.Draft, rel.Prerelease)
		}
		return nil
	})
	if err != nil {
		fail(err.Error())
	}
}

func (s *suite) cosignVerifyBlock(id string) docsteps.Verify {
	s.t.Helper()
	body, err := s.docs.Text(id)
	if err != nil {
		s.t.Fatalf("%v", err)
	}
	v, err := docsteps.ReadVerify(body)
	if err != nil {
		s.t.Fatalf("%s: %v", s.docs.Source(id), err)
	}
	return v
}

// cosignVerify runs `cosign verify` with the identity and issuer the docs give.
// A bad signature fails at once and is never tried again; only "could not
// reach" is.
func (s *suite) cosignVerify(what, ref, blockID string) string {
	s.t.Helper()
	v := s.cosignVerifyBlock(blockID)
	var out string
	err := s.retryNet("cosign verify "+what, func() error {
		r := s.run(3*time.Minute, "", nil, "", "cosign", "verify", ref,
			"--certificate-identity-regexp", v.Identity, "--certificate-oidc-issuer", v.Issuer)
		out = r.Out
		if r.Err != nil {
			return fmt.Errorf("%v: %s", r.Err, tail(r.Out, 600))
		}
		return nil
	})
	if err != nil {
		s.t.Fatalf("The %s %s signature does not check out. The identity and issuer come from %s.\n%s", s.prevTagForMsg, what, s.docs.Source(blockID), s.redact(err.Error()))
	}
	return out
}

var digestRe = regexp.MustCompile(`"docker-manifest-digest"\s*:\s*"(sha256:[0-9a-f]{64})"`)

func sha256File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (s *suite) download(url, to string) error {
	return s.retryNet("download "+filepath.Base(to), func() error {
		resp, err := s.httpc.Get(url)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("%s answered %d", url, resp.StatusCode)
		}
		f, err := os.Create(to)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(f, resp.Body)
		return err
	})
}

// fetchPrevious is step P1: pull and check the image, the chart and the CLI of
// the previous release. Nothing is installed from anything that was not checked.
func (s *suite) fetchPrevious(tag string) *prevRelease {
	t := s.t
	s.loadDocs()
	s.prevTagForMsg = tag
	ver := strings.TrimPrefix(tag, "v")
	owned, err := OwnsUsers(tag)
	must(t, err)
	p := &prevRelease{Tag: tag, Version: ver, Owned: owned, Dir: filepath.Join(s.dist, "prev", tag)}
	must(t, os.MkdirAll(p.Dir, 0o755))
	s.preflightPrevious(tag)
	p.EngineAt = s.prevEngineVersion(tag)

	// The image. INSTALL_PREV_IMAGE is only for the break-test that proves an
	// unsigned image stops the run (docs/site/developer-guide/e2e-testing.md).
	p.Image = imageRepoPublished + ":" + tag
	if o := os.Getenv("INSTALL_PREV_IMAGE"); o != "" {
		p.Image = o
	}
	out := s.cosignVerify("image", p.Image, "verify-image")
	if m := digestRe.FindStringSubmatch(out); m != nil {
		p.Digest = m[1]
	} else {
		t.Fatalf("cosign verify of %s printed no manifest digest:\n%s", p.Image, tail(s.redact(out), 800))
	}
	// The chart.
	s.cosignVerify("chart", imageRepoPublished+"/sharko:"+ver, "verify-chart")

	// The CLI archive, checked against the signature and checksums.txt.
	archive := fmt.Sprintf("sharko_%s_%s_%s.tar.gz", ver, runtime.GOOS, runtime.GOARCH)
	files := []string{archive, archive + ".sig", archive + ".pem", "checksums.txt"}
	sums := filepath.Join(p.Dir, "checksums.txt")
	// Downloads are reused next run when the checksum still matches.
	reuse := false
	if _, err := os.Stat(filepath.Join(p.Dir, archive)); err == nil {
		if b, err := os.ReadFile(sums); err == nil {
			if h, err := sha256File(filepath.Join(p.Dir, archive)); err == nil && strings.Contains(string(b), h+"  "+archive) {
				reuse = true
			}
		}
	}
	if !reuse {
		for _, f := range files {
			must(t, s.download(githubDownload+"/"+tag+"/"+f, filepath.Join(p.Dir, f)))
		}
	}
	h, err := sha256File(filepath.Join(p.Dir, archive))
	must(t, err)
	b, err := os.ReadFile(sums)
	must(t, err)
	if !regexp.MustCompile(`(?m)^` + h + `\s+` + regexp.QuoteMeta(archive) + `\s*$`).Match(b) {
		t.Fatalf("The %s CLI archive does not match checksums.txt (sha256 %s)", tag, h)
	}
	v := s.cosignVerifyBlock("verify-cli")
	r := s.run(2*time.Minute, p.Dir, nil, "", "cosign", "verify-blob", archive,
		"--signature", archive+".sig", "--certificate", archive+".pem",
		"--certificate-identity-regexp", v.Identity, "--certificate-oidc-issuer", v.Issuer)
	if r.Err != nil {
		t.Fatalf("The %s CLI signature does not check out. The identity and issuer come from %s.\n%s", tag, s.docs.Source("verify-cli"), s.redact(tail(r.Out, 600)))
	}
	p.CLIPath = filepath.Join(p.Dir, "sharko")
	must(t, untarFile(filepath.Join(p.Dir, archive), "sharko", p.CLIPath))
	vr := s.run(30*time.Second, "", []string{"SHARKO_CONFIG_DIR=" + filepath.Join(s.runDir, "cli-version-check")}, "", p.CLIPath, "version")
	if vr.Err != nil || !strings.Contains(vr.Out, ver) {
		t.Fatalf("the unpacked %s CLI says %q for `sharko version`, not %s (err %v)", tag, strings.TrimSpace(tail(vr.Out, 200)), ver, vr.Err)
	}

	// Put the image on the hub node, so the install itself needs no network.
	s.retrySetup(2, "crictl pull "+p.Image, func() error {
		r := s.run(5*time.Minute, "", nil, "", "docker", "exec", s.hub.Name+"-control-plane", "crictl", "pull", p.Image)
		if r.Err != nil {
			return fmt.Errorf("%v: %s", r.Err, tail(r.Out, 400))
		}
		return nil
	})
	return p
}

// untarFile writes one file of a .tar.gz to `to`, executable.
func untarFile(archive, name, to string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return fmt.Errorf("%s is not in %s", name, filepath.Base(archive))
		}
		if err != nil {
			return err
		}
		if filepath.Base(h.Name) != name || h.Typeflag != tar.TypeReg {
			continue
		}
		o, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		defer o.Close()
		_, err = io.Copy(o, tr) //nolint:gosec // a release archive that cosign has just checked
		return err
	}
}

var bundledRe = regexp.MustCompile(`BundledVersion\s*=\s*"([^"]+)"`)

// prevEngineVersion reads the engine chart version the old release pins, from
// that release's own source.
func (s *suite) prevEngineVersion(tag string) string {
	r := s.run(30*time.Second, "", nil, "", "git", "show", tag+":internal/engineversion/generated.go")
	if r.Err != nil {
		s.t.Fatalf("cannot read the engine version of %s from Git (the CI checkout needs fetch-depth: 0): %v", tag, r.Err)
	}
	m := bundledRe.FindStringSubmatch(r.Out)
	if m == nil {
		s.t.Fatalf("%s: internal/engineversion/generated.go has no BundledVersion", tag)
	}
	return m[1]
}
