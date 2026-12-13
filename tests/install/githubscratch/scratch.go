// Package githubscratch is the small GitHub client of the install suite's
// github run. The run uses a private scratch repo: a repo that holds nothing
// of value and has a marker file on main, so a wrong repo name can never wipe
// somebody's real repo.
//
// It has no build tag, so its unit tests (with a pretend GitHub) run in a
// plain `go test ./...`. The token only ever goes in the Authorization header
// of a request. It is never put in a URL, a file or an error message.
package githubscratch

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// Marker is the file that must be on main before the suite touches the repo.
const Marker = ".sharko-install-scratch"

// ErrNotScratch is returned when the marker file is not on main.
var ErrNotScratch = errors.New("this repo is not marked as a scratch repo; the suite would wipe it")

// Client talks to the GitHub API for one repo ("owner/name").
type Client struct {
	Base  string // https://api.github.com
	Repo  string
	Token string
	HTTP  *http.Client
}

// New makes a client for the real GitHub.
func New(repo, token string) *Client {
	return &Client{Base: "https://api.github.com", Repo: repo, Token: token, HTTP: &http.Client{}}
}

// Scrub removes the token from a text.
func (c *Client) Scrub(s string) string {
	if c.Token == "" {
		return s
	}
	return strings.ReplaceAll(s, c.Token, "[hidden]")
}

func (c *Client) do(method, path, accept string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.Base+path, rd)
	if err != nil {
		return 0, nil, errors.New(c.Scrub(err.Error()))
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, errors.New(c.Scrub(err.Error()))
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, b, nil
}

func (c *Client) fail(what string, status int, b []byte) error {
	s := string(b)
	if len(s) > 300 {
		s = s[:300]
	}
	return fmt.Errorf("GitHub answered %d for %s: %s", status, what, c.Scrub(s))
}

func escapePath(p string) string { return (&url.URL{Path: p}).EscapedPath() }

// Get reads one path from main. For a folder, names holds the entries.
func (c *Client) Get(path string) (exists, isDir bool, names []string, content string, err error) {
	status, b, err := c.do("GET", "/repos/"+c.Repo+"/contents/"+escapePath(path)+"?ref=main", "", nil)
	if err != nil {
		return false, false, nil, "", err
	}
	if status == http.StatusNotFound {
		return false, false, nil, "", nil
	}
	if status != http.StatusOK {
		return false, false, nil, "", c.fail(path, status, b)
	}
	var list []struct{ Name string }
	if json.Unmarshal(b, &list) == nil {
		for _, e := range list {
			names = append(names, e.Name)
		}
		return true, true, names, "", nil
	}
	var f struct{ Content, Encoding string }
	if err := json.Unmarshal(b, &f); err != nil {
		return false, false, nil, "", err
	}
	text := f.Content
	if f.Encoding == "base64" {
		raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
		if err != nil {
			return false, false, nil, "", err
		}
		text = string(raw)
	}
	return true, false, nil, text, nil
}

// Text reads one file from main.
func (c *Client) Text(path string) (string, error) {
	ok, dir, _, txt, err := c.Get(path)
	if err != nil {
		return "", err
	}
	if !ok || dir {
		return "", fmt.Errorf("main of %s has no file %s", c.Repo, path)
	}
	return txt, nil
}

// IsScratch says whether the marker file is on main.
func (c *Client) IsScratch() error {
	ok, dir, _, _, err := c.Get(Marker)
	if err != nil {
		return err
	}
	if !ok || dir {
		return ErrNotScratch
	}
	return nil
}

// OpenPRs lists the numbers of the open pull requests.
func (c *Client) OpenPRs() ([]int, error) {
	var all []int
	for page := 1; page < 20; page++ {
		status, b, err := c.do("GET", fmt.Sprintf("/repos/%s/pulls?state=open&per_page=100&page=%d", c.Repo, page), "", nil)
		if err != nil {
			return nil, err
		}
		if status != 200 {
			return nil, c.fail("the open pull requests", status, b)
		}
		var l []struct {
			Number int `json:"number"`
		}
		if err := json.Unmarshal(b, &l); err != nil {
			return nil, err
		}
		for _, p := range l {
			all = append(all, p.Number)
		}
		if len(l) < 100 {
			break
		}
	}
	return all, nil
}

// Branches lists the branch names.
func (c *Client) Branches() ([]string, error) {
	var all []string
	for page := 1; page < 20; page++ {
		status, b, err := c.do("GET", fmt.Sprintf("/repos/%s/branches?per_page=100&page=%d", c.Repo, page), "", nil)
		if err != nil {
			return nil, err
		}
		if status != 200 {
			return nil, c.fail("the branches", status, b)
		}
		var l []struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(b, &l); err != nil {
			return nil, err
		}
		for _, x := range l {
			all = append(all, x.Name)
		}
		if len(l) < 100 {
			break
		}
	}
	sort.Strings(all)
	return all, nil
}

// Reset puts the scratch repo in its starting state: no open pull requests, no
// branch but main, and main is one fresh commit holding a README and the
// marker. It refuses, and changes nothing, when the marker is not on main.
func (c *Client) Reset(readme string) error {
	if err := c.IsScratch(); err != nil {
		return err
	}
	prs, err := c.OpenPRs()
	if err != nil {
		return err
	}
	for _, n := range prs {
		status, b, err := c.do("PATCH", fmt.Sprintf("/repos/%s/pulls/%d", c.Repo, n), "", map[string]string{"state": "closed"})
		if err != nil {
			return err
		}
		if status != 200 {
			return c.fail(fmt.Sprintf("closing pull request %d", n), status, b)
		}
	}
	branches, err := c.Branches()
	if err != nil {
		return err
	}
	for _, br := range branches {
		if br == "main" {
			continue
		}
		status, b, err := c.do("DELETE", "/repos/"+c.Repo+"/git/refs/heads/"+escapePath(br), "", nil)
		if err != nil {
			return err
		}
		if status != 204 && status != 422 && status != 404 {
			return c.fail("deleting branch "+br, status, b)
		}
	}
	// One fresh commit with no parent, then main is moved to it by force.
	status, b, err := c.do("POST", "/repos/"+c.Repo+"/git/trees", "", map[string]any{"tree": []map[string]string{
		{"path": "README.md", "mode": "100644", "type": "blob", "content": readme},
		{"path": Marker, "mode": "100644", "type": "blob", "content": "This repo is the scratch repo of the Sharko install suite. The suite wipes it on every run.\n"},
	}})
	if err != nil {
		return err
	}
	if status != 201 {
		return c.fail("making the tree", status, b)
	}
	var tree struct {
		Sha string `json:"sha"`
	}
	if err := json.Unmarshal(b, &tree); err != nil || tree.Sha == "" {
		return errors.New("GitHub made the tree but did not say its id")
	}
	status, b, err = c.do("POST", "/repos/"+c.Repo+"/git/commits", "", map[string]any{
		"message": "Reset the scratch repo for the install suite", "tree": tree.Sha, "parents": []string{}})
	if err != nil {
		return err
	}
	if status != 201 {
		return c.fail("making the commit", status, b)
	}
	var commit struct {
		Sha string `json:"sha"`
	}
	if err := json.Unmarshal(b, &commit); err != nil || commit.Sha == "" {
		return errors.New("GitHub made the commit but did not say its id")
	}
	status, b, err = c.do("PATCH", "/repos/"+c.Repo+"/git/refs/heads/main", "", map[string]any{"sha": commit.Sha, "force": true})
	if err != nil {
		return err
	}
	if status != 200 {
		return c.fail("moving main to the new commit", status, b)
	}
	return nil
}
