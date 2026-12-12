package serverrender

// ingress_metrics_test.go - /metrics has no login, and an Ingress for path "/"
// sends it to the internet. ingress.blockMetrics (default false) makes
// ingress-nginx answer 404 for it. Both renders are pinned.

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type ingressDoc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
}

func renderIngress(t *testing.T, extra ...string) *ingressDoc {
	t.Helper()
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Fatalf("helm is not on PATH: %v", err)
	}
	root := repoRoot(t)
	args := append([]string{"template", "sharko", filepath.Join(root, "charts", "sharko"), "--set", "ingress.enabled=true"}, extra...)
	cmd := exec.Command(helm, args...)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helm template failed: %v\n%s", err, stderr.String())
	}
	dec := yaml.NewDecoder(bytes.NewReader(out))
	for {
		var d ingressDoc
		if dec.Decode(&d) != nil {
			break
		}
		if d.Kind == "Ingress" {
			return &d
		}
	}
	t.Fatal("no Ingress in the render")
	return nil
}

const snippetKey = "nginx.ingress.kubernetes.io/server-snippet"

func TestIngress_DefaultAddsNoMetricsBlock(t *testing.T) {
	d := renderIngress(t)
	if len(d.Metadata.Annotations) != 0 {
		t.Fatalf("the default Ingress must carry no annotations (an existing install must not change), got %v", d.Metadata.Annotations)
	}
}

func TestIngress_BlockMetricsRefusesMetricsAndKeepsYourSnippet(t *testing.T) {
	d := renderIngress(t, "--set", "ingress.blockMetrics=true")
	got := d.Metadata.Annotations[snippetKey]
	if !strings.Contains(got, "location = /metrics") || !strings.Contains(got, "return 404;") {
		t.Fatalf("server-snippet = %q, want a location = /metrics block that returns 404", got)
	}

	d = renderIngress(t, "--set", "ingress.blockMetrics=true",
		"--set", `ingress.annotations.nginx\.ingress\.kubernetes\.io/server-snippet=proxy_set_header X-A b;`)
	got = d.Metadata.Annotations[snippetKey]
	if !strings.Contains(got, "proxy_set_header X-A b;") || !strings.Contains(got, "location = /metrics") {
		t.Fatalf("a snippet you set must be kept, and ours added after it: %q", got)
	}
}
