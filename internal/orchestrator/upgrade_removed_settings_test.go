package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/config"
	"github.com/MoranWeissman/sharko/internal/models"
	"gopkg.in/yaml.v3"
)

// These tests cover launch readiness walk R2, D2 and D4:
//
//   - D2: cert-manager added at v1.20.5, then upgraded to 1.21.3 for all
//     clusters. Chart 1.21 no longer has three settings that the generated
//     values/global/cert-manager.yaml still set; its values.schema.json
//     refuses them, Helm refused the file, ArgoCD stopped at a
//     ComparisonError and the CLI said "done" with no warning.
//   - D4: upgrade-addon to a version lower than the catalog's just did it,
//     while the UI asks for a typed DOWNGRADE.
//
// The fake "demo" chart has three versions:
//
//	1.0.0  has metrics.targetPort, metrics.path, podmonitor.path, legacy.*
//	2.0.0  has none of those (like cert-manager 1.21), no schema
//	3.0.0  same values as 2.0.0, plus a values.schema.json that refuses
//	       any setting it does not know (like cert-manager 1.21)

const demoRepo = "https://charts.example.test/demo"

const demoValues100 = `# Default values for demo.
logLevel: info

metrics:
  enabled: false
  # The port the metrics endpoint listens on.
  # +docs:type=string,integer
  targetPort: http-metrics

  # The path to scrape for metrics.
  path: /metrics

  interval: 60s

podmonitor:
  enabled: false
  # The path to scrape.
  path: /metrics

# Old settings, gone in 2.0.0.
legacy:
  mode: old
  level: 1
`

const demoValues200 = `# Default values for demo.
logLevel: info

metrics:
  enabled: false

  interval: 60s

podmonitor:
  enabled: false
`

const demoSchema300 = `{
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "logLevel": {"type": "string"},
    "metrics": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "enabled": {"type": "boolean"},
        "interval": {"type": "string"}
      }
    },
    "podmonitor": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "enabled": {"type": "boolean"}
      }
    }
  }
}`

// seedDemoV4Repo builds a v4 repo with demo in the catalog at 1.0.0, a
// Sharko-generated global values file made from chart 1.0.0, and demo
// switched on on spoke-1.
func seedDemoV4Repo(t *testing.T, git *mockGitProvider) (*Orchestrator, string) {
	t.Helper()
	git.files[EnginePinPath] = []byte("apiVersion: argoproj.io/v1alpha1\nkind: Application\n")
	git.files[V4ManagedClustersPath] = []byte("clusters:\n  - name: spoke-1\n")
	git.files[config.AddonCatalogPath] = mustSaveCatalog(t, config.AddonCatalogSpec{
		Addons: map[string]config.AddonCatalogEntry{
			"demo": {RepoURL: demoRepo, Chart: "demo", Version: "1.0.0", Namespace: "demo"},
		},
	})
	gPath, err := v4GlobalValuesPath("demo")
	if err != nil {
		t.Fatal(err)
	}
	git.files[gPath] = GenerateGlobalValuesFileV4("demo", "demo", "1.0.0", demoRepo, []byte(demoValues100), false, false)
	seedClusterAddonsEntry(t, git, "spoke-1", "demo", models.ClusterAddonsAddon{Enabled: true})

	orch := New(nil, nil, newMockArgocd(), git, defaultGitOps(), defaultPaths(), nil)
	orch.SetChartVersionCheck(func(_ context.Context, _, _, version string) (string, bool, bool, error) {
		switch version {
		case "0.9.0", "1.0.0", "2.0.0", "3.0.0":
			return version, true, true, nil
		}
		return "", false, true, nil
	})
	orch.SetChartDefaultsFetcher(func(_ context.Context, _, _, version string) ([]byte, error) {
		if version == "1.0.0" || version == "0.9.0" {
			return []byte(demoValues100), nil
		}
		return []byte(demoValues200), nil
	})
	orch.SetChartSchemaFetcher(func(_ context.Context, _, _, version string) ([]byte, bool, error) {
		if version == "3.0.0" {
			return []byte(demoSchema300), true, nil
		}
		return nil, false, nil
	})
	return orch, gPath
}

func decodeValues(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := yaml.Unmarshal(data, &m); err != nil {
		t.Fatalf("the values file does not parse: %v\n%s", err, data)
	}
	return m
}

func hasSetting(m map[string]interface{}, path string) bool {
	parts := strings.Split(path, ".")
	cur := m
	for i, p := range parts {
		v, ok := cur[p]
		if !ok {
			return false
		}
		if i == len(parts)-1 {
			return true
		}
		next, ok := v.(map[string]interface{})
		if !ok {
			return false
		}
		cur = next
	}
	return false
}

// D2, the main case: nobody changed the file. Every setting chart 2.0.0 no
// longer has is removed, with the chart's comment above it, and the pull
// request says which ones.
func TestUpgradeAddon_V4_AllClusters_RemovesSettingsTheNewChartNoLongerHas(t *testing.T) {
	git := newMockGitProvider()
	orch, gPath := seedDemoV4Repo(t, git)
	before := string(git.files[gPath])

	result, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "2.0.0"})
	if err != nil {
		t.Fatalf("UpgradeAddon: %v", err)
	}
	after := git.files[gPath]
	m := decodeValues(t, after)
	for _, gone := range []string{"metrics.targetPort", "metrics.path", "podmonitor.path", "legacy"} {
		if hasSetting(m, gone) {
			t.Errorf("%s is not in chart 2.0.0 and nobody changed it; it must be removed:\n%s", gone, after)
		}
	}
	for _, stays := range []string{"logLevel", "metrics.enabled", "metrics.interval", "podmonitor.enabled"} {
		if !hasSetting(m, stays) {
			t.Errorf("%s is still in chart 2.0.0; it must stay:\n%s", stays, after)
		}
	}
	for _, comment := range []string{"# The port the metrics endpoint listens on.", "# +docs:type=string,integer", "# The path to scrape", "# Old settings, gone in 2.0.0."} {
		if strings.Contains(string(after), comment) {
			t.Errorf("the chart's comment for a removed setting is still there: %q\n%s", comment, after)
		}
	}
	if strings.Contains(string(after), "\n\n\n") {
		t.Errorf("removing settings left a double gap:\n%s", after)
	}
	if !strings.Contains(string(after), "# Generated by Sharko from demo@2.0.0 on ") {
		t.Errorf("the header must name the new chart version:\n%s", after)
	}
	if string(after) == before {
		t.Fatal("the values file did not change")
	}
	if len(result.Warnings) != 0 {
		t.Errorf("nothing a person changed was touched, so no warning is due: %q", result.Warnings)
	}
	if len(git.prs) != 1 {
		t.Fatalf("want one pull request, got %d", len(git.prs))
	}
	wantNote := "Sharko removed these settings from values/global/demo.yaml because the demo chart 2.0.0 no longer has them and nobody had changed them: legacy, metrics.path, metrics.targetPort, podmonitor.path."
	if !strings.Contains(git.prs[0].Description, wantNote) {
		t.Errorf("the pull request body must list the removed settings.\nwant: %s\nbody:\n%s", wantNote, git.prs[0].Description)
	}
}

// D2: a setting a person changed is never removed without asking. It stays,
// the answer carries a warning naming it (the CLI prints it as "Warning:"),
// and the pull request lists it.
func TestUpgradeAddon_V4_AllClusters_KeepsAndNamesRemovedSettingsAPersonChanged(t *testing.T) {
	git := newMockGitProvider()
	orch, gPath := seedDemoV4Repo(t, git)
	edited := strings.Replace(string(git.files[gPath]), "targetPort: http-metrics", "targetPort: 9402", 1)
	edited = strings.Replace(edited, "  level: 1", "  level: 2", 1)
	if !strings.Contains(edited, "targetPort: 9402") || !strings.Contains(edited, "  level: 2") {
		t.Fatalf("fixture: the hand edits did not apply:\n%s", edited)
	}
	git.files[gPath] = []byte(edited)

	result, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "2.0.0"})
	if err != nil {
		t.Fatalf("UpgradeAddon: %v", err)
	}
	m := decodeValues(t, git.files[gPath])
	for _, stays := range []string{"metrics.targetPort", "legacy.level"} {
		if !hasSetting(m, stays) {
			t.Errorf("%s was changed by a person; it must stay:\n%s", stays, git.files[gPath])
		}
	}
	for _, gone := range []string{"metrics.path", "podmonitor.path", "legacy.mode"} {
		if hasSetting(m, gone) {
			t.Errorf("%s was never changed; it must go:\n%s", gone, git.files[gPath])
		}
	}
	want := ValuesRemovedSettingsKeptWarning("values/global/demo.yaml", "demo", "2.0.0", []string{"legacy.level", "metrics.targetPort"}, true)
	if want != "The demo chart 2.0.0 no longer has these settings, but values/global/demo.yaml still sets them: legacy.level, metrics.targetPort. Sharko did not remove them because someone changed them. Helm may refuse the file or ignore them; remove or move them in that file." {
		t.Errorf("the warning sentence changed: %s", want)
	}
	found := false
	for _, w := range result.Warnings {
		if w == want {
			found = true
		}
	}
	if !found {
		t.Errorf("warnings = %q, want one to be exactly %q", result.Warnings, want)
	}
	if !strings.Contains(git.prs[0].Description, want) {
		t.Errorf("the pull request body must list the kept settings:\n%s", git.prs[0].Description)
	}
}

// D2: chart 3.0.0 has a values.schema.json that refuses settings it does not
// know. A file Sharko cleaned up passes it and the upgrade goes ahead.
func TestUpgradeAddon_V4_AllClusters_CleanedFilePassesTheNewChartSchema(t *testing.T) {
	git := newMockGitProvider()
	orch, _ := seedDemoV4Repo(t, git)
	if _, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "3.0.0"}); err != nil {
		t.Fatalf("UpgradeAddon: %v", err)
	}
	if len(git.prs) != 1 {
		t.Fatalf("want one pull request, got %d", len(git.prs))
	}
}

// D2: a setting a person changed that chart 3.0.0 does not have makes its
// schema refuse the file. The upgrade stops before any pull request (dry run
// too) and names the setting and the file.
func TestUpgradeAddon_V4_AllClusters_SchemaRefusal_OpensNoPullRequest(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		git := newMockGitProvider()
		orch, gPath := seedDemoV4Repo(t, git)
		git.files[gPath] = []byte(strings.Replace(string(git.files[gPath]), "targetPort: http-metrics", "targetPort: 9402", 1))
		before := string(git.files[gPath])
		catalogBefore := string(git.files[config.AddonCatalogPath])

		_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "3.0.0", DryRun: dryRun})
		if !errors.Is(err, ErrUpgradeValuesRefusedBySchema) {
			t.Fatalf("dryRun=%v: want ErrUpgradeValuesRefusedBySchema, got %v", dryRun, err)
		}
		msg := err.Error()
		for _, part := range []string{"The demo chart 3.0.0 does not accept values/global/demo.yaml, so Sharko did not open a pull request.", "metrics", "targetPort", "ComparisonError"} {
			if !strings.Contains(msg, part) {
				t.Errorf("dryRun=%v: the message must contain %q: %s", dryRun, part, msg)
			}
		}
		if len(git.prs) != 0 {
			t.Errorf("dryRun=%v: no pull request may open, got %d", dryRun, len(git.prs))
		}
		if string(git.files[gPath]) != before || string(git.files[config.AddonCatalogPath]) != catalogBefore {
			t.Errorf("dryRun=%v: nothing may be written", dryRun)
		}
	}
}

// A schema Sharko cannot read (here: it points at a file on the internet,
// which Sharko never downloads) is never a reason to refuse. The upgrade
// goes on and says the file was not checked.
func TestUpgradeAddon_V4_AllClusters_UnreadableSchema_WarnsAndGoesOn(t *testing.T) {
	git := newMockGitProvider()
	orch, _ := seedDemoV4Repo(t, git)
	orch.SetChartSchemaFetcher(func(context.Context, string, string, string) ([]byte, bool, error) {
		return []byte(`{"$ref": "https://example.test/other.json"}`), true, nil
	})
	result, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "3.0.0"})
	if err != nil {
		t.Fatalf("UpgradeAddon: %v", err)
	}
	want := ValuesSchemaNotCheckedWarning("demo", "3.0.0", "values/global/demo.yaml")
	found := false
	for _, w := range result.Warnings {
		if w == want {
			found = true
		}
	}
	if !found {
		t.Errorf("warnings = %q, want %q", result.Warnings, want)
	}
}

// A file a person wrote (no Sharko header) is never changed, but the
// settings the new chart no longer has are named.
func TestUpgradeAddon_V4_AllClusters_HandWrittenFile_NamesRemovedSettings(t *testing.T) {
	git := newMockGitProvider()
	orch, gPath := seedDemoV4Repo(t, git)
	hand := "metrics:\n  targetPort: http-metrics\n  enabled: true\n"
	git.files[gPath] = []byte(hand)

	result, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "2.0.0"})
	if err != nil {
		t.Fatalf("UpgradeAddon: %v", err)
	}
	if got := string(git.files[gPath]); got != hand {
		t.Errorf("a file a person wrote must not change:\n%s", got)
	}
	want := ValuesRemovedSettingsKeptWarning(gPath, "demo", "2.0.0", []string{"metrics.targetPort"}, false)
	found := false
	for _, w := range result.Warnings {
		if w == want {
			found = true
		}
	}
	if !found {
		t.Errorf("warnings = %q, want %q", result.Warnings, want)
	}
}

// D4: an all-clusters upgrade to a version lower than the catalog's needs
// the downgrade confirmation. Without it nothing is written; a dry run only
// warns; with it the pull request opens and is titled a downgrade.
func TestUpgradeAddon_V4_AllClusters_DowngradeNeedsConfirmation(t *testing.T) {
	git := newMockGitProvider()
	orch, _ := seedDemoV4Repo(t, git)
	catalogBefore := string(git.files[config.AddonCatalogPath])

	_, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "0.9.0"})
	if !errors.Is(err, ErrUpgradeDowngradeNeedsConfirmation) {
		t.Fatalf("want ErrUpgradeDowngradeNeedsConfirmation, got %v", err)
	}
	if got, want := err.Error(), UpgradeDowngradeNeedsConfirmationMessage("demo", "1.0.0", "0.9.0"); got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
	if !strings.Contains(err.Error(), "type DOWNGRADE") || !strings.Contains(err.Error(), "--allow-downgrade") {
		t.Errorf("the message must say how to confirm: %s", err)
	}
	if len(git.prs) != 0 || string(git.files[config.AddonCatalogPath]) != catalogBefore {
		t.Fatal("a refused downgrade must write nothing")
	}

	preview, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "0.9.0", DryRun: true})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	wantWarn := UpgradeDowngradePreviewWarning("demo", "1.0.0", "0.9.0")
	found := false
	for _, w := range preview.Warnings {
		if w == wantWarn {
			found = true
		}
	}
	if !found {
		t.Errorf("dry-run warnings = %q, want %q", preview.Warnings, wantWarn)
	}

	if _, err := orch.UpgradeAddon(context.Background(), UpgradeAddonRequest{Addon: "demo", Version: "0.9.0", AllowDowngrade: true}); err != nil {
		t.Fatalf("confirmed downgrade: %v", err)
	}
	if len(git.prs) != 1 || !strings.HasPrefix(git.prs[0].Title, "sharko: downgrade addon demo to 0.9.0") {
		t.Errorf("want one pull request titled as a downgrade, got %+v", git.prs)
	}

	// The batch door asks the same.
	git2 := newMockGitProvider()
	orch2, _ := seedDemoV4Repo(t, git2)
	if _, err := orch2.UpgradeAddons(context.Background(), map[string]string{"demo": "0.9.0"}, nil); !errors.Is(err, ErrUpgradeDowngradeNeedsConfirmation) {
		t.Fatalf("batch: want ErrUpgradeDowngradeNeedsConfirmation, got %v", err)
	}
	if _, err := orch2.UpgradeAddonsAllowingDowngrade(context.Background(), map[string]string{"demo": "0.9.0"}, nil, true); err != nil {
		t.Fatalf("batch, confirmed: %v", err)
	}
}

func TestDropRemovedChartSettings_ParentLeftEmptyGoesToo(t *testing.T) {
	oldD := []byte("a:\n  x: 1\n  y: 2\nb:\n  keep: true\n  gone:\n    deep: 1\n")
	newD := []byte("a: {}\nb:\n  keep: true\n")
	file := []byte("# head\n\na:\n  # x doc\n  x: 1\n  y: 2\n\nb:\n  keep: true\n  gone:\n    deep: 1\n")
	res := dropRemovedChartSettings(file, oldD, newD)
	want := "# head\n\nb:\n  keep: true\n"
	if string(res.File) != want {
		t.Errorf("file =\n%q\nwant\n%q", res.File, want)
	}
	if strings.Join(res.Dropped, ",") != "a,b.gone" {
		t.Errorf("dropped = %v", res.Dropped)
	}
}

func TestDropRemovedChartSettings_FlowStyleIsReportedNotEdited(t *testing.T) {
	oldD := []byte("a: {x: 1, y: 2}\n")
	newD := []byte("a: {y: 2}\n")
	file := []byte("a: {x: 1, y: 2}\n")
	res := dropRemovedChartSettings(file, oldD, newD)
	if string(res.File) != string(file) {
		t.Errorf("a flow-style block must not be edited:\n%s", res.File)
	}
	if strings.Join(res.NotDropped, ",") != "a.x" {
		t.Errorf("not dropped = %v", res.NotDropped)
	}

	// The same block written over several lines: the key line starts with
	// spaces only, so only the flow-style check keeps it from being edited.
	multi := []byte("a: {\n  x: 1,\n  y: 2\n}\n")
	res = dropRemovedChartSettings(multi, oldD, newD)
	if string(res.File) != string(multi) || strings.Join(res.NotDropped, ",") != "a.x" {
		t.Errorf("a multi-line flow block must not be edited: file=%q notDropped=%v", res.File, res.NotDropped)
	}
}

func TestDropRemovedChartSettings_ListAtKeyIndent(t *testing.T) {
	oldD := []byte("hosts:\n- a\n- b\nport: 1\n")
	newD := []byte("port: 1\n")
	file := []byte("hosts:\n- a\n- b\nport: 1\n")
	res := dropRemovedChartSettings(file, oldD, newD)
	if string(res.File) != "port: 1\n" {
		t.Errorf("file = %q", res.File)
	}
}

func TestCheckValuesAgainstChartSchema_NullRemovesADefault(t *testing.T) {
	schema := []byte(`{"type":"object","properties":{"a":{"type":"string"}}}`)
	// The default is a number (the schema refuses it), but the file sets
	// it to null, which Helm reads as "remove it".
	check, err := checkValuesAgainstChartSchema(schema, []byte("a: 1\n"), []byte("a: null\n"))
	if err != nil || len(check.fromFile) != 0 || len(check.fromDefaults) != 0 {
		t.Errorf("check=%+v err=%v", check, err)
	}
	check, err = checkValuesAgainstChartSchema(schema, []byte("a: x\n"), []byte("a: 3\n"))
	if err != nil || len(check.fromFile) != 1 || !strings.HasPrefix(check.fromFile[0].text, "a: ") {
		t.Errorf("check=%+v err=%v", check, err)
	}
}

// The self-check: an edit that would not give exactly "the file minus these
// settings" is thrown away. Here the removed setting carries an anchor that
// another setting points at, so removing its line would break the file.
func TestDropRemovedChartSettings_EditThatBreaksTheFileIsThrownAway(t *testing.T) {
	oldD := []byte("a:\n  x: 1\n  y: 2\nb: 1\n")
	newD := []byte("a:\n  y: 2\nb: 1\n")
	file := []byte("a:\n  x: &v 1\n  y: 2\nb: *v\n")
	res := dropRemovedChartSettings(file, oldD, newD)
	if string(res.File) != string(file) {
		t.Errorf("the file must stay as it is:\n%s", res.File)
	}
	if strings.Join(res.NotDropped, ",") != "a.x" || len(res.Dropped) != 0 {
		t.Errorf("dropped=%v notDropped=%v", res.Dropped, res.NotDropped)
	}
}
