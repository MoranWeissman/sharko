package docsteps

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Docs is every marked block found under docs/site, checked against the
// manifest. Load it once, at the start of a run.
type Docs struct {
	Manifest []Entry
	blocks   map[string]Block
}

// Load reads every page under root (docs/site), finds every marker and checks
// all of it against the manifest, without running anything. It returns every
// problem it finds, not just the first.
func Load(root string, manifest []Entry) (*Docs, []Problem) {
	d := &Docs{Manifest: manifest, blocks: map[string]Block{}}
	var probs []Problem
	var pages []string
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.HasSuffix(p, ".md") {
			pages = append(pages, p)
		}
		return nil
	})
	if err != nil {
		return d, []Problem{{Page: ".", Msg: "cannot read the docs folder: " + err.Error()}}
	}
	sort.Strings(pages)
	for _, p := range pages {
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		b, err := os.ReadFile(p) // #nosec G304 -- p comes from walking the docs folder the caller named; test harness only
		if err != nil {
			probs = append(probs, Problem{Page: rel, Msg: "cannot read the page: " + err.Error()})
			continue
		}
		blocks, ps := Extract(rel, string(b))
		probs = append(probs, ps...)
		for _, bl := range blocks {
			if first, dup := d.blocks[bl.ID]; dup {
				probs = append(probs, Problem{Page: rel, Line: bl.Line, ID: bl.ID,
					Msg: fmt.Sprintf("this id is also used on docs/site/%s line %d. Every id must be unique across all pages", first.Page, first.Line)})
				continue
			}
			d.blocks[bl.ID] = bl
		}
	}
	known := map[string]Entry{}
	for _, e := range manifest {
		known[e.ID] = e
	}
	var ids []string
	for id := range d.blocks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		bl := d.blocks[id]
		e, ok := known[id]
		if !ok {
			probs = append(probs, Problem{Page: bl.Page, Line: bl.Line, ID: id,
				Msg: "this marker is not in the suite's list (tests/install/docsteps/manifest.go). A marked block that nothing runs is false comfort: add it to the list with what the suite does with it, or remove the marker"})
			continue
		}
		if e.Page != bl.Page {
			probs = append(probs, Problem{Page: bl.Page, Line: bl.Line, ID: id,
				Msg: "the suite expects this block on docs/site/" + e.Page + ", not here"})
		}
	}
	for _, e := range manifest {
		bl, ok := d.blocks[e.ID]
		if !ok {
			probs = append(probs, Problem{Page: e.Page, ID: e.ID,
				Msg: "the page has no block marked `" + e.ID + "` any more. Someone deleted the marker or the block. The suite uses it for: " + e.Why})
			continue
		}
		probs = append(probs, d.checkEntry(e, bl)...)
	}
	return d, probs
}

// DummyValues returns a value for every key the manifest uses, so a block can
// be bound without a run.
func DummyValues(manifest []Entry) map[string]string {
	v := map[string]string{"port": "40123"}
	add := func(s string) {
		for _, m := range keyRe.FindAllStringSubmatch(s, -1) {
			v[m[1]] = "v-" + m[1]
		}
	}
	for _, e := range manifest {
		for _, p := range e.Picks {
			for _, s := range p.Subs {
				v[s.Key] = "v-" + s.Key
			}
			for _, f := range p.Flags {
				v[f.Key] = "v-" + f.Key
			}
			for _, a := range p.Adds {
				for _, x := range a.Args {
					add(x)
				}
			}
		}
	}
	return v
}

func (d *Docs) entry(id string) (Entry, bool) {
	for _, e := range d.Manifest {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

func (d *Docs) checkEntry(e Entry, bl Block) []Problem {
	var probs []Problem
	fail := func(line int, msg string) {
		probs = append(probs, Problem{Page: bl.Page, Line: line, ID: e.ID, Msg: msg})
	}
	if e.Text {
		if strings.TrimSpace(bl.Body) == "" {
			fail(bl.BodyLine, "the block is empty")
		}
		return probs
	}
	cmds, err := ParseShell(bl.Body)
	if err != nil {
		line := bl.BodyLine
		if se, ok := err.(*ShellError); ok {
			line = bl.BodyLine + se.Line - 1
		}
		fail(line, err.Error())
		return probs
	}
	if len(cmds) == 0 {
		fail(bl.BodyLine, "the block holds no command")
		return probs
	}
	for _, c := range cmds {
		if err := checkCommand(c); err != nil {
			fail(bl.BodyLine+c.Line-1, err.Error())
		}
	}
	if len(probs) > 0 {
		return probs
	}
	vals := DummyValues(d.Manifest)
	for _, p := range e.Picks {
		b, err := d.bindPick(e, bl, cmds, p, vals)
		if err != nil {
			fail(bl.BodyLine, pickName(p)+err.Error())
			continue
		}
		if p.SameAs != nil {
			other, err := d.Bind(p.SameAs.ID, p.SameAs.Pick, vals)
			if err != nil {
				fail(bl.BodyLine, err.Error())
				continue
			}
			want := append(append([]string{}, other.Words...), p.SameAs.Plus...)
			if strings.Join(want, "\x00") != strings.Join(b.Words, "\x00") {
				fail(b.Line, fmt.Sprintf("this command and the one in docs/site/%s (verify: %s, line %d) must be the same, but they are not.\n  this page:  %s\n  other page: %s",
					other.Page, other.ID, other.Line, b.Text(), strings.Join(want, " ")))
			}
		}
	}
	return probs
}

func pickName(p Pick) string {
	if p.Name == "" {
		return ""
	}
	return "(command " + p.Name + ") "
}

func (d *Docs) bindPick(e Entry, bl Block, cmds []Command, p Pick, vals map[string]string) (Bound, error) {
	var hit []Command
	for _, c := range cmds {
		if matches(c, p.Match) {
			hit = append(hit, c)
		}
	}
	switch len(hit) {
	case 1:
	case 0:
		return Bound{}, fmt.Errorf("none of the %d command(s) in the block holds %q. The docs changed, or the suite looks for the wrong words", len(cmds), p.Match)
	default:
		return Bound{}, fmt.Errorf("%d commands in the block hold %q. The suite needs exactly one. Use more words to tell them apart", len(hit), p.Match)
	}
	return bind(hit[0], bl, e.ID, p, vals)
}

func matches(c Command, match []string) bool {
	text := c.Text()
	for _, m := range match {
		if strings.HasPrefix(m, "^") {
			if text != m[1:] {
				return false
			}
		} else if !strings.Contains(text, m) {
			return false
		}
	}
	return true
}

// Bind returns the picked command of a block with the run's values in it.
// pick is the name of the Pick ("" when the entry has one).
func (d *Docs) Bind(id, pick string, vals map[string]string) (Bound, error) {
	e, ok := d.entry(id)
	if !ok {
		return Bound{}, fmt.Errorf("the suite asked for `%s`, which is not in docsteps/manifest.go", id)
	}
	bl, ok := d.blocks[id]
	if !ok {
		return Bound{}, fmt.Errorf("docs/site/%s has no block marked `%s`", e.Page, id)
	}
	for _, p := range e.Picks {
		if p.Name != pick {
			continue
		}
		cmds, err := ParseShell(bl.Body)
		if err != nil {
			return Bound{}, fmt.Errorf("docs/site/%s (verify: %s): %v", bl.Page, id, err)
		}
		b, err := d.bindPick(e, bl, cmds, p, vals)
		if err != nil {
			return Bound{}, fmt.Errorf("docs/site/%s:%d (verify: %s): %v", bl.Page, bl.Line, id, err)
		}
		return b, nil
	}
	return Bound{}, fmt.Errorf("the suite asked for command %q of `%s`, which the manifest does not list", pick, id)
}

// Text returns the body of a block (a yaml file, for example).
func (d *Docs) Text(id string) (string, error) {
	bl, ok := d.blocks[id]
	if !ok {
		return "", fmt.Errorf("no block marked `%s`", id)
	}
	return bl.Body + "\n", nil
}

// Source says where a block is, for messages.
func (d *Docs) Source(id string) string {
	bl, ok := d.blocks[id]
	if !ok {
		return "(verify: " + id + ")"
	}
	return fmt.Sprintf("from docs/site/%s:%d (verify: %s)", bl.Page, bl.BodyLine, id)
}

var argoVersionRe = regexp.MustCompile(`/argoproj/argo-cd/(v\d+\.\d+\.\d+)/manifests/`)

// ArgoCDVersion reads the ArgoCD version from the manifest install URL.
func (d *Docs) ArgoCDVersion() (string, error) {
	bl, ok := d.blocks["argocd-manifest"]
	if !ok {
		return "", fmt.Errorf("no block marked `argocd-manifest`")
	}
	m := argoVersionRe.FindStringSubmatch(bl.Body)
	if m == nil {
		return "", fmt.Errorf("docs/site/%s (verify: argocd-manifest): no ArgoCD version found in the install URL", bl.Page)
	}
	return m[1], nil
}

// ArgoCDChartVersion reads the chart version of the docs' ArgoCD Helm install
// (the word after --version in the `helm install` line of verify: argocd-helm).
func (d *Docs) ArgoCDChartVersion() (string, error) {
	bl, ok := d.blocks["argocd-helm"]
	if !ok {
		return "", fmt.Errorf("no block marked `argocd-helm`")
	}
	cmds, err := ParseShell(bl.Body)
	if err != nil {
		return "", err
	}
	for _, c := range cmds {
		if !strings.Contains(c.Text(), "helm install") {
			continue
		}
		for i, w := range c.Words {
			if w == "--version" && i+1 < len(c.Words) {
				return c.Words[i+1], nil
			}
		}
	}
	return "", fmt.Errorf("docs/site/%s (verify: argocd-helm): the helm install line has no --version", bl.Page)
}

// CheckTokenBlock checks the token commands name the account the patch makes.
func (d *Docs) CheckTokenBlock() error {
	patch, err := d.Text("argocd-account-patch")
	if err != nil {
		return err
	}
	m := regexp.MustCompile(`accounts\.([a-z0-9-]+):`).FindStringSubmatch(patch)
	if m == nil {
		return fmt.Errorf("%s: the account patch names no account", d.Source("argocd-account-patch"))
	}
	tok, err := d.Text("argocd-token-cli")
	if err != nil {
		return err
	}
	if !strings.Contains(tok, "--account "+m[1]) {
		return fmt.Errorf("%s: the token commands do not name the account %q that the patch makes", d.Source("argocd-token-cli"), m[1])
	}
	return nil
}
