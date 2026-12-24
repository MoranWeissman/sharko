// Package website holds the tests that keep the public page (website/public)
// honest. Every sentence on it must be a claim with a source, every number
// must be a claim, the quick start must be the docs' own commands, and the
// page must make no third-party requests.
//
// Every failure message names the file, the claim id or block id, and the
// line, in plain words, so whoever broke it can fix it without reading Go.
package website

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/tests/install/docsteps"
	"gopkg.in/yaml.v3"
)

const (
	indexPage   = "website/public/index.html"
	claimsFile  = "website/claims.yaml"
	chartFile   = "charts/sharko/Chart.yaml"
	quickPage   = "getting-started/installation.md" // under docs/site
	publicDir   = "website/public"
	quickIDList = "install-sharko, admin-password, sharko-port-forward"
)

// the three docs blocks the page must show, in this order
var quickStartIDs = []string{"install-sharko", "admin-password", "sharko-port-forward"}

// ---------------------------------------------------------------- quick start

func TestQuickStartBlocksEqualTheDocs(t *testing.T) {
	docsRel := "docs/site/" + quickPage
	blocks, probs := docsteps.Extract(quickPage, readFile(t, docsRel))
	for _, p := range probs {
		t.Errorf("%s", p.Error())
	}
	byID := map[string]docsteps.Block{}
	for _, b := range blocks {
		byID[b.ID] = b
	}
	pg := loadPage(t, indexPage)
	onPage := map[string]bool{}
	pg.root.walk(func(n *node) {
		id, ok := n.attrs["data-verify"]
		if n.tag != "pre" || !ok {
			return
		}
		onPage[id] = true
		b, found := byID[id]
		if !found {
			t.Errorf("%s, line %d: the quick start block %q is not in %s. The page may only show commands that the docs mark with <!-- verify: %s -->. Fix the id, or mark the block in the docs.",
				pg.rel, n.line, id, docsRel, id)
			return
		}
		shown := strings.TrimSuffix(n.textOf(), "\n")
		if shown != b.Body {
			t.Errorf("%s, line %d: the quick start block %q is not the same as the docs block %s, line %d (verify: %s).\n  page says: %q\n  docs say:  %q\n  First difference: %s\n  Copy the docs block into the page again, character for character.",
				pg.rel, n.line, id, docsRel, b.Line, id, shown, b.Body, firstDifference(shown, b.Body))
		}
	})
	for _, id := range quickStartIDs {
		if !onPage[id] {
			t.Errorf("%s: the quick start has no <pre data-verify=%q> block. The page must show all of: %s.", indexPage, id, quickIDList)
		}
	}
}

func firstDifference(a, b string) string {
	ra, rb := []rune(a), []rune(b)
	for i := 0; i < len(ra) && i < len(rb); i++ {
		if ra[i] != rb[i] {
			return fmt.Sprintf("character %d, the page has %q and the docs have %q", i+1, string(ra[i]), string(rb[i]))
		}
	}
	if len(ra) < len(rb) {
		return fmt.Sprintf("the page stops after %d characters, the docs go on with %q", len(ra), string(rb[len(ra):]))
	}
	return fmt.Sprintf("the docs stop after %d characters, the page goes on with %q", len(rb), string(ra[len(rb):]))
}

// --------------------------------------------------------------------- claims

type claim struct {
	ID        string `yaml:"id"`
	Text      string `yaml:"text"`
	Source    string `yaml:"source"`
	CheckedAt string `yaml:"checked_at"`
}

func loadClaims(t testing.TB) []claim {
	t.Helper()
	dec := yaml.NewDecoder(strings.NewReader(readFile(t, claimsFile)))
	dec.KnownFields(true)
	var cs []claim
	if err := dec.Decode(&cs); err != nil {
		t.Fatalf("%s: cannot read it as a list of entries with id, text, source and checked_at: %v", claimsFile, err)
	}
	return cs
}

// lineOfText finds the line where "needle" first shows up in raw (0 if not).
func lineOfText(raw, needle string) int {
	i := strings.Index(raw, needle)
	if i < 0 {
		return 0
	}
	return 1 + strings.Count(raw[:i], "\n")
}

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

func TestClaimsFileIsWellFormed(t *testing.T) {
	raw := readFile(t, claimsFile)
	seen := map[string]bool{}
	for _, c := range loadClaims(t) {
		line := lineOfText(raw, "id: "+c.ID)
		where := fmt.Sprintf("%s, claim %q, line %d", claimsFile, c.ID, line)
		switch {
		case c.ID == "":
			t.Errorf("%s: an entry has no id.", claimsFile)
			continue
		case seen[c.ID]:
			t.Errorf("%s: the id is used by two entries. Every id must be unique.", where)
		case strings.TrimSpace(c.Text) == "":
			t.Errorf("%s: the entry has no text.", where)
		case strings.TrimSpace(c.Source) == "":
			t.Errorf("%s: the entry has no source. Say which file in this repo the sentence comes from.", where)
		case !shaRe.MatchString(c.CheckedAt):
			t.Errorf("%s: checked_at must be the full 40-letter commit of origin/main the sentence was checked against, not %q.", where, c.CheckedAt)
		}
		seen[c.ID] = true
		if msg := checkSource(t, c.Source); msg != "" {
			t.Errorf("%s: source %q: %s", where, c.Source, msg)
		}
	}
}

var sourceRe = regexp.MustCompile(`^([^#:]+)(?::(\d+))?(?:#(.+))?$`)

// checkSource says what is wrong with a source, or "" when it is fine. A
// source is a path in the repo, optionally followed by :line or #heading.
func checkSource(t testing.TB, src string) string {
	m := sourceRe.FindStringSubmatch(src)
	if m == nil {
		return "write it as path, path:line or path#Heading"
	}
	rel := m[1]
	if path.IsAbs(rel) || strings.Contains(rel, "..") {
		return "it must be a path inside this repo, with no .."
	}
	b, err := os.ReadFile(filepath.Join(repoRoot(t), filepath.FromSlash(rel)))
	if err != nil {
		return "this file does not exist in the repo. Point to a file that does, or fix the name."
	}
	lines := strings.Split(string(b), "\n")
	if m[2] != "" {
		var n int
		fmt.Sscanf(m[2], "%d", &n)
		if n < 1 || n > len(lines) {
			return fmt.Sprintf("the file has %d lines, so line %d is not there", len(lines), n)
		}
	}
	if m[3] != "" {
		want := strings.ToLower(strings.TrimSpace(m[3]))
		for _, l := range lines {
			if strings.HasPrefix(l, "#") && strings.ToLower(strings.TrimSpace(strings.TrimLeft(l, "# "))) == want {
				return ""
			}
		}
		return fmt.Sprintf("the file has no heading called %q", m[3])
	}
	return ""
}

// claimUses is every element with data-claim, on every page.
type claimUse struct {
	page *page
	n    *node
	id   string
}

func claimUses(t testing.TB) []claimUse {
	var uses []claimUse
	for _, f := range pageFiles {
		pg := loadPage(t, f)
		pg.root.walk(func(n *node) {
			if id, ok := n.attrs["data-claim"]; ok {
				uses = append(uses, claimUse{pg, n, id})
			}
		})
	}
	return uses
}

func TestEveryClaimOnThePageHasAnEntryAndTheTextMatches(t *testing.T) {
	entries := map[string]claim{}
	for _, c := range loadClaims(t) {
		entries[c.ID] = c
	}
	for _, u := range claimUses(t) {
		c, ok := entries[u.id]
		if !ok {
			t.Errorf("%s, line %d: the sentence marked data-claim=%q has no entry in %s. Add an entry with its text and where it comes from, or take the mark off.",
				u.page.rel, u.n.line, u.id, claimsFile)
			continue
		}
		if got, want := norm(u.n.textOf()), norm(c.Text); got != want {
			t.Errorf("%s, line %d: the sentence marked data-claim=%q is not the text in %s.\n  page says:   %q\n  claims say:  %q\n  Make them the same. If the sentence changed, check it against its source again (%s) and update checked_at.",
				u.page.rel, u.n.line, u.id, claimsFile, got, want, c.Source)
		}
	}
}

func TestEveryClaimEntryIsUsedOnThePage(t *testing.T) {
	used := map[string]bool{}
	for _, u := range claimUses(t) {
		used[u.id] = true
	}
	raw := readFile(t, claimsFile)
	for _, c := range loadClaims(t) {
		if !used[c.ID] {
			t.Errorf("%s, claim %q, line %d: no sentence on the page has data-claim=%q. Remove the entry, or mark the sentence that uses it.",
				claimsFile, c.ID, lineOfText(raw, "id: "+c.ID), c.ID)
		}
	}
}

// ------------------------------------------------------------------- numbers

// numberFindings returns every digit in text a reader can see, outside code,
// pre and data-claim elements. It is used on real pages and, in the tests
// below, on small made-up ones.
func numberFindings(pg *page) []string {
	var out []string
	digit := regexp.MustCompile(`\d`)
	inSafe := func(n *node) bool {
		return n.within(func(x *node) bool {
			_, claimed := x.attrs["data-claim"]
			return claimed || x.tag == "code" || x.tag == "pre"
		})
	}
	hidden := func(n *node) bool {
		return n.within(func(x *node) bool { return x.tag == "script" || x.tag == "style" })
	}
	pg.root.walk(func(n *node) {
		if n.tag == "" {
			if !hidden(n.parent) && !inSafe(n.parent) && digit.MatchString(n.text) {
				out = append(out, fmt.Sprintf("%s, line %d: the text %q has a number in it. A number must sit inside a sentence marked data-claim (with its entry and source in %s), or inside <code>.",
					pg.rel, n.line, norm(n.text), claimsFile))
			}
			return
		}
		if n.tag == "script" || n.tag == "style" || inSafe(n) {
			return
		}
		for _, a := range []string{"alt", "aria-label", "title"} {
			if v := n.attrs[a]; digit.MatchString(v) {
				out = append(out, fmt.Sprintf("%s, line %d: the %s text %q has a number in it. Spell it out in words, or leave the number out.", pg.rel, n.line, a, v))
			}
		}
		if n.tag == "meta" {
			switch n.attrs["name"] + n.attrs["property"] {
			case "description", "og:title", "og:description", "og:image:alt", "twitter:title", "twitter:description":
				if digit.MatchString(n.attrs["content"]) {
					out = append(out, fmt.Sprintf("%s, line %d: the %s text %q has a number in it. Spell it out in words, or leave the number out.",
						pg.rel, n.line, n.attrs["name"]+n.attrs["property"], n.attrs["content"]))
				}
			}
		}
	})
	return out
}

func TestNoMadeUpNumbers(t *testing.T) {
	for _, f := range pageFiles {
		for _, msg := range numberFindings(loadPage(t, f)) {
			t.Error(msg)
		}
	}
}

// ------------------------------------------------------------ banned phrases

// bannedPhrases are words that sound like proof we do not have (no users, no
// ratings), then the owner's rule for plain English. All are matched without
// regard to capital letters.
var bannedPhrases = []string{
	// claims about users and praise we cannot back up
	"trusted by", "used by", "customers", "testimonial", "loved by", "enterprise-grade", "blazing",
	// the owner rule: plain words for people, not marketing
	"seamless", "leverage", "empower", "robust", "streamline", "unlock", "effortless", "single pane of glass",
	// not true, or not proven (see the facts list "Do NOT say")
	"production-ready", "production-grade", "battle-tested", "zero downtime", "zero-downtime",
	"secure by default", "security audited", "no lock-in", "highly available by", "scales out",
	"multi-tenant", "cncf sandbox", "cncf project", "works with flux", "any gitops tool",
	// S6 fixes: false or confusing sentences that must not come back
	"never as plain text",                                                    // the first admin password is kept in plain text until it is changed
	"labels and connections", "argocd's cluster labels", "argocd connection", // one name: ArgoCD's record of each cluster
	"(first-run setup", // the first-run step is a sentence of its own, not a bracket after "only two things"
	// S6 text fixes: idioms and wording that was not plain
	"keep up", "sits on top of", "walked by hand", "both helm charts", "is refused", "tested only with fakes", // plain words only
}

var starRatingRe = regexp.MustCompile(`[★☆⭐]|\bstars?\b|\bstar rating|\b\d(\.\d)?\s*(/|out of)\s*5\b|\brated\b`)

// pageText is everything a person reads or a screen reader says, with the
// line each piece starts on: text, alt/aria-label/title, and the head's
// title and descriptions.
type textPiece struct {
	text string
	line int
}

func pageTexts(pg *page) []textPiece {
	var out []textPiece
	pg.root.walk(func(n *node) {
		if n.tag == "" {
			if p := n.parent; p != nil && (p.tag == "script" || p.tag == "style") {
				return
			}
			out = append(out, textPiece{norm(n.text), n.line})
			return
		}
		for _, a := range []string{"alt", "aria-label", "title"} {
			if v := n.attrs[a]; v != "" {
				out = append(out, textPiece{norm(v), n.line})
			}
		}
		if n.tag == "meta" && n.attrs["content"] != "" {
			switch n.attrs["name"] + n.attrs["property"] {
			case "description", "og:title", "og:description", "og:image:alt", "twitter:title", "twitter:description":
				out = append(out, textPiece{norm(n.attrs["content"]), n.line})
			}
		}
	})
	return out
}

// bannedFindings checks the pieces both one by one and joined, because a
// phrase can be split by a tag ("used <b>by</b>").
func bannedFindings(rel string, pieces []textPiece) []string {
	var out []string
	var joined strings.Builder
	var starts []int
	var lines []int
	for _, p := range pieces {
		starts = append(starts, joined.Len())
		lines = append(lines, p.line)
		joined.WriteString(strings.ToLower(p.text))
		joined.WriteString(" ")
	}
	all := joined.String()
	lineAt := func(off int) int {
		i := sort.SearchInts(starts, off+1) - 1
		if i < 0 {
			i = 0
		}
		return lines[i]
	}
	for _, ph := range bannedPhrases {
		for off, from := 0, 0; ; from = off + len(ph) {
			i := strings.Index(all[from:], ph)
			if i < 0 {
				break
			}
			off = from + i
			out = append(out, fmt.Sprintf("%s, line %d: the page says %q. That phrase is not allowed: it sounds like proof we do not have, or it is not plain English. Say what is true in everyday words.", rel, lineAt(off), ph))
		}
	}
	for _, m := range starRatingRe.FindAllStringIndex(all, -1) {
		out = append(out, fmt.Sprintf("%s, line %d: the page says %q. Star ratings and star counts are not allowed.", rel, lineAt(m[0]), all[m[0]:m[1]]))
	}
	return out
}

func TestNoBannedPhrases(t *testing.T) {
	for _, f := range pageFiles {
		pg := loadPage(t, f)
		for _, msg := range bannedFindings(f, pageTexts(pg)) {
			t.Error(msg)
		}
	}
	// the scripts put words on the page too (button names, panel text)
	jsFiles, _ := filepath.Glob(filepath.Join(repoRoot(t), "website", "public", "js", "*.js"))
	for _, jf := range jsFiles {
		rel, _ := filepath.Rel(repoRoot(t), jf)
		rel = filepath.ToSlash(rel)
		raw := readFile(t, rel)
		var pieces []textPiece
		for i, l := range strings.Split(raw, "\n") {
			pieces = append(pieces, textPiece{l, i + 1})
		}
		for _, msg := range bannedFindings(rel, pieces) {
			t.Error(msg)
		}
	}
}

func TestNoDraftMarkersLeft(t *testing.T) {
	for _, f := range pageFiles {
		raw := readFile(t, f)
		if i := strings.Index(raw, "DRAFT"); i >= 0 {
			t.Errorf("%s, line %d: a DRAFT marker is still on the page. Write the final sentence and take the marker out.", f, lineOfText(raw, "DRAFT"))
		}
	}
}

// ------------------------------------------------------------------- version

var versionRe = regexp.MustCompile(`\d+\.\d+\.\d+`)

func chartAppVersion(t testing.TB) string {
	t.Helper()
	var c struct {
		AppVersion string `yaml:"appVersion"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, chartFile)), &c); err != nil || c.AppVersion == "" {
		t.Fatalf("%s: cannot read appVersion from it (%v)", chartFile, err)
	}
	return c.AppVersion
}

func TestPageVersionIsTheChartAppVersion(t *testing.T) {
	want := chartAppVersion(t)
	pg := loadPage(t, indexPage)
	found := false
	for _, p := range pageTexts(pg) {
		for _, loc := range versionRe.FindAllStringIndex(p.text, -1) {
			v := p.text[loc[0]:loc[1]]
			// An IP address such as 127.0.0.1 (the demo command) is four
			// numbers, not a version: skip a match that is part of one.
			if loc[1]+1 < len(p.text) && p.text[loc[1]] == '.' && p.text[loc[1]+1] >= '0' && p.text[loc[1]+1] <= '9' {
				continue
			}
			if v != want {
				t.Errorf("%s, line %d: the page names version %s, but appVersion in %s is %s. Update the page and check every sentence that depends on the release (the tested-on and limits lines), or take the old version out.",
					pg.rel, p.line, v, chartFile, want)
			} else {
				found = true
			}
		}
	}
	// the hero tag must show the version, in the form v4.2.1
	hero := false
	pg.root.walk(func(n *node) {
		if n.attrs["data-claim"] == "hero-version" && norm(n.textOf()) == "v"+want {
			hero = true
		}
	})
	if !hero {
		t.Errorf("%s: the hero tag (data-claim=\"hero-version\") must read %q, the appVersion in %s.", pg.rel, "v"+want, chartFile)
	}
	if !found {
		t.Errorf("%s: the page does not show the version %s anywhere.", pg.rel, want)
	}
}

// --------------------------------------------------------------------- links

// allowedHosts are the only other sites the page may link to.
// Docs links use docs.sharko.dev. The old sharko.readthedocs.io address redirects
// there, but the page must not link to it, so it is not on this list.
var allowedHosts = map[string]bool{
	"github.com":               true,
	"docs.sharko.dev":          true,
	"sharko.dev":               true, // the page's own address (canonical link, og:url, og:image)
	"youtube.com":              true,
	"www.youtube.com":          true,
	"youtube-nocookie.com":     true,
	"www.youtube-nocookie.com": true,
	"artifacthub.io":           true,
	"www.linkedin.com":         true, // the footer credit links to the maintainer's profile
}

// loadsOnOpen says whether the browser fetches this element's file as soon as
// the page opens. Those files must be local. A link the reader clicks only
// needs an allowed host.
func loadsOnOpen(n *node) bool {
	switch n.tag {
	case "script", "img", "source", "image", "iframe":
		return true
	case "link":
		for _, r := range strings.Fields(strings.ToLower(n.attrs["rel"])) {
			switch r {
			case "stylesheet", "icon", "preload", "modulepreload", "apple-touch-icon", "manifest", "prefetch":
				return true
			}
		}
	}
	return false
}

func TestLinksAreLocalAndExist_OrOnTheAllowList(t *testing.T) {
	root := repoRoot(t)
	for _, f := range pageFiles {
		pg := loadPage(t, f)
		ids := map[string]bool{}
		pg.root.walk(func(n *node) {
			if id := n.attrs["id"]; id != "" {
				ids[id] = true
			}
		})
		pg.root.walk(func(n *node) {
			if n.tag == "" {
				return
			}
			for _, a := range []string{"href", "src", "data-src"} {
				v, ok := n.attrs[a]
				if !ok || v == "" {
					continue
				}
				if n.tag == "meta" { // not for meta: handled below
					continue
				}
				checkOneLink(t, root, pg, n, a, v, ids)
			}
			if n.tag == "meta" {
				switch n.attrs["property"] {
				case "og:url", "og:image":
					checkOneLink(t, root, pg, n, "content", n.attrs["content"], ids)
				}
			}
		})
	}
}

func checkOneLink(t testing.TB, root string, pg *page, n *node, attr, v string, ids map[string]bool) {
	t.Helper()
	where := fmt.Sprintf("%s, line %d: the %s of <%s>, %q,", pg.rel, n.line, attr, n.tag, v)
	if strings.HasPrefix(v, "#") {
		if v != "#" && !ids[v[1:]] {
			t.Errorf("%s points at a place on this page that is not there. Fix the link or add the id.", where)
		}
		return
	}
	u, err := url.Parse(v)
	if err != nil {
		t.Errorf("%s is not a valid address.", where)
		return
	}
	if u.Scheme == "mailto" || u.Scheme == "tel" {
		t.Errorf("%s is not allowed: the page shows no email address or phone number.", where)
		return
	}
	if u.Scheme != "" || u.Host != "" {
		if u.Scheme != "https" {
			t.Errorf("%s must start with https://. Plain http and other kinds of address are not allowed.", where)
			return
		}
		if !allowedHosts[strings.ToLower(u.Hostname())] {
			t.Errorf("%s goes to %s, which is not on the short list of sites the page may use (%s). Remove it, or add the host to the list in tests/website/website_test.go with the reason.",
				where, u.Hostname(), hostList())
			return
		}
		if loadsOnOpen(n) {
			t.Errorf("%s would load from another site when the page opens. The page makes no requests to other sites: put the file under %s and use a local path.", where, publicDir)
		}
		return
	}
	// a local file
	p := u.Path
	var file string
	if strings.HasPrefix(p, "/") {
		file = filepath.Join(root, publicDir, filepath.FromSlash(p))
	} else {
		file = filepath.Join(root, filepath.Dir(filepath.FromSlash(pg.rel)), filepath.FromSlash(p))
	}
	if p == "" {
		return
	}
	st, err := os.Stat(file)
	if err != nil {
		t.Errorf("%s points at a file that is not there (looked for %s). Fix the name or add the file.", where, strings.TrimPrefix(file, root+string(filepath.Separator)))
		return
	}
	if st.IsDir() {
		if _, err := os.Stat(filepath.Join(file, "index.html")); err != nil {
			t.Errorf("%s points at a folder with no index.html in it.", where)
		}
	}
}

func hostList() string {
	var hs []string
	for h := range allowedHosts {
		hs = append(hs, h)
	}
	sort.Strings(hs)
	return strings.Join(hs, ", ")
}

// ----------------------------------------------------------------------- CSP

func TestContentSecurityPolicyBlocksInlineScripts(t *testing.T) {
	for _, f := range pageFiles {
		pg := loadPage(t, f)
		var csp string
		var cspLine int
		pg.root.walk(func(n *node) {
			if n.tag == "meta" && strings.EqualFold(n.attrs["http-equiv"], "content-security-policy") {
				csp, cspLine = n.attrs["content"], n.line
			}
		})
		if csp == "" {
			t.Errorf("%s: the page has no <meta http-equiv=\"Content-Security-Policy\"> in its head. Without it the browser will run any script that gets onto the page.", f)
			continue
		}
		dirs := map[string]string{}
		for _, d := range strings.Split(csp, ";") {
			d = strings.TrimSpace(d)
			if d == "" {
				continue
			}
			name, val, _ := strings.Cut(d, " ")
			dirs[strings.ToLower(name)] = val
		}
		script, has := dirs["script-src"]
		if !has {
			script, has = dirs["default-src"]
		}
		if !has {
			t.Errorf("%s, line %d: the Content-Security-Policy has no script-src (and no default-src). Add script-src 'self'.", f, cspLine)
			continue
		}
		for _, bad := range []string{"'unsafe-inline'", "'unsafe-eval'", "*", "data:", "http:"} {
			for _, w := range strings.Fields(script) {
				if w == bad {
					t.Errorf("%s, line %d: the Content-Security-Policy lets scripts use %s. Scripts may only come from 'self'.", f, cspLine, bad)
				}
			}
		}
		if !strings.Contains(" "+script+" ", " 'self' ") && script != "'none'" {
			t.Errorf("%s, line %d: script-src is %q. It must be 'self'.", f, cspLine, script)
		}
		// the policy blocks these anyway, so they could only be mistakes
		pg.root.walk(func(n *node) {
			if n.tag == "script" && n.attrs["src"] == "" {
				for _, k := range n.kids {
					if strings.TrimSpace(k.text) != "" {
						t.Errorf("%s, line %d: an inline <script> with code in it. The policy blocks it. Move the code to a file under %s/js.", f, n.line, publicDir)
					}
				}
			}
			for a := range n.attrs {
				if strings.HasPrefix(a, "on") && len(a) > 2 && a != "one" {
					t.Errorf("%s, line %d: the event attribute %q on <%s>. The policy blocks it. Add the listener in a script file.", f, n.line, a, n.tag)
				}
			}
		})
	}
}

// -------------------------------------------------- the checks themselves

// The tests below feed the checkers small made-up pages, so a change that
// quietly turns a check off shows up here and not only by luck.

func TestNumberCheckSeesAStrayNumber(t *testing.T) {
	cases := []struct {
		name, html string
		want       int
	}{
		{"plain text", `<body><p>Over 99% of clusters.</p></body>`, 1},
		{"in a claim", `<body><p data-claim="a">Over 99% of clusters.</p></body>`, 0},
		{"in code", `<body><p>Open <code>localhost:8080</code>.</p></body>`, 0},
		{"in pre", `<body><pre>kubectl 8080:80</pre></body>`, 0},
		{"in alt text", `<body><img alt="a 3 step picture" src="x"></body>`, 1},
		{"in a script", `<body><script>var x = 1;</script></body>`, 0},
		{"inside a claim, deep", `<body><p data-claim="a">Add <b>3</b> things</p></body>`, 0},
	}
	for _, c := range cases {
		if got := len(numberFindings(parsePage("test.html", c.html))); got != c.want {
			t.Errorf("number check, case %q: found %d, want %d", c.name, got, c.want)
		}
	}
}

func TestBannedPhraseCheckSeesBadPhrases(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"Trusted by teams", true},
		{"a tool used <b>by</b> teams", true},
		{"Seamless upgrades", true},
		{"A Single Pane Of Glass", true},
		{"rated 4.5/5", true},
		{"five stars", true},
		{"Sharko opens a pull request.", false},
	}
	for _, c := range cases {
		pg := parsePage("test.html", "<body><p>"+c.text+"</p></body>")
		if got := len(bannedFindings("test.html", pageTexts(pg))) > 0; got != c.want {
			t.Errorf("banned phrase check, %q: found=%v, want %v", c.text, got, c.want)
		}
	}
}

func TestSourceCheckSeesBadSources(t *testing.T) {
	cases := []struct {
		src     string
		wantMsg bool
	}{
		{"README.md:8", false},
		{"README.md#Features", false},
		{"README.md", false},
		{"no/such/file.md", true},
		{"README.md:99999999", true},
		{"README.md#No such heading anywhere", true},
		{"../outside.md", true},
	}
	for _, c := range cases {
		if got := checkSource(t, c.src) != ""; got != c.wantMsg {
			t.Errorf("source check, %q: problem=%v, want %v", c.src, got, c.wantMsg)
		}
	}
}
