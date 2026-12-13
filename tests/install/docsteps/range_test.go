package docsteps

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// The docs promise "Sharko is tested with ArgoCD vX.Y to vA.B". The weekly
// ArgoCD matrix job keeps ui/src/generated/argocd-tested-range.json current,
// and the System page shows that file. This test makes the two agree, so when
// the bot moves the range, it fails until the docs move too. It needs no
// cluster and runs in a plain `go test ./...`.

type testedRange struct {
	Min      string   `json:"tested_min"`
	Max      string   `json:"tested_max"`
	Versions []string `json:"tested_versions"`
}

func repoFile(t *testing.T, rel ...string) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..", "..")
	b, err := os.ReadFile(filepath.Join(append([]string{root}, rel...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func loadRange(t *testing.T) testedRange {
	t.Helper()
	var r testedRange
	if err := json.Unmarshal([]byte(repoFile(t, "ui", "src", "generated", "argocd-tested-range.json")), &r); err != nil {
		t.Fatal(err)
	}
	if r.Min == "" || r.Max == "" || len(r.Versions) == 0 {
		t.Fatalf("ui/src/generated/argocd-tested-range.json is missing tested_min, tested_max or tested_versions: %+v", r)
	}
	return r
}

var (
	rangeSentenceRe = regexp.MustCompile(`Sharko is tested with \*\*ArgoCD (v\d+\.\d+) to (v\d+\.\d+)\*\*`)
	manifestVerRe   = regexp.MustCompile(`/argoproj/argo-cd/(v\d+\.\d+\.\d+)/manifests/`)
)

// minor turns "v3.5.3" or "v3.5" into [3 5].
func minor(t *testing.T, v string) [2]int {
	t.Helper()
	p := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(p) < 2 {
		t.Fatalf("%q is not a version like v3.5", v)
	}
	a, err1 := strconv.Atoi(p[0])
	b, err2 := strconv.Atoi(p[1])
	if err1 != nil || err2 != nil {
		t.Fatalf("%q is not a version like v3.5", v)
	}
	return [2]int{a, b}
}

func TestDocsRangeMatchesTheTestedRangeFile(t *testing.T) {
	r := loadRange(t)
	page := repoFile(t, "docs", "site", "operator", "install-argocd.md")
	m := rangeSentenceRe.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("docs/site/operator/install-argocd.md no longer holds the sentence \"Sharko is tested with **ArgoCD vX.Y to vA.B**\". The install suite compares it with ui/src/generated/argocd-tested-range.json. Change the test and the page together.")
	}
	if m[1] != r.Min || m[2] != r.Max {
		t.Errorf("docs/site/operator/install-argocd.md says the tested range is ArgoCD %s to %s, but ui/src/generated/argocd-tested-range.json says %s to %s. The weekly ArgoCD matrix job moved the file: move the docs too (the pinned version in the commands, the sentence, and any other page that names the range).", m[1], m[2], r.Min, r.Max)
	}
	if !strings.HasPrefix(r.Versions[0], r.Min+".") || !strings.HasPrefix(r.Versions[len(r.Versions)-1], r.Max+".") {
		t.Errorf("tested_versions %v does not start in tested_min %s and end in tested_max %s", r.Versions, r.Min, r.Max)
	}
}

func TestDocsPinnedArgoCDIsInsideTheTestedRange(t *testing.T) {
	r := loadRange(t)
	page := repoFile(t, "docs", "site", "operator", "install-argocd.md")
	m := manifestVerRe.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("docs/site/operator/install-argocd.md has no ArgoCD manifest address with a version")
	}
	v, lo, hi := minor(t, m[1]), minor(t, r.Min), minor(t, r.Max)
	if v[0] < lo[0] || (v[0] == lo[0] && v[1] < lo[1]) || v[0] > hi[0] || (v[0] == hi[0] && v[1] > hi[1]) {
		t.Errorf("the docs install ArgoCD %s, which is outside the tested range %s to %s", m[1], r.Min, r.Max)
	}
	found := false
	for _, tv := range r.Versions {
		if tv == m[1] {
			found = true
		}
	}
	if !found {
		t.Errorf("the docs install ArgoCD %s, which is not one of the tested versions %v", m[1], r.Versions)
	}
}
