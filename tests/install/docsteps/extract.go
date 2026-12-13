// Package docsteps reads the commands a user types out of marked blocks in
// the docs pages, so the install suite runs the docs and not a copy of them.
//
// It has no build tag on purpose: its unit tests and TestDocsBlocksReady run in
// a plain `go test ./...`, on every pull request, without kind.
//
// A block is marked with one HTML comment on its own line, right before the
// code fence, at the same indent as the fence:
//
//	<!-- verify: install-sharko -->
//	```bash
//	helm install ...
//	```
//
// MkDocs drops the comment, so readers see nothing.
package docsteps

import (
	"fmt"
	"regexp"
	"strings"
)

// Block is one marked code block.
type Block struct {
	ID       string // the marker id
	Page     string // page path under docs/site, for example operator/install-argocd.md
	Line     int    // page line of the marker
	BodyLine int    // page line of the first line inside the fence
	Lang     string // what follows the opening fence (bash, yaml, ...)
	Body     string // the lines inside the fence, with the fence's indent removed
}

// Problem is something wrong with the docs or the suite's list of blocks. It
// names the page, the line and the id, in plain words.
type Problem struct {
	Page string
	Line int
	ID   string
	Msg  string
}

func (p Problem) Error() string {
	var b strings.Builder
	b.WriteString("docs/site/" + p.Page)
	if p.Line > 0 {
		fmt.Fprintf(&b, ", line %d", p.Line)
	}
	if p.ID != "" {
		fmt.Fprintf(&b, " (verify: %s)", p.ID)
	}
	b.WriteString(": " + p.Msg)
	return b.String()
}

var (
	idRe       = regexp.MustCompile(`^[a-z0-9-]+$`)
	markerRe   = regexp.MustCompile(`^(\s*)<!--\s*verify:\s*(\S*?)\s*-->\s*$`)
	loosePart  = "<!-- verify:"
	fenceRe    = regexp.MustCompile("^(\\s*)(`{3,}|~{3,})\\s*([A-Za-z0-9_+-]*)")
	closeFence = regexp.MustCompile("^\\s*(`{3,}|~{3,})\\s*$")
)

// Extract finds every marked block in one page. A marker inside some other
// code fence (a page that explains how to mark a block) is not a marker.
func Extract(page, text string) ([]Block, []Problem) {
	lines := strings.Split(text, "\n")
	var blocks []Block
	var probs []Problem
	seen := map[string]int{}
	add := func(line int, id, msg string) {
		probs = append(probs, Problem{Page: page, Line: line, ID: id, Msg: msg})
	}
	// skipFence moves past an ordinary code fence that starts at line i (0-based)
	// and returns the index of its closing line (or len(lines) when never closed).
	skipFence := func(i int, fenceChars string) int {
		for j := i + 1; j < len(lines); j++ {
			if m := closeFence.FindStringSubmatch(lines[j]); m != nil &&
				m[1][0] == fenceChars[0] && len(m[1]) >= len(fenceChars) {
				return j
			}
		}
		return len(lines)
	}
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if m := fenceRe.FindStringSubmatch(l); m != nil {
			// An ordinary fence: skip it whole.
			i = skipFence(i, m[2])
			continue
		}
		if !strings.Contains(l, loosePart) {
			continue
		}
		m := markerRe.FindStringSubmatch(l)
		if m == nil {
			add(i+1, "", "this line looks like a verify marker but is not one. A marker is a comment on its own line: <!-- verify: some-id -->")
			continue
		}
		indent, id := m[1], m[2]
		if !idRe.MatchString(id) {
			add(i+1, id, "the marker id must be lowercase letters, digits and dashes only")
			continue
		}
		if first, dup := seen[id]; dup {
			add(i+1, id, fmt.Sprintf("this id is already used on line %d of the same page. Every id must be unique", first))
			continue
		}
		seen[id] = i + 1
		if i+1 >= len(lines) {
			add(i+1, id, "the marker is the last line of the page, with no code block after it")
			continue
		}
		fm := fenceRe.FindStringSubmatch(lines[i+1])
		if fm == nil {
			add(i+1, id, "the marker is not followed straight away by a code fence. Put the marker on the line right before the opening fence")
			continue
		}
		if fm[1] != indent {
			add(i+1, id, "the marker and the opening fence must have the same indent")
			continue
		}
		end := skipFence(i+1, fm[2])
		if end >= len(lines) {
			add(i+2, id, "the code fence is never closed")
			i = len(lines)
			continue
		}
		var body []string
		for _, bl := range lines[i+2 : end] {
			body = append(body, strings.TrimPrefix(bl, indent))
		}
		blocks = append(blocks, Block{ID: id, Page: page, Line: i + 1, BodyLine: i + 3, Lang: fm[3],
			Body: strings.Join(body, "\n")})
		i = end
	}
	return blocks, probs
}
