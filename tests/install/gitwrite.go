//go:build e2e && install

package install

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// What a user does in Git: push a file to main, read main's head, look at the
// pull requests, clone the repo. Every write is a commit on main through the
// Gitea contents API, with a commit message, as a user's push would be.

func (s *suite) giteaAPI() *apiClient {
	return &apiClient{s: s, base: s.giteaPF.URL(), token: s.giteaToken, auth: "token"}
}

func repoAPI(path string) string {
	return fmt.Sprintf("/api/v1/repos/%s/%s%s", giteaUser, giteaRepo, path)
}

// giteaHead is the commit that main points at.
func (s *suite) giteaHead() string {
	s.t.Helper()
	var b struct {
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	s.giteaAPI().call("GET", repoAPI("/branches/main"), nil, &b, 200)
	if b.Commit.ID == "" {
		s.t.Fatalf("Gitea did not say which commit main points at")
	}
	return b.Commit.ID
}

type giteaPR struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Merged bool   `json:"merged"`
}

// giteaPRs lists every pull request, newest first.
func (s *suite) giteaPRs() []giteaPR {
	s.t.Helper()
	var all []giteaPR
	for page := 1; page < 20; page++ {
		var l []giteaPR
		s.giteaAPI().call("GET", repoAPI(fmt.Sprintf("/pulls?state=all&sort=recentupdate&limit=50&page=%d", page)), nil, &l, 200)
		all = append(all, l...)
		if len(l) < 50 {
			break
		}
	}
	return all
}

// giteaPush writes a file to main as one commit and returns the commit. A
// file that is not there yet is created.
func (s *suite) giteaPush(path, content, message string) string {
	s.t.Helper()
	c := s.giteaAPI()
	endpoint := repoAPI("/contents/" + (&url.URL{Path: path}).EscapedPath())
	body := map[string]any{
		"content": base64.StdEncoding.EncodeToString([]byte(content)),
		"message": message,
		"branch":  "main",
	}
	var cur struct {
		SHA string `json:"sha"`
	}
	status, b, err := c.do("GET", endpoint+"?ref=main", nil)
	if err != nil {
		s.t.Fatalf("Gitea is not reachable: %v", err)
	}
	method := "POST"
	if status == 200 {
		_ = json.Unmarshal(b, &cur)
		body["sha"] = cur.SHA
		method = "PUT"
	} else if status != 404 {
		s.t.Fatalf("Gitea answered %d for %s: %s", status, path, tail(string(b), 300))
	}
	var res struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	c.call(method, endpoint, body, &res, 200, 201)
	if res.Commit.SHA == "" {
		s.t.Fatalf("Gitea took %s but did not say which commit it made", path)
	}
	return res.Commit.SHA
}

// giteaRemove deletes a file on main as one commit and returns the commit.
func (s *suite) giteaRemove(path, message string) string {
	s.t.Helper()
	c := s.giteaAPI()
	endpoint := repoAPI("/contents/" + (&url.URL{Path: path}).EscapedPath())
	var cur struct {
		SHA string `json:"sha"`
	}
	c.call("GET", endpoint+"?ref=main", nil, &cur, 200)
	var res struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	c.call("DELETE", endpoint, map[string]any{"message": message, "sha": cur.SHA, "branch": "main"}, &res, 200)
	return res.Commit.SHA
}

// giteaClone copies the repo into a new folder under the run folder, as a
// user does before checking a file. The token goes in a header for this one
// command and is never written into the copy's own config.
func (s *suite) giteaClone(name string) string {
	s.t.Helper()
	dir := filepath.Join(s.runDir, "clone-"+name)
	_ = os.RemoveAll(dir)
	u := fmt.Sprintf("%s/%s/%s.git", s.giteaPF.URL(), giteaUser, giteaRepo)
	r := s.run(2*time.Minute, "", nil, "", "git", "-c", "http.extraHeader=Authorization: token "+s.giteaToken, "clone", "--quiet", u, dir)
	if r.Err != nil {
		s.t.Fatalf("git clone of the repo failed: %v\n%s", r.Err, s.redact(tail(r.Out, 800)))
	}
	return dir
}

// requireHeadUnchanged fails when main moved, and says which commit is new.
func (s *suite) requireHeadUnchanged(before, why string) {
	s.t.Helper()
	if now := s.giteaHead(); now != before {
		s.t.Fatalf("%s, but Git main moved from %s to %s", why, short(before), short(now))
	}
}

// requirePRCount fails when the repo has another number of pull requests.
func (s *suite) requirePRCount(want int, why string) {
	s.t.Helper()
	prs := s.giteaPRs()
	if len(prs) != want {
		var titles []string
		for _, p := range prs {
			titles = append(titles, fmt.Sprintf("#%d %s (%s)", p.Number, p.Title, p.State))
		}
		s.t.Fatalf("%s, but the repo has %d pull requests, wanted %d:\n%s", why, len(prs), want, strings.Join(titles, "\n"))
	}
}

// mergedPRWithTitle finds the newest pull request whose title holds the text
// and requires that it is merged.
func (s *suite) mergedPRWithTitle(text string) giteaPR {
	s.t.Helper()
	var titles []string
	for _, p := range s.giteaPRs() {
		titles = append(titles, fmt.Sprintf("#%d %q merged=%v", p.Number, p.Title, p.Merged))
		if strings.Contains(p.Title, text) {
			if !p.Merged {
				s.t.Fatalf("the pull request %q is not merged, but auto-merge is on", p.Title)
			}
			return p
		}
	}
	s.t.Fatalf("no pull request has a title with %q. Pull requests:\n%s", text, strings.Join(titles, "\n"))
	return giteaPR{}
}

// ---------------------------------------------------------------------------
// The Gitea webhook to ArgoCD (a setup step, see stepWebhook).
// ---------------------------------------------------------------------------

// argoWebhookURL is the address of ArgoCD's webhook in the run's ArgoCD namespace.
func (s *suite) argoWebhookURL() string {
	return fmt.Sprintf("http://argocd-server.%s.svc.cluster.local/api/webhook", s.argoNS)
}

func (s *suite) giteaMakeWebhook() error {
	status, b, err := s.giteaAPI().do("POST", repoAPI("/hooks"), map[string]any{
		"type":   "gitea",
		"active": true,
		"events": []string{"push"},
		"config": map[string]string{"url": s.argoWebhookURL(), "content_type": "json"},
	})
	if err != nil {
		return err
	}
	if status != 201 {
		return fmt.Errorf("Gitea answered %d: %s", status, tail(string(b), 300))
	}
	return nil
}
