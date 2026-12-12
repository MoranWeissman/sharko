//go:build e2e && install

package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVariantTable(t *testing.T) {
	codes := map[string]string{}
	for name, v := range variants {
		if v.Name != name || v.Code == "" || v.ArgoNS == "" || v.Why == "" {
			t.Errorf("variant %q is incomplete: %+v", name, v)
		}
		if other, dup := codes[v.Code]; dup {
			t.Errorf("variants %s and %s share the cluster-name code %q", name, other, v.Code)
		}
		codes[v.Code] = name
	}
	for _, want := range []string{"default", "gitops-ns", "argocd-oldest", "github"} {
		if _, ok := variants[want]; !ok {
			t.Errorf("the variant %s is missing", want)
		}
	}
	d := variants["default"]
	if d.ArgoNS != defaultArgoNS || d.Oldest || d.GitHub || d.GitopsNS || d.GitWaitExtra != 0 || d.Code != "def" {
		t.Errorf("the default variant must be today's path, got %+v", d)
	}
	if variants["gitops-ns"].ArgoNS == defaultArgoNS {
		t.Error("gitops-ns must not use the default namespace")
	}
	if variants["github"].GitWaitExtra == 0 {
		t.Error("the github variant carries the longer Git waits, with the reason in variants.go")
	}
}

func TestOldestComesFromTheTestedRangeFile(t *testing.T) {
	root := repoRoot(t)
	got, err := oldestTestedArgoCD(root)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, "ui", "src", "generated", "argocd-tested-range.json"))
	if !strings.Contains(string(b), `"`+got+`"`) || !strings.HasPrefix(got, "v3.") {
		t.Fatalf("oldest is %q, not a version from the file", got)
	}
	// A file with no versions is an error, not a silent fallback.
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "ui", "src", "generated"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "ui", "src", "generated", "argocd-tested-range.json"), []byte(`{"tested_versions": []}`), 0o644)
	if _, err := oldestTestedArgoCD(dir); err == nil {
		t.Fatal("an empty tested_versions must be an error")
	}
}

func TestChartLookupTakesTheNewestChartInTheMinorLine(t *testing.T) {
	chart := "argo/" + "argo-cd"
	rows := []helmChartRow{
		{Name: chart, Version: "9.1.0", AppVersion: "v3.4.1"},
		{Name: chart, Version: "9.0.5", AppVersion: "v3.3.9"},
		{Name: chart, Version: "9.0.4", AppVersion: "v3.3.8"},
		{Name: chart, Version: "9.0.3", AppVersion: "v3.2.13"},
	}
	// The first tested version (v3.3.14) has no chart; the line v3.3 has one: v3.3.9.
	c, app, err := newestChartInMinor(rows, chart, "v3.3.14")
	if err != nil || c != "9.0.5" || app != "3.3.9" {
		t.Fatalf("got chart %q app %q %v, want chart 9.0.5 app 3.3.9", c, app, err)
	}
	_, _, err = newestChartInMinor(rows, chart, "v3.9.1")
	if err == nil || err.Error() != "no argo-cd chart installs an ArgoCD in the v3.9 line; the tested range file and the Helm repo disagree" {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestMinorCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{{"3.3.14", "3.3", 0}, {"3.2.9", "3.3", -1}, {"3.6.0", "3.5", 1}, {"4.0.0", "3.9", 1}}
	for _, c := range cases {
		if got := cmpMinor(c.a, c.b); got != c.want {
			t.Errorf("cmpMinor(%s,%s)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestHelmJSONDropsWarnings(t *testing.T) {
	in := "WARNING: Kubernetes configuration file is group-readable.\n[{\"name\":\"a\"}]\n"
	if got := helmJSON(in); !strings.HasPrefix(got, "[{") {
		t.Fatalf("got %q", got)
	}
}

// The version check compares whole numbers: 3.3.1 is not 3.3.10.
func TestSameVersionComparesWholeNumbers(t *testing.T) {
	cases := []struct {
		got, want string
		ok        bool
	}{
		{"v3.3.10", "v3.3.1", false},
		{"3.3.1", "3.3.10", false},
		{"v3.3.1", "3.3.1", true},
		{"v3.3.9+abc1234", "v3.3.9", true},
		{"v3.3.9-rc1", "v3.3.9", true},
		{"v3.3.9", "v3.4.9", false},
		{"v3.3.9", "v3.3", true},
		{"v3.3", "v3.3.9", false},
		{"", "v3.3.9", false},
		{"v3.3.9", "", false},
	}
	for _, c := range cases {
		if got := sameVersion(c.got, c.want); got != c.ok {
			t.Errorf("sameVersion(%q, %q) = %v, want %v", c.got, c.want, got, c.ok)
		}
	}
}
