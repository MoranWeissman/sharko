package orchestrator

import (
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// LO-14: the per-cluster hint block must be nested YAML. A quoted dotted key
// ("ingress.host": x) is ONE key with a dot in its name to Helm, so a hint
// written that way did nothing once a person uncommented it.
func TestHintBlock_UncommentedIsNestedYAML(t *testing.T) {
	leaves := []string{"ingress.host", "ingress.tls.secretName", "region", "resources.requests.cpu"}
	var uncommented []string
	for _, l := range renderPlaceholderLines(leaves) {
		uncommented = append(uncommented, l)
	}
	var got map[string]interface{}
	if err := yaml.Unmarshal([]byte(strings.Join(uncommented, "\n")), &got); err != nil {
		t.Fatalf("hint block is not YAML once uncommented: %v\n%s", err, strings.Join(uncommented, "\n"))
	}
	want := map[string]interface{}{
		"ingress": map[string]interface{}{
			"host": hintPlaceholder,
			"tls":  map[string]interface{}{"secretName": hintPlaceholder},
		},
		"region":    hintPlaceholder,
		"resources": map[string]interface{}{"requests": map[string]interface{}{"cpu": hintPlaceholder}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("uncommented hint block = %#v, want nested %#v", got, want)
	}
	if _, flat := got["ingress.host"]; flat {
		t.Error("a key with a dot in its name is the bug this test pins")
	}
}

// The reader must understand the nested block AND the flat block that files
// already in Git hold, both giving the same dotted paths.
func TestExtractClusterTemplateLeaves_NestedAndOlderFlat(t *testing.T) {
	want := []string{"ingress.host", "ingress.tls.secretName", "region"}
	nested := "image: x\n\n# --- per-cluster overrides template ---\n# Copy these into values/clusters/<cluster>/a.yaml for any cluster that needs an override.\n" +
		"#   ingress:\n#     host: <set per cluster>\n#     tls:\n#       secretName: <set per cluster>\n#   region: <set per cluster>\n"
	flat := "image: x\n\n# --- per-cluster overrides template ---\n# Copy under the addon's stanza in configuration/addons-clusters-values/<cluster>.yaml.\n# a:\n" +
		"#   \"ingress.host\": <set per cluster>\n#   \"ingress.tls.secretName\": <set per cluster>\n#   region: <set per cluster>\n"
	for name, in := range map[string]string{"nested": nested, "older flat": flat} {
		if got := ExtractClusterTemplateLeaves([]byte(in), "a"); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
}

// The preview of a per-cluster file keeps showing Sharko's own nested hint lines.
func TestSharkoCommentAllowed_NestedHints(t *testing.T) {
	const path = "values/clusters/prod-eu/cert-manager.yaml"
	for _, line := range []string{
		"# ingress:",
		"#   host: <set per cluster>",
		"#     cpu: <set per cluster>",
		"#   clusterName: prod-eu",
		`# "ingress.host": <set per cluster>`,
	} {
		if !sharkoCommentAllowed(path, line) {
			t.Errorf("line %q should be allowed as Sharko's own hint", line)
		}
	}
	for _, line := range []string{"#   clusterName: other-cluster", "#   host: secret-value"} {
		if sharkoCommentAllowed(path, line) {
			t.Errorf("line %q must not be allowed", line)
		}
	}
}
