//go:build e2e && install

package install

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// The github variant: a private GitHub scratch repo in place of Gitea.
//
// What the owner sets up once (see docs/site/developer-guide/e2e-testing.md):
// a private repo with the file .sharko-install-scratch on main, a fine-grained
// token for that repo only (Contents and Pull requests read and write,
// Metadata read), the secret INSTALL_GITHUB_TOKEN and the variable
// INSTALL_GITHUB_REPO. Without the token the run skips (newSuite).
// ---------------------------------------------------------------------------

type githubFiles struct{ s *suite }

func (g githubFiles) get(path string) (bool, bool, []string, string) {
	g.s.t.Helper()
	ok, dir, names, content, err := g.s.gh.Get(path)
	if err != nil {
		g.s.t.Fatalf("GitHub: %s", g.s.redact(err.Error()))
	}
	return ok, dir, names, content
}

func (g githubFiles) text(path string) string {
	g.s.t.Helper()
	txt, err := g.s.gh.Text(path)
	if err != nil {
		g.s.t.Fatalf("could not read %s from Git: %s", path, g.s.redact(err.Error()))
	}
	return txt
}

// githubRepoURL is the repository address the docs example shows for a GitHub repo.
func (s *suite) githubRepoURL() string { return "https://github.com/" + s.gh.Repo }

// stepGit is step 5: the Git host. Gitea in the hub, or the GitHub scratch repo.
func (s *suite) stepGit() {
	if !s.v.GitHub {
		s.installGitea()
		return
	}
	token := os.Getenv("INSTALL_GITHUB_TOKEN")
	repo := strings.TrimSpace(os.Getenv("INSTALL_GITHUB_REPO"))
	s.hide(token)
	if repo == "" || strings.Count(repo, "/") != 1 {
		s.t.Fatalf("INSTALL_GITHUB_REPO must be the scratch repo as owner/name (it is %q)", repo)
	}
	s.gh = newGitHubClient(repo, token)
	// A setup step: the suite's own GitHub calls retry. Sharko's calls never do.
	s.retrySetup(2, "reset the GitHub scratch repo", func() error {
		return s.gh.Reset("# Install suite scratch repo\n\nThis repo is wiped on every run of the Sharko install suite.\n")
	})
	s.waitFor(time.Minute, "the scratch repo has its README on main", func() string {
		if ok, _, _, _ := s.giteaGet("README.md"); ok {
			return ""
		}
		return "no README.md on main yet"
	})
}

// requireGitHubClean is the end check of the github run: no open pull request
// and no branch but main are left in the repo.
func (s *suite) requireGitHubClean() {
	s.t.Helper()
	s.waitFor(2*time.Minute+s.v.GitWaitExtra, "the scratch repo has no open pull request and no branch but main", func() string {
		prs, err := s.gh.OpenPRs()
		if err != nil {
			return s.redact(err.Error())
		}
		if len(prs) > 0 {
			return fmt.Sprintf("open pull requests: %v", prs)
		}
		br, err := s.gh.Branches()
		if err != nil {
			return s.redact(err.Error())
		}
		if len(br) != 1 || br[0] != "main" {
			return fmt.Sprintf("branches: %v", br)
		}
		return ""
	})
}
