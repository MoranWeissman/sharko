package website

// A small reader for the page's HTML. It keeps the line number of every tag
// and every piece of text, so a failing test can say "line 214" and not just
// "somewhere". It uses the tokenizer from golang.org/x/net/html (already in
// go.mod) and nothing else.

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// node is one element, or one piece of text (tag == "").
type node struct {
	tag    string
	attrs  map[string]string
	line   int
	text   string
	parent *node
	kids   []*node
}

// page is one HTML file, read and parsed.
type page struct {
	rel  string // path from the repo root, for messages
	raw  string
	root *node
}

var voidTags = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
	"input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true,
}

// repoRoot finds the folder with go.mod, starting from this test file.
func repoRoot(t testing.TB) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot find where this test file is on disk")
	}
	dir := filepath.Dir(file)
	for i := 0; i < 8; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("cannot find go.mod above tests/website")
	return ""
}

func readFile(t testing.TB, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("%s: cannot read it: %v", rel, err)
	}
	return string(b)
}

// the pages the site publishes
var pageFiles = []string{"website/public/index.html", "website/public/404.html"}

func loadPage(t testing.TB, rel string) *page {
	t.Helper()
	return parsePage(rel, readFile(t, rel))
}

func parsePage(rel, raw string) *page {
	root := &node{tag: "#root", attrs: map[string]string{}, line: 1}
	cur := root
	z := html.NewTokenizer(strings.NewReader(raw))
	line := 1
	for {
		tt := z.Next()
		tok := z.Raw()
		startLine := line
		line += strings.Count(string(tok), "\n")
		if tt == html.ErrorToken {
			break
		}
		switch tt {
		case html.TextToken:
			txt := string(z.Text())
			if strings.TrimSpace(txt) == "" {
				continue
			}
			// the line of the first non-blank character, not of the blank before it
			lead := string(tok)
			lead = lead[:len(lead)-len(strings.TrimLeft(lead, " \t\r\n"))]
			n := &node{text: txt, line: startLine + strings.Count(lead, "\n"), parent: cur}
			cur.kids = append(cur.kids, n)
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			n := &node{tag: string(name), attrs: map[string]string{}, line: startLine, parent: cur}
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				n.attrs[string(k)] = string(v)
			}
			cur.kids = append(cur.kids, n)
			if tt == html.StartTagToken && !voidTags[n.tag] {
				cur = n
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			for p := cur; p != nil && p != root; p = p.parent {
				if p.tag == string(name) {
					cur = p.parent
					break
				}
			}
		}
	}
	return &page{rel: rel, raw: raw, root: root}
}

func (n *node) walk(f func(*node)) {
	f(n)
	for _, k := range n.kids {
		k.walk(f)
	}
}

func (n *node) find(tag string) *node {
	var found *node
	n.walk(func(x *node) {
		if found == nil && x.tag == tag {
			found = x
		}
	})
	return found
}

// ancestor says whether n or something above it matches.
func (n *node) within(match func(*node) bool) bool {
	for p := n; p != nil; p = p.parent {
		if p.tag != "" && match(p) {
			return true
		}
	}
	return false
}

// textOf is all the text inside n, joined.
func (n *node) textOf() string {
	var b strings.Builder
	n.walk(func(x *node) {
		if x.tag == "" {
			b.WriteString(x.text)
		}
	})
	return b.String()
}

var spaceRe = regexp.MustCompile(`\s+`)

// norm makes text comparable: runs of white space become one space, a
// non-breaking space is a space, and a non-breaking hyphen is a hyphen (the
// page uses them to stop a line breaking inside "add-ons").
func norm(s string) string {
	s = strings.NewReplacer("‑", "-", " ", " ").Replace(s)
	return strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
}
